package apicompat

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// Non-streaming: ResponsesResponse → ChatCompletionsResponse
// ---------------------------------------------------------------------------

// ResponsesToChatCompletions converts a Responses API response into a Chat
// Completions response. Text output items are concatenated into
// choices[0].message.content; function_call items become tool_calls.
func ResponsesToChatCompletions(resp *ResponsesResponse, model string, grok ...bool) *ChatCompletionsResponse {
	return responsesToChatCompletions(resp, model, "", grok...)
}

// ResponsesToChatCompletionsWithAnthropicThinking preserves only a verified
// project envelope. All other callers keep the standard Chat response shape.
func ResponsesToChatCompletionsWithAnthropicThinking(resp *ResponsesResponse, model, thinkingScope string) *ChatCompletionsResponse {
	if strings.TrimSpace(thinkingScope) == "" {
		return ResponsesToChatCompletions(resp, model)
	}
	return responsesToChatCompletions(resp, model, thinkingScope)
}

func responsesToChatCompletions(resp *ResponsesResponse, model, thinkingScope string, grok ...bool) *ChatCompletionsResponse {
	if len(grok) > 0 && grok[0] {
		resp = withoutGrokServerSearch(resp)
	}
	id := resp.ID
	if id == "" {
		id = generateChatCmplID()
	}

	out := &ChatCompletionsResponse{
		ID:      id,
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   model,
	}

	var contentText string
	var refusalText string
	var reasoningText string
	var toolCalls []ChatToolCall
	var reasoningDetails []ChatReasoningDetail

	for _, item := range resp.Output {
		switch item.Type {
		case "message":
			for _, part := range item.Content {
				if part.Type == "output_text" && part.Text != "" {
					contentText += part.Text
				}
				if part.Type == "refusal" {
					refusalText += part.Refusal
				}
			}
		case "function_call", "custom_tool_call":
			arguments := item.Arguments
			if item.Type == "custom_tool_call" {
				if !item.rebuiltFromStream {
					continue
				}
				arguments = item.Input
			}
			toolCalls = append(toolCalls, ChatToolCall{
				ID:   item.CallID,
				Type: "function",
				Function: ChatFunctionCall{
					Name:      item.Name,
					Arguments: arguments,
				},
			})
		case "reasoning":
			reasoningText += responsesReasoningText(item)
			if thinkingScope != "" && item.EncryptedContent != "" {
				if sealed, err := sealAnthropicThinkingForChat(item.EncryptedContent, thinkingScope, item.ID); err == nil {
					reasoningDetails = append(reasoningDetails, ChatReasoningDetail{
						Type: "anthropic_signed_thinking",
						ID:   item.ID,
						Data: sealed,
					})
				}
			}
		case "web_search_call":
			// silently consumed — results already incorporated into text output
		}
	}

	msg := ChatMessage{Role: "assistant"}
	msg.Refusal = refusalText
	if len(reasoningDetails) > 0 {
		msg.ReasoningDetails = reasoningDetails
	}
	if len(toolCalls) > 0 {
		msg.ToolCalls = toolCalls
	}
	if contentText != "" {
		raw, _ := json.Marshal(contentText)
		msg.Content = raw
	}
	if reasoningText != "" {
		msg.ReasoningContent = reasoningText
	}

	finishReason := responsesStatusToChatFinishReason(resp.Status, resp.IncompleteDetails, toolCalls)
	if refusalText != "" {
		finishReason = "content_filter"
	}

	out.Choices = []ChatChoice{{
		Index:        0,
		Message:      msg,
		FinishReason: finishReason,
	}}

	out.Usage = chatUsageFromResponsesUsage(resp.Usage)

	return out
}

func responsesStatusToChatFinishReason(status string, details *ResponsesIncompleteDetails, toolCalls []ChatToolCall) string {
	switch status {
	case "incomplete":
		if details != nil {
			switch details.Reason {
			case "max_output_tokens":
				return "length"
			case "content_filter":
				return "content_filter"
			}
		}
		return "stop"
	case "completed":
		if len(toolCalls) > 0 {
			return "tool_calls"
		}
		return "stop"
	default:
		return "stop"
	}
}

// ---------------------------------------------------------------------------
// Streaming: ResponsesStreamEvent → []ChatCompletionsChunk (stateful converter)
// ---------------------------------------------------------------------------

