package apicompat

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagetokens"
)

const (
	toolOutputMediaMarker      = "[Tool output media moved to the following user message]"
	toolOutputMediaAttribution = "[Tool output media for call %s]"
)

type toolOutputMediaByCallID map[string][]ChatContentPart

// ResponsesToChatCompletionsRequest converts a Responses API request into a
// Chat Completions request for upstreams that only implement
// /v1/chat/completions.
func ResponsesToChatCompletionsRequest(req *ResponsesRequest) (*ChatCompletionsRequest, error) {
	if req == nil {
		return nil, fmt.Errorf("responses request is nil")
	}

	messages, err := responsesInputToChatMessages(req.Instructions, req.Input)
	if err != nil {
		return nil, err
	}

	out := &ChatCompletionsRequest{
		Model:               req.Model,
		Messages:            messages,
		MaxCompletionTokens: req.MaxOutputTokens,
		Temperature:         req.Temperature,
		TopP:                req.TopP,
		Stop:                req.Stop,
		Stream:              req.Stream,
		ServiceTier:         req.ServiceTier,
		ParallelToolCalls:   req.ParallelToolCalls,
	}
	if req.Reasoning != nil {
		out.ReasoningEffort = req.Reasoning.Effort
	}
	effectiveTools, err := EffectiveResponsesTools(req)
	if err != nil {
		return nil, err
	}
	if len(effectiveTools) > 0 {
		tools, err := responsesToolsToChatTools(effectiveTools)
		if err != nil {
			return nil, err
		}
		out.Tools = tools
	}
	if len(out.Tools) > 0 && len(req.ToolChoice) > 0 {
		declared := make(map[string]bool, len(out.Tools))
		for _, tool := range out.Tools {
			if tool.Function != nil {
				declared[tool.Function.Name] = true
			}
		}
		out.ToolChoice = responsesToolChoiceToChatToolChoice(req.ToolChoice, declared)
	}
	if req.Text != nil {
		out.ResponseFormat = responsesTextFormatToChatResponseFormat(req.Text.Format)
	}

	return out, nil
}

// EffectiveResponsesTools returns tools declared either at the top level or
// in a Codex additional_tools input item. The latter is a client-side carrier
// and must not become a chat message when falling back to Chat Completions.
func EffectiveResponsesTools(req *ResponsesRequest) ([]ResponsesTool, error) {
	if req == nil {
		return nil, nil
	}

	tools := make([]ResponsesTool, 0, len(req.Tools))
	seen := make(map[string]struct{}, len(req.Tools))
	appendTool := func(tool ResponsesTool) error {
		encoded, err := json.Marshal(tool)
		if err != nil {
			return fmt.Errorf("encode responses tool: %w", err)
		}
		key := string(encoded)
		if _, exists := seen[key]; exists {
			return nil
		}
		seen[key] = struct{}{}
		tools = append(tools, tool)
		return nil
	}
	for _, tool := range req.Tools {
		if err := appendTool(tool); err != nil {
			return nil, err
		}
	}
	inputRaw := bytesTrimSpace(req.Input)
	if len(inputRaw) == 0 || string(inputRaw) == "null" || inputRaw[0] != '[' {
		return tools, nil
	}

	var items []json.RawMessage
	if err := json.Unmarshal(inputRaw, &items); err != nil {
		return nil, fmt.Errorf("parse responses input for additional tools: %w", err)
	}
	hasDiscovery := false
	for _, raw := range items {
		raw = bytesTrimSpace(raw)
		if len(raw) == 0 || raw[0] != '{' {
			continue
		}
		var item struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("parse responses additional tools item: %w", err)
		}
		if item.Type == "tool_search_output" {
			hasDiscovery = true
		}
		if item.Type != "additional_tools" {
			continue
		}
		var additional struct {
			Tools []ResponsesTool `json:"tools"`
		}
		if err := json.Unmarshal(raw, &additional); err != nil {
			return nil, fmt.Errorf("parse responses additional tools item: %w", err)
		}
		for _, tool := range additional.Tools {
			if err := appendTool(tool); err != nil {
				return nil, err
			}
		}
	}
	if !hasDiscovery || !HasToolSearchTool(tools) {
		return tools, nil
	}
	// Promote tools returned by a successful client-side tool search using the
	// same conflict checks as the native Responses adapter.
	toolsJSON, err := json.Marshal(tools)
	if err != nil {
		return nil, err
	}
	var rawTools, rawInput []any
	toolDecoder := json.NewDecoder(bytes.NewReader(toolsJSON))
	toolDecoder.UseNumber()
	if err := toolDecoder.Decode(&rawTools); err != nil {
		return nil, err
	}
	inputDecoder := json.NewDecoder(bytes.NewReader(inputRaw))
	inputDecoder.UseNumber()
	if err := inputDecoder.Decode(&rawInput); err != nil {
		return nil, err
	}
	request := map[string]any{"tools": rawTools, "input": rawInput}
	if changed, err := promoteResponsesToolSearchDiscoveries(request); err != nil {
		return nil, err
	} else if changed {
		encoded, err := json.Marshal(request["tools"])
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(encoded, &tools); err != nil {
			return nil, err
		}
	}
	return tools, nil
}

func CustomToolNames(tools []ResponsesTool) map[string]bool {
	var out map[string]bool
	for _, tool := range tools {
		if tool.Type == "custom" && tool.Name != "" {
			if out == nil {
				out = make(map[string]bool)
			}
			out[tool.Name] = true
		}
	}
	return out
}

type NamespacedToolName struct {
	Namespace string
	Name      string
}

func NamespaceToolNames(tools []ResponsesTool) map[string]NamespacedToolName {
	var out map[string]NamespacedToolName
	for _, tool := range tools {
		if tool.Type != "namespace" || tool.Name == "" {
			continue
		}
		children := tool.Tools
		if len(children) == 0 {
			children = tool.Children
		}
		for _, child := range children {
			if child.Type != "function" || child.Name == "" {
				continue
			}
			if out == nil {
				out = make(map[string]NamespacedToolName)
			}
			out[flattenNamespaceToolName(tool.Name, child.Name)] = NamespacedToolName{Namespace: tool.Name, Name: child.Name}
		}
	}
	return out
}

func HasToolSearchTool(tools []ResponsesTool) bool {
	for _, tool := range tools {
		if tool.Type == "tool_search" {
			return true
		}
	}
	return false
}

func responsesInputToChatMessages(instructions string, inputRaw json.RawMessage) ([]ChatMessage, error) {
	var messages []ChatMessage
	if strings.TrimSpace(instructions) != "" {
		content, _ := json.Marshal(instructions)
		messages = append(messages, ChatMessage{Role: "system", Content: content})
	}

	inputRaw = bytesTrimSpace(inputRaw)
	if len(inputRaw) == 0 || string(inputRaw) == "null" {
		return messages, nil
	}

	var inputText string
	if err := json.Unmarshal(inputRaw, &inputText); err == nil {
		content, _ := json.Marshal(inputText)
		messages = append(messages, ChatMessage{Role: "user", Content: content})
		return messages, nil
	}

	var rawItems []json.RawMessage
	if err := json.Unmarshal(inputRaw, &rawItems); err != nil {
		return nil, fmt.Errorf("parse responses input: %w", err)
	}

	built, mediaByCallID, err := buildChatMessagesFromItems(messages, rawItems)
	if err != nil {
		return nil, err
	}
	return normalizeChatMessagesWithToolOutputMedia(built, mediaByCallID), nil
}

