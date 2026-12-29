package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/websearch"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestUpgrade031RoutingSnapshot(t *testing.T) {
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{"public": "target"}}}
	a.readModelMapping(true)
	a.readHeaderOverrides(true)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 100 {
				view := a.GetModelMapping()
				view["public"] = "mutated"
				if a.GetMappedModel("public") != "target" {
					t.Error("shared snapshot changed")
					return
				}
				a.ApplyHeaderOverrides(make(http.Header))
			}
		})
	}
	wg.Wait()
}

func TestUpgrade031Prices(t *testing.T) {
	svc := new(BillingService)
	for size, tier := range map[string]string{"7680x4320": "8K", "4320x7680": "8K", "8192x8192": "8K", "4096x4096": "4K", "8K": "8K"} {
		got, ok := ClassifyImageBillingTier(size)
		require.True(t, ok)
		require.Equal(t, tier, got)
	}
	for size, want := range map[string]float64{"1K": .0336, "2K": .0504, "4K": .113, "8K": .3402} {
		require.InDelta(t, want, svc.getImageUnitPrice("gemini-nano-banana-3", size, nil), 1e-10)
	}
	zero := 0.0
	require.Zero(t, svc.getImageUnitPrice("gemini-nano-banana-3", "8K", &ImagePriceConfig{Price8K: &zero}))
	c := &CostBreakdown{TotalCost: 5, InputCost: 2, ImageInputCost: 1, ImageOutputCost: 2, BillingMode: string(BillingModeToken)}
	key := &APIKey{Group: &Group{ImageRateIndependent: true}}
	applyIndependentImageTokenRate(key, c, .5, 2)
	require.Equal(t, 7., c.ActualCost)
	require.Equal(t, 5., c.TotalCost)
	c.BillingMode = string(BillingModeImage)
	applyIndependentImageTokenRate(key, c, 0, 0)
	require.Equal(t, 7., c.ActualCost)
}

func TestUpgrade031Wham(t *testing.T) {
	a := &Account{ID: 1, Type: AccountTypeOAuth, Platform: PlatformOpenAI, Credentials: map[string]any{"access_token": "current"}}
	req, _ := http.NewRequest(http.MethodGet, openAIWhamUsageURL, nil)
	resp := &http.Response{StatusCode: 401, Request: req}
	body := []byte(`{"error":{"code":"token_invalidated"}}`)
	req.Header.Set("Authorization", "Bearer old")
	require.False(t, matchesRevokedWhamCredential(a, resp, body))
	req.Header.Set("Authorization", "Bearer current")
	require.True(t, matchesRevokedWhamCredential(a, resp, body))
	require.False(t, matchesRevokedWhamCredential(a, resp, []byte(`{"error":{"message":"token_invalidated"}}`)))
	a.ParentAccountID = &a.ID
	require.False(t, matchesRevokedWhamCredential(a, resp, body))
	for _, v := range []any{"all", "weekly", "7d", "true", true, 1, nil} {
		require.Equal(t, "off", openAICodexAutoResetModeFromExtra(map[string]any{"codex_auto_reset_mode": v}))
	}
}

func TestUpgrade031ParameterFailure(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"response":{"status":"failed","error":{"type":"invalid_request_error","code":"invalid_value","param":"input"}}}`, true},
		{`{"error":{"code":"invalid_type","status":"400"}}`, true},
		{`{"error":{"code":"invalid_type","status":400},"status_code":"503"}`, false},
		{`{"error":{"type":"invalid_request_error","code":"invalid_api_key"}}`, false},
		{`{"error":{"type":"invalid_request_error","message":"capacity exceeded"}}`, false},
		{`{"error":{"type":"invalid_request_error","code":"unknown_provider"}}`, false},
		{`{"error":{"code":"invalid_type","status":429}}`, false},
		{"\xff", false},
	} {
		require.Equal(t, tc.want, isOpenAIStreamDeterministicClientError([]byte(tc.body), ""), tc.body)
	}
	input := []byte(`{"input":[{"role":"user","content":null},{"type":"reasoning","content":null,"prompt_cache_breakpoint":true}]}`)
	next, _, ok, err := normalizeOpenAIResponsesRejectedFieldRetryBody(400, input, []byte(`{"error":{"message":"Invalid type for 'input[1].content': expected array, got null","code":"invalid_type"}}`))
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, gjson.GetBytes(next, "input.0.content").Exists())
	require.False(t, gjson.GetBytes(next, "input.1.content").Exists())
	require.True(t, gjson.GetBytes(next, "input.1.prompt_cache_breakpoint").Bool())
}

func TestUpgrade031AnthropicSSE(t *testing.T) {
	for _, committed := range []bool{false, true} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", nil)
		prefix := ": comment\n\n"
		if committed {
			prefix += `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":13}}}

`
		}
		body := prefix + `event: error
data: {"type":"error",
data: "error":{"type":"overloaded_error","message":"private.example"}}

