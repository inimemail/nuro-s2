package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestCodexVideoReadBridgeAccountOverridePrecedence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		global bool
		extra  map[string]any
		want   bool
	}{
		{name: "account enable over global off", global: false, extra: map[string]any{featureKeyCodexVideoReadBridge: true}, want: true},
		{name: "account disable over global on", global: true, extra: map[string]any{featureKeyCodexVideoReadBridge: false}, want: false},
		{name: "legacy alias", global: false, extra: map[string]any{CodexVideoReadBridgeLegacyExtraKey: true}, want: true},
		{name: "null clears aliases", global: false, extra: map[string]any{featureKeyCodexVideoReadBridge: nil, CodexVideoReadBridgeLegacyExtraKey: true}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{CodexVideoReadBridgeEnabled: tc.global}}}
			account := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: tc.extra}
			if got := svc.IsCodexVideoReadBridgeEnabled(context.Background(), account, nil); got != tc.want {
				t.Fatalf("enabled = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCodexVideoReadBridgeExcludesNonOpenAIAndReadsChannelOverride(t *testing.T) {
	if got := (&Account{Platform: PlatformAnthropic, Type: AccountTypeOAuth, Extra: map[string]any{featureKeyCodexVideoReadBridge: true}}).CodexVideoReadBridgeOverride(); got != nil {
		t.Fatalf("non-OpenAI account override = %v, want nil", *got)
	}
	channel := &Channel{FeaturesConfig: map[string]any{featureKeyCodexVideoReadBridge: map[string]any{PlatformOpenAI: false}}}
	if got := channel.CodexVideoReadBridgeOverride(PlatformOpenAI); got == nil || *got {
		t.Fatalf("channel override = %v, want false", got)
	}
}

func TestCodexVideoTurnPayloadPreservesStrongIsolation(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{"upstream_strong_isolation_enabled": true},
	}
	body := []byte(`{"model":"gpt-5.4","input":[{"role":"user","content":[{"type":"input_text","text":"Inspect the clip"}]}],"tools":[],"prompt_cache_key":"video-cache-key","store":true,"conversation_id":"client-conversation","session_id":"client-session","previous_response_id":"resp_previous","client_metadata":{"session_id":"client-session","x-codex-turn-state":"client-state"}}`)

	prepared, cacheKey, _, _, err := svc.prepareOpenAIVideoTurnPayload(
		context.Background(), nil, account, body, "gpt-5.4", "gpt-5.4", "gpt-5.4", true,
	)
	if err != nil {
		t.Fatalf("prepareOpenAIVideoTurnPayload returned error: %v", err)
	}
	for _, field := range []string{"conversation_id", "session_id", "previous_response_id", "client_metadata"} {
		if got := gjson.GetBytes(prepared, field); got.Exists() {
			t.Errorf("strong-isolated payload retained %s = %s", field, got.Raw)
		}
	}
	if got := gjson.GetBytes(prepared, "store"); !got.Exists() || !got.IsBool() || got.Bool() {
		t.Errorf("store = %s, want false", got.Raw)
	}
	if got := gjson.GetBytes(prepared, "prompt_cache_key").String(); got != "video-cache-key" || cacheKey != "video-cache-key" {
		t.Errorf("prompt cache key changed, body=%q return=%q", got, cacheKey)
	}
}

func TestCodexVideoHTTPUsesOpenAIMediaProfile(t *testing.T) {
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader("ok")),
	}}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	req := httptest.NewRequest(http.MethodPost, "https://chatgpt.com/backend-api/files", nil)
	resp, err := svc.doOpenAIVideoDirectHTTP(req, "", &Account{ID: 1})
	if err != nil {
		t.Fatalf("doOpenAIVideoDirectHTTP returned error: %v", err)
	}
	if resp != upstream.resp {
		t.Fatal("doOpenAIVideoDirectHTTP returned a different response")
	}
	if got := HTTPUpstreamProfileFromContext(upstream.lastReq.Context()); got != HTTPUpstreamProfileOpenAIMedia {
		t.Fatalf("HTTP upstream profile = %q, want %q", got, HTTPUpstreamProfileOpenAIMedia)
	}
}

func TestOpenAIVideoDrainBeginsOnDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, disconnect := context.WithCancel(t.Context())
		ctx, stop := openAIVideoTurnContext(parent, 30*time.Second)
		defer stop()
		time.Sleep(2 * time.Minute)
		disconnect()
		synctest.Wait()
		time.Sleep(29 * time.Second)
		if ctx.Err() != nil {
			t.Fatal("active inference or billing grace was cut short")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if ctx.Err() == nil {
			t.Fatal("disconnected turn exceeded grace period")
		}
	})
}

