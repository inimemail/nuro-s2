package apicompat

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagetokens"
)

// ---------------------------------------------------------------------------
// Non-streaming: AnthropicResponse → ResponsesResponse
// ---------------------------------------------------------------------------

func anthropicCacheCreationInputTokens(usage AnthropicUsage) (int, bool) {
	if usage.CacheCreationInputTokens < 0 {
		return 0, false
	}
	if usage.CacheCreation != nil {
		for _, n := range []*int{usage.CacheCreation.Ephemeral5mInputTokens, usage.CacheCreation.Ephemeral1hInputTokens} {
			if n != nil && *n < 0 {
				return 0, false
			}
		}
	}
	if usage.CacheCreationInputTokens > 0 {
		return usage.CacheCreationInputTokens, usage.CacheCreationInputTokens >= 0
	}
	if usage.CacheCreation != nil && (usage.CacheCreation.Ephemeral5mInputTokens != nil || usage.CacheCreation.Ephemeral1hInputTokens != nil) {
		cacheCreationTokens := 0
		if usage.CacheCreation.Ephemeral5mInputTokens != nil {
			cacheCreationTokens = max(*usage.CacheCreation.Ephemeral5mInputTokens, 0)
		}
		if usage.CacheCreation.Ephemeral1hInputTokens != nil {
			var valid bool
			cacheCreationTokens, valid = usagetokens.Add(cacheCreationTokens, max(*usage.CacheCreation.Ephemeral1hInputTokens, 0))
			if !valid {
				return 0, false
			}
		}
		return cacheCreationTokens, true
	}
	return usage.CacheCreationInputTokens, usage.CacheCreationInputTokens >= 0
}

// AnthropicToResponsesResponse converts an Anthropic Messages response into a
// Responses API response. This is the reverse of ResponsesToAnthropic and
// enables Anthropic upstream responses to be returned in OpenAI Responses format.
func AnthropicToResponsesResponse(resp *AnthropicResponse, scopes ...string) *ResponsesResponse {
	scope := ""
	if len(scopes) > 0 {
		scope = scopes[0]
	}
	id := resp.ID
	if id == "" {
		id = generateResponsesID()
	}

	out := &ResponsesResponse{
		CreatedAt: time.Now().Unix(),
		ID:        id,
		Object:    "response",
		Model:     resp.Model,
	}

	var outputs []ResponsesOutput
	var msgParts []ResponsesContentPart

	for _, block := range resp.Content {
		switch block.Type {
		case "thinking", "redacted_thinking":
			if claude.IsAdaptiveThinkingModel(resp.Model) && (block.Signature != "" || block.Data != "") {
				item := ResponsesOutput{Type: "reasoning", ID: generateItemID()}
				item.EncryptedContent = encodeAnthropicThinking(block, scope, item.ID)
				if block.Thinking != "" {
					item.Summary = []ResponsesSummary{{Type: "summary_text", Text: block.Thinking}}
				}
				outputs = append(outputs, item)
				continue
			}
			if block.Thinking != "" {
				outputs = append(outputs, ResponsesOutput{
					Type: "reasoning",
					ID:   generateItemID(),
					Summary: []ResponsesSummary{{
						Type: "summary_text",
						Text: block.Thinking,
					}},
				})
			}
		case "text":
			if claude.IsAdaptiveThinkingModel(resp.Model) && block.Text != "" {
				outputs = append(outputs, ResponsesOutput{Type: "message", ID: generateItemID(), Role: "assistant", Status: "completed", Content: []ResponsesContentPart{{Type: "output_text", Text: block.Text}}})
				continue
			}
			if block.Text != "" {
				msgParts = append(msgParts, ResponsesContentPart{
					Type: "output_text",
					Text: block.Text,
				})
			}
		case "tool_use":
			args := "{}"
			if len(block.Input) > 0 {
				args = string(block.Input)
			}
			outputs = append(outputs, ResponsesOutput{
				Type:      "function_call",
				ID:        generateItemID(),
				CallID:    toResponsesCallID(block.ID),
				Name:      block.Name,
				Arguments: args,
				Status:    "completed",
			})
		}
	}

	// Assemble message output item from text parts
	if len(msgParts) > 0 {
		outputs = append(outputs, ResponsesOutput{
			Type:    "message",
			ID:      generateItemID(),
			Role:    "assistant",
			Content: msgParts,
			Status:  "completed",
		})
	}

	if len(outputs) == 0 {
		outputs = append(outputs, ResponsesOutput{
			Type:    "message",
			ID:      generateItemID(),
			Role:    "assistant",
			Content: []ResponsesContentPart{{Type: "output_text", Text: ""}},
			Status:  "completed",
		})
	}
	out.Output = outputs

	// Map stop_reason → status
	out.Status = anthropicStopReasonToResponsesStatus(AnthropicStopReasonString(resp.StopReason), resp.Content)
	if out.Status == "incomplete" {
		out.IncompleteDetails = &ResponsesIncompleteDetails{Reason: "max_output_tokens"}
	}

	// Usage
	// Anthropic's input_tokens excludes cache_read/cache_creation, while OpenAI
	// Responses' input_tokens is the total including cached tokens. Add them back
	// when converting so downstream consumers see OpenAI semantics.
	cacheCreationTokens, validCreation := anthropicCacheCreationInputTokens(resp.Usage)
	totalInputTokens, validInput := usagetokens.Add(resp.Usage.InputTokens, resp.Usage.CacheReadInputTokens, cacheCreationTokens)
	totalTokens, validTotal := usagetokens.Add(totalInputTokens, resp.Usage.OutputTokens)
	if resp.Usage.UsageInvalid || !validCreation || !validInput || !validTotal {
		return out
	}
	out.Usage = &ResponsesUsage{
		InputTokens:              totalInputTokens,
		OutputTokens:             resp.Usage.OutputTokens,
		TotalTokens:              totalTokens,
		CacheCreationInputTokens: cacheCreationTokens,
		OutputTokensDetails:      anthropicReasoningTokens(resp.Usage.ThinkingTokens, resp.Usage.OutputTokens),
	}
	if resp.Usage.CacheReadInputTokens > 0 {
		out.Usage.InputTokensDetails = &ResponsesInputTokensDetails{
			CachedTokens: resp.Usage.CacheReadInputTokens,
		}
	}

	return out
}

