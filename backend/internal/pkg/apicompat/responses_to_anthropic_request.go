package apicompat

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
)

// ResponsesToAnthropicRequest converts a Responses API request into an
// Anthropic Messages request. This is the reverse of AnthropicToResponses and
// enables Anthropic platform groups to accept OpenAI Responses API requests
// by converting them to the native /v1/messages format before forwarding upstream.
func ResponsesToAnthropicRequest(req *ResponsesRequest) (*AnthropicRequest, error) {
	return responsesToAnthropicRequest(req, false)
}

func GeminiResponsesToAnthropicRequest(req *ResponsesRequest) (*AnthropicRequest, error) {
	return responsesToAnthropicRequest(req, true)
}

func responsesToAnthropicRequest(req *ResponsesRequest, inlinePDF bool) (*AnthropicRequest, error) {
	system, messages, err := convertResponsesInputToAnthropic(req.Instructions, req.Input, thinkingReplayOptions{Enabled: claude.IsAdaptiveThinkingModel(req.Model), Scope: req.ThinkingScope, InlinePDF: inlinePDF})
	if err != nil {
		return nil, err
	}

	out := &AnthropicRequest{
		Model:       req.Model,
		Messages:    messages,
		Temperature: req.Temperature,
		TopP:        req.TopP,
		Stream:      req.Stream,
	}

	if len(system) > 0 {
		out.System = system
	}

	// max_output_tokens → max_tokens
	if req.MaxOutputTokens != nil && *req.MaxOutputTokens > 0 {
		out.MaxTokens = *req.MaxOutputTokens
	}
	if out.MaxTokens == 0 {
		// Anthropic requires max_tokens; default to a sensible value.
		out.MaxTokens = 8192
	}

	// Convert tools
	if len(req.Tools) > 0 {
		tools := append([]ResponsesTool(nil), req.Tools...)
		for i := range tools {
			parameters, err := normalizeAnthropicRootSchema(tools[i].Parameters)
			if err != nil {
				return nil, fmt.Errorf("tool %q: %w", tools[i].Name, err)
			}
			tools[i].Parameters = parameters
		}
		out.Tools = convertResponsesToAnthropicTools(tools)
	}

	// Convert tool_choice (reverse of convertAnthropicToolChoiceToResponses)
	if len(req.ToolChoice) > 0 {
		tc, err := convertResponsesToAnthropicToolChoice(req.ToolChoice)
		if err != nil {
			return nil, fmt.Errorf("convert tool_choice: %w", err)
		}
		out.ToolChoice = tc
	}
	if req.ParallelToolCalls != nil && len(out.Tools) > 0 {
		choice := map[string]any{"type": "auto"}
		if len(out.ToolChoice) > 0 {
			if err := json.Unmarshal(out.ToolChoice, &choice); err != nil {
				return nil, fmt.Errorf("convert parallel tool choice: %w", err)
			}
		}
		if choice == nil {
			choice = map[string]any{"type": "auto"}
		}
		if choice["type"] != "none" {
			choice["disable_parallel_tool_use"] = !*req.ParallelToolCalls
			out.ToolChoice, _ = json.Marshal(choice)
		}
	}

	if claude.IsAdaptiveThinkingModel(req.Model) {
		if claude.Claude56ModelID(req.Model) != "" && (req.Temperature != nil || req.TopP != nil) {
			return nil, fmt.Errorf("Claude 5.6 does not support temperature or top_p")
		}

		var choice struct {
			Type string `json:"type"`
		}
		if len(out.ToolChoice) > 0 {
			if err := json.Unmarshal(out.ToolChoice, &choice); err != nil {
				return nil, fmt.Errorf("invalid tool_choice: %w", err)
			}
		}
		if !claude.IsHaiku55(req.Model) && (choice.Type == "any" || choice.Type == "tool") {
			return nil, fmt.Errorf("%s requires tool_choice auto or none", req.Model)
		}
		effort := "medium"
		if claude.IsClaude52(req.Model) {
			effort = "high"
		}
		if req.Reasoning != nil && req.Reasoning.Effort != "" {
			effort = req.Reasoning.Effort
		}
		switch effort {
		case "low", "medium", "high", "xhigh", "max":
		default:
			return nil, fmt.Errorf("unsupported %s reasoning effort %q", req.Model, effort)
		}
		if claude.IsClaude52(req.Model) {
			if req.Temperature != nil && *req.Temperature != 1 {
				return nil, fmt.Errorf("%s supports only temperature=1", req.Model)
			}
			if req.TopP != nil && *req.TopP != 0.99 {
				return nil, fmt.Errorf("%s supports only top_p=0.99", req.Model)
			}
			if req.Temperature != nil && req.TopP != nil {
				return nil, fmt.Errorf("%s does not allow temperature and top_p together", req.Model)
			}
		}
		if !claude.IsHaiku55(req.Model) && !claude.IsClaude52(req.Model) {
			out.Temperature, out.TopP = nil, nil
		}
		out.Thinking = &AnthropicThinking{Type: "adaptive"}
		out.OutputConfig = &AnthropicOutputConfig{Effort: effort}
		return out, nil
	}

	// reasoning.effort → output_config.effort + thinking
	if req.Reasoning != nil && req.Reasoning.Effort != "" {
		effort := mapResponsesEffortToAnthropic(req.Reasoning.Effort)
		out.OutputConfig = &AnthropicOutputConfig{Effort: effort}
		// Enable thinking for non-low efforts
		if effort != "low" {
			out.Thinking = &AnthropicThinking{
				Type:         "enabled",
				BudgetTokens: defaultThinkingBudget(effort),
			}
		}
	}
	// Respect the caller's output cap. Extended thinking needs at least 1024
	// tokens and a budget strictly below max_tokens; otherwise disable it.
	if out.Thinking != nil && out.Thinking.Type == "enabled" {
		if req.MaxOutputTokens == nil && out.MaxTokens <= out.Thinking.BudgetTokens {
			out.MaxTokens = out.Thinking.BudgetTokens + 1024
		} else if out.MaxTokens <= 1024 {
			out.Thinking = nil
		} else if out.Thinking.BudgetTokens >= out.MaxTokens {
			out.Thinking.BudgetTokens = out.MaxTokens - 1
		}
	}

	return out, nil
}

