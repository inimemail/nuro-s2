package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRefusalIncrementalAndTerminal(t *testing.T) {
	state := NewResponsesEventToChatState()
	got := ""
	terminals := 0
	for _, raw := range []string{
		`{"type":"response.refusal.delta","item_id":"i","delta":"抱"}`,
		`{"type":"response.refusal.done","item_id":"i","refusal":"抱歉"}`,
		`{"type":"response.refusal.delta","item_id":"i","delta":"歉"}`,
		`{"type":"response.content_part.done","item_id":"i","part":{"type":"refusal","refusal":"抱歉。"}}`,
		`{"type":"response.output_item.done","item":{"id":"i","type":"message","content":[{"type":"refusal","refusal":"抱歉。"}]}}`,
		`{"type":"response.refusal.done","item_id":"different","refusal":"抱歉。wrong"}`,
		`{"type":"response.completed","response":{"status":"completed","output":[{"id":"i","type":"message","content":[{"type":"refusal","refusal":"抱歉。!"},{"type":"refusal","refusal":"另"}]}]}}`,
		`{"type":"response.done"}`,
	} {
		var e ResponsesStreamEvent
		require.NoError(t, json.Unmarshal([]byte(raw), &e))
		for _, c := range ResponsesEventToChatChunks(&e, state) {
			for _, choice := range c.Choices {
				if choice.Delta.Refusal != nil {
					got += *choice.Delta.Refusal
				}
				if choice.FinishReason != nil {
					terminals++
				}
			}
		}
	}
	require.Equal(t, "抱歉。!另", got)
	require.Equal(t, 1, terminals)
}

func TestRefusalLateDeltaAfterShorterDone(t *testing.T) {
	state := NewResponsesEventToChatState()
	send := func(evt ResponsesStreamEvent) []ChatCompletionsChunk {
		evt.ItemID = "msg"
		return ResponsesEventToChatChunks(&evt, state)
	}
	require.Len(t, send(ResponsesStreamEvent{Type: "response.refusal.delta", Delta: "抱歉"}), 1)
	require.Empty(t, send(ResponsesStreamEvent{Type: "response.refusal.done", Refusal: "抱"}))
	require.Empty(t, send(ResponsesStreamEvent{Type: "response.refusal.delta", Delta: "歉"}))
	final := send(ResponsesStreamEvent{Type: "response.completed", Response: &ResponsesResponse{Status: "completed",
		Output: []ResponsesOutput{{ID: "msg", Type: "message", Content: []ResponsesContentPart{{Type: "refusal", Refusal: "抱歉。"}}}},
	}})
	require.Len(t, final, 2)
	require.Equal(t, "。", *final[0].Choices[0].Delta.Refusal)
	require.Equal(t, "content_filter", *final[1].Choices[0].FinishReason)
	require.Empty(t, FinalizeResponsesChatStream(state))
}

func TestRefusalSnapshotWithCompactedOutput(t *testing.T) {
	state := NewResponsesEventToChatState()
	delta := &ResponsesStreamEvent{Type: "response.refusal.delta", ItemID: "msg_1", OutputIndex: 2, Delta: "抱"}
	chunks := ResponsesEventToChatChunks(delta, state)
	require.Len(t, chunks, 1)
	require.Equal(t, "抱", *chunks[0].Choices[0].Delta.Refusal)
	// The terminal snapshot omits earlier reasoning and tool items.
	var final ResponsesStreamEvent
	require.NoError(t, json.Unmarshal([]byte(`{"type":"response.completed","response":{"status":"completed","output":[{"id":"msg_1","type":"message","content":[{"type":"refusal","refusal":"抱歉"}]}]}}`), &final))
	chunks = ResponsesEventToChatChunks(&final, state)
	require.Len(t, chunks, 2)
	require.Equal(t, "歉", *chunks[0].Choices[0].Delta.Refusal)
	require.Equal(t, "content_filter", *chunks[1].Choices[0].FinishReason)
}