func anthropicReasoningTokens(thinking *int, output int) *ResponsesOutputTokensDetails {
	if thinking == nil || *thinking <= 0 || *thinking > output {
		return nil
	}
	return &ResponsesOutputTokensDetails{ReasoningTokens: *thinking}
}

// anthropicStopReasonToResponsesStatus maps Anthropic stop_reason to Responses status.
func anthropicStopReasonToResponsesStatus(stopReason string, blocks []AnthropicContentBlock) string {
	switch stopReason {
	case "max_tokens":
		return "incomplete"
	case "end_turn", "tool_use", "stop_sequence":
		return "completed"
	default:
		return "completed"
	}
}

// ---------------------------------------------------------------------------
// Streaming: AnthropicStreamEvent → []ResponsesStreamEvent (stateful converter)
// ---------------------------------------------------------------------------

// AnthropicEventToResponsesState tracks state for converting a sequence of
// Anthropic SSE events into Responses SSE events.
type AnthropicEventToResponsesState struct {
	PreserveThinkingSignatures bool
	ThinkingScope              string
	CurrentThinking            AnthropicContentBlock
	ThinkingEnvelopeOverflow   bool
	ResponseID                 string
	Model                      string
	Created                    int64
	SequenceNumber             int

	// CreatedSent tracks whether response.created has been emitted.
	CreatedSent bool
	// CompletedSent tracks whether the terminal event has been emitted.
	CompletedSent bool

	// Current output tracking
	OutputIndex     int
	CurrentItemID   string
	CurrentItemType string // "message" | "function_call" | "reasoning"

	// For message output: accumulate text parts
	ContentIndex int
	TextAccum    string

	// Content of the currently open item, folded into Outputs when it closes.
	CurrentContent     []ResponsesContentPart
	CurrentArgs        string
	InitialArgsPending bool
	CurrentSummary     string

	// Outputs accumulates every closed output item so the terminal event is
	// useful to SDKs that read response.completed directly.
	Outputs []ResponsesOutput

	// For function_call: track per-output info
	CurrentCallID string
	CurrentName   string

	// Usage from message_start / message_delta. InputTokens here follows
	// Anthropic semantics (excludes cached tokens); they are added back when
	// emitting the OpenAI Responses usage.
	InputTokens              int
	OutputTokens             int
	ThinkingTokens           *int
	CacheReadInputTokens     int
	CacheCreationInputTokens int
	CacheCreation            AnthropicCacheCreation
	UsageInvalid             bool

	cacheCreationInputTokensPresent     bool
	cacheCreationInputTokensFromDetails bool

	StopReason string
}