// ResponsesEventToChatState tracks state for converting a sequence of Responses
// SSE events into Chat Completions SSE chunks.
type ResponsesEventToChatState struct {
	AnthropicThinkingScope string
	GrokServerSideSearch   bool
	ignoredServerSearch    map[int]bool
	ID                     string
	Model                  string
	Created                int64
	SentRole               bool
	SawToolCall            bool
	SawText                bool
	SawRefusal             bool
	refusals               map[[2]int]*streamedRefusal
	refusalIndexes         map[string]int
	refusalBytes           int
	refusalOverflow        bool
	Finalized              bool        // true after finish chunk has been emitted
	NextToolCallIndex      int         // next sequential tool_call index to assign
	OutputIndexToToolIndex map[int]int // Responses output_index → Chat tool_calls index
	OutputIndexToArguments map[int]string
	IncludeUsage           bool
	Usage                  *ChatUsage
}

type streamedRefusal struct {
	id   string
	text strings.Builder
	done bool
}

func (s *ResponsesEventToChatState) refusalItem(index int, item *ResponsesOutput) []ChatCompletionsChunk {
	var chunks []ChatCompletionsChunk
	for j, part := range item.Content {
		if part.Type == "refusal" {
			chunks = append(chunks, s.refusalChunks(index, j, item.ID, part.Refusal, true)...)
		}
	}
	return chunks
}

// Intermediate and terminal snapshots overlap. Only extend an exact prefix,
// never splice conflicting snapshots or re-emit a part on a later done event.
func (s *ResponsesEventToChatState) refusalChunks(index, part int, id, text string, snapshot bool) []ChatCompletionsChunk {
	if text == "" {
		return nil
	}
	if s.refusals == nil {
		s.refusals = make(map[[2]int]*streamedRefusal)
	}
	// A terminal response may omit earlier output items. Match an already
	// observed message by its stable ID before using its new array position.
	if previous, ok := s.refusalIndexes[id]; ok {
		index = previous
	}
	key := [2]int{index, part}
	r := s.refusals[key]
	if r == nil && !s.refusalOverflow {
		if len(s.refusals) >= 1024 {
			s.refusalOverflow = true
		} else {
			r = &streamedRefusal{}
			s.refusals[key] = r
		}
	}
	if r != nil {
		if r.id != "" && id != "" && r.id != id {
			return nil
		}
		if r.id == "" && id != "" && len(id) <= 256 {
			r.id = id
			if s.refusalIndexes == nil {
				s.refusalIndexes = make(map[string]int)
			}
			s.refusalIndexes[id] = index
		}
		if !snapshot && r.done {
			return nil
		}
	}
	if snapshot {
		if s.refusalOverflow || r == nil {
			return nil
		}
		// Even a stale done snapshot ends deltas for this part. A later
		// authoritative snapshot can still extend the prefix already sent.
		r.done = true
		suffix, ok := strings.CutPrefix(text, r.text.String())
		if !ok || suffix == "" {
			return nil
		}
		text = suffix
	}
	if !s.refusalOverflow && r != nil {
		if len(text) > 1<<20-s.refusalBytes {
			s.refusalOverflow = true
		} else {
			r.text.WriteString(text)
			s.refusalBytes += len(text)
		}
	}
	s.SawRefusal = true
	return []ChatCompletionsChunk{makeChatDeltaChunk(s, ChatDelta{Refusal: &text})}
}

// NewResponsesEventToChatState returns an initialised stream state.
func NewResponsesEventToChatState() *ResponsesEventToChatState {
	return &ResponsesEventToChatState{
		ID:                     generateChatCmplID(),
		Created:                time.Now().Unix(),
		OutputIndexToToolIndex: make(map[int]int),
		OutputIndexToArguments: make(map[int]string),
	}
}

