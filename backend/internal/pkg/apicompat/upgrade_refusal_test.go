package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUpgradeRefusalRoundTrip(t *testing.T) {
	var resp ChatCompletionsResponse
	require.NoError(t, json.Unmarshal([]byte(`{"choices":[{"message":{"role":"assistant","refusal":"declined"},"finish_reason":"stop"}]}`), &resp))
	result := ChatCompletionsResponseToResponses(&resp, "gpt-6.2-sol", nil, false, nil)
	require.Equal(t, "refusal", result.Output[0].Content[0].Type)
	require.Equal(t, "declined", result.Output[0].Content[0].Refusal)
	state := NewChatCompletionsToResponsesStreamState("gpt-6.2-sol")
	var events []ResponsesStreamEvent
	for _, part := range []string{"de", "clined"} {
		var chunk ChatCompletionsChunk
		require.NoError(t, json.Unmarshal([]byte(`{"choices":[{"index":0,"delta":{"refusal":"`+part+`"}}]}`), &chunk))
		events = append(events, ChatCompletionsChunkToResponsesEvents(&chunk, state)...)
	}
	events = append(events, FinalizeChatCompletionsResponsesStream(state)...)
	var kinds []string
	for _, event := range events {
		if event.Type == "response.output_item.done" {
			wire, err := json.Marshal(event)
			require.NoError(t, err)
			require.Contains(t, string(wire), `"refusal":"declined"`)
			require.NotContains(t, string(wire), `"text":""`)
		}
		if event.Type == "response.refusal.done" {
			require.Equal(t, "declined", event.Refusal)
		}
		if event.Type == "response.refusal.delta" || event.Type == "response.refusal.done" || event.Type == "response.completed" {
			kinds = append(kinds, event.Type)
		}
	}
	require.Equal(t, []string{"response.refusal.delta", "response.refusal.delta", "response.refusal.done", "response.completed"}, kinds)
}

func TestUpgradeToolBeforeRefusalKeepsOutputIndexes(t *testing.T) {
	state := NewChatCompletionsToResponsesStreamState("model")
	var events []ResponsesStreamEvent
	for _, delta := range []string{
		`{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"lookup","arguments":"{}"}}]}`,
		`{"refusal":"declined"}`,
		`{"content":"partial"}`,
	} {
		var chunk ChatCompletionsChunk
		require.NoError(t, json.Unmarshal([]byte(`{"choices":[{"index":0,"delta":`+delta+`}]}`), &chunk))
		events = append(events, ChatCompletionsChunkToResponsesEvents(&chunk, state)...)
	}
	events = append(events, FinalizeChatCompletionsResponsesStream(state)...)
	terminal := events[len(events)-1].Response
	require.NotNil(t, terminal)
	require.Len(t, terminal.Output, 3)
	for _, event := range events {
		if event.Type == "response.output_item.done" || event.Type == "response.output_item.added" {
			require.Equal(t, event.Item.ID, terminal.Output[event.OutputIndex].ID, "index %d", event.OutputIndex)
		}
	}
}