// NewAnthropicEventToResponsesState returns an initialised stream state.
func NewAnthropicEventToResponsesState() *AnthropicEventToResponsesState {
	return &AnthropicEventToResponsesState{
		Created: time.Now().Unix(),
	}
}

func (state *AnthropicEventToResponsesState) mergeCacheCreationUsage(usage AnthropicUsage) {
	_, valid := anthropicCacheCreationInputTokens(usage)
	state.UsageInvalid = state.UsageInvalid || usage.UsageInvalid || !valid
	if usage.HasCacheCreationInputTokens() && (usage.CacheCreationInputTokens > 0 || state.CacheCreationInputTokens <= 0) {
		state.CacheCreationInputTokens = max(usage.CacheCreationInputTokens, 0)
		state.cacheCreationInputTokensPresent = true
		state.cacheCreationInputTokensFromDetails = false
	}
	if usage.CacheCreation != nil {
		if usage.CacheCreation.Ephemeral5mInputTokens != nil {
			tokens := max(*usage.CacheCreation.Ephemeral5mInputTokens, 0)
			state.CacheCreation.Ephemeral5mInputTokens = &tokens
		}
		if usage.CacheCreation.Ephemeral1hInputTokens != nil {
			tokens := max(*usage.CacheCreation.Ephemeral1hInputTokens, 0)
			state.CacheCreation.Ephemeral1hInputTokens = &tokens
		}
	}
	if (!state.cacheCreationInputTokensPresent || state.cacheCreationInputTokensFromDetails || state.CacheCreationInputTokens <= 0) && (state.CacheCreation.Ephemeral5mInputTokens != nil || state.CacheCreation.Ephemeral1hInputTokens != nil) {
		total, valid := anthropicCacheCreationInputTokens(AnthropicUsage{CacheCreation: &state.CacheCreation})
		state.CacheCreationInputTokens = total
		state.UsageInvalid = state.UsageInvalid || !valid
		state.cacheCreationInputTokensFromDetails = true
	}
}

// AnthropicEventToResponsesEvents converts a single Anthropic SSE event into
// zero or more Responses SSE events, updating state as it goes.
func AnthropicEventToResponsesEvents(
	evt *AnthropicStreamEvent,
	state *AnthropicEventToResponsesState,
) []ResponsesStreamEvent {
	switch evt.Type {
	case "message_start":
		return anthToResHandleMessageStart(evt, state)
	case "content_block_start":
		return anthToResHandleContentBlockStart(evt, state)
	case "content_block_delta":
		return anthToResHandleContentBlockDelta(evt, state)
	case "content_block_stop":
		return anthToResHandleContentBlockStop(evt, state)
	case "message_delta":
		return anthToResHandleMessageDelta(evt, state)
	case "message_stop":
		return anthToResHandleMessageStop(state)
	default:
		return nil
	}
}

// FinalizeAnthropicResponsesStream emits synthetic termination events if the
// stream ended without a proper message_stop.
func FinalizeAnthropicResponsesStream(state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if !state.CreatedSent || state.CompletedSent {
		return nil
	}

	var events []ResponsesStreamEvent

	// Close any open item
	events = append(events, closeCurrentResponsesItem(state)...)

	status, incompleteDetails := anthropicResponsesStreamTerminalState(state.StopReason)
	events = append(events, makeResponsesCompletedEvent(state, status, incompleteDetails))
	state.CompletedSent = true
	return events
}