// ResponsesEventToChatChunks converts a single Responses SSE event into zero
// or more Chat Completions chunks, updating state as it goes.
func ResponsesEventToChatChunks(evt *ResponsesStreamEvent, state *ResponsesEventToChatState) []ChatCompletionsChunk {
	evt = filterGrokSearchEvent(evt, state.GrokServerSideSearch, &state.ignoredServerSearch)
	if evt == nil {
		return nil
	}
	if state.Finalized {
		return nil
	}
	switch evt.Type {
	case "response.created":
		return resToChatHandleCreated(evt, state)
	case "response.output_text.delta":
		return resToChatHandleTextDelta(evt, state)
	case "response.refusal.delta":
		return state.refusalChunks(evt.OutputIndex, evt.ContentIndex, evt.ItemID, evt.Delta, false)
	case "response.refusal.done":
		return state.refusalChunks(evt.OutputIndex, evt.ContentIndex, evt.ItemID, evt.Refusal, true)
	case "response.content_part.done":
		if evt.Part != nil && evt.Part.Type == "refusal" {
			return state.refusalChunks(evt.OutputIndex, evt.ContentIndex, evt.ItemID, evt.Part.Refusal, true)
		}
		return nil
	case "response.output_item.added":
		return resToChatHandleOutputItemAdded(evt, state)
	case "response.output_item.done":
		if evt.Item != nil && evt.Item.Type == "message" {
			return state.refusalItem(evt.OutputIndex, evt.Item)
		}
		return resToChatHandleOutputItemDone(evt, state)
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		return resToChatHandleFuncArgsDelta(evt, state)
	case "response.function_call_arguments.done", "response.custom_tool_call_input.done":
		return resToChatHandleFuncArgsDone(evt, state)
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		return resToChatHandleReasoningDelta(evt, state)
	case "response.reasoning_summary_text.done":
		return nil
	// response.done 是 Realtime/WS 与项目透传路径使用的终止别名；
	// 普通 Responses HTTP SSE 的公开终止事件仍以 response.completed 为主。
	case "response.completed", "response.done", "response.incomplete", "response.failed":
		return resToChatHandleCompleted(evt, state)
	default:
		return nil
	}
}

func resToChatHandleOutputItemDone(evt *ResponsesStreamEvent, state *ResponsesEventToChatState) []ChatCompletionsChunk {
	if evt.Item == nil || evt.Item.Type != "reasoning" || state.AnthropicThinkingScope == "" || evt.Item.EncryptedContent == "" {
		return nil
	}
	sealed, err := sealAnthropicThinkingForChat(evt.Item.EncryptedContent, state.AnthropicThinkingScope, evt.Item.ID)
	if err != nil {
		return nil
	}
	detail := ChatReasoningDetail{Type: "anthropic_signed_thinking", ID: evt.Item.ID, Data: sealed}
	return []ChatCompletionsChunk{makeChatDeltaChunk(state, ChatDelta{ReasoningDetails: []ChatReasoningDetail{detail}})}
}

// FinalizeResponsesChatStream emits a final chunk with finish_reason if the
// stream ended without a proper completion event (e.g. upstream disconnect).
// It is idempotent: if a completion event already emitted the finish chunk,
// this returns nil.
func FinalizeResponsesChatStream(state *ResponsesEventToChatState) []ChatCompletionsChunk {
	if state.Finalized {
		return nil
	}
	state.Finalized = true
	state.refusals = nil
	state.refusalIndexes = nil

	finishReason := "stop"
	if state.SawToolCall {
		finishReason = "tool_calls"
	}
	if state.SawRefusal {
		finishReason = "content_filter"
	}

	chunks := []ChatCompletionsChunk{makeChatFinishChunk(state, finishReason)}

	if state.IncludeUsage && state.Usage != nil {
		chunks = append(chunks, ChatCompletionsChunk{
			ID:      state.ID,
			Object:  "chat.completion.chunk",
			Created: state.Created,
			Model:   state.Model,
			Choices: []ChatChunkChoice{},
			Usage:   state.Usage,
		})
	}

	return chunks
}

// ChatChunkToSSE formats a ChatCompletionsChunk as an SSE data line.
func ChatChunkToSSE(chunk ChatCompletionsChunk) (string, error) {
	data, err := json.Marshal(chunk)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("data: %s\n\n", data), nil
}

// --- internal handlers ---

func resToChatHandleCreated(evt *ResponsesStreamEvent, state *ResponsesEventToChatState) []ChatCompletionsChunk {
	if evt.Response != nil {
		if evt.Response.ID != "" {
			state.ID = evt.Response.ID
		}
		if state.Model == "" && evt.Response.Model != "" {
			state.Model = evt.Response.Model
		}
	}
	// Emit the role chunk.
	if state.SentRole {
		return nil
	}
	state.SentRole = true

	role := "assistant"
	return []ChatCompletionsChunk{makeChatDeltaChunk(state, ChatDelta{Role: role})}
}

