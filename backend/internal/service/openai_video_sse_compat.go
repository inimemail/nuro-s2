package service

import (
	"bytes"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// forEachOpenAISSEFrame visits complete frames in buffered upstream output.
// It accepts CRLF and multi-line data fields and intentionally ignores a final
// unterminated frame so incomplete JSON is never treated as authoritative usage.
func forEachOpenAISSEFrame(body string, visit func(eventType string, data []byte)) {
	if visit == nil {
		return
	}
	body = strings.ReplaceAll(body, "\r\n", "\n")
	for {
		boundary := strings.Index(body, "\n\n")
		if boundary < 0 {
			return
		}
		frame := body[:boundary]
		body = body[boundary+2:]
		var eventType string
		var dataLines []string
		for _, line := range strings.Split(frame, "\n") {
			if strings.HasPrefix(line, "event:") {
				eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				dataLines = append(dataLines, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			}
		}
		if len(dataLines) == 0 {
			continue
		}
		data := []byte(strings.Join(dataLines, "\n"))
		if bytes.Equal(bytes.TrimSpace(data), []byte("[DONE]")) {
			return
		}
		if !gjson.ValidBytes(data) {
			if isOpenAIVideoTerminalSSEEvent(eventType) {
				return
			}
			continue
		}
		eventType = effectiveOpenAISSEEventType(data, eventType)
		visit(eventType, data)
		if isOpenAIVideoTerminalSSEEvent(eventType) {
			return
		}
	}
}

func effectiveOpenAISSEEventType(data []byte, eventType string) string {
	if typ := strings.TrimSpace(gjson.GetBytes(data, "type").String()); typ != "" {
		return typ
	}
	return strings.TrimSpace(eventType)
}

func openAIStreamEventTypeIsTerminal(eventType string) bool {
	switch strings.TrimSpace(eventType) {
	case "response.completed", "response.failed", "response.incomplete", "response.cancelled", "response.canceled", "response.done":
		return true
	default:
		return false
	}
}

func openAIVideoTerminalResponse(data []byte) gjson.Result {
	response := gjson.GetBytes(data, "response")
	if !response.IsObject() {
		response = gjson.GetBytes(data, "data.response")
	}
	return response
}

// Use the same terminal snapshot for the client payload and billing even
// when the provider sends the event name only in the SSE event field.
func openAIVideoUsageSnapshot(data []byte, eventType string) []byte {
	if openAIStreamEventTypeIsTerminal(eventType) {
		response := openAIVideoTerminalResponse(data)
		if _, ok := openAIUsageFromGJSON(response.Get("usage")); ok {
			return []byte(response.Raw)
		}
	}
	return data
}

func openAIUsageHasTokens(usage *OpenAIUsage) bool {
	return usage != nil && (usage.InputTokens > 0 || usage.ImageInputTokens > 0 || usage.OutputTokens > 0 || usage.CacheReadInputTokens > 0 || usage.CacheCreationInputTokens > 0 || usage.ImageOutputTokens > 0 || usage.ImageCacheReadTokens > 0)
}

func (s *OpenAIGatewayService) parseSSEUsageBytesWithType(data []byte, eventType string, usage *OpenAIUsage) {
	if usage == nil || len(data) == 0 || strings.TrimSpace(string(data)) == "[DONE]" || !bytes.Contains(data, []byte(`"usage"`)) {
		return
	}
	parsed, ok := extractOpenAIUsageFromJSONBytes(data)
	if !ok {
		return
	}
	if openAIStreamEventTypeIsTerminal(effectiveOpenAISSEEventType(data, eventType)) {
		if !openAIUsageHasTokens(&parsed) && openAIUsageHasTokens(usage) {
			return
		}
		*usage = parsed
		return
	}
	mergeOpenAIVideoUsageNonZero(usage, parsed)
}

func mergeOpenAIVideoUsageNonZero(dst *OpenAIUsage, src OpenAIUsage) {
	dst.usageInvalid = dst.usageInvalid || src.usageInvalid
	if src.InputTokens > 0 {
		dst.InputTokens = src.InputTokens
	}
	if src.ImageInputTokens > 0 {
		dst.ImageInputTokens = src.ImageInputTokens
	}
	if src.ImageCacheReadTokens > 0 {
		dst.ImageCacheReadTokens = src.ImageCacheReadTokens
	}
	if src.OutputTokens > 0 {
		dst.OutputTokens = src.OutputTokens
	}
	if src.CacheCreationInputTokens > 0 {
		dst.CacheCreationInputTokens = src.CacheCreationInputTokens
		dst.CacheCreation5mTokens = src.CacheCreation5mTokens
		dst.CacheCreation1hTokens = src.CacheCreation1hTokens
	}
	if src.CacheReadInputTokens > 0 {
		dst.CacheReadInputTokens = src.CacheReadInputTokens
	}
	if src.ImageOutputTokens > 0 {
		dst.ImageOutputTokens = src.ImageOutputTokens
	}
}

// Observe only complete events belonging to this turn. A read may contain
// data after the terminal event or an unterminated tail on disconnect.
func observeOpenAIVideoSSE(observer *upstreamResponseModelObserver, body string) (terminalType string, payload []byte) {
	forEachOpenAISSEFrame(body, func(event string, data []byte) {
		if nested := gjson.GetBytes(data, "data.response"); nested.IsObject() && !gjson.GetBytes(data, "response").IsObject() {
			observer.ObserveOpenAI([]byte(nested.Raw), event)
		} else {
			observer.ObserveOpenAI(data, event)
		}
		if isOpenAIVideoTerminalSSEEvent(event) {
			terminalType, payload = event, data
		}
	})
	return
}

func openAIResponsesOutputHasVisibleProduct(output gjson.Result) bool {
	for _, item := range output.Array() {
		if !item.IsObject() {
			return true
		}
		switch strings.TrimSpace(item.Get("type").String()) {
		case "reasoning":
			continue
		case "message":
			if text := item.Get("text"); text.Exists() && strings.TrimSpace(text.String()) != "" {
				return true
			}
			content := item.Get("content")
			if content.Type == gjson.String && strings.TrimSpace(content.String()) != "" {
				return true
			}
			for _, part := range content.Array() {
				if (part.Get("type").String() == "output_text" || part.Get("type").String() == "text") && strings.TrimSpace(part.Get("text").String()) != "" {
					return true
				}
				if part.Get("type").String() == "refusal" && strings.TrimSpace(part.Get("refusal").String()) != "" {
					return true
				}
			}
		default:
			return true
		}
	}
	return false
}

func restoreOpenAIResponsesInstructionsEchoInResponse(c *gin.Context, payload []byte) []byte {
	return restoreOpenAIResponsesInstructions(c, payload, "instructions")
}

func openAIVideoObserverServiceTier(observer *upstreamResponseModelObserver, account *Account) string {
	if observer == nil {
		return ""
	}
	observer.mu.RLock()
	defer observer.mu.RUnlock()
	if account.IsOpenAIIgnoreDefaultServiceTierDowngradeEnabled() {
		return observer.modelOptionalTier
	}
	return observer.serviceTier
}
