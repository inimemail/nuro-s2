//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAdditionalProviderProtocolAndPlatformIsolation(t *testing.T) {
	account := &Account{
		Platform: PlatformCommandCode, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "fixture"},
		Extra: map[string]any{
			"command_code_model_protocols": map[string]any{"vendor/model": "chat_completions,responses"},
		},
	}
	require.True(t, isOpenAICompatibleRequestPlatformAccount(account, PlatformCommandCode))
	require.False(t, isOpenAICompatibleRequestPlatformAccount(account, PlatformOpenAI))
	require.False(t, isOpenAICompatibleRequestPlatformAccount(account, PlatformCline))
	require.False(t, account.IsOpenAIApiKey())
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityResponses))
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilitySeedance))
	require.Equal(t, APIProtocolAnthropic, account.additionalProviderProtocol("anthropic/claude-example", APIProtocolChatCompletions))
	require.Equal(t, APIProtocolResponses, account.additionalProviderProtocol("vendor/model", APIProtocolResponses))
	require.Equal(t, DefaultCommandCodeAnthropicBaseURL, account.GetAnthropicProtocolBaseURL())
	account.Credentials["api_base_urls"] = map[string]any{APIProtocolAnthropic: "https://relay.example/provider/v1/"}
	require.Equal(t, "https://relay.example/provider", account.GetAnthropicProtocolBaseURL())
	account.Credentials["base_url"] = "https://api.commandcode.ai.example.invalid/provider/v1"
	require.Empty(t, account.additionalProviderOfficialHost())
	require.Equal(t, APIProtocolChatCompletions, account.additionalProviderProtocol("vendor/model", APIProtocolResponses))
}

func TestCommandCodeFixedProtocolAndMultipleRuleProtocols(t *testing.T) {
	account := &Account{Platform: PlatformCommandCode, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"api_key": "fixture", "api_protocol": APIProtocolAdaptive,
		"api_base_urls": map[string]any{
			APIProtocolChatCompletions: "https://chat.example/v1",
			APIProtocolAnthropic:       "https://messages.example/v1",
			APIProtocolResponses:       "https://responses.example/v1",
		},
		"protocol_rules": []any{map[string]any{
			"pattern": "fixture-*", "protocol": APIProtocolResponses,
			"protocols": []any{APIProtocolResponses, APIProtocolChatCompletions},
		}},
	}}
	require.NoError(t, validateAdditionalProviderAccount(account))
	require.Equal(t, APIProtocolChatCompletions, account.additionalProviderProtocol("fixture-model", APIProtocolChatCompletions))
	require.Equal(t, APIProtocolResponses, account.additionalProviderProtocol("fixture-model", APIProtocolAnthropic))
	require.Equal(t, APIProtocolAnthropic, account.additionalProviderProtocol("anthropic/claude-existing", APIProtocolResponses))
	require.Equal(t, APIProtocolResponses, account.additionalProviderProtocol("openai/gpt-existing", APIProtocolResponses))
	require.Equal(t, "https://messages.example", account.GetAnthropicProtocolBaseURL())
	require.Equal(t, "https://responses.example/v1", account.additionalProviderBaseURL(APIProtocolResponses))
	require.NoError(t, NormalizeOpenCodeProtocolRulesCredentials(account.Credentials))
	require.Equal(t, APIProtocolChatCompletions, account.additionalProviderProtocol("fixture-model", APIProtocolChatCompletions))
	account.Credentials["api_protocol"] = APIProtocolAnthropic
	account.Credentials["base_url"] = "https://pinned.example/v1"
	require.Equal(t, APIProtocolAnthropic, account.additionalProviderProtocol("fixture-model", APIProtocolResponses))
	require.Equal(t, "https://pinned.example", account.GetAnthropicProtocolBaseURL())
	require.Empty(t, account.additionalProviderOfficialHost())
	account.Platform = PlatformCline
	require.Error(t, validateAdditionalProviderAccount(account))
}