func resToChatHandleTextDelta(evt *ResponsesStreamEvent, state *ResponsesEventToChatState) []ChatCompletionsChunk {
	if evt.Delta == "" {
		return nil
	}
	state.SawText = true
	content := evt.Delta
	return []ChatCompletionsChunk{makeChatDeltaChunk(state, ChatDelta{Content: &content})}
}

func resToChatHandleOutputItemAdded(evt *ResponsesStreamEvent, state *ResponsesEventToChatState) []ChatCompletionsChunk {
	if evt.Item == nil || (evt.Item.Type != "function_call" && evt.Item.Type != "custom_tool_call") {
		return nil
	}

	state.SawToolCall = true
	idx := state.NextToolCallIndex
	state.OutputIndexToToolIndex[evt.OutputIndex] = idx
	state.NextToolCallIndex++

	return []ChatCompletionsChunk{makeChatDeltaChunk(state, ChatDelta{
		ToolCalls: []ChatToolCall{{
			Index: &idx,
			ID:    evt.Item.CallID,
			Type:  "function",
			Function: ChatFunctionCall{
				Name: evt.Item.Name,
			},
		}},
	})}
}

func resToChatHandleFuncArgsDelta(evt *ResponsesStreamEvent, state *ResponsesEventToChatState) []ChatCompletionsChunk {
	if evt.Delta == "" {
		return nil
	}

	idx, ok := state.OutputIndexToToolIndex[evt.OutputIndex]
	if !ok {
		return nil
	}
	if state.OutputIndexToArguments == nil {
		state.OutputIndexToArguments = make(map[int]string)
	}
	state.OutputIndexToArguments[evt.OutputIndex] += evt.Delta

	return []ChatCompletionsChunk{makeChatDeltaChunk(state, ChatDelta{
		ToolCalls: []ChatToolCall{{
			Index: &idx,
			Function: ChatFunctionCall{
				Arguments: evt.Delta,
			},
		}},
	})}
}

func resToChatHandleFuncArgsDone(evt *ResponsesStreamEvent, state *ResponsesEventToChatState) []ChatCompletionsChunk {
	if _, ok := state.OutputIndexToToolIndex[evt.OutputIndex]; !ok {
		return nil
	}
	complete := evt.Arguments
	if evt.Type == "response.custom_tool_call_input.done" {
		complete = evt.Input
	}
	current := state.OutputIndexToArguments[evt.OutputIndex]
	if complete == current || !strings.HasPrefix(complete, current) {
		return nil
	}
	copy := *evt
	copy.Delta = complete[len(current):]
	return resToChatHandleFuncArgsDelta(&copy, state)
}

func resToChatHandleReasoningDelta(evt *ResponsesStreamEvent, state *ResponsesEventToChatState) []ChatCompletionsChunk {
	if evt.Delta == "" {
		return nil
	}
	reasoning := evt.Delta
	return []ChatCompletionsChunk{makeChatDeltaChunk(state, ChatDelta{ReasoningContent: &reasoning})}
}

func resToChatHandleCompleted(evt *ResponsesStreamEvent, state *ResponsesEventToChatState) []ChatCompletionsChunk {
	state.Finalized = true
	finishReason := "stop"

	if evt.Usage != nil {
		state.Usage = chatUsageFromResponsesUsage(evt.Usage)
	}
	if evt.Response != nil {
		if evt.Response.Usage != nil {
			state.Usage = chatUsageFromResponsesUsage(evt.Response.Usage)
		}

		switch evt.Response.Status {
		case "incomplete":
			if evt.Response.IncompleteDetails != nil {
				switch evt.Response.IncompleteDetails.Reason {
				case "max_output_tokens":
					finishReason = "length"
				case "content_filter":
					finishReason = "content_filter"
				}
			}
		case "completed":
			if state.SawToolCall {
				finishReason = "tool_calls"
			}
		}
	} else if state.SawToolCall {
		finishReason = "tool_calls"
	}
	if state.SawRefusal {
		finishReason = "content_filter"
	}

	var chunks []ChatCompletionsChunk
	if evt.Response != nil {
		for i := range evt.Response.Output {
			chunks = append(chunks, state.refusalItem(i, &evt.Response.Output[i])...)
		}
		if state.SawRefusal {
			finishReason = "content_filter"
		}
	}
	state.refusals = nil
	state.refusalIndexes = nil
	chunks = append(chunks, makeChatFinishChunk(state, finishReason))

	if state.IncludeUsage && state.Usage != nil {
		chunks = append(chunks, ChatCompletionsChunk{
			ID:      state.ID,
			Object:  "chat.completion.chunk",
			Created: state.Created,
			Model:   state.Model,
			Choices: []ChatChunkChoice{},
			Usage:   state.Usage,
		})
	}

	return chunks
}