// ResponsesEventToSSE formats a ResponsesStreamEvent as an SSE data line.
func ResponsesEventToSSE(evt ResponsesStreamEvent) (string, error) {
	data, err := json.Marshal(evt)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("event: %s\ndata: %s\n\n", evt.Type, data), nil
}

// --- internal handlers ---

func anthToResHandleMessageStart(evt *AnthropicStreamEvent, state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if evt.Message != nil {
		state.PreserveThinkingSignatures = state.PreserveThinkingSignatures || claude.IsAdaptiveThinkingModel(evt.Message.Model)
		state.ResponseID = evt.Message.ID
		if state.Model == "" {
			state.Model = evt.Message.Model
		}
		if evt.Message.Usage.InputTokens > 0 {
			state.InputTokens = evt.Message.Usage.InputTokens
		}
		if evt.Message.Usage.OutputTokens > 0 {
			state.OutputTokens = evt.Message.Usage.OutputTokens
		}
		state.ThinkingTokens = evt.Message.Usage.ThinkingTokens
		if evt.Message.Usage.CacheReadInputTokens > 0 {
			state.CacheReadInputTokens = evt.Message.Usage.CacheReadInputTokens
		}
		state.mergeCacheCreationUsage(evt.Message.Usage)
	}

	if state.CreatedSent {
		return nil
	}
	state.CreatedSent = true

	// Emit response.created
	return []ResponsesStreamEvent{makeResponsesCreatedEvent(state)}
}

func anthToResHandleContentBlockStart(evt *AnthropicStreamEvent, state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if evt.ContentBlock == nil {
		return nil
	}

	var events []ResponsesStreamEvent

	switch evt.ContentBlock.Type {
	case "thinking", "redacted_thinking":
		events = append(events, closeCurrentResponsesItem(state)...)
		state.ThinkingEnvelopeOverflow = false
		state.CurrentThinking = *evt.ContentBlock
		state.CurrentThinking.Thinking = ""
		state.CurrentItemID = generateItemID()
		state.CurrentItemType = "reasoning"
		state.ContentIndex = 0

		events = append(events, makeResponsesEvent(state, "response.output_item.added", &ResponsesStreamEvent{
			OutputIndex: state.OutputIndex,
			Item: &ResponsesOutput{
				Type: "reasoning",
				ID:   state.CurrentItemID,
			},
		}))
		if evt.ContentBlock.Thinking != "" {
			events = append(events, anthToResHandleContentBlockDelta(&AnthropicStreamEvent{Delta: &AnthropicDelta{
				Type: "thinking_delta", Thinking: evt.ContentBlock.Thinking,
			}}, state)...)
		}

	case "text":
		// If we don't have an open message item, open one
		if state.CurrentItemType != "message" {
			state.CurrentItemID = generateItemID()
			state.CurrentItemType = "message"
			state.ContentIndex = 0

			events = append(events, makeResponsesEvent(state, "response.output_item.added", &ResponsesStreamEvent{
				OutputIndex: state.OutputIndex,
				Item: &ResponsesOutput{
					Type:   "message",
					ID:     state.CurrentItemID,
					Role:   "assistant",
					Status: "in_progress",
				},
			}))
		}
		events = append(events, makeResponsesEvent(state, "response.content_part.added", &ResponsesStreamEvent{
			OutputIndex:  state.OutputIndex,
			ContentIndex: state.ContentIndex,
			ItemID:       state.CurrentItemID,
			Part:         &ResponsesContentPart{Type: "output_text", Text: ""},
		}))
		state.TextAccum = ""
		if evt.ContentBlock.Text != "" {
			events = append(events, anthToResHandleContentBlockDelta(&AnthropicStreamEvent{Delta: &AnthropicDelta{
				Type: "text_delta", Text: evt.ContentBlock.Text,
			}}, state)...)
		}

	case "tool_use":
		// Close previous item if any
		events = append(events, closeCurrentResponsesItem(state)...)

		state.CurrentItemID = generateItemID()
		state.CurrentItemType = "function_call"
		state.CurrentCallID = toResponsesCallID(evt.ContentBlock.ID)
		state.CurrentName = evt.ContentBlock.Name
		state.CurrentArgs = string(evt.ContentBlock.Input)
		state.InitialArgsPending = true

		events = append(events, makeResponsesEvent(state, "response.output_item.added", &ResponsesStreamEvent{
			OutputIndex: state.OutputIndex,
			Item: &ResponsesOutput{
				Type:   "function_call",
				ID:     state.CurrentItemID,
				CallID: state.CurrentCallID,
				Name:   state.CurrentName,
				Status: "in_progress",
			},
		}))
	}

	return events
}