func TestAdditionalProviderClineWalletIsolation(t *testing.T) {
	account := &Account{
		Platform: PlatformCline, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"pool_mode": true, "model_mapping": map[string]any{"alias": "cline-pass/example"}},
		Extra: map[string]any{modelRateLimitsKey: map[string]any{
			clinePassRateLimitKey: map[string]any{"rate_limit_reset_at": time.Now().Add(time.Hour).Format(time.RFC3339)},
		}},
	}
	require.True(t, account.isModelRateLimitedWithContext(t.Context(), "alias"))
	require.False(t, account.isModelRateLimitedWithContext(t.Context(), "cline-free/example"))
	require.False(t, account.isModelRateLimitedWithContext(t.Context(), "vendor/model"))
	require.True(t, account.IsPoolMode())
	require.False(t, account.IsSchedulableForModel("alias"))
	require.True(t, account.IsSchedulableForModel("cline-free/example"))
	require.True(t, account.IsSchedulableForModel("vendor/model"))
	require.Positive(t, account.GetModelRateLimitRemainingTime("alias"))
}

type additionalProviderLimitRecorder struct {
	AccountRepository
	scope string
	until time.Time
}

func (r *additionalProviderLimitRecorder) SetAdditionalProviderModelRateLimit(_ context.Context, _ *Account, scope string, until time.Time, _ string, _ []byte) error {
	r.scope = scope
	r.until = until
	return nil
}

func TestAdditionalProviderFailuresRespectWalletAndModelBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, platform, model, body, scope string
		status                             int
		minCooldown                        time.Duration
	}{
		{"inference cap on pay as you go", PlatformCline, "vendor/model", `{"error":{"code":"INFERENCE_CAP_ERROR"}}`, clineCreditsRateLimitKey, 429, time.Minute},
		{"provider status does not hide nested spend code", PlatformCline, "cline-pass/example", `{"error":{"code":"WRAPPER","details":{"code":"SPEND_LIMIT_EXCEEDED"}}}`, clinePassRateLimitKey, 402, time.Minute},
		{"free model has its own reset", PlatformCline, "cline-free/example", `{"error":{"details":{"message":"Free limit reached on model example. Try again in 3h 20m."}}}`, "cline-free/example", 400, 3 * time.Hour},
		{"payment error on free model leaves both wallets available", PlatformCline, "cline-free/example", `{"error":{"code":"insufficient_credits"}}`, "", 402, 0},
		{"organization model limit", PlatformCommandCode, "vendor/model", `{"error":{"message":"You've reached the $10.00/mo spending limit your organization set for GLM-5. It resets in 3 days."}}`, "vendor/model", 400, 71 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &additionalProviderLimitRecorder{}
			svc := &OpenAIGatewayService{rateLimitService: &RateLimitService{accountRepo: repo}}
			account := &Account{Platform: tc.platform, Type: AccountTypeAPIKey, Credentials: map[string]any{"pool_mode": true}}
			require.True(t, svc.shouldFailoverOpenAIAccountResponse(t.Context(), account, tc.status, "", []byte(tc.body)))
			decision := svc.classifyOpenAIPoolFailover(t.Context(), account, tc.status, "", []byte(tc.body))
			require.True(t, decision.SkipSoftCooldown)
			require.False(t, decision.RetryableOnSameAccount)
			require.False(t, svc.handleOpenAIAccountUpstreamError(t.Context(), account, tc.status, nil, []byte(tc.body), tc.model))
			require.Equal(t, tc.scope, repo.scope)
			if tc.scope != "" {
				require.GreaterOrEqual(t, time.Until(repo.until), tc.minCooldown)
			}
		})
	}

	account := &Account{Platform: PlatformCommandCode, Type: AccountTypeAPIKey}
	svc := &OpenAIGatewayService{}
	body := []byte(`{"error":{"message":"Invalid argument containing spending limit"}}`)
	require.False(t, svc.shouldFailoverOpenAIAccountResponse(t.Context(), account, http.StatusBadRequest, "", body))
	account.Credentials = map[string]any{"base_url": "https://relay.example/v1"}
	body = []byte(`{"error":{"message":"You've reached your 5-hour usage limit."}}`)
	require.False(t, svc.shouldFailoverOpenAIAccountResponse(t.Context(), account, http.StatusBadRequest, "", body))
}