func chatUsageFromResponsesUsage(u *ResponsesUsage) *ChatUsage {
	if u == nil {
		return nil
	}
	usage := &ChatUsage{
		PromptTokens:     u.InputTokens,
		CompletionTokens: u.OutputTokens,
		TotalTokens:      u.InputTokens + u.OutputTokens,
	}
	usage.PromptTokensDetails = promptDetailsFromResponses(u.InputTokensDetails)
	if u.CacheCreationInputTokens > 0 {
		if usage.PromptTokensDetails == nil {
			usage.PromptTokensDetails = &ChatTokenDetails{}
		}
		if usage.PromptTokensDetails.CacheWriteTokens == 0 && usage.PromptTokensDetails.CacheCreationTokens == 0 {
			usage.PromptTokensDetails.CacheCreationTokens = u.CacheCreationInputTokens
		}
	}
	usage.CompletionTokensDetails = completionDetailsFromResponses(u.OutputTokensDetails)
	return usage
}

// promptDetailsFromResponses maps Responses-API input_tokens_details into a
// Chat-Completions prompt_tokens_details. Returns nil when nothing would be
// emitted, so upstreams that do not break down prompt usage stay clean.
func promptDetailsFromResponses(src *ResponsesInputTokensDetails) *ChatTokenDetails {
	if src == nil {
		return nil
	}
	if src.CachedTokens == 0 && src.AudioTokens == 0 && src.CacheCreationTokens == 0 && src.CacheWriteTokens == 0 {
		return nil
	}
	return &ChatTokenDetails{
		CachedTokens:        src.CachedTokens,
		AudioTokens:         src.AudioTokens,
		CacheCreationTokens: src.CacheCreationTokens,
		CacheWriteTokens:    src.CacheWriteTokens,
	}
}

// completionDetailsFromResponses maps Responses-API output_tokens_details
// into a Chat-Completions completion_tokens_details. Mirrors the OpenAI
// official CompletionUsage schema: reasoning_tokens, audio_tokens, and
// the predicted-outputs accepted/rejected counts. Returns nil when nothing
// would be emitted so non-reasoning, non-audio responses stay clean.
func completionDetailsFromResponses(src *ResponsesOutputTokensDetails) *ChatTokenDetails {
	if src == nil {
		return nil
	}
	if src.ReasoningTokens == 0 && src.AudioTokens == 0 &&
		src.AcceptedPredictionTokens == 0 && src.RejectedPredictionTokens == 0 {
		return nil
	}
	return &ChatTokenDetails{
		ReasoningTokens:          src.ReasoningTokens,
		AudioTokens:              src.AudioTokens,
		AcceptedPredictionTokens: src.AcceptedPredictionTokens,
		RejectedPredictionTokens: src.RejectedPredictionTokens,
	}
}

func makeChatDeltaChunk(state *ResponsesEventToChatState, delta ChatDelta) ChatCompletionsChunk {
	return ChatCompletionsChunk{
		ID:      state.ID,
		Object:  "chat.completion.chunk",
		Created: state.Created,
		Model:   state.Model,
		Choices: []ChatChunkChoice{{
			Index:        0,
			Delta:        delta,
			FinishReason: nil,
		}},
	}
}

func makeChatFinishChunk(state *ResponsesEventToChatState, finishReason string) ChatCompletionsChunk {
	empty := ""
	return ChatCompletionsChunk{
		ID:      state.ID,
		Object:  "chat.completion.chunk",
		Created: state.Created,
		Model:   state.Model,
		Choices: []ChatChunkChoice{{
			Index:        0,
			Delta:        ChatDelta{Content: &empty},
			FinishReason: &finishReason,
		}},
	}
}

// generateChatCmplID returns a "chatcmpl-" prefixed random hex ID.
func generateChatCmplID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "chatcmpl-" + hex.EncodeToString(b)
}

// ---------------------------------------------------------------------------
// BufferedResponseAccumulator: accumulates SSE delta events for non-streaming
// paths where the terminal event may have empty output.
// ---------------------------------------------------------------------------