func anthToResHandleContentBlockDelta(evt *AnthropicStreamEvent, state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if evt.Delta == nil {
		return nil
	}

	switch evt.Delta.Type {
	case "text_delta":
		if evt.Delta.Text == "" {
			return nil
		}
		state.TextAccum += evt.Delta.Text
		return []ResponsesStreamEvent{makeResponsesEvent(state, "response.output_text.delta", &ResponsesStreamEvent{
			OutputIndex:  state.OutputIndex,
			ContentIndex: state.ContentIndex,
			Delta:        evt.Delta.Text,
			ItemID:       state.CurrentItemID,
		})}

	case "thinking_delta":
		if evt.Delta.Thinking == "" {
			return nil
		}
		state.CurrentSummary += evt.Delta.Thinking
		if state.PreserveThinkingSignatures && len(state.CurrentThinking.Thinking)+len(evt.Delta.Thinking) <= maxAnthropicThinkingEnvelope {
			state.CurrentThinking.Thinking += evt.Delta.Thinking
		} else if state.PreserveThinkingSignatures {
			state.ThinkingEnvelopeOverflow = true
		}
		return []ResponsesStreamEvent{makeResponsesEvent(state, "response.reasoning_summary_text.delta", &ResponsesStreamEvent{
			OutputIndex:  state.OutputIndex,
			SummaryIndex: 0,
			Delta:        evt.Delta.Thinking,
			ItemID:       state.CurrentItemID,
		})}

	case "input_json_delta":
		if evt.Delta.PartialJSON == "" {
			return nil
		}
		// The initial input is a placeholder when the provider sends deltas.
		if state.InitialArgsPending {
			state.CurrentArgs = ""
			state.InitialArgsPending = false
		}
		state.CurrentArgs += evt.Delta.PartialJSON
		return []ResponsesStreamEvent{makeResponsesEvent(state, "response.function_call_arguments.delta", &ResponsesStreamEvent{
			OutputIndex: state.OutputIndex,
			Delta:       evt.Delta.PartialJSON,
			ItemID:      state.CurrentItemID,
			CallID:      state.CurrentCallID,
			Name:        state.CurrentName,
		})}

	case "signature_delta":
		if state.PreserveThinkingSignatures && len(state.CurrentThinking.Signature)+len(evt.Delta.Signature) <= maxAnthropicThinkingEnvelope {
			state.CurrentThinking.Signature += evt.Delta.Signature
		} else if state.PreserveThinkingSignatures {
			state.ThinkingEnvelopeOverflow = true
		}
		return nil
	}

	return nil
}