func TestOpenAIVideoTurnFirstCompleteTerminalWins(t *testing.T) {
	complete := "event: response.completed\r\ndata: {\"response\":\r\ndata: {\"model\":\"gpt-5.4\",\"usage\":{\"input_tokens\":7},\"output\":[]}}\r\n\r\n"
	extra := "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":99}}}\n\n"
	raw, err := readOpenAIVideoTurnResponseBody(strings.NewReader(complete+extra), true, 4096, nil)
	if err != nil || string(raw) != complete {
		t.Fatalf("invalid frame boundary %q %v", raw, err)
	}
	svc := &OpenAIGatewayService{}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	beginUpstreamResponseModelObservation(c).ObserveOpenAI([]byte(`{"model":"old","service_tier":"flex"}`), "")
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}}
	_, usage, ok, tier, err := svc.extractOpenAIVideoTurnResponseJSON(c, resp, &Account{}, raw, "gpt-5.4", nil, true)
	if err != nil || !ok || usage.InputTokens != 7 || tier != "" {
		t.Fatalf("usage=%+v tier=%s err=%v", usage, tier, err)
	}
	if _, _, ok := svc.extractPartialOpenAIVideoTurnUsage(c, nil, []byte(strings.TrimSpace(extra)), true); ok {
		t.Fatal("unterminated event counted")
	}
	if _, _, _, _, err := svc.extractOpenAIVideoTurnResponseJSON(c, resp, &Account{}, []byte("data: {\"type\":\"error\",\"message\":\"failed\"}\n\n"+extra), "", nil, true); err == nil {
		t.Fatal("error event replaced by later success")
	}
}