// defaultThinkingBudget returns a sensible thinking budget based on effort level.
func defaultThinkingBudget(effort string) int {
	switch effort {
	case "low":
		return 1024
	case "medium":
		return 4096
	case "high":
		return 10240
	case "max":
		return 32768
	default:
		return 10240
	}
}

// mapResponsesEffortToAnthropic converts OpenAI Responses reasoning effort to
// Anthropic effort levels. Reverse of mapAnthropicEffortToResponses.
//
//	low    → low
//	medium → medium
//	high   → high
//	xhigh  → max
func mapResponsesEffortToAnthropic(effort string) string {
	if effort == "xhigh" {
		return "max"
	}
	return effort // low→low, medium→medium, high→high, unknown→passthrough
}

// convertResponsesInputToAnthropic extracts system prompt and messages from
// Responses API instructions + input. Returns the system as raw JSON (for
// Anthropic's polymorphic system field) and a list of Anthropic messages.
type thinkingReplayOptions struct {
	Enabled   bool
	Scope     string
	InlinePDF bool
}

func convertResponsesInputToAnthropic(instructions string, inputRaw json.RawMessage, thinkingOptions ...thinkingReplayOptions) (json.RawMessage, []AnthropicMessage, error) {
	preserveThinking := len(thinkingOptions) > 0 && thinkingOptions[0].Enabled
	scope := ""
	if len(thinkingOptions) > 0 {
		scope = thinkingOptions[0].Scope
	}
	var systemParts []string
	if strings.TrimSpace(instructions) != "" {
		systemParts = append(systemParts, strings.TrimSpace(instructions))
	}

	// Try as plain string input.
	var inputStr string
	if err := json.Unmarshal(inputRaw, &inputStr); err == nil {
		content, _ := json.Marshal(inputStr)
		var system json.RawMessage
		if len(systemParts) > 0 {
			system, _ = json.Marshal(strings.Join(systemParts, "\n\n"))
		}
		return system, []AnthropicMessage{{Role: "user", Content: content}}, nil
	}

	var items []ResponsesInputItem
	if err := json.Unmarshal(inputRaw, &items); err != nil {
		return nil, nil, fmt.Errorf("parse responses input: %w", err)
	}

	var messages []AnthropicMessage
	seenOutput := false
	nativeAnthropic := len(thinkingOptions) == 0 || !thinkingOptions[0].InlinePDF
	for _, item := range items {
		if nativeAnthropic && (item.Role == "assistant" || item.Type == "function_call" || item.Type == "reasoning") {
			seenOutput = true
		}
		switch {
		case item.Role == "system" || item.Role == "developer":
			// System/developer prompts → Anthropic system field.
			text := extractTextFromContent(item.Content)
			if text != "" && seenOutput {
				content, _ := json.Marshal("<system-reminder>\n" + text + "\n</system-reminder>")
				messages = append(messages, AnthropicMessage{Role: "user", Content: content})
			} else if text != "" {
				systemParts = append(systemParts, text)
			}

		case item.Type == "reasoning":
			if !preserveThinking || item.EncryptedContent == "" {
				continue
			}
			if item.Role != "" && item.Role != "assistant" {
				return nil, nil, fmt.Errorf("thinking item must be assistant content")
			}
			block, err := decodeAnthropicThinking(item.EncryptedContent, scope, item.ID)
			if err != nil {
				return nil, nil, err
			}
			raw, _ := json.Marshal([]AnthropicContentBlock{block})
			messages = append(messages, AnthropicMessage{Role: "assistant", Content: raw})

		case item.Type == "function_call":
			// function_call → assistant message with tool_use block
			input := json.RawMessage("{}")
			if item.Arguments != "" {
				candidate := bytes.TrimSpace([]byte(item.Arguments))
				var object map[string]json.RawMessage
				if json.Valid(candidate) && json.Unmarshal(candidate, &object) == nil && object != nil {
					input = json.RawMessage(candidate)
				}
			}
			block := AnthropicContentBlock{
				Type:  "tool_use",
				ID:    fromResponsesCallIDToAnthropic(item.CallID),
				Name:  item.Name,
				Input: input,
			}
			blockJSON, _ := json.Marshal([]AnthropicContentBlock{block})
			messages = append(messages, AnthropicMessage{
				Role:    "assistant",
				Content: blockJSON,
			})

		case item.Type == "function_call_output":
			// function_call_output → user message with tool_result block
			contentJSON := responsesFunctionOutputToAnthropicContent(item)
			block := AnthropicContentBlock{
				Type:      "tool_result",
				ToolUseID: fromResponsesCallIDToAnthropic(item.CallID),
				Content:   contentJSON,
			}
			blockJSON, _ := json.Marshal([]AnthropicContentBlock{block})
			messages = append(messages, AnthropicMessage{
				Role:    "user",
				Content: blockJSON,
			})

		case item.Role == "user":
			content, err := convertResponsesUserToAnthropicContent(item.Content, len(thinkingOptions) > 0 && thinkingOptions[0].InlinePDF)
			if err != nil {
				return nil, nil, err
			}
			messages = append(messages, AnthropicMessage{
				Role:    "user",
				Content: content,
			})

		case item.Role == "assistant":
			content, err := convertResponsesAssistantToAnthropicContent(item.Content)
			if err != nil {
				return nil, nil, err
			}
			messages = append(messages, AnthropicMessage{
				Role:    "assistant",
				Content: content,
			})

		default:
			// Unknown role/type — attempt as user message
			if item.Content != nil {
				messages = append(messages, AnthropicMessage{
					Role:    "user",
					Content: item.Content,
				})
			}
		}
	}

	messages = mergeConsecutiveMessages(messages)
	allowInlineAudio := len(thinkingOptions) > 0 && thinkingOptions[0].InlinePDF
	messages = sanitizeAnthropicMessages(messages, allowInlineAudio)
	messages = normalizeAnthropicToolPairing(messages)
	messages = mergeConsecutiveMessages(messages)
	if len(messages) == 0 {
		return nil, nil, fmt.Errorf("responses input contains no convertible messages")
	}

	var system json.RawMessage
	if len(systemParts) > 0 {
		system, _ = json.Marshal(strings.Join(systemParts, "\n\n"))
	}

	return system, messages, nil
}

