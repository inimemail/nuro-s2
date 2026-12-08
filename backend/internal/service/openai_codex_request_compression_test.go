package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func TestCodexCompressionPreservesReplayBytesAndAttemptTracking(t *testing.T) {
	body := []byte(`{"input":"` + strings.Repeat("a coding turn with context\n", 1200) + `"}`)
	attempt := newOpenAIUpstreamAttempt()
	req, err := http.NewRequestWithContext(withOpenAIUpstreamAttempt(t.Context(), attempt), http.MethodPost, chatgptCodexURL, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Content-Length", "123")
	req.Header.Set("session_id", "existing-session")
	trackOpenAIRequestBody(req, req.Context())
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{"codex_request_compression": true}}

	compressCodexHTTPRequest(req, account)
	require.Equal(t, "zstd", req.Header.Get("Content-Encoding"))
	require.Empty(t, req.Header.Get("Content-Length"))
	require.Equal(t, "existing-session", req.Header.Get("session_id"))
	require.False(t, attempt.bodyWriteStarted.Load())
	wire, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Len(t, wire, int(req.ContentLength))
	require.NoError(t, req.Body.Close())
	require.True(t, attempt.bodyWriteStarted.Load())
	require.True(t, attempt.bodyWriteCompleted.Load())
	replay, err := req.GetBody()
	require.NoError(t, err)
	replayed, err := io.ReadAll(replay)
	require.NoError(t, err)
	require.NoError(t, replay.Close())
	require.Equal(t, wire, replayed)
	decoder, err := zstd.NewReader(nil)
	require.NoError(t, err)
	defer decoder.Close()
	decoded, err := decoder.DecodeAll(wire, nil)
	require.NoError(t, err)
	require.Equal(t, body, decoded)
}

func TestCodexCompressionLeavesIneligibleRequestsUnchanged(t *testing.T) {
	body := []byte(`{"input":"` + strings.Repeat("a coding turn with context", 1200) + `"}`)
	for _, tc := range []struct {
		name string
		edit func(*http.Request, *Account)
	}{
		{"default off", func(_ *http.Request, account *Account) { account.Extra = nil }},
		{"API key", func(_ *http.Request, account *Account) { account.Type = AccountTypeAPIKey }},
		{"compact", func(req *http.Request, _ *Account) { req.URL.Path += "/compact" }},
		{"other host", func(req *http.Request, _ *Account) { req.URL.Host = "example.test" }},
		{"already encoded", func(req *http.Request, _ *Account) { req.Header.Set("Content-Encoding", "gzip") }},
		{"integrity header", func(req *http.Request, _ *Account) { req.Header.Set("Content-Digest", "fixture") }},
		{"cancelled", func(req *http.Request, _ *Account) {
			ctx, cancel := context.WithCancel(req.Context())
			cancel()
			*req = *req.WithContext(ctx)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, chatgptCodexURL, bytes.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			account := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{"codex_request_compression": true}}
			tc.edit(req, account)
			before := req.Header.Clone()
			compressCodexHTTPRequest(req, account)
			require.Equal(t, before, req.Header)
			require.Equal(t, int64(len(body)), req.ContentLength)
			unchanged, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, body, unchanged)
			require.NoError(t, req.Body.Close())
		})
	}
}

func TestCodexCompressionUsesFinalGoResponsesBody(t *testing.T) {
	setGinTestMode()
	input := []byte(`{"model":"gpt-5.5","stream":true,"instructions":"fixture","input":"` + strings.Repeat("a coding turn with context", 1200) + `"}`)
	var uncompressed []byte
	for _, enabled := range []bool{false, true} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(input))
		c.Request.Header.Set("Content-Type", "application/json")
		upstream := &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(successfulOpenAIResponsesSSE())),
		}}
		svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
		account := &Account{
			ID: 12, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
			Credentials: map[string]any{"access_token": "fixture"},
			Extra:       map[string]any{"codex_request_compression": enabled},
		}
		_, err := svc.Forward(t.Context(), c, account, input)
		require.NoError(t, err)
		require.NotNil(t, upstream.lastReq)
		if !enabled {
			require.Empty(t, upstream.lastReq.Header.Get("Content-Encoding"))
			uncompressed = upstream.lastBody
			continue
		}
		require.Equal(t, "zstd", upstream.lastReq.Header.Get("Content-Encoding"))
		decoder, err := zstd.NewReader(nil)
		require.NoError(t, err)
		defer decoder.Close()
		decoded, err := decoder.DecodeAll(upstream.lastBody, nil)
		require.NoError(t, err)
		require.Equal(t, uncompressed, decoded)
	}
}

func TestOpenCodeGoGzipRequiresConfiguredOfficialEndpoint(t *testing.T) {
	raw := []byte(`{"messages":[{"role":"user","content":"` + strings.Repeat("Go compression fixture ", 1200) + `"}]}`)
	for _, tc := range []struct {
		name    string
		url     string
		enabled bool
		want    bool
	}{
		{"default off", "https://opencode.ai/zen/go/anthropic/v1/messages", false, false},
		{"official messages", "https://opencode.ai/zen/go/anthropic/v1/messages", true, true},
		{"custom endpoint", "https://example.test/zen/go/anthropic/v1/messages", true, false},
		{"model listing", "https://opencode.ai/zen/go/v1/models", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusTooManyRequests}}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			if tc.enabled {
				svc.cfg.Gateway.UpstreamGzipRequestHosts = []string{"opencode.ai"}
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, tc.url, bytes.NewReader(raw))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			resp, err := svc.doOpenAIUpstream(req, "", &Account{Platform: PlatformOpenCodeGo, Type: AccountTypeAPIKey})
			require.NoError(t, err)
			require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
			require.Len(t, upstream.requests, 1)
			if !tc.want {
				require.Empty(t, req.Header.Get("Content-Encoding"))
				require.Equal(t, raw, upstream.lastBody)
				return
			}
			require.Equal(t, "gzip", req.Header.Get("Content-Encoding"))
			require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
			reader, err := gzip.NewReader(bytes.NewReader(upstream.lastBody))
			require.NoError(t, err)
			decoded, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.NoError(t, reader.Close())
			require.Equal(t, raw, decoded)
		})
	}
}