`
		resp := &http.Response{Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
		result, err := new(GatewayService).handleStreamingResponseAnthropicAPIKeyPassthrough(context.Background(), resp, c, &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}, time.Now(), "claude-test")
		require.Error(t, err)
		require.NotContains(t, w.Body.String(), "private.example")
		if committed {
			require.NotNil(t, result)
			require.Equal(t, 13, result.usage.InputTokens)
			require.Equal(t, 1, strings.Count(w.Body.String(), "event: error"))
		} else {
			var e *UpstreamFailoverError
			require.ErrorAs(t, err, &e)
			require.Equal(t, 529, e.StatusCode)
			require.False(t, c.Writer.Written())
		}
	}
}

func TestUpgrade031Interactions(t *testing.T) {
	for _, stream := range []bool{false, true} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", nil)
		payload := `{"id":"ix_01","status":"completed","outputs":[{"type":"text","text":"ok"}],"usage":{"total_input_tokens":20,"total_cached_tokens":3,"total_output_tokens":8,"total_thought_tokens":2}}`
		if stream {
			payload = "data: " + `{"event_type":"interaction.start","interaction":{"usage":{"total_input_tokens":20}}}` + "\n\ndata: " + payload + "\n\n"
		}
		r, err := (&GeminiMessagesCompatService{cfg: &config.Config{}}).readInteraction(c, &http.Response{Body: io.NopCloser(strings.NewReader(payload)), Header: make(http.Header), StatusCode: 200}, stream, time.Now())
		require.NoError(t, err)
		require.False(t, r.failedOutcome)
		require.Equal(t, 17, r.usage.InputTokens)
		require.Equal(t, 10, r.usage.OutputTokens)
		require.Equal(t, 3, r.usage.CacheReadInputTokens)
		require.Equal(t, "ix_01", c.GetString(GeminiInteractionIDKey))
	}
	tracker := newInteractionStreamImageTracker()
	for _, mime := range []string{"image/png", "image/svg+xml", "image/png"} {
		require.Equal(t, 1, tracker.Observe([]byte(fmt.Sprintf(`{"index":1,"content_index":0,"delta":{"type":"image","mime_type":%q,"data":"a"}}`, mime))))
	}
}

type upgrade031MediaTransport struct {
	HTTPUpstream
	calls       []string
	queries     []string
	fail        bool
	failedUsage bool
	omitUsage   bool
	fileID      string
	echo        bool
	status      string
	model       string
}

func (u *upgrade031MediaTransport) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.calls = append(u.calls, req.Method+" "+req.URL.Path)
	u.queries = append(u.queries, req.URL.RawQuery)
	if req.Header.Get("Authorization") != "Bearer relay" {
		return nil, fmt.Errorf("unexpected credential")
	}
	remote := firstNonEmpty(u.fileID, "file-remote")
	body := fmt.Sprintf(`{"id":%q}`, remote)
	if req.URL.Path == "/v1/responses" {
		b, _ := io.ReadAll(req.Body)
		u.model = gjson.GetBytes(b, "model").String()
		if gjson.GetBytes(b, "input.0.content.0.file_id").String() != remote {
			return nil, fmt.Errorf("missing file")
		}
		if u.failedUsage {
			return &http.Response{StatusCode: 502, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":{"message":"private.example"},"usage":{"input_tokens":9,"output_tokens":2}}`))}, nil
		}
		if u.fail {
			return nil, io.ErrUnexpectedEOF
		}
		body = `{"id":"resp_123","model":"private-model","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":9,"output_tokens":2}}`
		if u.omitUsage {
			body = strings.Replace(body, `,"usage":{"input_tokens":9,"output_tokens":2}`, "", 1)
		}
		if u.echo {
			body = strings.Replace(body, `"text":"ok"`, `"text":"see file\u002dremote"`, 1)
		}
		if u.status != "" {
			body = strings.Replace(body, "completed", u.status, 1)
		}
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestUpgrade031Relay(t *testing.T) {
	id := "file-" + strings.Repeat("1", 32)
	body := []byte(fmt.Sprintf(`{"model":"gpt-5","tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":%q}]}]}`, id))
	for _, mode := range []string{"deny", "disabled", "unknown", "frame_review", "blocked", "failure", "failed_usage", "escaped", "short", "success", "query", "fragment"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", nil)
		tr := &upgrade031MediaTransport{fail: mode == "failure", failedUsage: mode == "failed_usage"}
		tr.fileID = "file-remote"
		if mode == "short" {
			tr.fileID = "9"
		}
		tr.echo = mode == "escaped"
		s := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: tr}
		a := &Account{ID: 12, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example", "api_key": "relay"}, Extra: map[string]any{CodexVideoReadBridgeExtraKey: mode != "disabled"}}
		const query = "api-version=2026&project=a%2Fb/"
		switch mode {
		case "query":
			a.Credentials["base_url"] = "https://relay.example/v1/responses?" + query
		case "fragment":
			a.Credentials["base_url"] = "https://relay.example/v1#section"
		}
		ctx := openaivideo.WithFile(context.Background(), id, []byte("mp4"))
		if mode != "deny" {
			ctx = WithVideoRelayAdmission(ctx, &ContentModerationDecision{Allowed: true})
			switch mode {
			case "unknown":
				ctx = WithVideoRelayAdmission(ctx, nil)
			case "frame_review":
				ctx = WithVideoRelayAdmission(ctx, &ContentModerationDecision{Allowed: true, VideoFrameReviewRequired: true})
			case "blocked":
				ctx = WithVideoRelayAdmission(ctx, &ContentModerationDecision{Allowed: true, Blocked: true})
			}
		}
		result, err := s.forwardOpenAIAPIKeyVideoRead(ctx, c, a, body, "gpt-5", "gpt-5", "gpt-5", time.Now())
		if mode == "deny" || mode == "disabled" || mode == "unknown" || mode == "frame_review" || mode == "blocked" {
			require.Error(t, err)
			require.Empty(t, tr.calls)
			continue
		}
		require.Equal(t, []string{"POST /v1/files", "POST /v1/responses", "DELETE /v1/files/" + tr.fileID}, tr.calls)
		if mode == "query" {
			require.Equal(t, []string{query, query, query}, tr.queries)
		}
		if mode == "failure" {
			require.Error(t, err)
			continue
		}
		if mode == "failed_usage" || mode == "escaped" {
			require.Error(t, err)
			require.NotContains(t, w.Body.String(), "private.example")
			require.Equal(t, 502, w.Code)
		} else {
			require.NoError(t, err)
		}
		require.NotNil(t, result)
		require.Empty(t, result.TurnUsages)
		require.Equal(t, 9, result.Usage.InputTokens)
		require.Equal(t, 2, result.Usage.OutputTokens)
		require.NotContains(t, w.Body.String(), "file-remote")
	}
}

func TestUpgrade031SnapshotExpiryFence(t *testing.T) {
	s := NewSchedulerLocalSnapshot(config.GatewaySchedulingConfig{LocalSnapshotEnabled: true, LocalSnapshotTTLMS: 1000, LocalSnapshotMaxKeys: 5})
	bucket := SchedulerBucket{GroupID: 1, Platform: PlatformOpenAI}
	now := time.Now()
	s.Set(bucket, []Account{{ID: 1}}, now)
	stale := s.buckets[bucket.String()]
	s.Set(bucket, []Account{{ID: 2}}, now.Add(time.Second))
	s.deleteExpired(bucket.String(), stale.version, now.Add(time.Second))
	a, ok := s.Get(bucket, now.Add(time.Second))
	require.True(t, ok)
	require.Equal(t, int64(2), a[0].ID)
}

func TestUpgrade031BridgeContract(t *testing.T) {
	payload := []byte(`{"type":"response.create","generate":false,"model":"a","client_metadata":{"x":"签名"},"previous_response_id":"resp_01","input":[{"arguments":"<中文>"}],"stream":false}`)
	got, err := prepareOpenAIWSHTTPBridgeBody(payload)
	require.NoError(t, err)
	require.Equal(t, `{"input":[{"arguments":"\u003c中文\u003e"}],"model":"a","stream":true}`, string(got))
}