func buildChatMessagesFromItems(messages []ChatMessage, rawItems []json.RawMessage) ([]ChatMessage, toolOutputMediaByCallID, error) {
	var pendingReasoning string
	var turnReasoning string
	reasoningForAssistant := func() string {
		if pendingReasoning != "" {
			return pendingReasoning
		}
		return turnReasoning
	}
	mediaByCallID := make(toolOutputMediaByCallID)
	invalidFunctionCallIDs := make(map[string]struct{})
	invalidEmptyFunctionCallOutputs := 0
	for _, raw := range rawItems {
		raw = bytesTrimSpace(raw)
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}

		var item map[string]json.RawMessage
		if err := json.Unmarshal(raw, &item); err != nil {
			var text string
			if textErr := json.Unmarshal(raw, &text); textErr == nil {
				content, _ := json.Marshal(text)
				messages = append(messages, ChatMessage{Role: "user", Content: content})
				turnReasoning = ""
				pendingReasoning = ""
				continue
			}
			return nil, nil, fmt.Errorf("parse responses input item: %w", err)
		}

		role := chatCompletionsBridgeRole(rawString(item["role"]))
		itemType := rawString(item["type"])
		switch itemType {
		case "agent_message":
			text := agentMessageText(item["content"])
			if text != "" {
				content, _ := json.Marshal(text)
				messages = append(messages, ChatMessage{Role: "user", Content: content})
			}
			pendingReasoning, turnReasoning = "", ""
			continue
		case "reasoning":
			if txt := extractResponsesReasoningText(item); txt != "" {
				pendingReasoning = txt
				turnReasoning = txt
			}
			continue
		case "function_call":
			arguments, decodeErr := decodeResponsesToolArguments(item["arguments"])
			if strings.TrimSpace(arguments) == "" {
				arguments = "{}"
			}
			callID := rawString(item["call_id"])
			if decodeErr != nil || !json.Valid([]byte(arguments)) {
				if callID != "" {
					invalidFunctionCallIDs[callID] = struct{}{}
				} else {
					invalidEmptyFunctionCallOutputs++
				}
				pendingReasoning = ""
				continue
			}
			name := rawString(item["name"])
			if namespace := rawString(item["namespace"]); namespace != "" {
				name = flattenNamespaceToolName(namespace, name)
			}
			toolCall := ChatToolCall{
				ID:   callID,
				Type: "function",
				Function: ChatFunctionCall{
					Name:      name,
					Arguments: arguments,
				},
			}
			messages = appendAssistantToolCall(messages, toolCall, reasoningForAssistant())
			pendingReasoning = ""
			continue
		case "tool_search_call":
			arguments := strings.TrimSpace(string(bytesTrimSpace(item["arguments"])))
			if value := rawString(item["arguments"]); value != "" {
				arguments = value
			}
			if arguments == "" || arguments == "null" {
				arguments = "{}"
			}
			messages = appendAssistantToolCall(messages, ChatToolCall{
				ID: rawString(item["call_id"]), Type: "function",
				Function: ChatFunctionCall{Name: toolSearchProxyName, Arguments: arguments},
			}, reasoningForAssistant())
			pendingReasoning = ""
			continue
		case "custom_tool_call":
			arguments, _ := json.Marshal(map[string]string{"input": rawString(item["input"])})
			messages = appendAssistantToolCall(messages, ChatToolCall{
				ID: rawString(item["call_id"]), Type: "function",
				Function: ChatFunctionCall{Name: rawString(item["name"]), Arguments: string(arguments)},
			}, reasoningForAssistant())
			pendingReasoning = ""
			continue
		case "function_call_output", "custom_tool_call_output", "tool_search_output":
			outputRaw := bytesTrimSpace(item["output"])
			if itemType == "tool_search_output" && (len(outputRaw) == 0 || string(outputRaw) == "null") {
				outputRaw = bytesTrimSpace(item["tools"])
			}
			callID := rawString(item["call_id"])
			if callID == "" && invalidEmptyFunctionCallOutputs > 0 {
				invalidEmptyFunctionCallOutputs--
				pendingReasoning = ""
				continue
			}
			if _, skipped := invalidFunctionCallIDs[callID]; skipped {
				pendingReasoning = ""
				continue
			}
			delete(mediaByCallID, callID)
			outputText, media, rewritten := extractToolOutputMedia(outputRaw)
			if rewritten {
				if callID != "" {
					mediaByCallID[callID] = media
				}
			} else {
				outputText = rawString(outputRaw)
				if outputText == "" && len(outputRaw) > 0 && string(outputRaw) != "null" && string(outputRaw) != `""` {
					outputText = string(outputRaw)
				}
			}
			content, _ := json.Marshal(outputText)
			messages = append(messages, ChatMessage{
				Role:       "tool",
				ToolCallID: callID,
				Content:    content,
			})
			pendingReasoning = ""
			continue
		case "input_text", "text":
			turnReasoning = ""
			content, _ := json.Marshal(rawString(item["text"]))
			messages = append(messages, ChatMessage{Role: "user", Content: content})
			pendingReasoning = ""
			continue
		case "input_image":
			turnReasoning = ""
			content, err := chatContentFromSingleResponsesPart(itemType, item)
			if err != nil {
				return nil, nil, err
			}
			messages = append(messages, ChatMessage{Role: "user", Content: content})
			pendingReasoning = ""
			continue
		}

		if itemType != "" && itemType != "message" {
			pendingReasoning = ""
			continue
		}

		content := item["content"]
		if len(bytesTrimSpace(content)) == 0 {
			if text := rawString(item["text"]); text != "" {
				content, _ = json.Marshal(text)
			}
		}
		chatContent, err := responsesContentToChatContent(content, role)
		if err != nil {
			return nil, nil, err
		}
		message := ChatMessage{Role: role, Content: chatContent}
		if role == "assistant" {
			message.ReasoningContent = reasoningForAssistant()
			if item["phase"] != nil && rawString(item["phase"]) == "commentary" && len(messages) > 0 {
				previous := &messages[len(messages)-1]
				if previous.Role == "assistant" && len(previous.ToolCalls) > 0 && isBlankChatContent(previous.Content) {
					previous.Content = message.Content
					if previous.ReasoningContent == "" {
						previous.ReasoningContent = message.ReasoningContent
					}
					continue
				}
			}
		}
		messages = append(messages, message)
		if role != "assistant" {
			pendingReasoning = ""
			turnReasoning = ""
		}
	}

	return messages, mediaByCallID, nil
}

func extractToolOutputMedia(outputRaw json.RawMessage) (string, []ChatContentPart, bool) {
	outputRaw = bytesTrimSpace(outputRaw)
	if len(outputRaw) == 0 || string(outputRaw) == "null" {
		return "", nil, false
	}
	var outputString string
	if err := json.Unmarshal(outputRaw, &outputString); err == nil {
		if isToolOutputImageDataURL(outputString) {
			return toolOutputMediaMarker, []ChatContentPart{toolOutputImagePart(outputString)}, true
		}
		nested, ok := decodeToolOutputJSON([]byte(outputString))
		if !ok {
			return "", nil, false
		}
		rewritten, media, changed := rewriteToolOutputMediaValue(nested)
		if !changed {
			return "", nil, false
		}
		encoded, err := json.Marshal(rewritten)
		if err != nil {
			return "", nil, false
		}
		return string(encoded), media, true
	}
	value, ok := decodeToolOutputJSON(outputRaw)
	if !ok {
		return "", nil, false
	}
	rewritten, media, changed := rewriteToolOutputMediaValue(value)
	if !changed {
		return "", nil, false
	}
	encoded, err := json.Marshal(rewritten)
	if err != nil {
		return "", nil, false
	}
	return string(encoded), media, true
}

func decodeToolOutputJSON(raw []byte) (any, bool) {
	if !json.Valid(raw) {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}
	return value, true
}

func rewriteToolOutputMediaValue(value any) (any, []ChatContentPart, bool) {
	switch typed := value.(type) {
	case []any:
		var media []ChatContentPart
		changed := false
		for i, item := range typed {
			rewritten, itemMedia, itemChanged := rewriteToolOutputMediaValue(item)
			if !itemChanged {
				continue
			}
			typed[i] = rewritten
			media = append(media, itemMedia...)
			changed = true
		}
		return typed, media, changed
	case map[string]any:
		if imageURL, ok := recognizedToolOutputImageURL(typed); ok {
			return map[string]any{"type": "input_text", "text": toolOutputMediaMarker}, []ChatContentPart{toolOutputImagePart(imageURL)}, true
		}
		content, ok := typed["content"]
		if !ok {
			return typed, nil, false
		}
		rewritten, media, changed := rewriteToolOutputMediaValue(content)
		if !changed {
			return typed, nil, false
		}
		typed["content"] = rewritten
		return typed, media, true
	default:
		return value, nil, false
	}
}

