package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestForwardAlphaSearchOAuthPreservesWire(t *testing.T) {
	setGinTestMode()
	body := []byte(`{
		"id":"search-session",
		"model":"gpt-5.6-sol",
		"reasoning":{"effort":"max","context":"all_turns"},
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"latest news"}]}],
		"commands":{"search_query":[{"q":"OpenAI news","recency":1}]},
		"settings":{"allowed_callers":["direct"],"external_web_access":true},
		"max_output_tokens":2000,
		"future_field":{"keep":true}
	}`)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search?feature=standalone", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("User-Agent", codexCLIUserAgent)
	c.Request.Header.Set("Originator", "codex_cli_rs")
	c.Request.Header.Set("Version", "0.144.1")

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"encrypted_output":"ciphertext","output":"search result"}`)),
	}}
	service := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	account := &Account{
		ID:          42,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Concurrency: 1,
		Credentials: map[string]any{
			"access_token":       "oauth-token",
			"chatgpt_account_id": "chatgpt-account",
		},
	}

	result, err := service.ForwardAlphaSearch(context.Background(), c, account, body)

	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 1, result.WebSearchCalls)
	require.Equal(t, "gpt-5.6-sol", result.Model)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.JSONEq(t, `{"encrypted_output":"ciphertext","output":"search result"}`, recorder.Body.String())
	require.Equal(t, chatgptCodexAlphaSearchURL+"?feature=standalone", upstream.lastReq.URL.String())
	require.Equal(t, "chatgpt.com", upstream.lastReq.Host)
	require.Equal(t, "Bearer oauth-token", upstream.lastReq.Header.Get("Authorization"))
	require.Equal(t, "chatgpt-account", upstream.lastReq.Header.Get("chatgpt-account-id"))
	require.Equal(t, "application/json", upstream.lastReq.Header.Get("Accept"))
	require.Equal(t, "0.144.1", upstream.lastReq.Header.Get("Version"))
	require.Empty(t, upstream.lastReq.Header.Get("OpenAI-Beta"))
	require.JSONEq(t, string(body), string(upstream.lastBody))
}

func TestForwardAlphaSearchUsesCustomAPIKeyUpstream(t *testing.T) {
	setGinTestMode()
	body := []byte(`{"id":"search-session","model":"gpt-5.6-sol","commands":{"search_query":[{"q":"news"}]}}`)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/alpha/search", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusBadRequest,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"endpoint unsupported"}}`)),
	}}
	service := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	account := &Account{
		ID:       7,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":  "sk-test",
			"base_url": "https://compat.example/v4",
			"model_mapping": map[string]any{
				"gpt-5.6-sol": "upstream-5.6",
			},
		},
	}

	result, err := service.ForwardAlphaSearch(context.Background(), c, account, body)

	require.Nil(t, result)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.Equal(t, http.StatusBadRequest, failoverErr.StatusCode)
	require.Equal(t, "https://compat.example/v4/alpha/search", upstream.lastReq.URL.String())
	require.Equal(t, "upstream-5.6", gjson.GetBytes(upstream.lastBody, "model").String())
	require.False(t, c.Writer.Written())
	require.Empty(t, recorder.Body.String())
}

func TestIsOpenAIAlphaSearchAccountEligibleAllowsOfficialDefaultAPIKeyURL(t *testing.T) {
	account := &Account{
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test"},
	}

	require.True(t, IsOpenAIAlphaSearchAccountEligible(account))
	account.Credentials["base_url"] = "https://api.openai.com/v1"
	require.True(t, IsOpenAIAlphaSearchAccountEligible(account))
	account.Credentials["base_url"] = "https://compat.example/v1"
	require.True(t, IsOpenAIAlphaSearchAccountEligible(account))
}

func TestAlphaSearchCapabilityAllowsCustomUpstreamBeforeSchedulerAcquire(t *testing.T) {
	official := &Account{
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test", "openai_capabilities": []any{"chat_completions"}},
	}
	custom := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":             "sk-test",
			"base_url":            "https://compat.example/v1",
			"openai_capabilities": []any{"chat_completions"},
		},
	}

	require.True(t, official.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAlphaSearch))
	require.True(t, custom.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAlphaSearch))
}

