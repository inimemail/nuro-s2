package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const upgradeMessagesPrefix = "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_a\",\"model\":\"gpt-5.4\",\"status\":\"in_progress\"}}\n\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"content_index\":0,\"delta\":\"partial\"}\n\n"

func upgradeMessagesStream(t *testing.T, body io.ReadCloser, timeout int) (*OpenAIForwardResult, string, error) {
	t.Helper()
	defer body.Close()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequestWithContext(t.Context(), "POST", "/v1/messages", nil)
	s := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: timeout}}}
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}
	result, err := s.handleAnthropicStreamingResponse(t.Context(), resp, c, &Account{Platform: PlatformOpenAI}, "gpt-5.4", "gpt-5.4", "gpt-5.4", time.Now())
	return result, rec.Body.String(), err
}

func TestUpgradeMessagesTimeoutAfterOutput(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	go func() { _, _ = io.WriteString(w, upgradeMessagesPrefix) }()
	_, body, err := upgradeMessagesStream(t, r, 1)
	require.ErrorContains(t, err, "interval timeout")
	require.Contains(t, body, "partial")
	require.Equal(t, 1, strings.Count(body, "event: error"))
	require.NotContains(t, body, "event: message_stop")
}

func TestUpgradeMessagesTerminalUsagePrecedence(t *testing.T) {
	last := `data: {"type":"response.completed","usage":{"input_tokens":99},"response":{"id":"resp_a","status":"completed","usage":{"input_tokens":7,"output_tokens":2}}}` + "\n\n"
	result, body, err := upgradeMessagesStream(t, io.NopCloser(strings.NewReader(upgradeMessagesPrefix+last)), 0)
	require.NoError(t, err)
	require.Contains(t, body, "event: message_stop")
	require.Equal(t, 7, result.Usage.InputTokens)
	require.Equal(t, 2, result.Usage.OutputTokens)
}