func BenchmarkUpgrade031Bridge(b *testing.B) {
	for _, n := range []int{16, 64, 256, 1025} {
		b.Run(fmt.Sprintf("%dKiB", n), func(b *testing.B) {
			payload := []byte(`{"type":"response.create","model":"test","input":"` + strings.Repeat("x", 1024*n) + `","stream":false,"previous_response_id":"resp_a"}`)
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if _, err := prepareOpenAIWSHTTPBridgeBody(payload); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

type upgrade031Locks map[string]string

func (l upgrade031Locks) TryAcquireLeaderLock(_ context.Context, k, owner string, _ time.Duration) (bool, error) {
	if l[k] != "" {
		return false, nil
	}
	l[k] = owner
	return true, nil
}

func (l upgrade031Locks) ReleaseLeaderLock(_ context.Context, k, owner string) error {
	if l[k] == owner {
		delete(l, k)
	}
	return nil
}

func TestUpgrade031MonitorReplica(t *testing.T) {
	lock := upgrade031Locks{}
	a, b := ChannelMonitorRunner{lock: lock}, ChannelMonitorRunner{lock: lock}
	task := &scheduledMonitor{id: 123, interval: time.Minute}
	now := time.Unix(0, 0)
	release, ok := a.claimMonitor(t.Context(), task, now)
	require.True(t, ok)
	_, ok = b.claimMonitor(t.Context(), task, now)
	require.False(t, ok)
	release()
	_, ok = b.claimMonitor(t.Context(), task, now.Add(time.Second))
	require.False(t, ok)
	release, ok = b.claimMonitor(t.Context(), task, now.Add(time.Minute))
	require.True(t, ok)
	release()
}

func TestUpgrade031GeminiSignals(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	for _, body := range []string{`{"response_format":[{"type":"image","type":"text"}]}`, `{"generation_config":{"response_format":[2]}}`, `{"imageConfig":{"imageSize":"8K"}}`} {
		require.True(t, GeminiImageGenerationDenied(&Group{Platform: PlatformGemini}, []byte(body), "gemini-test"))
	}
	raw := []byte(`{"candidates":[{"groundingMetadata":{"webSearchQueries":["foo","bar"]}}]}`)
	observeGeminiQueries(c, raw)
	observeGeminiQueries(c, raw)
	const model = "gemini-nano-banana-3"
	require.Equal(t, 2, geminiNanoSearchCount(c, model))
	require.Zero(t, geminiNanoSearchCount(c, "gemini-other"))
	require.Equal(t, 2, geminiNanoSearchCount(c, "gemini-3.1-pro"))
	require.Equal(t, 2, geminiNanoSearchCount(c, "projects/p/locations/us/models/gemini-3.5-flash"))
	require.Zero(t, geminiNanoSearchCount(c, "gemini-2.5-pro"))
	gateway := &GatewayService{billingService: new(BillingService)}
	require.InDelta(t, .028, gateway.calculateNativeSearchSurcharge(&ForwardResult{UpstreamModel: model, SearchCount: 2}, nil, 1).TotalCost, 1e-10)
	groupPrice := 10.0
	require.InDelta(t, .02, gateway.calculateNativeSearchSurcharge(&ForwardResult{UpstreamModel: "gemini-3.1-pro", SearchCount: 2}, &groupPrice, 1).TotalCost, 1e-10)
	resetGeminiResponseSignal(c)
	require.Zero(t, geminiNanoSearchCount(c, model))
}

func TestGeminiGroundingQueryCountDeduplicatesCandidatesAndStreamFrames(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	observeGeminiQueries(c, []byte(`{"candidates":[{"groundingMetadata":{"webSearchQueries":[" alpha ","beta"]}},{"groundingMetadata":{"webSearchQueries":["beta","gamma"]}}]}`))
	observeGeminiQueries(c, []byte(`{"response":{"candidates":[{"groundingMetadata":{"webSearchQueries":["gamma","delta"]}}]}}`))
	require.Equal(t, 4, geminiNanoSearchCount(c, "gemini-3.0-pro"))
	require.Equal(t, 2, geminiNanoSearchCount(c, "gemini-nano-banana-3"))
	observeGeminiQueries(c, []byte(`{"candidates":[{"groundingMetadata":{"webSearchQueries":["alpha","alpha","beta"]}},{"groundingMetadata":{"webSearchQueries":["alpha","beta","gamma","delta"]}}]}`))
	require.Equal(t, 3, geminiNanoSearchCount(c, "gemini-nano-banana-3"))
	require.Equal(t, 4, geminiNanoSearchCount(c, "gemini-3.0-pro"))
	require.Zero(t, geminiNanoSearchCount(c, "gemini-2.5-pro"))
	resetGeminiResponseSignal(c)
	require.Zero(t, geminiNanoSearchCount(c, "gemini-3.0-pro"))
}

func TestGeminiGroundingPriceRequiresGroupSetting(t *testing.T) {
	gateway := &GatewayService{billingService: new(BillingService)}
	result := &ForwardResult{UpstreamModel: "models/gemini-3.1-pro", SearchCount: 2}
	zero, price := 0.0, 10.0
	for _, configured := range []*float64{nil, &zero} {
		cost := gateway.calculateNativeSearchSurcharge(result, configured, 1.5)
		require.Zero(t, cost.TotalCost)
		require.Zero(t, cost.ActualCost)
	}
	cost := gateway.calculateNativeSearchSurcharge(result, &price, 1.5)
	require.InDelta(t, .02, cost.TotalCost, 1e-10)
	require.InDelta(t, .03, cost.ActualCost, 1e-10)
	result.UpstreamModel = "grok-4"
	require.InDelta(t, .01, gateway.calculateNativeSearchSurcharge(result, nil, 1).TotalCost, 1e-10)
	result.UpstreamModel = "gemini-nano-banana-3"
	require.InDelta(t, .028, gateway.calculateNativeSearchSurcharge(result, nil, 1).TotalCost, 1e-10)
}

func TestUpgrade031SystemOne(t *testing.T) {
	a := &Account{Platform: PlatformTypeSafe, Type: AccountTypeAPIKey}
	require.True(t, a.SupportsSystemOne("jev-latest"))
	require.False(t, a.SupportsSystemOne("clef"))
	a.Platform = PlatformOllamaCloud
	require.False(t, a.SupportsSystemOne("clef"))
	a.Extra = map[string]any{"allowed_models": []any{"clef"}}
	require.True(t, a.SupportsSystemOne("clef"))
	a.Type = AccountTypeOAuth
	require.False(t, a.SupportsSystemOne("clef"))
}

func TestUpgrade031MediaAudit(t *testing.T) {
	require.False(t, VideoRelayReviewAllowed(nil))
	require.False(t, VideoRelayReviewAllowed(&ContentModerationDecision{Allowed: true, VideoFrameReviewRequired: true}))
	require.True(t, VideoRelayReviewAllowed(&ContentModerationDecision{Allowed: true}))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	a := &Account{Platform: PlatformOpenAI}
	observeUpstreamRefusal(c, a, "", []byte(`{"error":{"code":"content_filter","message":"private"}}`))
	require.Equal(t, "safety_refusal", c.GetString(refusalActionKey))
	require.Nil(t, GetOpsCyberPolicy(c))
	observeUpstreamRefusal(c, &Account{Platform: PlatformAnthropic}, "", []byte(`{"error":{"type":"safeguard"}}`))
	require.Equal(t, "claude_safeguard", c.GetString(refusalActionKey))
	markOpenAICyberPolicyOps(c, a, false, "", 403, []byte(`{"error":{"message":"private"}}`), CyberPolicyDecision{Matched: true, Message: "private"})
	mark := GetOpsCyberPolicy(c)
	require.NotNil(t, mark)
	require.Empty(t, mark.Body)
	require.NotContains(t, mark.Message, "private")
}

func TestUpgrade031Transformations(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, waitOAuthRetry(ctx, time.Hour), context.Canceled)
	got, err := patchGrokResponsesBody([]byte(`{"input":[{"type":"reasoning","summary":null}]}`), "grok-4")
	require.NoError(t, err)
	require.True(t, gjson.GetBytes(got, "input.0.summary").IsArray())
	require.Equal(t, 1.99, gjson.GetBytes(clampDeepSeekChatTemperature([]byte(`{"temperature":2}`)), "temperature").Float())
}

func TestUpgrade031OpenAIStreamTerminal(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, started := range []bool{false, true} {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
			svc := &OpenAIGatewayService{cfg: &config.Config{}}
			body := `data: {"type":"response.failed","response":{"status":"failed","id":"resp_abc","error":{"type":"invalid_request_error","code":"invalid_type","message":"private.example"}}}

`
			if started {
				body = `data: {"type":"response.output_text.delta","delta":"hello"}

` + body
			}
			resp := &http.Response{Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), StatusCode: 200}
			var err error
			if passthrough {
				_, err = svc.handleStreamingResponsePassthrough(t.Context(), resp, c, a, time.Now(), "gpt-5", "gpt-5")
			} else {
				_, err = svc.handleStreamingResponse(t.Context(), resp, c, a, time.Now(), "gpt-5", "gpt-5")
			}
			require.Error(t, err)
			var retry *UpstreamFailoverError
			require.NotErrorAs(t, err, &retry)
			require.True(t, OpenAIParameterFailure(c))
			require.NotContains(t, w.Body.String(), "private.example")
			if started {
				require.Equal(t, 200, w.Code)
				require.Contains(t, w.Body.String(), "hello")
				require.Contains(t, w.Body.String(), "response.failed")
			} else {
				require.Equal(t, 400, w.Code)
			}
		}
	}
}

func TestUpgrade031GeminiFailedStream(t *testing.T) {
	for _, body := range []string{`data: {"event_type":"interaction.start","interaction":{"id":"ix","usage":{"total_input_tokens":10}}}

`, `data: {"event_type":"interaction.failed","error":{"message":"private.example"},"usage":{"total_input_tokens":10}}

`} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", nil)
		r, err := (&GeminiMessagesCompatService{cfg: &config.Config{}}).readInteraction(c, &http.Response{Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), StatusCode: 200}, true, time.Now())
		require.NoError(t, err)
		require.True(t, r.failedOutcome)
		require.Equal(t, 10, r.usage.InputTokens)
		require.Empty(t, c.GetString(GeminiInteractionIDKey))
		require.NotContains(t, w.Body.String(), "private.example")
		require.Contains(t, w.Body.String(), "error")
	}
}

