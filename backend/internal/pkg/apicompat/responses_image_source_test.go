package apicompat

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestResponsesImageSource032(t *testing.T) {
	for _, s := range []string{"http://", "ftp://example.org/a", "https://user@example.org/a", "file:///test", "relative.png"} {
		require.Nil(t, responsesImageSource(s))
	}
	raw, err := json.Marshal(responsesImageSource("https://example.org/i?a=1&b=2"))
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"url","url":"https://example.org/i?a=1&b=2"}`, string(raw))
	raw, err = json.Marshal(responsesImageSource("data:image/png;base64,YQ=="))
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"base64","media_type":"image/png","data":"YQ=="}`, string(raw))
}

func TestClaude56SignedReplay032(t *testing.T) {
	for _, id := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		resp := AnthropicToResponsesResponse(&AnthropicResponse{Model: id, Content: []AnthropicContentBlock{{Type: "thinking", Signature: "sig"}, {Type: "redacted_thinking", Data: "opaque"}, {Type: "text", Text: "hi"}}}, "first")
		raw, err := json.Marshal(resp.Output)
		require.NoError(t, err)
		req := &ResponsesRequest{Model: id, Input: raw, ThinkingScope: "first"}
		out, err := ResponsesToAnthropicRequest(req)
		require.NoError(t, err)
		require.Contains(t, string(out.Messages[0].Content), "sig")
		require.Contains(t, string(out.Messages[0].Content), "opaque")
		req.ThinkingScope = "different"
		_, err = ResponsesToAnthropicRequest(req)
		require.Error(t, err)
	}
}