func recognizedToolOutputImageURL(value map[string]any) (string, bool) {
	partType, _ := value["type"].(string)
	if partType != "input_image" && partType != "image_url" {
		return "", false
	}
	switch imageURL := value["image_url"].(type) {
	case string:
		return imageURL, strings.TrimSpace(imageURL) != ""
	case map[string]any:
		url, _ := imageURL["url"].(string)
		return url, strings.TrimSpace(url) != ""
	default:
		return "", false
	}
}

func isToolOutputImageDataURL(value string) bool {
	const prefix = "data:image/"
	const separator = ";base64,"
	if !strings.HasPrefix(value, prefix) {
		return false
	}
	separatorIndex := strings.Index(value[len(prefix):], separator)
	if separatorIndex <= 0 {
		return false
	}
	payloadIndex := len(prefix) + separatorIndex + len(separator)
	return payloadIndex < len(value) && strings.TrimSpace(value[payloadIndex:]) != ""
}

func toolOutputImagePart(imageURL string) ChatContentPart {
	return ChatContentPart{Type: "image_url", ImageURL: &ChatImageURL{URL: imageURL}}
}

func appendAssistantToolCall(messages []ChatMessage, toolCall ChatToolCall, pendingReasoning string) []ChatMessage {
	if n := len(messages); n > 0 && messages[n-1].Role == "assistant" {
		messages[n-1].ToolCalls = append(messages[n-1].ToolCalls, toolCall)
		if messages[n-1].ReasoningContent == "" {
			messages[n-1].ReasoningContent = pendingReasoning
		}
		return messages
	}
	return append(messages, ChatMessage{Role: "assistant", ToolCalls: []ChatToolCall{toolCall}, ReasoningContent: pendingReasoning})
}

func normalizeChatMessages(messages []ChatMessage) []ChatMessage {
	return normalizeChatMessagesWithToolOutputMedia(messages, nil)
}

func normalizeChatMessagesWithToolOutputMedia(messages []ChatMessage, mediaByCallID toolOutputMediaByCallID) []ChatMessage {
	replies := make(map[string]ChatMessage)
	for _, m := range messages {
		if m.Role == "tool" && m.ToolCallID != "" {
			replies[m.ToolCallID] = m
		}
	}

	out := make([]ChatMessage, 0, len(messages))
	for _, m := range messages {
		switch {
		case m.Role == "tool":
			if m.ToolCallID == "" {
				out = append(out, m)
			}
			continue
		case len(m.ToolCalls) > 0:
			kept := make([]ChatToolCall, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				if tc.ID == "" {
					continue
				}
				if _, ok := replies[tc.ID]; ok {
					kept = append(kept, tc)
				}
			}
			if len(kept) == 0 {
				if isBlankChatContent(m.Content) {
					continue
				}
				m.ToolCalls = nil
				out = append(out, m)
				continue
			}
			m.ToolCalls = kept
			out = append(out, m)
			for _, tc := range kept {
				out = append(out, replies[tc.ID])
			}
			var mediaParts []ChatContentPart
			for _, tc := range kept {
				media := mediaByCallID[tc.ID]
				if len(media) == 0 {
					continue
				}
				mediaParts = append(mediaParts, ChatContentPart{Type: "text", Text: fmt.Sprintf(toolOutputMediaAttribution, tc.ID)})
				mediaParts = append(mediaParts, media...)
			}
			if len(mediaParts) > 0 {
				content, _ := json.Marshal(mediaParts)
				out = append(out, ChatMessage{Role: "user", Content: content})
			}
		default:
			out = append(out, m)
		}
	}
	return out
}

func isBlankChatContent(raw json.RawMessage) bool {
	raw = bytesTrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" || string(raw) == `""` {
		return true
	}
	return chatMessageContentText(raw) == ""
}

func extractResponsesReasoningText(item map[string]json.RawMessage) string {
	var parts []string
	collect := func(raw json.RawMessage) {
		raw = bytesTrimSpace(raw)
		if len(raw) == 0 || string(raw) == "null" {
			return
		}
		var arr []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &arr); err == nil {
			for _, p := range arr {
				if t := rawString(p["text"]); t != "" {
					parts = append(parts, t)
				}
			}
			return
		}
		if t := rawString(raw); t != "" {
			parts = append(parts, t)
		}
	}
	collect(item["summary"])
	if len(parts) == 0 {
		collect(item["content"])
	}
	return strings.Join(parts, "\n")
}

func chatCompletionsBridgeRole(role string) string {
	trimmed := strings.TrimSpace(role)
	if trimmed == "" {
		return "user"
	}
	if strings.EqualFold(trimmed, "developer") {
		return "system"
	}
	return role
}

func responsesContentToChatContent(raw json.RawMessage, role string) (json.RawMessage, error) {
	raw = bytesTrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		empty, _ := json.Marshal("")
		return empty, nil
	}

	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return raw, nil
	}

	var rawParts []json.RawMessage
	if err := json.Unmarshal(raw, &rawParts); err == nil {
		return responsesContentPartsToChatContent(rawParts, role)
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err == nil {
		return chatContentFromSingleResponsesPart(rawString(obj["type"]), obj)
	}

	return raw, nil
}

func responsesContentPartsToChatContent(rawParts []json.RawMessage, role string) (json.RawMessage, error) {
	var textParts []string
	var chatParts []ChatContentPart
	hasNonText := false

	for _, rawPart := range rawParts {
		var part map[string]json.RawMessage
		if err := json.Unmarshal(rawPart, &part); err != nil {
			continue
		}
		partType := rawString(part["type"])
		switch partType {
		case "input_text", "output_text", "text", "":
			text := rawString(part["text"])
			if text == "" {
				continue
			}
			textParts = append(textParts, text)
			chatParts = append(chatParts, ChatContentPart{Type: "text", Text: text})
		case "input_image", "image_url":
			imageURL := rawString(part["image_url"])
			if imageURL == "" {
				imageURL = rawNestedString(part["image_url"], "url")
			}
			if imageURL == "" {
				continue
			}
			hasNonText = true
			chatParts = append(chatParts, ChatContentPart{
				Type:     "image_url",
				ImageURL: &ChatImageURL{URL: imageURL},
			})
		}
	}

	if !hasNonText {
		joined, _ := json.Marshal(strings.Join(textParts, "\n\n"))
		return joined, nil
	}
	if role != "user" {
		joined, _ := json.Marshal(strings.Join(textParts, "\n\n"))
		return joined, nil
	}
	if len(chatParts) == 0 {
		empty, _ := json.Marshal("")
		return empty, nil
	}
	return json.Marshal(chatParts)
}

func chatContentFromSingleResponsesPart(partType string, part map[string]json.RawMessage) (json.RawMessage, error) {
	switch partType {
	case "input_image", "image_url":
		imageURL := rawString(part["image_url"])
		if imageURL == "" {
			imageURL = rawNestedString(part["image_url"], "url")
		}
		return json.Marshal([]ChatContentPart{{
			Type:     "image_url",
			ImageURL: &ChatImageURL{URL: imageURL},
		}})
	default:
		return json.Marshal(rawString(part["text"]))
	}
}

const customToolInputSchema = `{"type":"object","properties":{"input":{"type":"string","description":"The raw input for this tool, passed through verbatim."}},"required":["input"]}`