func TestForwardAlphaSearchUnsafeCustomURLFailsOverWithoutLeakingURL(t *testing.T) {
	setGinTestMode()
	body := []byte(`{"model":"gpt-5.6-sol","commands":{}}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", bytes.NewReader(body))
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = true
	cfg.Security.URLAllowlist.UpstreamHosts = []string{"approved.example"}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: &httpUpstreamRecorder{}}
	account := &Account{
		ID: 71, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://private.invalid/v1"},
	}

	result, err := svc.ForwardAlphaSearch(context.Background(), c, account, body)
	require.Nil(t, result)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.Empty(t, failoverErr.ResponseBody)
	require.NotContains(t, err.Error(), "private.invalid")
}

func TestForwardAlphaSearchRaceDoesNotRetryURLConfigurationFailure(t *testing.T) {
	setGinTestMode()
	body := []byte(`{"model":"gpt-5.6-sol","commands":{}}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", bytes.NewReader(body))
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = true
	cfg.Security.URLAllowlist.UpstreamHosts = []string{"approved.example"}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: &httpUpstreamRecorder{}}
	account := &Account{
		ID: 72, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":                              "sk-test",
			"pool_mode":                            true,
			"base_url":                             "https://private.invalid/v1",
			"upstream_concurrency_race_enabled":    true,
			"upstream_concurrency_race_http_rules": []any{map[string]any{"matcher": "502", "max_retries": 1}},
		},
	}

	result, err := svc.ForwardAlphaSearch(context.Background(), c, account, body)
	require.Nil(t, result)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.False(t, failoverErr.RetryableOnSameAccount)
	require.Empty(t, failoverErr.RetryRuleKey)
	require.Zero(t, failoverErr.RetryRuleLimit)
}

func TestForwardAlphaSearchReturnsFailoverBeforeWriting(t *testing.T) {
	setGinTestMode()
	body := []byte(`{"id":"search-session","model":"gpt-5.6-sol","commands":{}}`)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", bytes.NewReader(body))

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": {"8"}, "X-Private-Diagnostic": {"internal"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"rate limited"}}`)),
	}}
	service := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	account := &Account{
		ID:       8,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":   "sk-test",
			"pool_mode": true,
		},
	}

	result, err := service.ForwardAlphaSearch(context.Background(), c, account, body)

	require.Nil(t, result)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.Equal(t, http.StatusTooManyRequests, failoverErr.StatusCode)
	require.Equal(t, http.Header{"Retry-After": {"8"}}, failoverErr.ResponseHeaders)
	require.False(t, failoverErr.RetryableOnSameAccount)
	require.NotEmpty(t, failoverErr.AttemptID)
	require.True(t, failoverErr.UpstreamRequestBodyStarted)
	require.False(t, failoverErr.ExecutionUnknown, "an explicit 429 response is a known rejection")
	require.True(t, failoverErr.SkipPoolSoftCooldown)
	require.True(t, failoverErr.SkipPromptCacheAvoidance)
	require.True(t, failoverErr.SkipStickySessionEviction)
	require.True(t, failoverErr.SkipSchedulePenalty)
	require.Equal(t, openAIPlatformAlphaSearchURL, upstream.lastReq.URL.String())
	require.False(t, c.Writer.Written())
	require.Empty(t, recorder.Body.String())
}