func anthToResHandleContentBlockStop(evt *AnthropicStreamEvent, state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	switch state.CurrentItemType {
	case "reasoning":
		// Emit reasoning summary done + output item done
		events := []ResponsesStreamEvent{
			makeResponsesEvent(state, "response.reasoning_summary_text.done", &ResponsesStreamEvent{
				OutputIndex:  state.OutputIndex,
				SummaryIndex: 0,
				ItemID:       state.CurrentItemID,
				Text:         state.CurrentSummary,
			}),
		}
		events = append(events, closeCurrentResponsesItem(state)...)
		return events

	case "function_call":
		// Emit function_call_arguments.done + output item done
		arguments := state.CurrentArgs
		if arguments == "" {
			arguments = "{}"
		}
		events := flushAnthropicInitialToolArguments(state)
		events = append(events,
			makeResponsesEvent(state, "response.function_call_arguments.done", &ResponsesStreamEvent{
				OutputIndex: state.OutputIndex,
				ItemID:      state.CurrentItemID,
				CallID:      state.CurrentCallID,
				Name:        state.CurrentName,
				Arguments:   arguments,
			}),
		)
		events = append(events, closeCurrentResponsesItem(state)...)
		return events

	case "message":
		text := state.TextAccum
		state.TextAccum = ""
		contentIndex := state.ContentIndex
		state.CurrentContent = append(state.CurrentContent, ResponsesContentPart{Type: "output_text", Text: text})
		events := []ResponsesStreamEvent{
			makeResponsesEvent(state, "response.output_text.done", &ResponsesStreamEvent{
				OutputIndex:  state.OutputIndex,
				ContentIndex: contentIndex,
				ItemID:       state.CurrentItemID,
				Text:         text,
			}),
			makeResponsesEvent(state, "response.content_part.done", &ResponsesStreamEvent{
				OutputIndex:  state.OutputIndex,
				ContentIndex: contentIndex,
				ItemID:       state.CurrentItemID,
				Part:         &ResponsesContentPart{Type: "output_text", Text: text},
			}),
		}
		state.ContentIndex++
		return events
	}

	return nil
}

func anthToResHandleMessageDelta(evt *AnthropicStreamEvent, state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	// Update usage
	if evt.Usage != nil {
		if evt.Usage.OutputTokens > 0 {
			state.OutputTokens = evt.Usage.OutputTokens
		}
		if evt.Usage.ThinkingTokens != nil {
			state.ThinkingTokens = evt.Usage.ThinkingTokens
		}
		if evt.Usage.InputTokens > 0 {
			state.InputTokens = evt.Usage.InputTokens
		}
		if evt.Usage.CacheReadInputTokens > 0 {
			state.CacheReadInputTokens = evt.Usage.CacheReadInputTokens
		}
		state.mergeCacheCreationUsage(*evt.Usage)
	}
	if evt.Delta != nil && evt.Delta.StopReason != "" {
		state.StopReason = evt.Delta.StopReason
	}

	return nil
}

func anthToResHandleMessageStop(state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if state.CompletedSent {
		return nil
	}

	var events []ResponsesStreamEvent

	// Close any open item
	events = append(events, closeCurrentResponsesItem(state)...)

	status, incompleteDetails := anthropicResponsesStreamTerminalState(state.StopReason)
	// Emit the protocol-specific terminal event. Responses clients use the
	// event type, not only response.status, to classify an incomplete turn.
	events = append(events, makeResponsesCompletedEvent(state, status, incompleteDetails))
	state.CompletedSent = true
	return events
}

// --- helper functions ---

func anthropicResponsesStreamTerminalState(stopReason string) (string, *ResponsesIncompleteDetails) {
	if stopReason == "max_tokens" {
		return "incomplete", &ResponsesIncompleteDetails{Reason: "max_output_tokens"}
	}
	return "completed", nil
}

func flushAnthropicInitialToolArguments(state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if state.CurrentItemType != "function_call" || !state.InitialArgsPending {
		return nil
	}
	state.InitialArgsPending = false
	if state.CurrentArgs == "" {
		return nil
	}
	return []ResponsesStreamEvent{makeResponsesEvent(state, "response.function_call_arguments.delta", &ResponsesStreamEvent{
		OutputIndex: state.OutputIndex, ItemID: state.CurrentItemID,
		CallID: state.CurrentCallID, Name: state.CurrentName, Delta: state.CurrentArgs,
	})}
}

