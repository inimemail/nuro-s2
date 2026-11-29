package service

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestV0226KeepaliveTotalsAcrossAttempts(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	MarkOpenAICompactClientStream(c)
	for range 2 {
		stop := StartOpenAICompactSSEKeepalive(c, time.Hour)
		value, _ := c.Get(openAICompactSSEKeepaliveKey)
		require.True(t, value.(*openAICompactSSEKeepalive).beat())
		require.Equal(t, -1, OpenAICompactKeepaliveAdjustedWrittenSize(c))
		stop()
	}
	_, err := c.Writer.Write([]byte("actual data"))
	require.NoError(t, err)
	require.Equal(t, len("actual data"), OpenAICompactKeepaliveAdjustedWrittenSize(c))
	require.True(t, StopOpenAICompactSSEKeepaliveCommitted(c))
}

func TestV0226ModerationQueueInitializesOnFirstTask(t *testing.T) {
	svc := NewContentModerationService(nil, nil, nil, nil, nil, nil, nil)
	require.Nil(t, svc.currentAsyncQueue())
	task := contentModerationTask{inputHash: "fixture"}
	require.True(t, svc.enqueueTask(task, 1))
	require.False(t, svc.enqueueTask(task, 1))
	actual, ok := svc.dequeueAsyncTask(context.Background(), time.Second)
	require.True(t, ok)
	require.Equal(t, task.inputHash, actual.inputHash)
}

func TestV0226QuotaExhaustedSkipsSameAccount(t *testing.T) {
	body := []byte(`{"error":{"status":"RESOURCE_EXHAUSTED","message":"Resource has been exhausted","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"QUOTA_EXHAUSTED","metadata":{"model":"gemini-fixture"}},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"2s"}]}}`)
	require.False(t, isURLLevelRateLimit(body))
	retry, cooldown, delay, model, capacity := shouldTriggerAntigravitySmartRetry(&Account{Platform: PlatformAntigravity}, body)
	require.False(t, retry)
	require.True(t, cooldown)
	require.Equal(t, 2*time.Second, delay)
	require.Equal(t, "gemini-fixture", model)
	require.False(t, capacity)
}

func TestV0226GeminiUsageRetainsOmittedCounters(t *testing.T) {
	var snapshot geminiUsageSnapshot
	initial := snapshot.observe([]byte(`{"usageMetadata":{"promptTokenCount":25,"cachedContentTokenCount":5,"candidatesTokenCount":3,"thoughtsTokenCount":2}}`))
	require.Equal(t, &ClaudeUsage{InputTokens: 20, CacheReadInputTokens: 5, OutputTokens: 5}, initial)
	require.Nil(t, snapshot.observe([]byte(`{"usageMetadata":{}}`)))
	require.Nil(t, snapshot.observe([]byte(`{"usageMetadata":{"cachedContentTokenCount":-1}}`)))
	updated := snapshot.observe([]byte(`{"usageMetadata":{"cachedContentTokenCount":0,"candidatesTokenCount":7}}`))
	require.Equal(t, &ClaudeUsage{InputTokens: 25, OutputTokens: 9}, updated)
}

func TestV0226AntigravityClaudeStreamRetainsGeminiUsage(t *testing.T) {
	stream := antigravity.NewStreamingProcessor("claude-fixture")
	stream.ProcessLine(`data: {"response":{"usageMetadata":{"promptTokenCount":25,"cachedContentTokenCount":5,"candidatesTokenCount":3,"thoughtsTokenCount":2}}}`)
	stream.ProcessLine(`data: {"response":{"usageMetadata":{"candidatesTokenCount":7},"candidates":[{"finishReason":"STOP"}]}}`)
	require.Empty(t, stream.ProcessLine(`data: {"response":{"usageMetadata":{}}}`))
	_, usage := stream.Finish()
	require.Equal(t, &antigravity.ClaudeUsage{InputTokens: 20, CacheReadInputTokens: 5, OutputTokens: 9}, usage)
}

func TestV0226ToolAliasAcrossChunks(t *testing.T) {
	restorer := newToolNameStreamRestorer(&ToolNameRewrite{ReverseOrdered: [][2]string{{"fake_lookup", "real_lookup"}}})
	var output string
	emit := func(event *apicompat.AnthropicStreamEvent) bool {
		if event.Delta != nil {
			output += event.Delta.PartialJSON
		}
		return false
	}
	index := 7
	delta := func(text string) {
		restorer.forward(&apicompat.AnthropicStreamEvent{
			Type: "content_block_delta", Index: &index,
			Delta: &apicompat.AnthropicDelta{Type: "input_json_delta", PartialJSON: text},
		}, emit)
	}
	delta(`{"tool":"fake_`)
	require.Equal(t, `{"tool":"`, output)
	delta(`lookup","tail":"fake_"`)
	delta(",\"end\":\"fake_")
	restorer.forward(&apicompat.AnthropicStreamEvent{Type: "content_block_stop", Index: &index}, emit)
	require.Equal(t, `{"tool":"fake_lookup","tail":"fake_","end":"fake_`, output)
	require.Empty(t, restorer.pending)

	delta("fake_")
	restorer.forward(&apicompat.AnthropicStreamEvent{Type: "message_stop"}, emit)
	require.Contains(t, output, "fake_fake_")
	require.Empty(t, restorer.pending)
}