func responsesToolsToChatTools(tools []ResponsesTool) ([]ChatTool, error) {
	topLevel := make(map[string]bool)
	topLevelTypes := make(map[string]string)
	for _, tool := range tools {
		if tool.Type == "x_search" {
			topLevel["x_search"] = true
		} else if (tool.Type == "function" || tool.Type == "custom") && tool.Name != "" {
			if previous, exists := topLevelTypes[tool.Name]; exists && previous != tool.Type {
				return nil, fmt.Errorf("custom tool %q conflicts with a function tool of the same name; this upstream cannot disambiguate them, rename one of the tools", tool.Name)
			}
			topLevelTypes[tool.Name] = tool.Type
			topLevel[tool.Name] = true
		}
	}
	flatOwner := make(map[string]NamespacedToolName)
	toolSearchDeclared := false
	out := make([]ChatTool, 0, len(tools))
	for _, tool := range tools {
		switch tool.Type {
		case "x_search":
			out = append(out, ChatTool{Type: "x_search", AllowedXHandles: tool.AllowedXHandles, ExcludedXHandles: tool.ExcludedXHandles, FromDate: tool.FromDate, ToDate: tool.ToDate, EnableImageUnderstanding: tool.EnableImageUnderstanding, EnableVideoUnderstanding: tool.EnableVideoUnderstanding})
		case "function":
			out = append(out, ChatTool{Type: "function", Function: &ChatFunction{
				Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters, Strict: tool.Strict,
			}})
		case "custom":
			out = append(out, ChatTool{Type: "function", Function: &ChatFunction{
				Name: tool.Name, Description: loweredCustomToolDescription(tool.Description, tool.Format), Parameters: json.RawMessage(customToolInputSchema),
			}})
		case "tool_search":
			if topLevel[toolSearchProxyName] {
				return nil, fmt.Errorf("built-in tool_search conflicts with a declared tool named %q; rename the tool", toolSearchProxyName)
			}
			if !toolSearchDeclared {
				toolSearchDeclared = true
				out = append(out, toolSearchProxyChatTool())
			}
		case "namespace":
			flattened, err := namespaceChildrenToChatTools(tool, topLevel, flatOwner)
			if err != nil {
				return nil, err
			}
			out = append(out, flattened...)
		}
	}
	return out, nil
}

const toolSearchProxyName = "tool_search"
const toolSearchProxySchema = `{"type":"object","properties":{"query":{"type":"string","description":"Search query for tools or connectors to load."},"limit":{"type":"integer","description":"Maximum number of tool groups to return."}},"required":["query"]}`

func toolSearchProxyChatTool() ChatTool {
	return ChatTool{Type: "function", Function: &ChatFunction{
		Name: toolSearchProxyName, Description: "Search and load Codex tools, plugins, connectors, and MCP namespaces for the current task.",
		Parameters: json.RawMessage(toolSearchProxySchema),
	}}
}

func namespaceChildrenToChatTools(tool ResponsesTool, topLevel map[string]bool, flatOwner map[string]NamespacedToolName) ([]ChatTool, error) {
	if tool.Name == "" {
		return nil, nil
	}
	children := tool.Tools
	if len(children) == 0 {
		children = tool.Children
	}
	var out []ChatTool
	for _, child := range children {
		if child.Type != "function" || child.Name == "" {
			continue
		}
		flat := flattenNamespaceToolName(tool.Name, child.Name)
		entry := NamespacedToolName{Namespace: tool.Name, Name: child.Name}
		if topLevel[flat] {
			return nil, fmt.Errorf("namespace tool %q/%q conflicts with top-level tool %q", tool.Name, child.Name, flat)
		}
		if previous, exists := flatOwner[flat]; exists {
			if previous == entry {
				continue
			}
			return nil, fmt.Errorf("namespace tools %q/%q and %q/%q both flatten to %q", previous.Namespace, previous.Name, tool.Name, child.Name, flat)
		}
		flatOwner[flat] = entry
		out = append(out, ChatTool{Type: "function", Function: &ChatFunction{
			Name: flat, Description: loweredNamespaceToolDescription(tool.Name, child.Name, tool.Description, child.Description), Parameters: child.Parameters, Strict: child.Strict,
		}})
	}
	return out, nil
}

const chatToolNameMaxLen = 64

func flattenNamespaceToolName(namespace, name string) string {
	full := namespace + "__" + name
	if len(full) <= chatToolNameMaxLen {
		return full
	}
	sum := sha256.Sum256([]byte(full))
	suffix := "__" + hex.EncodeToString(sum[:4])
	prefixLen := chatToolNameMaxLen - len(suffix)
	var prefix strings.Builder
	for _, char := range full {
		if prefix.Len()+len(string(char)) > prefixLen {
			break
		}
		_, _ = prefix.WriteRune(char)
	}
	return prefix.String() + suffix
}

func responsesToolChoiceToChatToolChoice(raw json.RawMessage, declared map[string]bool) json.RawMessage {
	var choice map[string]json.RawMessage
	if err := json.Unmarshal(raw, &choice); err != nil {
		return raw
	}
	var name string
	switch rawString(choice["type"]) {
	case "x_search":
		if !declared["x_search"] {
			return nil
		}
		return json.RawMessage(`{"type":"x_search"}`)
	case "tool_search":
		name = toolSearchProxyName
	case "function", "custom":
		name = rawString(choice["name"])
		if name == "" {
			name = rawNestedString(choice["function"], "name")
		}
		if namespace := rawString(choice["namespace"]); namespace != "" && name != "" {
			name = flattenNamespaceToolName(namespace, name)
		}
	default:
		return nil
	}
	if name == "" || !declared[name] {
		return nil
	}
	out, err := json.Marshal(map[string]any{
		"type": "function",
		"function": map[string]string{
			"name": name,
		},
	})
	if err != nil {
		return raw
	}
	return out
}

func extractCustomToolCallInput(arguments string) string {
	trimmed := strings.TrimSpace(arguments)
	if trimmed == "" {
		return ""
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &object); err != nil {
		return trimmed
	}
	if raw, ok := object["input"]; ok {
		var input string
		if err := json.Unmarshal(raw, &input); err == nil {
			return input
		}
		return trimmed
	}
	if len(object) == 0 {
		return ""
	}
	return trimmed
}

// ChatCompletionsResponseToResponses converts a non-streaming Chat Completions
// response into a Responses API response.
func ChatCompletionsResponseToResponses(resp *ChatCompletionsResponse, model string, customTools map[string]bool, toolSearch bool, namespaceTools map[string]NamespacedToolName, functionTools ...map[string]bool) *ResponsesResponse {
	id := ""
	if resp != nil {
		id = resp.ID
	}
	if id == "" {
		id = generateResponsesID()
	}

	out := &ResponsesResponse{
		CreatedAt: time.Now().Unix(),
		ID:        id,
		Object:    "response",
		Model:     model,
		Status:    "completed",
	}
	if resp == nil {
		out.Output = []ResponsesOutput{emptyResponsesMessageOutput()}
		return out
	}
	if err := ValidateChatToolCalls(resp, customTools, toolSearch, namespaceTools, functionTools...); err != nil {
		out.Status = "failed"
		out.Output = []ResponsesOutput{}
		out.Error = &ResponsesError{Code: "invalid_tool_arguments", Message: err.Error()}
		return out
	}
	if out.Model == "" {
		out.Model = resp.Model
	}

	if len(resp.Choices) > 0 {
		choice := resp.Choices[0]
		out.Output = chatMessageToResponsesOutput(choice.Message, customTools, toolSearch, namespaceTools, firstFunctionTools(functionTools))
		if choice.FinishReason == "length" || choice.FinishReason == "content_filter" {
			out.Status = "incomplete"
			reason := "max_output_tokens"
			if choice.FinishReason == "content_filter" {
				reason = "content_filter"
			}
			out.IncompleteDetails = &ResponsesIncompleteDetails{Reason: reason}
			for i := range out.Output {
				if out.Output[i].Status != "" {
					out.Output[i].Status = "incomplete"
				}
			}
		}
	}
	if len(out.Output) == 0 {
		out.Output = []ResponsesOutput{emptyResponsesMessageOutput()}
	}
	out.UpstreamServiceTier = resp.ServiceTier
	if resp.Usage != nil {
		out.Usage = ChatUsageToResponsesUsage(resp.Usage)
	}
	return out
}