// sanitizeAnthropicMessages removes Responses-only or malformed content blocks
// before the request reaches Anthropic. Responses can contain reasoning,
// provider-specific output items, and partially assembled tool calls that are
// not legal Messages blocks. Unknown blocks are ignored; valid text/image
// content is preserved. This is a pure conversion step and does not affect
// scheduling, caching, or usage accounting.
func sanitizeAnthropicMessages(messages []AnthropicMessage, allowInlineAudio ...bool) []AnthropicMessage {
	keepAudio := len(allowInlineAudio) > 0 && allowInlineAudio[0]
	out := make([]AnthropicMessage, 0, len(messages))
	for _, message := range messages {
		blocks := parseContentBlocks(message.Content)
		if blocks == nil {
			// Anthropic accepts a string or an array of content blocks only.
			// Preserve neither null/object/invalid JSON content: forwarding it
			// can make json.Marshal fail later and produce an empty message.
			continue
		}
		kept := make([]AnthropicContentBlock, 0, len(blocks))
		for _, block := range blocks {
			switch block.Type {
			case "text":
				if strings.TrimSpace(block.Text) != "" {
					kept = append(kept, block)
				}
			case "image":
				if block.Source != nil && strings.TrimSpace(block.Source.MediaType) != "" && strings.TrimSpace(block.Source.Data) != "" {
					kept = append(kept, block)
				}
			case "audio":
				if keepAudio && block.Source != nil && strings.TrimSpace(block.Source.MediaType) != "" && strings.TrimSpace(block.Source.Data) != "" {
					kept = append(kept, block)
				}
			case "tool_use":
				if strings.TrimSpace(block.ID) != "" && strings.TrimSpace(block.Name) != "" {
					// Anthropic requires tool_use.input to be a JSON object.
					// A partially assembled or malformed Responses call must not
					// poison the whole serialized content array.
					trimmedInput := bytes.TrimSpace(block.Input)
					var inputObject map[string]json.RawMessage
					if len(trimmedInput) == 0 || !json.Valid(trimmedInput) || json.Unmarshal(trimmedInput, &inputObject) != nil || inputObject == nil {
						block.Input = json.RawMessage(`{}`)
					}
					kept = append(kept, block)
				}
			case "tool_result":
				if strings.TrimSpace(block.ToolUseID) != "" {
					if len(bytes.TrimSpace(block.Content)) > 0 && !json.Valid(block.Content) {
						fallback, _ := json.Marshal("(invalid tool result)")
						block.Content = fallback
					}
					kept = append(kept, block)
				}
			case "redacted_thinking":
				if block.Data != "" {
					kept = append(kept, block)
				}
			case "thinking":
				// Responses reasoning items are not valid historical Anthropic
				// thinking blocks unless a provider signature is present. Drop
				// unsigned blocks to avoid upstream validation failures.
				if strings.TrimSpace(block.Signature) != "" {
					kept = append(kept, block)
				}
			}
		}
		if len(kept) == 0 {
			continue
		}
		out = append(out, anthropicMessageFromBlocks(message.Role, kept))
	}
	return out
}

