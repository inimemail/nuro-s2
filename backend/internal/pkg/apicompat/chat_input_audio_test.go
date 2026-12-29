package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChatInputAudioIsConvertedOnlyForGemini(t *testing.T) {
	var req ChatCompletionsRequest
	err := json.Unmarshal([]byte(`{"model":"gemini-3.1-pro","messages":[{"role":"user","content":[{"type":"text","text":"transcribe"},{"type":"input_audio","input_audio":{"data":"YXVkaW8=","format":"wav"}}]}]}`), &req)
	require.NoError(t, err)
	_, err = ChatCompletionsToResponses(&req)
	require.Error(t, err)
	var audioErr *InputAudioValidationError
	require.ErrorAs(t, err, &audioErr)

	converted, err := ChatCompletionsToResponsesForGemini(&req)
	require.NoError(t, err)
	var items []ResponsesInputItem
	require.NoError(t, json.Unmarshal(converted.Input, &items))
	require.Len(t, items, 1)
	var parts []ResponsesContentPart
	require.NoError(t, json.Unmarshal(items[0].Content, &parts))
	require.Len(t, parts, 2)
	require.Equal(t, "input_text", parts[0].Type)
	require.Equal(t, "input_file", parts[1].Type)
	require.Equal(t, "data:audio/wav;base64,YXVkaW8=", parts[1].FileData)
}

func TestChatInputAudioRejectsAmbiguousAndInvalidInputs(t *testing.T) {
	tests := []string{
		`{"model":"gemini-3.1-pro","messages":[{"role":"user","role":"assistant","content":[{"type":"input_audio","input_audio":{"data":"YXVkaW8=","format":"wav"}}]}]}`,
		`{"model":"gemini-3.1-pro","messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"%%%","format":"wav"}}]}]}`,
		`{"model":"gemini-3.1-pro","messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"YXVkaW8=","format":"exe"}}]}]}`,
		`{"model":"gemini-3.1-pro","messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"YXVkaW8=","format":"wav","url":"https://example.test/a.wav"}}]}]}`,
		`{"model":"gemini-3.1-pro","messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"YXVkaW8=","format":"wav"},"audio_url":"https://example.test/a.wav"}]}]}`,
		`{"model":"gemini-3.1-pro","messages":[{"role":"assistant","content":[{"type":"input_audio","input_audio":{"data":"YXVkaW8=","format":"wav"}}]}]}`,
		`{"model":"gemini-3.1-pro","messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"YXVkaW8=","format":"wav"}},{"type":"future_audio_part","payload":"ignored"}]}]}`,
	}
	for _, input := range tests {
		var req ChatCompletionsRequest
		require.NoError(t, json.Unmarshal([]byte(input), &req))
		_, err := ChatCompletionsToResponsesForGemini(&req)
		require.Error(t, err, input)
		var audioErr *InputAudioValidationError
		require.ErrorAs(t, err, &audioErr, input)
	}
}

func TestGeminiResponsesToAnthropicPreservesInlineAudio(t *testing.T) {
	req := &ResponsesRequest{
		Model: "gemini-3.1-pro",
		Input: json.RawMessage(`[{"role":"user","content":[{"type":"input_file","file_data":"data:audio/wav;base64,YXVkaW8="}]}]`),
	}
	got, err := GeminiResponsesToAnthropicRequest(req)
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	var blocks []AnthropicContentBlock
	require.NoError(t, json.Unmarshal(got.Messages[0].Content, &blocks))
	require.Len(t, blocks, 1)
	require.Equal(t, "audio", blocks[0].Type)
	require.Equal(t, "audio/wav", blocks[0].Source.MediaType)
	require.Equal(t, "YXVkaW8=", blocks[0].Source.Data)

	ordinary, err := ResponsesToAnthropicRequest(req)
	require.Error(t, err)
	require.Nil(t, ordinary)
}
