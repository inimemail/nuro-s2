package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResponsesToChatCompletionsPreservesOnlyScopedAnthropicThinking(t *testing.T) {
	scope := "account-model-scope"
	itemID := "rs_123"
	envelope := encodeAnthropicThinking(AnthropicContentBlock{Type: "thinking", Thinking: "private", Signature: "sig"}, scope, itemID)
	sealed, err := sealAnthropicThinkingForChat(envelope, scope, itemID)
	require.NoError(t, err)
	require.NotContains(t, sealed, "private")
	resp := &ResponsesResponse{
		Status: "completed",
		Output: []ResponsesOutput{{
			Type: "reasoning", ID: itemID,
			Summary:          []ResponsesSummary{{Type: "summary_text", Text: "safe summary"}},
			EncryptedContent: envelope,
		}},
	}

	out := ResponsesToChatCompletionsWithAnthropicThinking(resp, "claude-test", scope)
	require.Equal(t, "safe summary", out.Choices[0].Message.ReasoningContent)
	require.Len(t, out.Choices[0].Message.ReasoningDetails, 1)
	require.Equal(t, "anthropic_signed_thinking", out.Choices[0].Message.ReasoningDetails[0].Type)
	require.Equal(t, itemID, out.Choices[0].Message.ReasoningDetails[0].ID)
	replayed, err := openAnthropicThinkingFromChat(out.Choices[0].Message.ReasoningDetails[0].Data, scope, itemID)
	require.NoError(t, err)
	require.Equal(t, envelope, replayed)

	wrongScope := ResponsesToChatCompletionsWithAnthropicThinking(resp, "claude-test", "another-account")
	require.Empty(t, wrongScope.Choices[0].Message.ReasoningDetails)
	require.Equal(t, "safe summary", wrongScope.Choices[0].Message.ReasoningContent)

	defaultOutput := ResponsesToChatCompletions(resp, "claude-test")
	require.Empty(t, defaultOutput.Choices[0].Message.ReasoningDetails)
}

func TestChatReasoningDetailsReplayRequiresValidScopeAndItemID(t *testing.T) {
	scope := "account-model-scope"
	itemID := "rs_456"
	envelope := encodeAnthropicThinking(AnthropicContentBlock{Type: "thinking", Thinking: "private", Signature: "sig"}, scope, itemID)
	sealed, err := sealAnthropicThinkingForChat(envelope, scope, itemID)
	require.NoError(t, err)
	req := &ChatCompletionsRequest{
		Model:         "claude-test",
		ThinkingScope: scope,
		Messages: []ChatMessage{{
			Role: "assistant",
			ReasoningDetails: []ChatReasoningDetail{{
				Type: "anthropic_signed_thinking", ID: itemID, Data: sealed,
			}},
		}},
	}

	converted, err := ChatCompletionsToResponses(req)
	require.NoError(t, err)
	var items []ResponsesInputItem
	require.NoError(t, json.Unmarshal(converted.Input, &items))
	require.Len(t, items, 1)
	require.Equal(t, "reasoning", items[0].Type)
	require.Equal(t, itemID, items[0].ID)
	require.Equal(t, envelope, items[0].EncryptedContent)
	require.Equal(t, scope, converted.ThinkingScope)

	req.ThinkingScope = "wrong-scope"
	converted, err = ChatCompletionsToResponses(req)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(converted.Input, &items))
	require.Empty(t, items, "invalid opaque details must be discarded")

	req.ThinkingScope = scope
	req.Messages[0].ReasoningDetails[0].ID = "wrong-item"
	converted, err = ChatCompletionsToResponses(req)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(converted.Input, &items))
	require.Empty(t, items, "item ID is part of the signed binding")
}

func TestChatReasoningDetailsIgnoreUnknownProviderShapes(t *testing.T) {
	var req ChatCompletionsRequest
	require.NoError(t, json.Unmarshal([]byte(`{
		"model":"claude-opus-5-5",
		"messages":[{"role":"assistant","reasoning_details":[
			{"type":"other-provider","data":{"opaque":true}},
			{"type":"anthropic_signed_thinking","id":42,"data":false},
			"unknown-entry"
		]}]
	}`), &req))
	req.ThinkingScope = "account-model-scope"

	converted, err := ChatCompletionsToResponses(&req)
	require.NoError(t, err)
	var items []ResponsesInputItem
	require.NoError(t, json.Unmarshal(converted.Input, &items))
	require.Empty(t, items)
}

func TestResponsesEventToChatEmitsVerifiedThinkingDetailAtItemDone(t *testing.T) {
	scope := "stream-scope"
	itemID := "rs_stream"
	envelope := encodeAnthropicThinking(AnthropicContentBlock{Type: "thinking", Thinking: "private", Signature: "sig"}, scope, itemID)
	state := NewResponsesEventToChatState()
	state.AnthropicThinkingScope = scope

	chunks := ResponsesEventToChatChunks(&ResponsesStreamEvent{
		Type: "response.output_item.done",
		Item: &ResponsesOutput{Type: "reasoning", ID: itemID, EncryptedContent: envelope},
	}, state)
	require.Len(t, chunks, 1)
	require.Len(t, chunks[0].Choices[0].Delta.ReasoningDetails, 1)
	detail := chunks[0].Choices[0].Delta.ReasoningDetails[0]
	require.Equal(t, "anthropic_signed_thinking", detail.Type)
	require.Equal(t, itemID, detail.ID)
	replayed, err := openAnthropicThinkingFromChat(detail.Data, scope, itemID)
	require.NoError(t, err)
	require.Equal(t, envelope, replayed)

	state.AnthropicThinkingScope = "wrong-scope"
	chunks = ResponsesEventToChatChunks(&ResponsesStreamEvent{
		Type: "response.output_item.done",
		Item: &ResponsesOutput{Type: "reasoning", ID: itemID, EncryptedContent: envelope},
	}, state)
	require.Empty(t, chunks)
}

func TestAnthropicSignedThinkingChatRoundTrip(t *testing.T) {
	scope := "realistic-account-model-scope"
	upstream := &AnthropicResponse{
		Model: "claude-opus-5-5",
		Content: []AnthropicContentBlock{{
			Type: "thinking", Thinking: "private signed thought", Signature: "provider-signature",
		}},
	}
	responses := AnthropicToResponsesResponse(upstream, scope)
	chat := ResponsesToChatCompletionsWithAnthropicThinking(responses, upstream.Model, scope)
	require.Len(t, chat.Choices[0].Message.ReasoningDetails, 1)
	require.NotContains(t, chat.Choices[0].Message.ReasoningDetails[0].Data, "private signed thought")

	request := &ChatCompletionsRequest{
		Model:         upstream.Model,
		ThinkingScope: scope,
		Messages:      []ChatMessage{chat.Choices[0].Message},
	}
	responsesRequest, err := ChatCompletionsToResponses(request)
	require.NoError(t, err)
	anthropicRequest, err := ResponsesToAnthropicRequest(responsesRequest)
	require.NoError(t, err)
	require.Len(t, anthropicRequest.Messages, 1)
	var blocks []AnthropicContentBlock
	require.NoError(t, json.Unmarshal(anthropicRequest.Messages[0].Content, &blocks))
	require.Equal(t, upstream.Content, blocks)
}