func responsesFunctionOutputToAnthropicContent(item ResponsesInputItem) json.RawMessage {
	if len(item.outputRaw) == 0 {
		output := item.Output
		if output == "" {
			output = "(empty)"
		}
		content, _ := json.Marshal(output)
		return content
	}
	var parts []ResponsesContentPart
	if err := json.Unmarshal(item.outputRaw, &parts); err == nil {
		blocks := make([]AnthropicContentBlock, 0, len(parts))
		for _, part := range parts {
			switch part.Type {
			case "input_text", "output_text", "text":
				if part.Text != "" {
					blocks = append(blocks, AnthropicContentBlock{Type: "text", Text: part.Text})
				}
			case "input_image":
				if source := responsesImageSource(part.ImageURL); source != nil {
					blocks = append(blocks, AnthropicContentBlock{Type: "image", Source: source})
				}
			}
		}
		if len(blocks) > 0 {
			content, _ := json.Marshal(blocks)
			return content
		}
		if len(parts) == 0 {
			content, _ := json.Marshal("(empty)")
			return content
		}
	}
	content, _ := json.Marshal(item.Output)
	return content
}

func normalizeAnthropicToolPairing(messages []AnthropicMessage) []AnthropicMessage {
	results := make(map[string]AnthropicContentBlock)
	for _, m := range messages {
		if m.Role != "user" {
			continue
		}
		for _, b := range parseContentBlocks(m.Content) {
			if b.Type == "tool_result" && b.ToolUseID != "" {
				results[b.ToolUseID] = b
			}
		}
	}

	out := make([]AnthropicMessage, 0, len(messages))
	for _, m := range messages {
		blocks := parseContentBlocks(m.Content)
		switch m.Role {
		case "assistant":
			var toolUses, others []AnthropicContentBlock
			for _, b := range blocks {
				if b.Type == "tool_use" {
					toolUses = append(toolUses, b)
				} else {
					others = append(others, b)
				}
			}
			if len(toolUses) == 0 {
				out = append(out, m)
				continue
			}
			kept := make([]AnthropicContentBlock, 0, len(toolUses))
			for _, tu := range toolUses {
				if _, ok := results[tu.ID]; ok {
					kept = append(kept, tu)
				}
			}
			if len(kept) == 0 {
				if len(others) > 0 {
					out = append(out, anthropicMessageFromBlocks("assistant", others))
				}
				continue
			}
			asstBlocks := make([]AnthropicContentBlock, 0, len(others)+len(kept))
			asstBlocks = append(asstBlocks, others...)
			asstBlocks = append(asstBlocks, kept...)
			out = append(out, anthropicMessageFromBlocks("assistant", asstBlocks))

			resBlocks := make([]AnthropicContentBlock, 0, len(kept))
			for _, tu := range kept {
				resBlocks = append(resBlocks, results[tu.ID])
			}
			out = append(out, anthropicMessageFromBlocks("user", resBlocks))
		case "user":
			var nonResult []AnthropicContentBlock
			hasResult := false
			for _, b := range blocks {
				if b.Type == "tool_result" {
					hasResult = true
					continue
				}
				nonResult = append(nonResult, b)
			}
			if !hasResult {
				out = append(out, m)
				continue
			}
			if len(nonResult) > 0 {
				out = append(out, anthropicMessageFromBlocks("user", nonResult))
			}
		default:
			out = append(out, m)
		}
	}
	return out
}