func TestAdditionalProviderResponsesQuotaFailureIsScopedBeforeFailover(t *testing.T) {
	setGinTestMode()
	body := []byte(`{"model":"vendor/model","input":"hello","stream":false}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"error":{"code":"INFERENCE_CAP_ERROR"}}`)),
	}}
	repo := &additionalProviderLimitRecorder{}
	svc := &OpenAIGatewayService{
		cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream,
		rateLimitService: &RateLimitService{accountRepo: repo},
	}
	account := &Account{Platform: PlatformCline, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture", "pool_mode": true}}
	_, err := svc.Forward(t.Context(), c, account, body)
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.True(t, IsAdditionalProviderQuotaFailure(account, failover))
	require.False(t, IsAdditionalProviderQuotaFailure(&Account{Platform: PlatformOpenAI}, failover))
	require.True(t, failover.SkipPoolSoftCooldown)
	require.False(t, failover.RetryableOnSameAccount)
	require.Equal(t, clineCreditsRateLimitKey, repo.scope)
}

func TestAdditionalProviderClineResponsesPreservesUpstreamUsage(t *testing.T) {
	setGinTestMode()
	body := []byte(`{"model":"public-alias","input":"hello","stream":false}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"id":"chatcmpl_fixture","model":"cline-pass/example","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)),
	}}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := &Account{Platform: PlatformCline, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"api_key": "fixture", "model_mapping": map[string]any{"account-model": "cline-pass/example"},
	}}
	ctx := WithResolvedUpstreamModel(t.Context(), "account-model")
	require.Equal(t, "account-model", AdditionalProviderRoutingModel(ctx, PlatformCline, "public-alias"))
	require.Equal(t, "public-alias", AdditionalProviderRoutingModel(ctx, PlatformOpenAI, "public-alias"))
	result, err := svc.Forward(ctx, c, account, body)
	require.NoError(t, err)
	require.Equal(t, DefaultClineBaseURL+"/chat/completions", upstream.lastReq.URL.String())
	require.True(t, HTTPUpstreamRedirectsDisabled(upstream.lastReq.Context()))
	require.Equal(t, "Bearer fixture", upstream.lastReq.Header.Get("Authorization"))
	require.Equal(t, "cline-pass/example", gjson.GetBytes(upstream.lastBody, "model").String())
	require.Equal(t, "public-alias", result.Model)
	require.Equal(t, "cline-pass/example", result.BillingModel)
	require.Equal(t, "cline-pass/example", result.UpstreamModel)
	require.Equal(t, "public-alias", account.GetMappedModel("public-alias"))
	require.Equal(t, 3, result.Usage.InputTokens)
	require.Equal(t, 2, result.Usage.OutputTokens)
	require.Equal(t, "public-alias", gjson.Get(rec.Body.String(), "model").String())
	require.Equal(t, "ok", gjson.Get(rec.Body.String(), "output.0.content.0.text").String())
}

type additionalProviderFixture struct {
	HTTPUpstream
	responses map[string]string
	paths     []string
}

func (f *additionalProviderFixture) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	path := req.URL.RequestURI()
	f.paths = append(f.paths, path)
	body, ok := f.responses[path]
	if !ok {
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestAdditionalProviderCommandCodeCreditsAndPeriod(t *testing.T) {
	reset := "2026-12-30T00:00:00Z"
	upstream := &additionalProviderFixture{responses: map[string]string{
		"/alpha/whoami": `{"org":{"id":"organization"}}`,
		"/alpha/billing/credits?orgId=organization":                              `{"credits":{"monthlyCredits":4,"purchasedCredits":"3.5","freeCredits":1},"windowLimits":{"limited":true,"fiveHour":{"used":2,"cap":4}}}`,
		"/alpha/billing/subscriptions?orgId=organization":                        `{"data":{"planId":"individual-pro","currentPeriodStart":"2026-12-01T00:00:00Z","currentPeriodEnd":"` + reset + `"}}`,
		"/alpha/usage/summary?orgId=organization&since=2026-12-01T00%3A00%3A00Z": `{"totalCost":8,"totalMonthlyCredits":4}`,
	}}
	account := &Account{Platform: PlatformCommandCode, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture"}}
	p := additionalProviderProbe{upstream: upstream, account: account}
	balance, purchased, tiers, plan, err := p.commandCodeUsage(t.Context(), true)
	require.NoError(t, err)
	require.Equal(t, 8.5, balance)
	require.Equal(t, 3.5, purchased)
	require.Equal(t, "individual-pro", plan)
	require.Equal(t, []CNQuotaTier{{Window: "5h", UsedPercent: 50}, {Window: "monthly", UsedPercent: 50, ResetAt: reset}}, tiers)
}

func TestAdditionalProviderClineRejectsCustomOriginBeforeFetching(t *testing.T) {
	upstream := &additionalProviderFixture{}
	account := &Account{Platform: PlatformCline, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "relay-only", "base_url": "https://relay.example/v1"}}
	p := additionalProviderProbe{upstream: upstream, account: account}
	_, err := p.clineBalance(t.Context())
	require.Error(t, err)
	require.Empty(t, upstream.paths)
}

func TestAdditionalProviderProbeDoesNotShareRotatedCredentialsOrBypassProxy(t *testing.T) {
	proxyID := int64(1)
	account := &Account{Platform: PlatformCline, Type: AccountTypeAPIKey, ID: 10, ProxyID: &proxyID,
		Credentials: map[string]any{"api_key": "old-fixture-key"}}
	key := additionalProviderProbeFlightKey("cline:10", account)
	require.NotContains(t, key, "old-fixture-key")
	require.Equal(t, key, additionalProviderProbeFlightKey("cline:10", account))
	rotated := *account
	rotated.Credentials = map[string]any{"api_key": "new-fixture-key"}
	require.NotEqual(t, key, additionalProviderProbeFlightKey("cline:10", &rotated))
	rotated.ProxyID = nil
	require.NotEqual(t, additionalProviderProbeFlightKey("cline:10", account), additionalProviderProbeFlightKey("cline:10", &rotated))

	upstream := &additionalProviderFixture{}
	quota := &CNProviderQuotaService{httpUpstream: upstream}
	_, err := quota.queryAdditionalProviderUsage(t.Context(), account)
	require.ErrorContains(t, err, "Account proxy is unavailable")
	balance := &CNProviderBalanceService{httpUpstream: upstream}
	_, err = balance.queryAdditionalProviderBalance(t.Context(), account)
	require.ErrorContains(t, err, "Account proxy is unavailable")
	require.Empty(t, upstream.paths)
}

func TestAdditionalProviderClineReadsBalanceAndPlanWindows(t *testing.T) {
	upstream := &additionalProviderFixture{responses: map[string]string{
		"/api/v1/users/me":                   `{"success":true,"data":{"id":"fixture-user"}}`,
		"/api/v1/users/fixture-user/balance": `{"success":true,"data":{"balance":4250000}}`,
		"/api/v1/users/me/plan/usage-limits": `{"success":true,"data":{"limits":[{"type":"five_hour","percentUsed":25},{"type":"monthly","percentUsed":50,"resetsAt":"2026-12-30T00:00:00Z"}]}}`,
	}}
	account := &Account{Platform: PlatformCline, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture"}}
	probe := additionalProviderProbe{upstream: upstream, account: account}
	balance, err := probe.clineBalance(t.Context())
	require.NoError(t, err)
	require.Equal(t, 4.25, balance)
	tiers, subscribed, err := probe.clineWindows(t.Context())
	require.NoError(t, err)
	require.True(t, subscribed)
	require.Equal(t, []CNQuotaTier{{Window: "5h", UsedPercent: 25}, {Window: "monthly", UsedPercent: 50, ResetAt: "2026-12-30T00:00:00Z"}}, tiers)
}

func TestAdditionalProviderModelSyncAndMonitorEndpoints(t *testing.T) {
	svc := &AccountTestService{cfg: rawChatCompletionsTestConfig()}
	for _, tc := range []struct {
		platform, model, baseURL, monitorPath, authHeader string
	}{
		{PlatformCommandCode, "anthropic/claude-sonnet-4-6", DefaultCommandCodeBaseURL, "/provider/v1/messages", "x-api-key"},
		{PlatformCommandCode, "gpt-5.4", DefaultCommandCodeBaseURL, "/provider/v1/chat/completions", "Authorization"},
		{PlatformCline, "deepseek/deepseek-v4-flash", DefaultClineBaseURL, "/api/v1/chat/completions", "Authorization"},
	} {
		account := &Account{Platform: tc.platform, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture"}}
		req, err := svc.buildUpstreamModelsRequest(t.Context(), account)
		require.NoError(t, err)
		require.Equal(t, tc.baseURL+"/models", req.URL.String())
		require.Equal(t, "Bearer fixture", req.Header.Get("Authorization"))
		adapter, prefix := additionalProviderMonitorAdapter(tc.platform, "https://"+req.URL.Host, tc.model, providerAdapters[tc.platform])
		require.Equal(t, tc.monitorPath, prefix+adapter.buildPath(tc.model))
		require.NotEmpty(t, adapter.buildHeaders("fixture")[tc.authHeader])
	}
	_, prefix := additionalProviderMonitorAdapter(PlatformCline, "https://relay.example", "model", providerAdapters[PlatformCline])
	require.Empty(t, prefix)
}

func TestAdditionalProviderAvailableModelsUseOnlyTheRequestedPlatform(t *testing.T) {
	groupID := int64(15)
	repo := &modelsListAccountRepoStub{byGroup: map[int64][]Account{
		groupID: {
			{Platform: PlatformCommandCode, Extra: map[string]any{"command_code_model_protocols": map[string]any{"vendor/model": "chat_completions"}}},
			{Platform: PlatformCline, Credentials: map[string]any{"model_mapping": map[string]any{"pass-alias": "cline-pass/example"}}, Extra: map[string]any{"cline_model_ids": []any{"vendor/ignored"}}},
			{Platform: PlatformCline, Extra: map[string]any{"cline_model_ids": []any{"vendor/synced-model"}}},
		},
	}}
	gateway := &GatewayService{accountRepo: repo}
	require.Equal(t, []string{"vendor/model"}, gateway.GetAvailableModels(t.Context(), &groupID, PlatformCommandCode))
	require.Equal(t, []string{"pass-alias", "vendor/synced-model"}, gateway.GetAvailableModels(t.Context(), &groupID, PlatformCline))
}

type additionalProviderBusyBucketCache struct{ SchedulerCache }

func (additionalProviderBusyBucketCache) TryLockBucket(context.Context, SchedulerBucket, time.Duration) (bool, error) {
	return false, nil
}

type additionalProviderOutboxFixture struct {
	SchedulerOutboxRepository
	events []SchedulerOutboxEvent
}

func (f additionalProviderOutboxFixture) ListAfter(_ context.Context, afterID int64, _ int) ([]SchedulerOutboxEvent, error) {
	if afterID > 0 {
		return nil, nil
	}
	return f.events, nil
}

func TestAdditionalProviderBucketContentionKeepsRepairsWithoutBlockingOutbox(t *testing.T) {
	events := []SchedulerOutboxEvent{
		{ID: 1, EventType: SchedulerOutboxEventAccountChanged, Payload: map[string]any{
			"deleted_provider_platform": PlatformCline, "group_ids": []any{42},
		}},
		{ID: 2, EventType: SchedulerOutboxEventAccountChanged},
	}
	cache := additionalProviderSchedulerCache{SchedulerCache: additionalProviderBusyBucketCache{}}
	outbox := additionalProviderSchedulerOutbox{
		SchedulerOutboxRepository: additionalProviderOutboxFixture{events: events},
		snapshot:                  &SchedulerSnapshotService{cache: cache},
	}
	loaded, err := outbox.ListAfter(t.Context(), 0, 200)
	require.NoError(t, err)
	require.Equal(t, events, loaded)
	require.Contains(t, outbox.pendingBuckets, batchSeenKey{42, PlatformCline})
	loaded, err = outbox.ListAfter(t.Context(), 2, 200)
	require.NoError(t, err)
	require.Empty(t, loaded)
	require.Contains(t, outbox.pendingBuckets, batchSeenKey{42, PlatformCline})
}