func TestUpgrade031InteractionEventBoundary(t *testing.T) {
	for _, event := range []string{"interaction.completed", "error", "interaction.cancelled"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", nil)
		body := "event: " + event + "\r\ndata: {\"id\":\"ix\",\r\ndata: \"usage\":{\"total_input_tokens\":11}}\r\n\r\n"
		r, err := (&GeminiMessagesCompatService{cfg: &config.Config{}}).readInteraction(c, &http.Response{Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), StatusCode: 200}, true, time.Now())
		require.NoError(t, err)
		require.Equal(t, 11, r.usage.InputTokens)
		require.Equal(t, event == "error", r.failedOutcome)
		require.Equal(t, event == "interaction.cancelled", r.neutralOutcome)
		if event == "interaction.completed" {
			require.Equal(t, "ix", c.GetString(GeminiInteractionIDKey))
			require.Contains(t, w.Body.String(), "event: interaction.completed\n")
		} else {
			require.Empty(t, c.GetString(GeminiInteractionIDKey))
			require.Equal(t, 502, w.Code)
			require.NotContains(t, w.Body.String(), "event:")
		}
	}
}

func TestUpgrade031SearchProviderRoundTrip(t *testing.T) {
	types := []string{websearch.ProviderTypeBrave, websearch.ProviderTypeExa, websearch.ProviderTypeTavily, websearch.ProviderTypeSearchAPI}
	var check func(int)
	check = func(start int) {
		if start < len(types) {
			for i := start; i < len(types); i++ {
				types[start], types[i] = types[i], types[start]
				check(start + 1)
				types[start], types[i] = types[i], types[start]
			}
			return
		}
		config := &WebSearchEmulationConfig{Enabled: true}
		var old []WebSearchProviderConfig
		for _, kind := range types {
			provider := WebSearchProviderConfig{Type: kind, APIKey: "key-" + kind}
			config.Providers = append(config.Providers, provider)
			if kind != websearch.ProviderTypeSearchAPI {
				old = append(old, provider)
			}
		}
		settings, err := marshalWebSearchSettings(config)
		require.NoError(t, err)
		require.NotContains(t, settings[SettingKeyWebSearchEmulationConfig], "key-"+websearch.ProviderTypeSearchAPI)
		hydrated, err := webSearchConfigFromSettings(settings)
		require.NoError(t, err)
		require.Equal(t, config, hydrated)
		delete(settings, settingKeyWebSearchSearchAPI)
		legacy, err := webSearchConfigFromSettings(settings)
		require.NoError(t, err)
		require.Equal(t, old, legacy.Providers)
	}
	check(0)
}