func chatMessageToResponsesOutput(message ChatMessage, customTools map[string]bool, toolSearch bool, namespaceTools map[string]NamespacedToolName, functionTools ...map[string]bool) []ResponsesOutput {
	var outputs []ResponsesOutput
	if reasoning := message.reasoningText(); reasoning != "" {
		outputs = append(outputs, ResponsesOutput{
			Type: "reasoning",
			ID:   generateItemID(),
			Summary: []ResponsesSummary{{
				Type: "summary_text",
				Text: reasoning,
			}},
		})
	}

	text := chatMessageContentText(message.Content)
	var content []ResponsesContentPart
	if text != "" || (message.Refusal == "" && len(message.ToolCalls) == 0 && message.reasoningText() == "") {
		content = append(content, ResponsesContentPart{Type: "output_text", Text: text})
	}
	if message.Refusal != "" {
		content = append(content, ResponsesContentPart{Type: "refusal", Refusal: message.Refusal})
	}
	if len(content) > 0 {
		outputs = append(outputs, ResponsesOutput{Type: "message", ID: generateItemID(), Role: "assistant", Content: content, Status: "completed"})
	}

	for _, toolCall := range message.ToolCalls {
		arguments := toolCall.Function.Arguments
		if strings.TrimSpace(arguments) == "" {
			arguments = "{}"
		}
		if customName, ok := customToolCallName(toolCall.Function.Name, customTools, firstFunctionTools(functionTools), namespaceTools); ok {
			outputs = append(outputs, ResponsesOutput{
				Type: "custom_tool_call", ID: generateItemID(), CallID: toolCall.ID,
				Name: customName, Input: extractCustomToolCallInput(arguments), Status: "completed",
			})
			continue
		}
		if toolSearch && toolCall.Function.Name == toolSearchProxyName {
			outputs = append(outputs, ResponsesOutput{
				Type: "tool_search_call", ID: generateItemID(), CallID: toolCall.ID, Arguments: arguments, Status: "completed",
			})
			continue
		}
		if !json.Valid([]byte(arguments)) {
			continue
		}
		if namespace, ok := namespaceTools[toolCall.Function.Name]; ok {
			outputs = append(outputs, ResponsesOutput{
				Type: "function_call", ID: generateItemID(), CallID: toolCall.ID,
				Name: namespace.Name, Namespace: namespace.Namespace, Arguments: arguments, Status: "completed",
			})
			continue
		}
		outputs = append(outputs, ResponsesOutput{
			Type:      "function_call",
			ID:        generateItemID(),
			CallID:    toolCall.ID,
			Name:      toolCall.Function.Name,
			Arguments: arguments,
			Status:    "completed",
		})
	}

	return outputs
}

func toolSearchCallArgumentsJSON(arguments string) json.RawMessage {
	trimmed := strings.TrimSpace(arguments)
	if trimmed == "" {
		return json.RawMessage(`{}`)
	}
	if json.Valid([]byte(trimmed)) {
		return json.RawMessage(trimmed)
	}
	fallback, _ := json.Marshal(arguments)
	return fallback
}

func emptyResponsesMessageOutput() ResponsesOutput {
	return ResponsesOutput{
		Type:    "message",
		ID:      generateItemID(),
		Role:    "assistant",
		Content: []ResponsesContentPart{{Type: "output_text", Text: ""}},
		Status:  "completed",
	}
}

func chatMessageContentText(raw json.RawMessage) string {
	raw = bytesTrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}
	var parts []ChatContentPart
	if err := json.Unmarshal(raw, &parts); err == nil {
		var texts []string
		for _, part := range parts {
			if part.Type == "text" && part.Text != "" {
				texts = append(texts, part.Text)
			}
		}
		return strings.Join(texts, "\n\n")
	}
	return ""
}

// ChatUsageToResponsesUsage converts Chat Completions token usage to Responses
// usage shape.
func ChatUsageToResponsesUsage(usage *ChatUsage) *ResponsesUsage {
	if usage == nil {
		return nil
	}
	total, valid := usagetokens.Add(usage.PromptTokens, usage.CompletionTokens)
	if !valid || usage.TotalTokens < 0 {
		return nil
	}
	out := &ResponsesUsage{
		InputTokens:  usage.PromptTokens,
		OutputTokens: usage.CompletionTokens,
		TotalTokens:  usage.TotalTokens,
	}
	if out.TotalTokens == 0 {
		out.TotalTokens = total
	}
	if usage.PromptTokensDetails != nil && (usage.PromptTokensDetails.CachedTokens > 0 ||
		usage.PromptTokensDetails.CacheCreationTokens > 0 || usage.PromptTokensDetails.CacheWriteTokens > 0 || usage.PromptTokensDetails.cacheWriteTokensPresent) {
		out.InputTokensDetails = &ResponsesInputTokensDetails{
			CachedTokens:        usage.PromptTokensDetails.CachedTokens,
			CacheCreationTokens: usage.PromptTokensDetails.CacheCreationTokens,
			CacheWriteTokens:    usage.PromptTokensDetails.CacheWriteTokens,
		}
		out.CacheCreationInputTokens = usage.PromptTokensDetails.cacheCreationInputTokens()
		out.InputTokensDetails.CacheCreationTokens = out.CacheCreationInputTokens
		out.InputTokensDetails.CacheWriteTokens = out.CacheCreationInputTokens
	}
	return out
}

// ChatCompletionsToResponsesStreamState tracks state while converting Chat
// Completions SSE chunks into Responses SSE events.
type ChatCompletionsToResponsesStreamState struct {
	UpstreamServiceTier string
	ResponseID          string
	Model               string
	Created             int64
	SequenceNumber      int
	CreatedSent         bool
	CompletedSent       bool

	nextOutputIndex int

	ReasoningItemID string
	ReasoningIndex  int
	ReasoningOpen   bool
	ReasoningDone   bool

	MessageItemID string
	MessageIndex  int
	TextPartOpen  bool

	Text          strings.Builder
	Reasoning     strings.Builder
	Refusal       strings.Builder
	RefusalItemID string
	RefusalIndex  int

	ToolCalls          map[int]*ChatToolCall
	ToolItemIDs        map[int]string
	ToolOutputIndex    map[int]int
	CustomTools        map[string]bool
	FunctionTools      map[string]bool
	ToolSearchDeclared bool
	NamespaceTools     map[string]NamespacedToolName
	toolIsCustom       map[int]bool
	toolIsToolSearch   map[int]bool
	toolNamespace      map[int]NamespacedToolName
	toolAnnounced      map[int]bool
	toolSlotsByIndex   map[int]int
	toolSlotsByID      map[string]int
	toolRoutingErr     error

	FinishReason string
	Usage        *ResponsesUsage
}

// NewChatCompletionsToResponsesStreamState returns an initialized stream state.
func NewChatCompletionsToResponsesStreamState(model string) *ChatCompletionsToResponsesStreamState {
	return &ChatCompletionsToResponsesStreamState{
		ResponseID:       generateResponsesID(),
		Model:            model,
		Created:          time.Now().Unix(),
		ToolCalls:        make(map[int]*ChatToolCall),
		ToolItemIDs:      make(map[int]string),
		ToolOutputIndex:  make(map[int]int),
		toolIsCustom:     make(map[int]bool),
		toolIsToolSearch: make(map[int]bool),
		toolNamespace:    make(map[int]NamespacedToolName),
		toolAnnounced:    make(map[int]bool),
		toolSlotsByIndex: make(map[int]int),
		toolSlotsByID:    make(map[string]int),
	}
}

// ValidateToolCallArguments prevents truncated JSON tool arguments from being
// persisted into the next Responses turn.
func (state *ChatCompletionsToResponsesStreamState) ValidateToolCallArguments() error {
	if state == nil {
		return nil
	}
	if state.toolRoutingErr != nil {
		return state.toolRoutingErr
	}
	for idx, toolCall := range state.ToolCalls {
		if toolCall == nil || state.toolIsCustom[idx] || state.toolIsToolSearch[idx] {
			continue
		}
		arguments := strings.TrimSpace(toolCall.Function.Arguments)
		if arguments != "" && !json.Valid([]byte(arguments)) {
			return fmt.Errorf("tool call %q (%s) arguments are invalid JSON", toolCall.ID, toolCall.Function.Name)
		}
	}
	return nil
}