func closeCurrentResponsesItem(state *AnthropicEventToResponsesState) []ResponsesStreamEvent {
	if state.CurrentItemType == "" {
		return nil
	}
	events := flushAnthropicInitialToolArguments(state)

	itemType := state.CurrentItemType
	itemID := state.CurrentItemID
	item := ResponsesOutput{Type: itemType, ID: itemID, Status: "completed"}
	switch itemType {
	case "message":
		item.Role = "assistant"
		item.Content = append([]ResponsesContentPart(nil), state.CurrentContent...)
	case "function_call":
		item.CallID = state.CurrentCallID
		item.Name = state.CurrentName
		item.Arguments = state.CurrentArgs
		if item.Arguments == "" {
			item.Arguments = "{}"
		}
	case "reasoning":
		if state.PreserveThinkingSignatures && !state.ThinkingEnvelopeOverflow && (state.CurrentThinking.Signature != "" || state.CurrentThinking.Data != "") {
			item.EncryptedContent = encodeAnthropicThinking(state.CurrentThinking, state.ThinkingScope, item.ID)
		}
		if state.CurrentSummary != "" {
			item.Summary = []ResponsesSummary{{Type: "summary_text", Text: state.CurrentSummary}}
		}
	}
	state.Outputs = append(state.Outputs, item)

	// Reset
	state.CurrentItemType = ""
	state.CurrentItemID = ""
	state.CurrentCallID = ""
	state.CurrentName = ""
	state.CurrentContent = nil
	state.CurrentArgs = ""
	state.InitialArgsPending = false
	state.CurrentSummary = ""
	state.CurrentThinking = AnthropicContentBlock{}
	state.TextAccum = ""
	state.OutputIndex++
	state.ContentIndex = 0

	return append(events, makeResponsesEvent(state, "response.output_item.done", &ResponsesStreamEvent{
		OutputIndex: state.OutputIndex - 1, // Use the index before increment
		Item:        &item,
	}))
}

func makeResponsesCreatedEvent(state *AnthropicEventToResponsesState) ResponsesStreamEvent {
	seq := state.SequenceNumber
	state.SequenceNumber++
	return ResponsesStreamEvent{
		Type:           "response.created",
		SequenceNumber: seq,
		Response: &ResponsesResponse{
			CreatedAt: state.Created,
			ID:        state.ResponseID,
			Object:    "response",
			Model:     state.Model,
			Status:    "in_progress",
			Output:    []ResponsesOutput{},
		},
	}
}

func makeResponsesCompletedEvent(
	state *AnthropicEventToResponsesState,
	status string,
	incompleteDetails *ResponsesIncompleteDetails,
) ResponsesStreamEvent {
	seq := state.SequenceNumber
	state.SequenceNumber++

	// Anthropic's input_tokens excludes cache_read/cache_creation; add them
	// back to match OpenAI Responses semantics where input_tokens is the total.
	totalInputTokens, validInput := usagetokens.Add(state.InputTokens, state.CacheReadInputTokens, state.CacheCreationInputTokens)
	totalTokens, validTotal := usagetokens.Add(totalInputTokens, state.OutputTokens)
	usage := &ResponsesUsage{
		InputTokens:              totalInputTokens,
		OutputTokens:             state.OutputTokens,
		TotalTokens:              totalTokens,
		CacheCreationInputTokens: state.CacheCreationInputTokens,
		OutputTokensDetails:      anthropicReasoningTokens(state.ThinkingTokens, state.OutputTokens),
	}
	if state.CacheReadInputTokens > 0 {
		usage.InputTokensDetails = &ResponsesInputTokensDetails{
			CachedTokens: state.CacheReadInputTokens,
		}
	}

	if state.UsageInvalid || !validInput || !validTotal {
		usage = nil
	}
	eventType := "response.completed"
	if status == "incomplete" {
		eventType = "response.incomplete"
	}
	return ResponsesStreamEvent{
		Type:           eventType,
		SequenceNumber: seq,
		Response: &ResponsesResponse{
			CreatedAt:         state.Created,
			ID:                state.ResponseID,
			Object:            "response",
			Model:             state.Model,
			Status:            status,
			Output:            append([]ResponsesOutput{}, state.Outputs...),
			Usage:             usage,
			IncompleteDetails: incompleteDetails,
		},
	}
}

func makeResponsesEvent(state *AnthropicEventToResponsesState, eventType string, template *ResponsesStreamEvent) ResponsesStreamEvent {
	seq := state.SequenceNumber
	state.SequenceNumber++

	evt := *template
	evt.Type = eventType
	evt.SequenceNumber = seq
	return evt
}

func generateResponsesID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "resp_" + hex.EncodeToString(b)
}

func generateItemID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "item_" + hex.EncodeToString(b)
}