func TestReview031GeminiInteractionInput(t *testing.T) {
	for _, tc := range []struct {
		raw, want string
		images    int
	}{
		{`{"input":"current"}`, "current", 0},
		{`{"input":[{"type":"text","text":"current"},{"type":"image","data":"aGVsbG8=","mime_type":"image/png"},{"type":"image","uri":"https://example.test/asset"}]}`, "current", 2},
		{`{"input":[{"role":"user","content":"first"},{"role":"model","content":"earlier"},{"role":"user","content":[{"type":"text","text":"last"}]}]}`, "last", 0},
		{`{"input":[{"role":"user","content":"earlier"},{"role":"model","content":"response"}]}`, "", 0},
		{`{"input":{"role":"user","parts":[{"text":"part"},{"inlineData":{"mimeType":"image/png","data":"WA=="}}]}}`, "part", 1},
		{`{"contents":[{"role":"user","parts":[{"text":"native"}]}]}`, "native", 0},
	} {
		v := ExtractContentModerationInput(ContentModerationProtocolGemini, []byte(tc.raw))
		require.Equal(t, tc.want, v.Text)
		require.Len(t, v.Images, tc.images)
	}
}

func TestReview031InteractionTerminalUsage(t *testing.T) {
	for _, suffix := range []string{"", "\n", "\r\n\r\n"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", nil)
		data := `data: {"id":"evt_8","usageMetadata":{},"event_type":"interaction.completed","interaction":{"id":"ix_1","usage":{"total_output_tokens":120,"output_tokens_by_modality":[{"modality":"image","tokens":106}]},"groundingMetadata":{"webSearchQueries":["a","b"]}}}` + suffix
		r, e := (&GeminiMessagesCompatService{cfg: &config.Config{}}).readInteraction(c, &http.Response{Header: make(http.Header), StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, true, time.Now())
		require.NoError(t, e)
		require.False(t, r.failedOutcome)
		require.Equal(t, 106, r.usage.ImageOutputTokens)
		require.Equal(t, 120, r.usage.OutputTokens)
		require.Equal(t, "ix_1", c.GetString(GeminiInteractionIDKey))
		require.Equal(t, 2, geminiNanoSearchCount(c, "gemini-nano-banana-3"))
		require.True(t, strings.HasSuffix(w.Body.String(), "\n\n"))
	}
}
func TestReview031InvalidInteraction(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/", nil)
	data := `data: {"event_type":"interaction.failed","error":{"code":"INVALID_ARGUMENT","message":"private.example"},"usage":{"total_input_tokens":7}}`
	r, e := (&GeminiMessagesCompatService{cfg: &config.Config{}}).readInteraction(c, &http.Response{Header: make(http.Header), StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, true, time.Now())
	require.NoError(t, e)
	require.True(t, r.neutralOutcome)
	require.Equal(t, 7, r.usage.InputTokens)
	require.Equal(t, 400, w.Code)
	require.Contains(t, w.Header().Get("Content-Type"), "application/json")
	require.NotContains(t, w.Body.String(), "private.example")
	require.Empty(t, c.GetString(GeminiInteractionIDKey))
	require.False(t, IsGeminiInteractionsSupportedAccount(&Account{Platform: PlatformGemini, Type: AccountTypeOAuth, Credentials: map[string]any{"oauth_type": "code_assist"}}))
}

func TestReview031ImagesPerCandidate(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	data := []byte(`{"candidates":[{"index":0,"content":{"parts":[{"inlineData":{"mimeType":"image/svg+xml","data":"vector"}},{"inlineData":{"mimeType":"image/png","data":"preview"}}]}},{"index":1,"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"other"}},{"inlineData":{"mimeType":"image/png","data":"another"}}]}},{"index":2,"content":{"parts":[{"inlineData":{"mimeType":"image/svg+xml","data":"standalone"}}]}}]}`)
	for range 2 {
		observeGeminiImageCount(c, data)
		require.Equal(t, 4, c.GetInt(geminiObservedImageCountKey))
	}
}

func TestReview031InteractionCancellation(t *testing.T) {
	for _, body := range []string{"event: interaction.cancelled\n\n", "event: interaction.canceled\ndata: {\"error\":{\"code\":499},\"usage\":{\"total_input_tokens\":4}}\n\n", "data: {\"interaction\":{\"status\":\"canceled\",\"id\":\"ignored\"}}\n\n"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", nil)
		r, err := (&GeminiMessagesCompatService{cfg: &config.Config{}}).readInteraction(c, &http.Response{Header: make(http.Header), StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, true, time.Now())
		require.NoError(t, err)
		require.False(t, r.failedOutcome)
		require.True(t, r.neutralOutcome)
		if strings.Contains(body, "usage") {
			require.Equal(t, 4, r.usage.InputTokens)
			_, marked := GetOpsStreamError(c)
			require.False(t, marked)
		}
		require.Equal(t, 502, w.Code)
		require.Empty(t, c.GetString(GeminiInteractionIDKey))
	}
}

func TestReview031CompositeInteractionPricing(t *testing.T) {
	const id int64 = 3
	svc := &ChannelService{}
	svc.cache.Store(&channelCache{
		loadedAt:         time.Now(),
		channelByGroupID: map[int64]*Channel{id: {Status: StatusActive, RestrictModels: true, BillingModelSource: BillingModelSourceChannelMapped}},
		groupPlatform:    map[int64]string{id: PlatformComposite},
		mappingByGroupModel: map[channelModelKey]string{
			{id, PlatformGemini, "alias"}:    "gemini-target",
			{id, PlatformComposite, "alias"}: "legacy",
		},
		pricingByGroupModel: map[channelModelKey]*ChannelModelPricing{
			{id, PlatformGemini, "gemini-target"}:    {ID: 57},
			{id, PlatformComposite, "gemini-target"}: {ID: 23},
		},
	})
	ctx := context.Background()
	normal := WithResolvedTargetPlatform(ctx, PlatformGemini)
	require.Equal(t, "legacy", svc.ResolveChannelMapping(normal, id, "alias").MappedModel)
	require.Equal(t, int64(23), svc.GetChannelModelPricing(normal, id, "gemini-target").ID)
	native := WithGeminiInteractionRoute(ctx)
	require.Equal(t, "gemini-target", svc.ResolveChannelMapping(native, id, "alias").MappedModel)
	require.Equal(t, int64(57), svc.GetChannelModelPricing(native, id, "gemini-target").ID)
	gateway := &GatewayService{channelService: svc}
	routes := []CompositeModelRoute{{Enabled: true, Endpoint: CompositeRouteEndpointGemini, PublicModel: "public", UpstreamModel: "alias", TargetPlatform: PlatformGemini}}
	accounts := []Account{{Platform: PlatformGemini, Type: AccountTypeAPIKey}}
	require.Equal(t, []string{"public"}, gateway.filterCompositeListing(ctx, id, "", []string{"public"}, accounts, routes))
	routes = append(routes, CompositeModelRoute{Enabled: true, Endpoint: CompositeRouteEndpointAny, PublicModel: "public", TargetPlatform: PlatformOpenAI})
	require.Equal(t, []string{"public"}, gateway.filterCompositeListing(ctx, id, "", []string{"public"}, accounts, routes))
	require.Empty(t, gateway.filterCompositeListing(ctx, id, CompositeRouteEndpointResponses, []string{"public"}, accounts, routes))
	routes[0].TargetPlatform = PlatformOpenAI
	require.Empty(t, gateway.filterCompositeListing(ctx, id, "", []string{"public"}, accounts, routes))
}

func TestReview031VideoRelayOutcome(t *testing.T) {
	for _, name := range []string{"incomplete", "cancelled", "canceled", "failed", "completed", "in_progress", "cancelled/no_usage", "canceled/no_usage", "incomplete/no_usage"} {
		t.Run(name, func(t *testing.T) {
			status, _, omitUsage := strings.Cut(name, "/")
			id := "file-" + strings.Repeat("2", 32)
			body := []byte(fmt.Sprintf(`{"model":"public","tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":%q}]}]}`, id))
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/", nil)
			tr := &upgrade031MediaTransport{status: status, omitUsage: omitUsage}
			s := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: tr}
			a := &Account{ID: 12, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example", "api_key": "relay"}, Extra: map[string]any{CodexVideoReadBridgeExtraKey: true, "openai_passthrough": status == "completed"}}
			ctx := WithVideoRelayAdmission(openaivideo.WithFile(context.Background(), id, []byte("mp4")), &ContentModerationDecision{Allowed: true})
			result, err := s.forwardOpenAIAPIKeyVideoRead(ctx, c, a, body, "public", "mapped", "mapped", time.Now())
			require.Equal(t, []string{"POST /v1/files", "POST /v1/responses", "DELETE /v1/files/file-remote"}, tr.calls)
			if status == "in_progress" {
				require.Error(t, err)
				require.Nil(t, result)
				return
			}
			require.NotNil(t, result)
			require.Equal(t, "response."+status, result.TerminalEventType)
			require.Equal(t, "mapped", result.BillingModel)
			require.Equal(t, tr.model, result.UpstreamModel)
			require.Equal(t, "private-model", result.UpstreamResponseModel)
			if omitUsage {
				require.False(t, openAIUsageHasBillableTokens(result.Usage))
			} else {
				require.Equal(t, 9, result.Usage.InputTokens)
			}
			if status == "completed" || status == "incomplete" {
				require.NoError(t, err)
				require.Equal(t, "public", gjson.GetBytes(w.Body.Bytes(), "model").String())
				require.Equal(t, status, gjson.GetBytes(w.Body.Bytes(), "status").String())
			} else {
				require.Error(t, err)
				require.Equal(t, 502, w.Code)
			}
		})
	}
}

func TestReview031RelayReviewDisabled(t *testing.T) {
	svc := &ContentModerationService{settingRepo: &contentModerationTestSettingRepo{values: map[string]string{SettingKeyRiskControlEnabled: "false"}}, repo: &contentModerationTestRepo{}}
	decision, err := svc.Check(t.Context(), ContentModerationCheckInput{Protocol: ContentModerationProtocolOpenAIResponses})
	require.NoError(t, err)
	require.True(t, VideoRelayReviewAllowed(decision))
}

func TestReview031InteractionStepBoundary(t *testing.T) {
	for _, step := range []string{
		"event: step.stop\ndata: " + `{"id":"event_id","status":"completed"}`,
		"data: " + `{"event_type":"step.stop","id":"event_id","status":"completed"}`,
		"event: content.delta\ndata: " + `{"id":"event_id","delta":{"type":"text","text":"ok"}}`,
	} {
		t.Run(step, func(t *testing.T) {
			body := "data: " + `{"event_type":"interaction.start","interaction":{"id":"ix_real","usage":{"total_input_tokens":13}}}` + "\n\n" + step + "\n\n" +
				"event: interaction.completed\ndata: " + `{"interaction":{"status":"completed","usage":{"total_output_tokens":17}}}` + "\n\n"
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/", nil)
			r, err := (&GeminiMessagesCompatService{cfg: &config.Config{}}).readInteraction(c, &http.Response{Header: make(http.Header), StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, true, time.Now())
			require.NoError(t, err)
			require.False(t, r.failedOutcome)
			require.Equal(t, 13, r.usage.InputTokens)
			require.Equal(t, 17, r.usage.OutputTokens)
			require.Equal(t, "ix_real", c.GetString(GeminiInteractionIDKey))
			require.Contains(t, w.Body.String(), "event: interaction.completed")
		})
	}
}

func TestReview031InteractionUsageSplit(t *testing.T) {
	for _, stream := range []bool{true, false} {
		body := `{"usageMetadata":{"promptTokenCount":18,"cachedContentTokenCount":4},"interaction":{"id":"ix","status":"completed","usage":{"total_output_tokens":12,"total_thought_tokens":3,"output_tokens_by_modality":[{"modality":"image","tokens":10}]}}}`
		if stream {
			body = "data: " + body + "\n\n"
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", nil)
		r, err := (&GeminiMessagesCompatService{cfg: &config.Config{}}).readInteraction(c, &http.Response{Header: make(http.Header), StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, stream, time.Now())
		require.NoError(t, err)
		require.Equal(t, 14, r.usage.InputTokens)
		require.Equal(t, 4, r.usage.CacheReadInputTokens)
		require.Equal(t, 15, r.usage.OutputTokens)
		require.Equal(t, 10, r.usage.ImageOutputTokens)
	}
}

func TestReview031InteractionThoughtAndDuplicate(t *testing.T) {
	t.Run("thought", func(t *testing.T) {
		tr := newInteractionStreamImageTracker()
		tr.Observe([]byte(`{"event_type":"step.start","index":1,"step":{"type":"thought"}}`))
		tr.Observe([]byte(`{"event_type":"content.start","index":1,"content":{"type":"image"}}`))
		require.Zero(t, tr.Observe([]byte(`{"event_type":"step.delta","index":1,"delta":{"type":"image","data":"hidden"}}`)))
	})
	t.Run("duplicate", func(t *testing.T) {
		tr := newInteractionStreamImageTracker()
		for i, id := range []string{"e1", "e1", "e2"} {
			frame := []byte(fmt.Sprintf(`{"event_type":"step.delta","id":%q,"index":1,"delta":{"type":"image","data":"same"}}`, id))
			require.Equal(t, []int{1, 1, 2}[i], tr.Observe(frame))
		}
	})
	t.Run("header-only event", func(t *testing.T) {
		tr := newInteractionStreamImageTracker()
		for range 2 {
			require.Equal(t, 1, tr.observeEvent([]byte(`{"id":"e","index":1,"delta":{"type":"image","data":"layer"}}`), "step.delta"))
		}
	})
}

type review031CatalogAccounts struct {
	AccountRepository
	accounts []Account
}

func (r review031CatalogAccounts) ListSchedulableByGroupID(context.Context, int64) ([]Account, error) {
	return r.accounts, nil
}

func TestReview031SystemOneCompositeListing(t *testing.T) {
	var id int64 = 22
	previous := DefaultCompositeRouteResolver()
	t.Cleanup(func() { registerCompositeRouteResolver(previous) })
	repo := &compositeRouteRepoStub{}
	NewCompositeRouteResolver(repo)
	key := Account{Platform: PlatformTypeSafe, Type: AccountTypeAPIKey, Extra: map[string]any{"allowed_models": []any{"internal-name", "step-a"}}}
	gateway := &GatewayService{accountRepo: review031CatalogAccounts{accounts: []Account{key}}}
	list := func() []string { return gateway.GetCompositeCatalogModels(t.Context(), &id, "", true) }
	require.Empty(t, list())
	repo.routes = []CompositeModelRoute{
		{GroupID: id, PublicModel: "public", UpstreamModel: "internal-name", Endpoint: CompositeRouteEndpointSystemOne, TargetPlatform: PlatformTypeSafe, Enabled: true},
		{GroupID: id, PublicModel: "missing", UpstreamModel: "other", Endpoint: CompositeRouteEndpointSystemOne, TargetPlatform: PlatformTypeSafe, Enabled: true},
		{GroupID: id, PublicModel: "step-", MatchType: CompositeRouteMatchPrefix, Endpoint: CompositeRouteEndpointSystemOne, TargetPlatform: PlatformTypeSafe, Enabled: true},
		{GroupID: id, PublicModel: "shared", UpstreamModel: "other", Endpoint: CompositeRouteEndpointSystemOne, TargetPlatform: PlatformOllamaCloud, Enabled: true},
		{GroupID: id, PublicModel: "shared", UpstreamModel: "gpt-5", Endpoint: CompositeRouteEndpointResponses, TargetPlatform: PlatformOpenAI, Enabled: true},
	}
	gateway.accountRepo = review031CatalogAccounts{accounts: []Account{key, {Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{"gpt-5": "gpt-5"}}}}}
	require.ElementsMatch(t, []string{"public", "shared", "step-a", "gpt-5"}, list())
	repo.routes = append(repo.routes, CompositeModelRoute{GroupID: id, PublicModel: "gpt-5", UpstreamModel: "other", Endpoint: CompositeRouteEndpointSystemOne, TargetPlatform: PlatformTypeSafe, Enabled: true})
	require.Contains(t, list(), "gpt-5")
	gateway.accountRepo = review031CatalogAccounts{}
	require.NotContains(t, list(), "public")
	require.NotContains(t, list(), "gpt-5")
}

func TestReview031RelayFileIDNumbers(t *testing.T) {
	require.False(t, videoRelayEchoesFileID([]byte(`{"created_at":1712345678,"output":[{"text":"ok"}]}`), "1712345678"))
	require.True(t, videoRelayEchoesFileID([]byte(`{"output":[{"text":"see 1712345678"}]}`), "1712345678"))
	require.True(t, videoRelayEchoesFileID([]byte(`{"output":[{"text":"see file-abcxyz"}]}`), "file-abcxyz"))
}

func TestReview031GeminiWrappedObservations(t *testing.T) {
	t.Run("queries", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		s := &GeminiMessagesCompatService{}
		const nano = "gemini-nano-banana-3"
		one := `{"response":{"candidates":[{"groundingMetadata":{"webSearchQueries":["one"]}}]}}`
		two := `{"response":{"candidates":[{"grounding_metadata":{"web_search_queries":["one"," ","two"]}}]}}`
		s.observeGeminiCollectedPayload(c, []byte(one))
		require.Equal(t, 1, geminiNanoSearchCount(c, nano))
		s.observeGeminiPayload(c, []byte("["+one+","+two+","+two+"]"), false)
		require.Equal(t, 2, geminiNanoSearchCount(c, nano))
		require.Zero(t, geminiNanoSearchCount(c, "gemini-2.5-pro"))
		resetGeminiResponseSignal(c)
		require.Zero(t, geminiNanoSearchCount(c, nano))
	})
	t.Run("non-image placeholders", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		observeGeminiImageCount(c, []byte(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"  "}},{"inlineData":{"mimeType":"image/png","data":false}},{"file_data":{"mime_type":"image/webp","file_uri":{}}}]}}]}`))
		require.Zero(t, c.GetInt(geminiObservedImageCountKey))
	})
	t.Run("svg MIME parameters", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		observeGeminiImageCount(c, []byte(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/svg+xml; charset=utf-8","data":"vector"}},{"inlineData":{"mimeType":"image/png","data":"preview"}}]}}]}`))
		require.Equal(t, 1, c.GetInt(geminiObservedImageCountKey))
		require.Equal(t, 1, countGeminiInteractionImageOutputs([]byte(`{"outputs":[{"type":"image","mime_type":"image/svg+xml; charset=utf-8","data":"vector"},{"type":"image","mime_type":"image/png","data":"preview"}]}`)))
	})
}