func anthropicMessageFromBlocks(role string, blocks []AnthropicContentBlock) AnthropicMessage {
	content, _ := json.Marshal(blocks)
	return AnthropicMessage{Role: role, Content: content}
}

// extractTextFromContent extracts text from a content field that may be a
// plain string or an array of content parts.
func extractTextFromContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []ResponsesContentPart
	if err := json.Unmarshal(raw, &parts); err == nil {
		var texts []string
		for _, p := range parts {
			if (p.Type == "input_text" || p.Type == "output_text" || p.Type == "text") && p.Text != "" {
				texts = append(texts, p.Text)
			}
		}
		return strings.Join(texts, "\n\n")
	}
	return ""
}

// convertResponsesUserToAnthropicContent converts a Responses user message
// content field into Anthropic content blocks JSON.
func convertResponsesUserToAnthropicContent(raw json.RawMessage, inlinePDF bool) (json.RawMessage, error) {
	if len(raw) == 0 {
		return json.Marshal("") // empty string content
	}

	// Try plain string.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return json.Marshal(s)
	}

	// Array of content parts → Anthropic content blocks.
	var parts []ResponsesContentPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		// Pass through as-is if we can't parse
		return raw, nil
	}

	var blocks []AnthropicContentBlock
	for _, p := range parts {
		switch p.Type {
		case "input_text", "text":
			if p.Text != "" {
				blocks = append(blocks, AnthropicContentBlock{
					Type: "text",
					Text: p.Text,
				})
			}
		case "input_image":
			src := responsesImageSource(p.ImageURL)
			if src != nil {
				blocks = append(blocks, AnthropicContentBlock{
					Type:   "image",
					Source: src,
				})
			}
		case "input_file":
			if !inlinePDF {
				continue
			}
			if audio, ok := responsesInlineAudioSource(p.FileData); ok && p.FileID == "" {
				blocks = append(blocks, AnthropicContentBlock{Type: "audio", Source: audio})
				continue
			}
			data, ok := strings.CutPrefix(p.FileData, "data:application/pdf;base64,")
			if !ok || p.FileID != "" || len(data) == 0 || len(data) > 16<<20 {
				return nil, fmt.Errorf("Gemini input_file requires an inline PDF")
			}
			decoded, err := base64.StdEncoding.DecodeString(data)
			if err != nil || !bytes.HasPrefix(decoded, []byte("%PDF-")) {
				return nil, fmt.Errorf("Gemini input_file contains invalid PDF data")
			}
			blocks = append(blocks, AnthropicContentBlock{Type: "document", Source: &AnthropicImageSource{Type: "base64", MediaType: "application/pdf", Data: data}})
		}
	}

	if len(blocks) == 0 {
		return json.Marshal("")
	}
	return json.Marshal(blocks)
}

