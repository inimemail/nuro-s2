package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type geminiHistoryFixture struct {
	GatewayCache
	data map[string][]byte
	ttl  time.Duration
}

func (s *geminiHistoryFixture) SaveGeminiResponsesHistory(_ context.Context, groupID, keyID int64, id string, data []byte, ttl time.Duration) error {
	s.data[fmt.Sprintf("%d/%d/%s", groupID, keyID, id)] = data
	s.ttl = ttl
	return nil
}

func (s *geminiHistoryFixture) LoadGeminiResponsesHistory(_ context.Context, groupID, keyID int64, id string) ([]byte, error) {
	return s.data[fmt.Sprintf("%d/%d/%s", groupID, keyID, id)], nil
}

func TestGeminiResponsesContinuationStoresCompletedOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	terminal := `{"candidates":[{"content":{"role":"model","parts":[{"text":"First answer"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":2}}`
	upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{
		{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("data: " + terminal + "\n\n"))},
		{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(terminal))},
	}}
	store := &geminiHistoryFixture{data: make(map[string][]byte)}
	svc := &GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}, cache: store}
	groupID := int64(21)
	key := &APIKey{ID: 11, GroupID: &groupID}
	account := geminiCompatThinkingTestAccount()
	first := []byte(`{"model":"gemini-3.8-flash","stream":true,"input":"First question"}`)
	c, recorder := newAntigravityCompatContext(http.MethodPost, "/v1/responses", first)
	c.Set("api_key", key)
	result, err := svc.ForwardAsResponses(c.Request.Context(), c, account, first)
	require.NoError(t, err)
	require.Equal(t, 2, result.Usage.OutputTokens)
	var responseID string
	for _, line := range strings.Split(recorder.Body.String(), "\n") {
		if raw, ok := strings.CutPrefix(line, "data: "); ok && gjson.Get(raw, "type").String() == "response.completed" {
			responseID = gjson.Get(raw, "response.id").String()
			require.Equal(t, "First answer", gjson.Get(raw, "response.output.0.content.0.text").String())
		}
	}
	require.NotEmpty(t, responseID)
	require.Equal(t, geminiResponsesHistoryTTL, store.ttl)
	_, _, err = svc.LoadResponsesHistory(context.Background(), &APIKey{ID: 12, GroupID: &groupID}, responseID)
	require.Error(t, err)
	ctx, accountID, err := svc.LoadResponsesHistory(context.Background(), key, responseID)
	require.NoError(t, err)
	require.Equal(t, account.ID, accountID)

	mismatched := []byte(`{"model":"gemini-3.8-flash","previous_response_id":"resp_other","input":"Second question"}`)
	c, recorder = newAntigravityCompatContext(http.MethodPost, "/v1/responses", mismatched)
	c.Header("Content-Type", "text/event-stream")
	_, err = c.Writer.WriteString(": keepalive\n\n")
	require.NoError(t, err)
	rejected, err := svc.ForwardAsResponses(ctx, c, account, mismatched)
	require.Error(t, err)
	require.True(t, rejected.NeutralOutcome)
	WriteGeminiPreviousResponseNotFound(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, 1, strings.Count(recorder.Body.String(), "event: response.failed\n"))
	require.Contains(t, recorder.Body.String(), `"code":"previous_response_not_found"`)
	require.Len(t, upstream.requestBodies, 1)

	second := []byte(fmt.Sprintf(`{"model":"gemini-3.8-flash","store":false,"previous_response_id":%q,"input":"Second question"}`, responseID))
	c, recorder = newAntigravityCompatContext(http.MethodPost, "/v1/responses", second)
	c.Set("api_key", key)
	other := *account
	other.ID++
	_, err = svc.ForwardAsResponses(ctx, c, &other, second)
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Equal(t, "previous_response_id", gjson.Get(recorder.Body.String(), "error.param").String())
	require.Len(t, upstream.requestBodies, 1)

	c, recorder = newAntigravityCompatContext(http.MethodPost, "/v1/responses", second)
	c.Set("api_key", key)
	_, err = svc.ForwardAsResponses(ctx, c, account, second)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Len(t, upstream.requestBodies, 2)
	require.Equal(t, "First question", gjson.GetBytes(upstream.requestBodies[1], "contents.0.parts.0.text").String())
	require.Equal(t, "First answer", gjson.GetBytes(upstream.requestBodies[1], "contents.1.parts.0.text").String())
	require.Equal(t, "Second question", gjson.GetBytes(upstream.requestBodies[1], "contents.2.parts.0.text").String())
	require.Len(t, store.data, 1, "store:false must not cache the second turn")
}

func TestGeminiResponsesContinuationReplaysSignatureFromLaterToolFrame(t *testing.T) {
	toolFirst := `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"upstream-tool","name":"lookup","args":{"city":"Berlin"}}}]}}]}`
	toolLast := `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"upstream-tool","name":"lookup","args":{"city":"Berlin"}},"thoughtSignature":"fixture-signature"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":2}}`
	answer := `{"candidates":[{"content":{"role":"model","parts":[{"text":"Done"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":8,"candidatesTokenCount":2}}`
	upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{
		{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("data: " + toolFirst + "\n\ndata: " + toolLast + "\n\n"))},
		{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(answer))},
	}}
	store := &geminiHistoryFixture{data: make(map[string][]byte)}
	svc := &GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}, cache: store}
	groupID := int64(21)
	key := &APIKey{ID: 11, GroupID: &groupID}
	account := geminiCompatThinkingTestAccount()
	first := []byte(`{"model":"gemini-3.8-flash","stream":true,"input":"Look up Berlin","tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}]}`)
	c, recorder := newAntigravityCompatContext(http.MethodPost, "/v1/responses", first)
	c.Set("api_key", key)
	_, err := svc.ForwardAsResponses(c.Request.Context(), c, account, first)
	require.NoError(t, err)
	var responseID, callID string
	for _, line := range strings.Split(recorder.Body.String(), "\n") {
		if raw, ok := strings.CutPrefix(line, "data: "); ok && gjson.Get(raw, "type").String() == "response.completed" {
			responseID = gjson.Get(raw, "response.id").String()
			callID = gjson.Get(raw, `response.output.#(type=="function_call").call_id`).String()
		}
	}
	require.NotEmpty(t, responseID)
	require.NotEmpty(t, callID)

	second := []byte(fmt.Sprintf(`{"model":"gemini-3.8-flash","previous_response_id":%q,"input":[{"type":"function_call_output","call_id":%q,"output":"Found"}]}`, responseID, callID))
	c, recorder = newAntigravityCompatContext(http.MethodPost, "/v1/responses", second)
	c.Set("api_key", key)
	ctx, _, err := svc.LoadResponsesHistory(c.Request.Context(), key, responseID)
	require.NoError(t, err)
	_, err = svc.ForwardAsResponses(ctx, c, account, second)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Len(t, upstream.requestBodies, 2)
	require.Equal(t, "fixture-signature", gjson.GetBytes(upstream.requestBodies[1], "contents.1.parts.0.thoughtSignature").String())
}