func TestReview031GenerationRateBoundary(t *testing.T) {
	const model = "gpt-5.4"
	const id int64 = 1
	bs := NewBillingService(&config.Config{}, nil)
	channels := &ChannelService{}
	channels.cache.Store(&channelCache{
		loadedAt:         time.Now(),
		channelByGroupID: map[int64]*Channel{id: {ID: id, Status: StatusActive}},
		groupPlatform:    map[int64]string{id: PlatformOpenAI},
		pricingByGroupModel: map[channelModelKey]*ChannelModelPricing{
			{id, PlatformOpenAI, model}: {BillingMode: BillingModeToken, InputPrice: new(1.0), OutputPrice: new(1.0), ImageInputPrice: new(1.0), ImageOutputPrice: new(1.0)},
		},
	})
	resolver := NewModelPricingResolver(channels, bs)
	s := &OpenAIGatewayService{billingService: bs, resolver: resolver}
	key := &APIKey{Group: &Group{ID: id, Platform: PlatformOpenAI, ImageRateIndependent: true, ImageRateMultiplier: 2, SearchPricePer1K: new(1000.0)}}
	for _, tc := range []struct {
		name           string
		images, search int
		want           float64
	}{
		{"vision input only", 0, 0, 2.5},
		{"vision with search", 0, 1, 3},
		{"generated image", 1, 0, 7},
		{"generated image with search", 1, 1, 7.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := OpenAIUsage{InputTokens: 4, ImageInputTokens: 3, OutputTokens: 1}
			if tc.images > 0 {
				u.ImageInputTokens = 2
				u.ImageOutputTokens = 1
			}
			result := &OpenAIForwardResult{Model: model, Usage: u, ImageCount: tc.images, SearchCount: tc.search}
			cost, err := s.calculateOpenAIRecordUsageCost(t.Context(), result, key, []string{model}, .5, 2, 1, .5, videoTurnTokens(u), "", true)
			require.NoError(t, err)
			require.InDelta(t, 5+float64(tc.search), cost.TotalCost, 1e-10)
			require.InDelta(t, tc.want, cost.ActualCost, 1e-10)
		})
	}
	t.Run("no generated image on gateway", func(t *testing.T) {
		g := &GatewayService{billingService: bs, resolver: resolver}
		result := &ForwardResult{Usage: ClaudeUsage{InputTokens: 2, OutputTokens: 3, ImageOutputTokens: 3}}
		cost := g.calculateRecordUsageCost(t.Context(), result, key, model, .5, 2, nil)
		require.InDelta(t, 5, cost.TotalCost, 1e-10)
		require.InDelta(t, 2.5, cost.ActualCost, 1e-10)
		result.ImageCount = 1
		cost = g.calculateRecordUsageCost(t.Context(), result, key, model, .5, 2, nil)
		require.InDelta(t, 7, cost.ActualCost, 1e-10)
	})
}