func responsesInlineAudioSource(fileData string) (*AnthropicImageSource, bool) {
	const maxInlineAudioBytes = 16 << 20
	if !strings.HasPrefix(fileData, "data:") {
		return nil, false
	}
	metadata, encoded, ok := strings.Cut(strings.TrimPrefix(fileData, "data:"), ",")
	if !ok || !strings.HasSuffix(strings.ToLower(metadata), ";base64") {
		return nil, false
	}
	mimeType := strings.TrimSuffix(metadata, ";base64")
	switch strings.ToLower(mimeType) {
	case "audio/wav", "audio/mpeg", "audio/ogg", "audio/flac", "audio/aac", "audio/mp4":
	default:
		return nil, false
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(decoded) == 0 || len(decoded) > maxInlineAudioBytes {
		return nil, false
	}
	return &AnthropicImageSource{Type: "base64", MediaType: mimeType, Data: encoded}, true
}

// convertResponsesAssistantToAnthropicContent converts a Responses assistant
// message content field into Anthropic content blocks JSON.
func convertResponsesAssistantToAnthropicContent(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return json.Marshal([]AnthropicContentBlock{{Type: "text", Text: ""}})
	}

	// Try plain string.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return json.Marshal([]AnthropicContentBlock{{Type: "text", Text: s}})
	}

	// Array of content parts → Anthropic content blocks.
	var parts []ResponsesContentPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		return raw, nil
	}

	var blocks []AnthropicContentBlock
	for _, p := range parts {
		switch p.Type {
		case "output_text", "text":
			if p.Text != "" {
				blocks = append(blocks, AnthropicContentBlock{
					Type: "text",
					Text: p.Text,
				})
			}
		}
	}

	if len(blocks) == 0 {
		blocks = append(blocks, AnthropicContentBlock{Type: "text", Text: ""})
	}
	return json.Marshal(blocks)
}

// fromResponsesCallIDToAnthropic converts an OpenAI function call ID back to
// Anthropic format. Reverses toResponsesCallID.
func fromResponsesCallIDToAnthropic(id string) string {
	// If it has our "fc_" prefix wrapping a known Anthropic prefix, strip it
	if after, ok := strings.CutPrefix(id, "fc_"); ok {
		if strings.HasPrefix(after, "toolu_") || strings.HasPrefix(after, "call_") {
			return after
		}
	}
	// Generate a synthetic Anthropic tool ID
	if !strings.HasPrefix(id, "toolu_") && !strings.HasPrefix(id, "call_") {
		return "toolu_" + id
	}
	return id
}

// dataURIToAnthropicImageSource parses a data URI into an AnthropicImageSource.
func responsesImageSource(raw string) *AnthropicImageSource {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "data:") {
		return dataURIToAnthropicImageSource(raw)
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil
	}
	return &AnthropicImageSource{Type: "url", URL: raw}
}

func dataURIToAnthropicImageSource(dataURI string) *AnthropicImageSource {
	if !strings.HasPrefix(dataURI, "data:") {
		return nil
	}
	// Format: data:<media_type>;base64,<data>
	rest := strings.TrimPrefix(dataURI, "data:")
	semicolonIdx := strings.Index(rest, ";")
	if semicolonIdx < 0 {
		return nil
	}
	mediaType := rest[:semicolonIdx]
	rest = rest[semicolonIdx+1:]
	if !strings.HasPrefix(rest, "base64,") {
		return nil
	}
	data := strings.TrimPrefix(rest, "base64,")
	return &AnthropicImageSource{
		Type:      "base64",
		MediaType: mediaType,
		Data:      data,
	}
}

// mergeConsecutiveMessages merges consecutive messages with the same role
// because Anthropic requires alternating user/assistant turns.
func mergeConsecutiveMessages(messages []AnthropicMessage) []AnthropicMessage {
	if len(messages) <= 1 {
		return messages
	}

	var merged []AnthropicMessage
	for _, msg := range messages {
		if len(merged) == 0 || merged[len(merged)-1].Role != msg.Role {
			merged = append(merged, msg)
			continue
		}

		// Same role — merge content arrays
		last := &merged[len(merged)-1]
		lastBlocks := parseContentBlocks(last.Content)
		newBlocks := parseContentBlocks(msg.Content)
		combined := append(lastBlocks, newBlocks...)
		last.Content, _ = json.Marshal(combined)
	}
	return merged
}