func TestCodexVideoReadBridgeTwoTurns(t *testing.T) {
	reply := func(status int, body string) *http.Response {
		header := http.Header{"Content-Type": {"application/json"}}
		if strings.HasPrefix(body, "data:") {
			header.Set("Content-Type", "text/event-stream")
			body += "\n\n"
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}
	}
	const request = `{"model":"client-model","service_tier":"priority","tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_text","text":"Describe the clip"},{"type":"input_video_reference","execution":"server","file_id":"file-control"}]}]}`
	const first = `data: {"type":"response.completed","response":{"id":"resp_a","model":"gpt-5.4","status":"completed","service_tier":"flex","usage":{"input_tokens":10,"output_tokens":3},"output":[{"id":"fc_1","type":"function_call","call_id":"call_video","name":"video_read","arguments":"{\"start\":0,\"end\":1,\"fps\":1}"}]}}`
	const second = `data: {"type":"response.completed","response":{"id":"resp_b","model":"gpt-5.4","status":"completed","usage":{"input_tokens":21,"output_tokens":4},"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"A red frame"}]}]}}`
	const frames = `{"jsonrpc":"2.0","id":1,"result":{"isError":false,"content":[{"type":"image","mimeType":"image/png","data":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC"}]}}`
	for _, mode := range []string{"success", "moderated", "disconnect", "interrupted", "cancelled", "httpFailed", "httpEmpty", "nestedSSE", "invalidUsage", "overflowUsage"} {
		t.Run(mode, func(t *testing.T) {
			init := reply(200, `{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":"2025-06-18"}}`)
			init.Header.Set("Mcp-Session-Id", "sample")
			last := reply(200, second)
			if mode == "interrupted" {
				last = reply(200, `data: {"type":"response.in_progress","response":{"usage":{"input_tokens":9}}}`)
			}
			if mode == "cancelled" {
				last = reply(200, `data: {"type":"response.cancelled","usage":{"input_tokens":99},"response":{"usage":{"input_tokens":9}}}`)
			}
			switch mode {
			case "httpFailed":
				last = reply(502, `{"type":"response.failed","usage":{"input_tokens":99},"response":{"id":"resp_failed","status":"failed","usage":{"input_tokens":9,"output_tokens":1}}}`)
			case "httpEmpty":
				last = reply(502, `{"error":{"message":"temporary failure"}}`)
			case "invalidUsage":
				last = reply(200, strings.Replace(second, `"output_tokens":4`, `"output_tokens":-1`, 1))
			case "overflowUsage":
				last = reply(200, strings.Replace(second, `"input_tokens":21`, `"input_tokens":9223372036854775807`, 1))
			case "nestedSSE":
				last = reply(200, strings.Replace(second, `"response":`, `"data":{"response":`, 1)+"}")
			}
			up := &httpUpstreamRecorder{responses: []*http.Response{
				reply(200, `{"file_id":"file_uploaded","status":"success","upload_url":"https://upload.blob.core.windows.net/staging/clip.mp4?sig=test"}`),
				reply(201, ""), reply(200, `{"status":"success","download_url":"https://files.oaiusercontent.com/clip.mp4"}`), reply(200, first), init, reply(202, ""), reply(200, frames), reply(204, ""), last,
			}}
			svc := &OpenAIGatewayService{httpUpstream: up, cfg: &config.Config{Gateway: config.GatewayConfig{CodexVideoReadBridgeEnabled: true}}}
			acc := &Account{ID: 123, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"chatgpt_account_id": "sample", "access_token": "test", "upstream_strong_isolation_enabled": true, "chatgpt_account_is_fedramp": true}}
			acc.Extra = map[string]any{codexFingerprintModeExtraKey: "full", codexFingerprintSeedExtraKey: newCodexFingerprintSeed()}
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := openaivideo.WithFile(WithResolvedUpstreamModel(parent, "gpt-5.4"), "file-control", []byte("clip"))
			ctx = openaivideo.WithFrameModerator(ctx, func(_ context.Context, frames []string) error {
				if len(frames) != 1 {
					t.Fatalf("expected a single frame, got %d", len(frames))
				}
				if mode == "moderated" {
					return openaivideo.NewModerationError(403, "blocked")
				}
				if mode == "disconnect" {
					cancel()
				}
				return nil
			})
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequestWithContext(ctx, "POST", "/v1/responses", strings.NewReader(request))
			result, err := svc.Forward(ctx, c, acc, []byte(request))
			if result == nil || len(result.TurnUsages) == 0 {
				t.Fatalf("missing first usage after %d requests, err %v, response %s", len(up.requests), err, w.Body.String())
			}
			if result.AttemptID == "" {
				t.Error("video usage missing mandatory settlement attempt ID")
			}
			if store := svc.VideoStore(); store.WorkingUsed() != 0 || store.ActiveReads() != 0 {
				t.Error("video working memory or active slot retained")
			}
			if result.TurnUsages[0].BillingServiceTier != "flex" {
				t.Fatalf("first turn tier %+v", result.TurnUsages[0])
			}
			if mode == "moderated" || mode == "disconnect" {
				if err == nil || len(up.requests) != 8 || result.Usage.InputTokens != 10 || (mode == "moderated" && w.Code != 403) || (mode == "disconnect" && !result.ClientDisconnect) {
					t.Fatalf("unexpected continuation, calls=%d usage=%+v error=%v", len(up.requests), result.Usage, err)
				}
				return
			}
			if mode == "httpEmpty" || mode == "httpFailed" || mode == "invalidUsage" || mode == "overflowUsage" {
				wantTurns, wantInput, wantOutput := 1, 10, 3
				if mode == "httpFailed" {
					wantTurns, wantInput, wantOutput = 2, 19, 4
				}
				if err == nil || result.Usage.usageInvalid || len(up.requests) != 9 || len(result.TurnUsages) != wantTurns || result.Usage.InputTokens != wantInput || result.Usage.OutputTokens != wantOutput {
					t.Fatalf("failed turn settlement: calls=%d turns=%d usage=%+v err=%v", len(up.requests), len(result.TurnUsages), result.Usage, err)
				}
				return
			}
			if len(up.requests) != 9 || len(result.TurnUsages) != 2 || result.TurnUsages[1].BillingServiceTier != "priority" {
				t.Fatalf("calls=%d turns=%+v error=%v", len(up.requests), result.TurnUsages, err)
			}
			if mode == "cancelled" {
				if !openaivideo.IsAccountNeutralError(err) || result.TerminalEventType != "response.cancelled" || result.Usage.InputTokens != 19 {
					t.Fatalf("cancelled turn lost usage or health status: usage=%+v terminal=%q err=%v", result.Usage, result.TerminalEventType, err)
				}
				return
			}
			if mode == "interrupted" {
				if err == nil || result.Usage.InputTokens != 19 {
					t.Fatalf("partial usage=%+v, err=%v", result.Usage, err)
				}
				return
			}
			if err != nil || result.Usage.InputTokens != 31 || result.Usage.OutputTokens != 7 || gjson.Get(w.Body.String(), "usage.input_tokens").Int() != 31 || gjson.Get(w.Body.String(), "model").String() != "client-model" {
				t.Fatalf("usage=%+v err=%v response=%s", result.Usage, err, w.Body.String())
			}
			for _, idx := range []int{3, 8} {
				req := up.requests[idx]
				data, _ := io.ReadAll(req.Body)
				if req.URL.String() != chatgptCodexURL || req.Header.Get("X-OpenAI-FedRAMP") != "true" || gjson.GetBytes(data, "model").String() != "gpt-5.4" || gjson.GetBytes(data, "client_metadata").Exists() || strings.Contains(string(data), "file-control") {
					t.Fatalf("invalid outbound turn %d: %s", idx, data)
				}
			}
		})
	}
}