func TestReview031VideoAdmission(t *testing.T) {
	dsn := os.Getenv("TEST_VIDEO_PG")
	if dsn == "" {
		t.Skip("requires TEST_VIDEO_PG")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := t.Context()
	_, err = db.ExecContext(ctx, `CREATE TEMP TABLE accounts (
		id bigint, deleted_at timestamptz, status text, platform text, type text,
		schedulable boolean, parent_account_id bigint, auto_pause_on_expired boolean,
		expires_at timestamptz, credentials jsonb, extra jsonb);
		CREATE TEMP TABLE account_groups (account_id bigint, group_id bigint);
		INSERT INTO account_groups VALUES (1,7);
		INSERT INTO accounts (id,status,platform,type,schedulable,auto_pause_on_expired)
		VALUES (1,'active','openai','apikey',true,false)`)
	require.NoError(t, err)
	store := &videoStorage{db: db}
	group, other := int64(7), int64(8)
	for _, tc := range []struct {
		name               string
		credentials, extra map[string]any
		want               bool
	}{
		{"explicit", nil, nil, true},
		{"missing key", map[string]any{"api_key": nil}, nil, false},
		{"blank key", map[string]any{"api_key": " \t "}, nil, false},
		{"no host", map[string]any{"base_url": "https:///v1"}, nil, false},
		{"invalid key", map[string]any{"api_key": true}, nil, false},
		{"image pool", map[string]any{"image_pool_mode": "y"}, nil, false},
		{"numeric image pool", map[string]any{"image_pool_mode": 2}, nil, false},
		{"agent identity", map[string]any{"auth_mode": "agentidentity"}, nil, false},
		{"invalid capabilities", map[string]any{"openai_capabilities": true}, nil, false},
		{"no responses", nil, map[string]any{"openai_responses_supported": false}, false},
		{"legacy", nil, map[string]any{CodexVideoReadBridgeExtraKey: "true"}, false},
		{"empty list", map[string]any{"openai_capabilities": []any{}}, nil, false},
		{"list", map[string]any{"openai_capabilities": []any{" Chat_Completions "}}, nil, true},
		{"map", map[string]any{"openai_capabilities": map[string]any{" CHAT_COMPLETIONS ": true}}, nil, true},
		{"disabled", map[string]any{"openai_capabilities": map[string]any{"chat_completions": false}}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test", "base_url": "https://relay.example"}, Extra: map[string]any{CodexVideoReadBridgeExtraKey: true}}
			for k, v := range tc.credentials {
				a.Credentials[k] = v
			}
			for k, v := range tc.extra {
				a.Extra[k] = v
			}
			creds, err := json.Marshal(a.Credentials)
			require.NoError(t, err)
			extra, err := json.Marshal(a.Extra)
			require.NoError(t, err)
			_, err = db.ExecContext(ctx, `UPDATE pg_temp.accounts SET credentials=$1, extra=$2`, string(creds), string(extra))
			require.NoError(t, err)
			got, err := store.hasVideoAccount(ctx, &group, false, true)
			require.NoError(t, err)
			require.Equal(t, tc.want, got, "upload")
			require.Equal(t, tc.want, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead), "forward")
			got, err = store.hasVideoAccount(ctx, &other, false, true)
			require.NoError(t, err)
			require.False(t, got)
		})
	}
}

func TestReview031InteractionURL(t *testing.T) {
	for _, base := range []string{"https://relay.example/custom", "https://relay.example/custom/v1beta/", "https://relay.example/custom/v1beta/interactions"} {
		got, err := geminiNativeActionURL(base+"?project=a%2Fb#section", "gemini-2.5-flash", "interactions", false)
		require.NoError(t, err)
		require.Equal(t, "https://relay.example/custom/v1beta/interactions?project=a%2Fb", got)
	}
}