func (state *ChatCompletionsToResponsesStreamState) allocOutputIndex() int {
	idx := state.nextOutputIndex
	state.nextOutputIndex++
	return idx
}

// ChatCompletionsChunkToResponsesEvents converts one Chat Completions stream
// chunk into zero or more Responses stream events.
func ChatCompletionsChunkToResponsesEvents(
	chunk *ChatCompletionsChunk,
	state *ChatCompletionsToResponsesStreamState,
) []ResponsesStreamEvent {
	if chunk == nil || state == nil {
		return nil
	}
	if chunk.ID != "" && !state.CreatedSent {
		state.ResponseID = chunk.ID
	}
	if state.Model == "" && chunk.Model != "" {
		state.Model = chunk.Model
	}
	if chunk.ServiceTier != "" {
		state.UpstreamServiceTier = chunk.ServiceTier
	}
	if chunk.Usage != nil {
		state.Usage = ChatUsageToResponsesUsage(chunk.Usage)
	}

	var events []ResponsesStreamEvent
	events = append(events, ensureChatToResponsesCreated(state)...)

	for _, choice := range chunk.Choices {
		if reasoning := choice.Delta.reasoningText(); reasoning != nil && *reasoning != "" {
			events = append(events, ensureChatReasoningItem(state)...)
			_, _ = state.Reasoning.WriteString(*reasoning)
			events = append(events, chatToResponsesEvent(state, "response.reasoning_summary_text.delta", &ResponsesStreamEvent{
				OutputIndex:  state.ReasoningIndex,
				SummaryIndex: 0,
				Delta:        *reasoning,
				ItemID:       state.ReasoningItemID,
			}))
		}
		if choice.Delta.Content != nil && *choice.Delta.Content != "" {
			events = append(events, closeChatReasoningItem(state)...)
			events = append(events, ensureChatToResponsesMessageItem(state)...)
			events = append(events, ensureChatToResponsesTextPart(state)...)
			_, _ = state.Text.WriteString(*choice.Delta.Content)
			events = append(events, chatToResponsesEvent(state, "response.output_text.delta", &ResponsesStreamEvent{
				OutputIndex:  state.MessageIndex,
				ContentIndex: 0,
				Delta:        *choice.Delta.Content,
				ItemID:       state.MessageItemID,
			}))
		}
		if refusal := choice.Delta.Refusal; refusal != nil && *refusal != "" {
			events = append(events, closeChatReasoningItem(state)...)
			if state.RefusalItemID == "" {
				state.RefusalItemID = generateItemID()
				state.RefusalIndex = state.allocOutputIndex()
				item := state.refusalItem("in_progress")
				item.Content = nil
				events = append(events,
					chatToResponsesEvent(state, "response.output_item.added", &ResponsesStreamEvent{
						OutputIndex: state.RefusalIndex, Item: &item,
					}),
					chatToResponsesEvent(state, "response.content_part.added", &ResponsesStreamEvent{
						OutputIndex: state.RefusalIndex, ItemID: state.RefusalItemID,
						Part: &ResponsesContentPart{Type: "refusal"},
					}),
				)
			}
			_, _ = state.Refusal.WriteString(*refusal)
			events = append(events, chatToResponsesEvent(state, "response.refusal.delta", &ResponsesStreamEvent{
				OutputIndex: state.RefusalIndex, ItemID: state.RefusalItemID, Delta: *refusal,
			}))
		}

		for _, toolCall := range choice.Delta.ToolCalls {
			if state.toolRoutingErr != nil {
				break
			}
			if len(choice.Delta.ToolCalls) > 1 && toolCall.ID == "" && toolCall.Index == nil {
				state.toolRoutingErr = errors.New("upstream tool delta cannot be assigned to a parallel tool call")
				break
			}
			idx, err := state.toolCallSlot(toolCall, len(choice.Delta.ToolCalls) == 1)
			if err != nil {
				state.toolRoutingErr = err
				break
			}
			stored, ok := state.ToolCalls[idx]
			if !ok {
				events = append(events, closeChatReasoningItem(state)...)
				copyCall := toolCall
				copyCall.Type = "function"
				// Arguments are accumulated by the shared block below. Some upstreams
				// send id/name/arguments together in the first chunk; keeping the
				// copied arguments here would append that first delta twice.
				copyCall.Function.Arguments = ""
				state.ToolCalls[idx] = &copyCall
				stored = &copyCall
				state.ToolItemIDs[idx] = generateItemID()
				state.ToolOutputIndex[idx] = state.allocOutputIndex()
			} else {
				if toolCall.ID != "" {
					stored.ID = toolCall.ID
				}
				if toolCall.Function.Name != "" {
					stored.Function.Name = toolCall.Function.Name
				}
			}
			if name, ok := customToolCallName(stored.Function.Name, state.CustomTools, state.FunctionTools, state.NamespaceTools); ok {
				stored.Function.Name = name
			}
			events = append(events, announceChatToolItem(state, idx, stored, false)...)
			if toolCall.Function.Arguments != "" {
				stored.Function.Arguments += toolCall.Function.Arguments
				if state.toolAnnounced[idx] && !state.toolIsCustom[idx] && !state.toolIsToolSearch[idx] {
					events = append(events, chatToResponsesEvent(state, "response.function_call_arguments.delta", &ResponsesStreamEvent{
						OutputIndex: state.ToolOutputIndex[idx], ItemID: state.ToolItemIDs[idx],
						Delta: toolCall.Function.Arguments, CallID: stored.ID, Name: stored.Function.Name,
					}))
				}
			}
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			state.FinishReason = *choice.FinishReason
		}
	}

	return events
}

func (state *ChatCompletionsToResponsesStreamState) toolCallSlot(toolCall ChatToolCall, singleDelta bool) (int, error) {
	slot, hasID := state.toolSlotsByID[toolCall.ID]
	if toolCall.Index != nil {
		index := *toolCall.Index
		if indexedSlot, ok := state.toolSlotsByIndex[index]; ok {
			if (hasID && indexedSlot != slot) ||
				(toolCall.ID != "" && state.ToolCalls[indexedSlot].ID != "" && state.ToolCalls[indexedSlot].ID != toolCall.ID) {
				return 0, errors.New("conflicting upstream tool call index and ID")
			}
			slot = indexedSlot
		} else {
			if !hasID {
				slot = len(state.ToolCalls)
				// An arguments-only delta at index zero can introduce the index of the sole call.
				if slot == 1 && len(state.toolSlotsByIndex) == 0 &&
					((toolCall.ID != "" && state.ToolCalls[0].ID == "") ||
						(singleDelta && index == 0 && toolCall.ID == "" && toolCall.Function.Name == "")) {
					slot = 0
				}
			}
			state.toolSlotsByIndex[index] = slot
		}
	} else if !hasID {
		slot = len(state.ToolCalls)
		if toolCall.ID == "" {
			if slot > 1 {
				return 0, errors.New("upstream tool delta cannot be assigned to a parallel tool call")
			}
			slot = 0
		} else if slot == 1 && state.ToolCalls[0].ID == "" {
			slot = 0
		}
	}
	if toolCall.ID != "" {
		state.toolSlotsByID[toolCall.ID] = slot
	}
	return slot, nil
}