func TestCodexVideoReadBillingModes(t *testing.T) {
	turns := []OpenAIUsage{
		{InputTokens: 100, OutputTokens: 10, BillingServiceTier: "priority", HasBillingServiceTier: true},
		{InputTokens: 200, OutputTokens: 10, BillingServiceTier: "default", HasBillingServiceTier: true},
	}
	bs := NewBillingService(&config.Config{}, nil)
	svc := &OpenAIGatewayService{billingService: bs}
	key := &APIKey{Group: &Group{ID: 1}}
	cost, err := svc.calculateOpenAIRecordUsageCost(t.Context(), &OpenAIForwardResult{TurnUsages: turns}, key, []string{"unpriced-model-alias", "gpt-5.4"}, 2, 1, 1, 1, UsageTokens{}, "priority", true)
	if err != nil || cost == nil || cost.ActualCost < 0.002899999 || cost.ActualCost > 0.002900001 {
		t.Fatalf("expected each turn at its own tier with 2x multiplier: %+v, %v", cost, err)
	}
	cs := &ChannelService{}
	cs.cache.Store(&channelCache{
		loadedAt: time.Now(),
		pricingByGroupModel: map[channelModelKey]*ChannelModelPricing{
			{groupID: 1, model: "gpt-5.4"}: {BillingMode: BillingModePerRequest, PerRequestPrice: new(0.05)},
		},
		channelByGroupID: map[int64]*Channel{1: {ID: 1, Status: StatusActive}},
		groupPlatform:    map[int64]string{1: ""},
	})
	svc.resolver = NewModelPricingResolver(cs, bs)
	cost, err = svc.calculateOpenAIVideoTurnCosts(t.Context(), key, "gpt-5.4", 2, turns, "", "", true)
	if err != nil || cost == nil || cost.TotalCost != 0.05 || cost.ActualCost != 0.10 {
		t.Fatalf("expected one request, got %+v, %v", cost, err)
	}
}

func TestVideoHonorsChannelBillingSource(t *testing.T) {
	cs := &ChannelService{}
	cs.cache.Store(&channelCache{loadedAt: time.Now(), pricingByGroupModel: map[channelModelKey]*ChannelModelPricing{
		{groupID: 1, model: "client-alias"}: {BillingMode: BillingModePerRequest, PerRequestPrice: new(0.08)},
	}, channelByGroupID: map[int64]*Channel{1: {ID: 1, Status: StatusActive}}, groupPlatform: map[int64]string{1: ""}})
	bs := NewBillingService(&config.Config{}, nil)
	svc := &OpenAIGatewayService{billingService: bs, resolver: NewModelPricingResolver(cs, bs)}
	key := &APIKey{Group: &Group{ID: 1}}
	turns := []OpenAIUsage{{TurnModel: "gpt-5.4", InputTokens: 100, OutputTokens: 10}, {TurnModel: "gpt-5.4", InputTokens: 200, OutputTokens: 10}}
	result := &OpenAIForwardResult{BillingModel: "gpt-5.4", TurnUsages: turns}
	cost, err := svc.calculateOpenAIRecordUsageCost(t.Context(), result, key, []string{"client-alias", "gpt-5.4"}, 2, 1, 1, 1, UsageTokens{}, "", true)
	if err != nil || cost == nil || cost.ActualCost != 0.16 {
		t.Fatalf("requested model price was ignored: %+v %v", cost, err)
	}
	if turns[0].TurnModel != "gpt-5.4" {
		t.Fatal("provider audit mutated by pricing")
	}
	for _, order := range []bool{false, true} {
		mixed := []OpenAIUsage{{TurnModel: "client-alias", InputTokens: 200}, {TurnModel: "gpt-5.4", InputTokens: 100, OutputTokens: 10}}
		if order {
			mixed[0], mixed[1] = mixed[1], mixed[0]
		}
		cost, err = svc.calculateOpenAIVideoTurnCosts(t.Context(), key, "client-alias", 2, mixed, "", "", true)
		if err != nil || cost == nil || cost.ActualCost <= 0.16 {
			t.Fatalf("token costs lost on mixed turns: %+v %v", cost, err)
		}
	}
}