// parseContentBlocks attempts to parse content as []AnthropicContentBlock.
// If it's a string, wraps it in a text block.
func parseContentBlocks(raw json.RawMessage) []AnthropicContentBlock {
	var blocks []AnthropicContentBlock
	if err := json.Unmarshal(raw, &blocks); err == nil {
		return blocks
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return []AnthropicContentBlock{{Type: "text", Text: s}}
	}
	return nil
}

// convertResponsesToAnthropicTools maps Responses API tools to Anthropic format.
// Reverse of convertAnthropicToolsToResponses.
func convertResponsesToAnthropicTools(tools []ResponsesTool) []AnthropicTool {
	var out []AnthropicTool
	for _, t := range tools {
		switch t.Type {
		case "web_search", "google_search", "web_search_20250305":
			out = append(out, AnthropicTool{
				Type: "web_search_20250305",
				Name: "web_search",
			})
		case "function":
			out = append(out, AnthropicTool{
				Name:        t.Name,
				Description: t.Description,
				InputSchema: normalizeAnthropicInputSchema(t.Parameters),
			})
		case "custom":
			out = append(out, AnthropicTool{
				Name:        t.Name,
				Description: t.Description,
				InputSchema: normalizeAnthropicInputSchema(t.Parameters),
			})
		default:
			// Pass through unknown tool types
			out = append(out, AnthropicTool{
				Type:        t.Type,
				Name:        t.Name,
				Description: t.Description,
				InputSchema: normalizeAnthropicInputSchema(t.Parameters),
			})
		}
	}
	return out
}

// normalizeAnthropicInputSchema ensures input_schema is a valid object schema.
func normalizeAnthropicInputSchema(schema json.RawMessage) json.RawMessage {
	const emptyObjectSchema = `{"type":"object","properties":{}}`

	trimmed := strings.TrimSpace(string(schema))
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage(emptyObjectSchema)
	}

	var m map[string]json.RawMessage
	if err := json.Unmarshal(schema, &m); err != nil {
		return json.RawMessage(emptyObjectSchema)
	}

	typeRaw, ok := m["type"]
	if !ok || strings.TrimSpace(string(typeRaw)) == "" || string(typeRaw) == "null" {
		m["type"] = json.RawMessage(`"object"`)
	} else {
		var typ string
		if err := json.Unmarshal(typeRaw, &typ); err != nil || typ != "object" {
			return json.RawMessage(emptyObjectSchema)
		}
	}

	if _, ok := m["properties"]; !ok {
		m["properties"] = json.RawMessage(`{}`)
	}

	out, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage(emptyObjectSchema)
	}
	return out
}

// convertResponsesToAnthropicToolChoice maps Responses tool_choice to Anthropic format.
// Reverse of convertAnthropicToolChoiceToResponses.
//
//	"auto"                                     → {"type":"auto"}
//	"required"                                 → {"type":"any"}
//	"none"                                     → {"type":"none"}
//	{"type":"function","name":"X"}                 → {"type":"tool","name":"X"}
//	{"type":"function","function":{"name":"X"}}     → {"type":"tool","name":"X"} // legacy
func convertResponsesToAnthropicToolChoice(raw json.RawMessage) (json.RawMessage, error) {
	// Try as string first
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		switch s {
		case "auto":
			return json.Marshal(map[string]string{"type": "auto"})
		case "required":
			return json.Marshal(map[string]string{"type": "any"})
		case "none":
			return json.Marshal(map[string]string{"type": "none"})
		default:
			return raw, nil
		}
	}

	// Try as object with type=function
	var tc struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &tc); err == nil && tc.Type == "function" {
		name := strings.TrimSpace(tc.Name)
		if name == "" {
			name = strings.TrimSpace(tc.Function.Name)
		}
		if name == "" {
			return raw, nil
		}
		return json.Marshal(map[string]string{
			"type": "tool",
			"name": name,
		})
	}

	// Pass through unknown
	return raw, nil
}
