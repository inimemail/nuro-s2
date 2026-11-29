package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestV0226ResponsesObjectArguments(t *testing.T) {
	var item ResponsesInputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"function_call","arguments":{"value":[1,2]}}`), &item))
	require.JSONEq(t, `{"value":[1,2]}`, item.Arguments)
	require.Error(t, json.Unmarshal([]byte(`{"type":"function_call","arguments":[1,2]}`), &item))
}

func TestV0226IndexlessParallelToolCalls(t *testing.T) {
	state := NewChatCompletionsToResponsesStreamState("fixture")
	for _, data := range []string{
		`{"choices":[{"delta":{"tool_calls":[{"id":"call_a","function":{"name":"tool","arguments":"{\"a\":"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"id":"call_b","function":{"name":"tool","arguments":"{\"b\":"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_b","function":{"arguments":"2}"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":" "}},{"id":"call_a","function":{"arguments":"1}"}}]},"finish_reason":"tool_calls"}]}`,
	} {
		var chunk ChatCompletionsChunk
		require.NoError(t, json.Unmarshal([]byte(data), &chunk))
		ChatCompletionsChunkToResponsesEvents(&chunk, state)
	}
	require.NoError(t, state.ValidateToolCallArguments())
	final := FinalizeChatCompletionsResponsesStream(state)
	output := final[len(final)-1].Response.Output
	require.Len(t, output, 2)
	require.Equal(t, "call_a", output[0].CallID)
	require.JSONEq(t, `{"a":1}`, output[0].Arguments)
	require.Equal(t, "call_b", output[1].CallID)
	require.JSONEq(t, `{"b":2}`, output[1].Arguments)
	require.Empty(t, FinalizeChatCompletionsResponsesStream(state))
}

func TestV0226IndexedArgumentDeltaContinuesSingleIndexlessToolCall(t *testing.T) {
	state := NewChatCompletionsToResponsesStreamState("fixture")
	for _, data := range []string{
		`{"choices":[{"delta":{"tool_calls":[{"id":"call_a","function":{"name":"tool","arguments":"{\"a\":"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]},"finish_reason":"tool_calls"}]}`,
	} {
		var chunk ChatCompletionsChunk
		require.NoError(t, json.Unmarshal([]byte(data), &chunk))
		ChatCompletionsChunkToResponsesEvents(&chunk, state)
	}

	require.NoError(t, state.ValidateToolCallArguments())
	final := FinalizeChatCompletionsResponsesStream(state)
	output := final[len(final)-1].Response.Output
	require.Len(t, output, 1)
	require.Equal(t, "call_a", output[0].CallID)
	require.JSONEq(t, `{"a":1}`, output[0].Arguments)
}

func TestV0226RejectsAmbiguousParallelToolDelta(t *testing.T) {
	state := NewChatCompletionsToResponsesStreamState("fixture")
	var chunk ChatCompletionsChunk
	require.NoError(t, json.Unmarshal([]byte(`{"choices":[{"delta":{"tool_calls":[{"id":"call_a","function":{"name":"a","arguments":"{}"}},{"id":"call_b","function":{"name":"b","arguments":"{}"}}]}}]}`), &chunk))
	ChatCompletionsChunkToResponsesEvents(&chunk, state)

	chunk = ChatCompletionsChunk{}
	require.NoError(t, json.Unmarshal([]byte(`{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":" "}}]}}]}`), &chunk))
	require.Empty(t, ChatCompletionsChunkToResponsesEvents(&chunk, state))
	require.ErrorContains(t, state.ValidateToolCallArguments(), "cannot be assigned")
}