func TestForwardAlphaSearchTransportFailureWithoutResponse(t *testing.T) {
	setGinTestMode()
	body := []byte(`{"model":"gpt-5.6-sol","commands":{}}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", bytes.NewReader(body))
	upstream := &httpUpstreamRecorder{err: errors.New("transport interrupted")}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	account := &Account{ID: 8, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "sk-test"}}

	result, err := svc.ForwardAlphaSearch(context.Background(), c, account, body)
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Nil(t, result)
	require.Equal(t, http.StatusBadGateway, failover.StatusCode)
	require.True(t, failover.ExecutionUnknown)
	require.False(t, failover.RetryableOnSameAccount)
	require.Empty(t, failover.ResponseHeaders)
	require.False(t, c.Writer.Written())
}

func TestAlphaSearchRaceTransportFailuresUseTransportRule(t *testing.T) {
	account := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode":                         true,
			"upstream_concurrency_race_enabled": true,
			"upstream_concurrency_race_http_rules": []any{
				map[string]any{"matcher": "502", "max_retries": 0},
			},
		},
	}

	failoverErr := newOpenAIAlphaSearchFailoverErrorForAccount(account, http.StatusBadGateway, nil, "upstream failed", false, true)
	require.True(t, failoverErr.RetryableOnSameAccount)
	require.Equal(t, "transport", failoverErr.RetryRuleKey)
	require.Equal(t, 1, failoverErr.RetryRuleLimit)
}

func TestAlphaSearchRaceHTTPClientErrorStaysNonRetryable(t *testing.T) {
	account := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"pool_mode":                         true,
			"upstream_concurrency_race_enabled": true,
			"upstream_concurrency_race_http_rules": []any{
				map[string]any{"matcher": "503", "max_retries": 3},
			},
		},
	}
	body := []byte(`{"error":{"message":"No available channel for model gpt-5.6"}}`)
	retryable := openAIPoolFailoverRetryableOnSameAccount(
		account,
		http.StatusServiceUnavailable,
		"No available channel for model gpt-5.6",
		body,
	)

	failoverErr := newOpenAIAlphaSearchFailoverErrorForAccount(
		account,
		http.StatusServiceUnavailable,
		body,
		"No available channel for model gpt-5.6",
		retryable,
		false,
	)

	require.False(t, failoverErr.RetryableOnSameAccount)
	require.Empty(t, failoverErr.RetryRuleKey)
	require.Zero(t, failoverErr.RetryRuleLimit)
}

func TestForwardAlphaSearchRejectsHTMLSuccessWithoutExposingIt(t *testing.T) {
	setGinTestMode()
	body := []byte(`{"model":"gpt-5.6-sol","commands":{}}`)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", bytes.NewReader(body))

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/html"}},
		Body:       io.NopCloser(strings.NewReader(`<!DOCTYPE html><title>private.example | 502</title>`)),
	}}
	service := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	account := &Account{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "sk-test"}}

	result, err := service.ForwardAlphaSearch(context.Background(), c, account, body)
	require.Nil(t, result)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	require.True(t, failoverErr.SkipPoolSoftCooldown)
	require.True(t, failoverErr.SkipPromptCacheAvoidance)
	require.True(t, failoverErr.SkipStickySessionEviction)
	require.True(t, failoverErr.SkipSchedulePenalty)
	require.False(t, c.Writer.Written())
	require.NotContains(t, recorder.Body.String(), "private.example")
}

func TestForwardAlphaSearchRejectsDiagnosticSuccessObject(t *testing.T) {
	setGinTestMode()
	body := []byte(`{"model":"gpt-5.6-sol","commands":{}}`)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", bytes.NewReader(body))

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"message":"private-provider.example failed"}`)),
	}}
	service := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	account := &Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "sk-test"}}

	result, err := service.ForwardAlphaSearch(context.Background(), c, account, body)
	require.Nil(t, result)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	require.False(t, c.Writer.Written())
	require.NotContains(t, recorder.Body.String(), "private-provider.example")
}

func TestForwardAlphaSearchRejectsEmptySuccessObjectWithoutBilling(t *testing.T) {
	setGinTestMode()
	body := []byte(`{"model":"gpt-5.6-sol","commands":{}}`)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", bytes.NewReader(body))

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{}`)),
	}}
	service := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	account := &Account{ID: 11, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "sk-test"}}

	result, err := service.ForwardAlphaSearch(context.Background(), c, account, body)
	require.Nil(t, result)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	require.False(t, c.Writer.Written())
}