// FinalizeChatCompletionsResponsesStream emits terminal Responses events.
func FinalizeChatCompletionsResponsesStream(state *ChatCompletionsToResponsesStreamState) []ResponsesStreamEvent {
	if state == nil || state.CompletedSent {
		return nil
	}
	var events []ResponsesStreamEvent
	events = append(events, ensureChatToResponsesCreated(state)...)
	events = append(events, closeChatReasoningItem(state)...)
	if state.MessageItemID != "" {
		if state.TextPartOpen {
			events = append(events, chatToResponsesEvent(state, "response.output_text.done", &ResponsesStreamEvent{
				OutputIndex:  state.MessageIndex,
				ContentIndex: 0,
				Text:         state.Text.String(),
				ItemID:       state.MessageItemID,
			}))
			events = append(events, chatToResponsesEvent(state, "response.content_part.done", &ResponsesStreamEvent{
				OutputIndex:  state.MessageIndex,
				ContentIndex: 0,
				ItemID:       state.MessageItemID,
				Part:         &ResponsesContentPart{Type: "output_text", Text: state.Text.String()},
			}))
		}
		events = append(events, chatToResponsesEvent(state, "response.output_item.done", &ResponsesStreamEvent{
			OutputIndex: state.MessageIndex,
			Item: &ResponsesOutput{
				Type:    "message",
				ID:      state.MessageItemID,
				Role:    "assistant",
				Content: []ResponsesContentPart{{Type: "output_text", Text: state.Text.String()}},
				Status:  "completed",
			},
		}))
	}
	if state.RefusalItemID != "" {
		item := state.refusalItem("completed")
		events = append(events,
			chatToResponsesEvent(state, "response.refusal.done", &ResponsesStreamEvent{
				OutputIndex: state.RefusalIndex, ItemID: item.ID, Refusal: state.Refusal.String(),
			}),
			chatToResponsesEvent(state, "response.content_part.done", &ResponsesStreamEvent{
				OutputIndex: state.RefusalIndex, ItemID: item.ID, Part: &item.Content[0],
			}),
			chatToResponsesEvent(state, "response.output_item.done", &ResponsesStreamEvent{
				OutputIndex: state.RefusalIndex, Item: &item,
			}),
		)
	}

	events = append(events, closeChatToolItems(state)...)

	status := "completed"
	terminalEventType := "response.completed"
	var incompleteDetails *ResponsesIncompleteDetails
	if state.FinishReason == "length" || state.FinishReason == "content_filter" {
		status = "incomplete"
		terminalEventType = "response.incomplete"
		reason := "max_output_tokens"
		if state.FinishReason == "content_filter" {
			reason = "content_filter"
		}
		incompleteDetails = &ResponsesIncompleteDetails{Reason: reason}
		for i := range events {
			if events[i].Item != nil && events[i].Item.Status != "" {
				events[i].Item.Status = "incomplete"
			}
		}
	}

	state.CompletedSent = true
	output := state.chatOutput()
	if status == "incomplete" {
		for i := range output {
			if output[i].Status != "" {
				output[i].Status = "incomplete"
			}
		}
	}
	events = append(events, chatToResponsesEvent(state, terminalEventType, &ResponsesStreamEvent{
		Response: &ResponsesResponse{
			UpstreamServiceTier: state.UpstreamServiceTier,
			CreatedAt:           state.Created,
			ID:                  state.ResponseID,
			Object:              "response",
			Model:               state.Model,
			Status:              status,
			Output:              output,
			Usage:               state.Usage,
			IncompleteDetails:   incompleteDetails,
		},
	}))
	return events
}

func ensureChatToResponsesCreated(state *ChatCompletionsToResponsesStreamState) []ResponsesStreamEvent {
	if state.CreatedSent {
		return nil
	}
	state.CreatedSent = true
	return []ResponsesStreamEvent{chatToResponsesEvent(state, "response.created", &ResponsesStreamEvent{
		Response: &ResponsesResponse{
			CreatedAt: state.Created,
			ID:        state.ResponseID,
			Object:    "response",
			Model:     state.Model,
			Status:    "in_progress",
			Output:    []ResponsesOutput{},
		},
	})}
}

func ensureChatToResponsesMessageItem(state *ChatCompletionsToResponsesStreamState) []ResponsesStreamEvent {
	if state.MessageItemID != "" {
		return nil
	}
	state.MessageItemID = generateItemID()
	state.MessageIndex = state.allocOutputIndex()
	return []ResponsesStreamEvent{chatToResponsesEvent(state, "response.output_item.added", &ResponsesStreamEvent{
		OutputIndex: state.MessageIndex,
		Item: &ResponsesOutput{
			Type:   "message",
			ID:     state.MessageItemID,
			Role:   "assistant",
			Status: "in_progress",
		},
	})}
}

func ensureChatToResponsesTextPart(state *ChatCompletionsToResponsesStreamState) []ResponsesStreamEvent {
	if state.TextPartOpen {
		return nil
	}
	state.TextPartOpen = true
	return []ResponsesStreamEvent{chatToResponsesEvent(state, "response.content_part.added", &ResponsesStreamEvent{
		OutputIndex:  state.MessageIndex,
		ContentIndex: 0,
		ItemID:       state.MessageItemID,
		Part:         &ResponsesContentPart{Type: "output_text"},
	})}
}

func ensureChatReasoningItem(state *ChatCompletionsToResponsesStreamState) []ResponsesStreamEvent {
	if state.ReasoningOpen || state.ReasoningDone {
		return nil
	}
	state.ReasoningOpen = true
	state.ReasoningItemID = generateItemID()
	state.ReasoningIndex = state.allocOutputIndex()
	return []ResponsesStreamEvent{
		chatToResponsesEvent(state, "response.output_item.added", &ResponsesStreamEvent{
			OutputIndex: state.ReasoningIndex,
			Item:        &ResponsesOutput{Type: "reasoning", ID: state.ReasoningItemID, Status: "in_progress"},
		}),
		chatToResponsesEvent(state, "response.reasoning_summary_part.added", &ResponsesStreamEvent{
			OutputIndex:  state.ReasoningIndex,
			SummaryIndex: 0,
			ItemID:       state.ReasoningItemID,
			Part:         &ResponsesContentPart{Type: "summary_text"},
		}),
	}
}

func closeChatReasoningItem(state *ChatCompletionsToResponsesStreamState) []ResponsesStreamEvent {
	if !state.ReasoningOpen {
		return nil
	}
	state.ReasoningOpen = false
	state.ReasoningDone = true
	reasoning := state.Reasoning.String()
	return []ResponsesStreamEvent{
		chatToResponsesEvent(state, "response.reasoning_summary_text.done", &ResponsesStreamEvent{
			OutputIndex:  state.ReasoningIndex,
			SummaryIndex: 0,
			Text:         reasoning,
			ItemID:       state.ReasoningItemID,
		}),
		chatToResponsesEvent(state, "response.reasoning_summary_part.done", &ResponsesStreamEvent{
			OutputIndex:  state.ReasoningIndex,
			SummaryIndex: 0,
			ItemID:       state.ReasoningItemID,
			Part:         &ResponsesContentPart{Type: "summary_text", Text: reasoning},
		}),
		chatToResponsesEvent(state, "response.output_item.done", &ResponsesStreamEvent{
			OutputIndex: state.ReasoningIndex,
			Item: &ResponsesOutput{
				Type:    "reasoning",
				ID:      state.ReasoningItemID,
				Status:  "completed",
				Summary: []ResponsesSummary{{Type: "summary_text", Text: reasoning}},
			},
		}),
	}
}

func announceChatToolItem(state *ChatCompletionsToResponsesStreamState, idx int, stored *ChatToolCall, force bool) []ResponsesStreamEvent {
	if state.toolAnnounced[idx] {
		return nil
	}
	if !force && (stored.ID == "" || stored.Function.Name == "") {
		return nil
	}
	if stored.ID == "" {
		stored.ID = generateItemID()
	}
	state.toolAnnounced[idx] = true
	customName, isCustom := customToolCallName(stored.Function.Name, state.CustomTools, state.FunctionTools, state.NamespaceTools)
	if isCustom {
		stored.Function.Name = customName
	}
	isToolSearch := !isCustom && state.ToolSearchDeclared && stored.Function.Name == toolSearchProxyName
	state.toolIsCustom[idx] = isCustom
	state.toolIsToolSearch[idx] = isToolSearch
	itemType := "function_call"
	if isCustom {
		itemType = "custom_tool_call"
	} else if isToolSearch {
		itemType = "tool_search_call"
	}
	name, namespace := stored.Function.Name, ""
	if ns, ok := state.NamespaceTools[stored.Function.Name]; ok && !isCustom && !isToolSearch {
		state.toolNamespace[idx] = ns
		name, namespace = ns.Name, ns.Namespace
	}
	events := []ResponsesStreamEvent{chatToResponsesEvent(state, "response.output_item.added", &ResponsesStreamEvent{
		OutputIndex: state.ToolOutputIndex[idx],
		Item:        &ResponsesOutput{Type: itemType, ID: state.ToolItemIDs[idx], CallID: stored.ID, Name: name, Namespace: namespace, Status: "in_progress"},
	})}
	if !isCustom && !isToolSearch && stored.Function.Arguments != "" {
		events = append(events, chatToResponsesEvent(state, "response.function_call_arguments.delta", &ResponsesStreamEvent{
			OutputIndex: state.ToolOutputIndex[idx], ItemID: state.ToolItemIDs[idx], Delta: stored.Function.Arguments,
			CallID: stored.ID, Name: stored.Function.Name,
		}))
	}
	return events
}

func closeChatToolItems(state *ChatCompletionsToResponsesStreamState) []ResponsesStreamEvent {
	var events []ResponsesStreamEvent
	for _, i := range sortedChatToolCallIndexes(state.ToolCalls) {
		toolCall, ok := state.ToolCalls[i]
		if !ok || toolCall == nil {
			continue
		}
		events = append(events, announceChatToolItem(state, i, toolCall, true)...)
		outputIndex, ok := state.ToolOutputIndex[i]
		if !ok {
			continue
		}
		itemID := state.ToolItemIDs[i]
		arguments := toolCall.Function.Arguments
		if strings.TrimSpace(arguments) == "" {
			arguments = "{}"
		}
		if state.toolIsCustom[i] {
			input := extractCustomToolCallInput(arguments)
			if input != "" {
				events = append(events, chatToResponsesEvent(state, "response.custom_tool_call_input.delta", &ResponsesStreamEvent{OutputIndex: outputIndex, ItemID: itemID, Delta: input}))
			}
			events = append(events,
				chatToResponsesEvent(state, "response.custom_tool_call_input.done", &ResponsesStreamEvent{OutputIndex: outputIndex, ItemID: itemID, CallID: toolCall.ID, Name: toolCall.Function.Name, Input: input}),
				chatToResponsesEvent(state, "response.output_item.done", &ResponsesStreamEvent{OutputIndex: outputIndex, Item: &ResponsesOutput{Type: "custom_tool_call", ID: itemID, CallID: toolCall.ID, Name: toolCall.Function.Name, Input: input, Status: "completed"}}),
			)
			continue
		}
		if state.toolIsToolSearch[i] {
			events = append(events, chatToResponsesEvent(state, "response.output_item.done", &ResponsesStreamEvent{OutputIndex: outputIndex, Item: &ResponsesOutput{Type: "tool_search_call", ID: itemID, CallID: toolCall.ID, Arguments: arguments, Status: "completed"}}))
			continue
		}
		if !json.Valid([]byte(arguments)) {
			continue
		}
		name, namespace := toolCall.Function.Name, ""
		if ns, ok := state.toolNamespace[i]; ok {
			name, namespace = ns.Name, ns.Namespace
		}
		events = append(events, chatToResponsesEvent(state, "response.function_call_arguments.done", &ResponsesStreamEvent{
			OutputIndex: outputIndex,
			ItemID:      itemID,
			Arguments:   arguments,
			CallID:      toolCall.ID,
			Name:        name,
		}))
		events = append(events, chatToResponsesEvent(state, "response.output_item.done", &ResponsesStreamEvent{
			OutputIndex: outputIndex,
			Item: &ResponsesOutput{
				Type:      "function_call",
				ID:        itemID,
				CallID:    toolCall.ID,
				Name:      name,
				Namespace: namespace,
				Arguments: arguments,
				Status:    "completed",
			},
		}))
	}
	return events
}

func (state *ChatCompletionsToResponsesStreamState) refusalItem(status string) ResponsesOutput {
	return ResponsesOutput{
		Type:    "message",
		ID:      state.RefusalItemID,
		Role:    "assistant",
		Status:  status,
		Content: []ResponsesContentPart{{Type: "refusal", Refusal: state.Refusal.String()}},
	}
}

func (state *ChatCompletionsToResponsesStreamState) chatOutput() []ResponsesOutput {
	// The first delta assigns output_index. Later deltas can interleave
	// tool calls, text and refusals in any order.
	outputs := make([]ResponsesOutput, state.nextOutputIndex)
	put := func(index int, item ResponsesOutput) {
		if index >= 0 && index < state.nextOutputIndex {
			outputs[index] = item
			return
		}
		// Empty responses and directly constructed states have no deltas.
		outputs = append(outputs, item)
	}
	if state.Reasoning.Len() > 0 {
		put(state.ReasoningIndex, ResponsesOutput{
			Type: "reasoning",
			ID:   nonEmpty(state.ReasoningItemID, generateItemID()),
			Summary: []ResponsesSummary{{
				Type: "summary_text",
				Text: state.Reasoning.String(),
			}},
		})
	}
	if state.MessageItemID != "" || (state.RefusalItemID == "" && len(state.ToolCalls) == 0 && state.Reasoning.Len() == 0) {
		put(state.MessageIndex, ResponsesOutput{
			Type: "message",
			ID:   nonEmpty(state.MessageItemID, generateItemID()),
			Role: "assistant",
			Content: []ResponsesContentPart{{
				Type: "output_text",
				Text: state.Text.String(),
			}},
			Status: "completed",
		})
	}
	if state.RefusalItemID != "" {
		put(state.RefusalIndex, state.refusalItem("completed"))
	}

	for _, i := range sortedChatToolCallIndexes(state.ToolCalls) {
		toolCall, ok := state.ToolCalls[i]
		if !ok || toolCall == nil {
			continue
		}
		arguments := toolCall.Function.Arguments
		if strings.TrimSpace(arguments) == "" {
			arguments = "{}"
		}
		if state.toolIsCustom[i] {
			put(state.ToolOutputIndex[i], ResponsesOutput{Type: "custom_tool_call", ID: nonEmpty(state.ToolItemIDs[i], generateItemID()), CallID: toolCall.ID, Name: toolCall.Function.Name, Input: extractCustomToolCallInput(arguments), Status: "completed"})
			continue
		}
		if state.toolIsToolSearch[i] {
			put(state.ToolOutputIndex[i], ResponsesOutput{Type: "tool_search_call", ID: nonEmpty(state.ToolItemIDs[i], generateItemID()), CallID: toolCall.ID, Arguments: arguments, Status: "completed"})
			continue
		}
		name, namespace := toolCall.Function.Name, ""
		if ns, ok := state.toolNamespace[i]; ok {
			name, namespace = ns.Name, ns.Namespace
		}
		put(state.ToolOutputIndex[i], ResponsesOutput{
			Type:      "function_call",
			ID:        nonEmpty(state.ToolItemIDs[i], generateItemID()),
			CallID:    toolCall.ID,
			Name:      name,
			Namespace: namespace,
			Arguments: arguments,
			Status:    "completed",
		})
	}
	return outputs
}

func sortedChatToolCallIndexes(toolCalls map[int]*ChatToolCall) []int {
	indexes := make([]int, 0, len(toolCalls))
	for index := range toolCalls {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	return indexes
}

func chatToResponsesEvent(
	state *ChatCompletionsToResponsesStreamState,
	eventType string,
	template *ResponsesStreamEvent,
) ResponsesStreamEvent {
	seq := state.SequenceNumber
	state.SequenceNumber++
	evt := *template
	evt.Type = eventType
	evt.SequenceNumber = seq
	return evt
}

func rawString(raw json.RawMessage) string {
	raw = bytesTrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return ""
}

func rawNestedString(raw json.RawMessage, key string) string {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	return rawString(obj[key])
}

func bytesTrimSpace(raw json.RawMessage) json.RawMessage {
	return json.RawMessage(strings.TrimSpace(string(raw)))
}

func nonEmpty(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

// Agent envelopes carry ordered plaintext segments on compatible providers.
func agentMessageText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []map[string]json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var out strings.Builder
	for _, part := range parts {
		switch rawString(part["type"]) {
		case "text", "input_text":
			_, _ = out.WriteString(rawString(part["text"]))
		case "encrypted_content":
			_, _ = out.WriteString(rawString(part["encrypted_content"]))
		}
	}
	return out.String()
}
