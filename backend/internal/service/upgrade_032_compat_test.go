package service

import (
	"context"
	"encoding/base64"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPToolCompatibility032(t *testing.T) {
	original := []byte(`{"to\u006fls":[null,{"type":null},{"ty\u0070e":" None "},{"type":"NULL"},{"type":" "},{"name":"legacy"},{"type":"namespace","tools":[null]}],"tool_choice":"none","additional_tools":[null],"max_tool_calls":1,"big":918273645546372819}`)
	filtered := filterResponsesTools(original)
	require.Equal(t, `{"to\u006fls":[{"name":"legacy"},{"type":"namespace","tools":[null]}],"tool_choice":"none","additional_tools":[null],"max_tool_calls":1,"big":918273645546372819}`, string(filtered))
	require.Same(t, &filtered[0], &filterResponsesTools(filtered)[0])
	account := &Account{Type: AccountTypeAPIKey, Platform: PlatformOpenAI}
	rejection := []byte(`{"error":{"message":"Unsupported parameter: 'max_tool_calls'"}}`)
	next, field, ok, err := normalizeHTTPRejectedField(account, true, 400, filtered, rejection)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "max_tool_calls", field)
	require.False(t, gjson.GetBytes(next, field).Exists())
	require.True(t, gjson.GetBytes(filtered, field).Exists())
	for _, rejection := range []string{
		`{"error":{"message":"Unsupported parameter: max_tool_calls.","param":"max_tool_calls","code":"unsupported_parameter"}}`,
		`{"error":{"message":"Unknown parameter: max_tool_calls. Please remove this parameter."}}`,
	} {
		got, _, changed, err := normalizeHTTPRejectedField(account, true, 400, filtered, []byte(rejection))
		require.NoError(t, err)
		require.True(t, changed, rejection)
		require.Equal(t, next, got)
	}
	state := &openAIResponsesRejectedFieldRetryState{}
	require.True(t, state.Allow(filtered, next))
	require.False(t, state.Allow(filtered, next))
	_, _, ok, err = (&OpenAIResponsesRejectedFieldRetryState{}).Rewrite(400, filtered, rejection)
	require.NoError(t, err)
	require.False(t, ok)
	for _, tc := range []struct {
		status   int
		path     bool
		response string
	}{
		{400, true, `{"error":{"message":"Unsupported parameter: max_tool_calls.child"}}`},
		{400, true, `{"error":{"message":"Unsupported parameter: max_tool_calls[0]"}}`},
		{400, true, `{"error":{"message":"Unsupported parameter: max_tool_calls/limit"}}`},
		{429, true, string(rejection)}, {400, false, string(rejection)}, {400, true, `{"error":{"message":"Unsupported parameter: max_tool_calls","param":"other"}}`}, {400, true, `{"error":{"message":"bad request","param":"max_tool_calls"}}`}, {400, true, `{"error":{"message":"Unsupported parameter: max_tool_calls_extra"}}`},
	} {
		_, _, ok, err := normalizeHTTPRejectedField(account, tc.path, tc.status, filtered, []byte(tc.response))
		require.NoError(t, err)
		require.False(t, ok)
	}
	req := map[string]any{"max_tool_calls": 1, "tools": []any{nil, map[string]any{"type": "none"}, map[string]any{"type": "custom", "name": "shell"}}}
	converted := accountResponsesMap(req)
	applyCodexOAuthTransform(converted, true, false)
	require.NotContains(t, converted, "max_tool_calls")
	require.Len(t, converted["tools"], 1)
	require.Contains(t, req, "max_tool_calls")
	require.Len(t, req["tools"], 3)
}

func TestEdgeTools032(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	account := &Account{ID: 456, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test", "base_url": "https://api.openai.com"}, Extra: map[string]any{"openai_passthrough": true, openai_compat.ExtraKeyResponsesSupported: true}}
	body := []byte(`{"model":"gpt-5","stream":true,"tools":[null,{"type":"none"}],"max_tool_calls":2,"input":[]}`)
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	for _, enabled := range []bool{false, true} {
		account.Extra["openai_responses_passthrough_compat"] = enabled
		plan, err := svc.BuildRawResponsesEdgePlan(context.Background(), c, account, body)
		require.NoError(t, err)
		raw, err := base64.StdEncoding.DecodeString(plan.Plan.BodyRawBase64)
		require.NoError(t, err)
		require.EqualValues(t, 2, gjson.GetBytes(raw, "max_tool_calls").Int())
		if enabled {
			require.Empty(t, gjson.GetBytes(raw, "tools").Array())
		} else {
			require.Equal(t, body, raw)
		}
	}
}

func TestResponseObserver032(t *testing.T) {
	o := &upstreamResponseModelObserver{serviceTier: "priority"}
	o.Observe("A", false)
	o.resetReportedModel()
	require.Empty(t, o.Model())
	require.Equal(t, "priority", o.serviceTier)
	o.Observe("B", false)
	require.False(t, o.Conflict())
	o.Observe("C", true)
	require.True(t, o.Conflict())
	require.Equal(t, "C", o.Model())
}

func TestCompositeRule032(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	service := &ErrorPassthroughService{}
	BindErrorPassthroughService(c, service)
	status, message := ApplyCompositeNoAccountRule(c, "busy")
	require.Equal(t, 503, status)
	require.Equal(t, "busy", message)
	code, custom := 429, "Please try again later"
	rule := &model.ErrorPassthroughRule{Enabled: true, Keywords: []string{compositeNoAccountKeyword}, ErrorCodes: []int{503}, MatchMode: "all", ResponseCode: &code, CustomMessage: &custom, SkipMonitoring: true}
	service.setLocalCache([]*model.ErrorPassthroughRule{rule})
	require.Nil(t, service.MatchRule("openai", 503, []byte(compositeNoAccountKeyword)))
	status, message = ApplyCompositeNoAccountRule(c, "busy")
	require.Equal(t, 429, status)
	require.Equal(t, custom, message)
	require.True(t, c.GetBool(OpsSkipPassthroughKey))
	rule.Platforms = []string{"openai"}
	service.setLocalCache([]*model.ErrorPassthroughRule{rule})
	status, _ = ApplyCompositeNoAccountRule(c, "busy")
	require.Equal(t, 503, status)
}

func TestAdminStream032(t *testing.T) {
	for _, tc := range []struct {
		chat    bool
		payload string
		ok      bool
	}{
		{false, `data: {"type":"response.completed","response":{"output_text":"hello"}}`, true},
		{false, `data: {"type":"response.completed","response":{"output_text":" "}}`, false},
		{false, `data: {"type":"response.output_text.done","text":"hello"}
data: {"type":"response.completed","response":{"status":"completed"}}`, true},
		{false, `data: {"type":"response.output_text.delta","delta":"hello"}
data: {"type":"response.completed","response":{"output_text":"hello"}}`, true},
		{false, `data: {"type":"response.completed","response":{"status":"incomplete","output_text":"hello"}}`, false},
		{false, `data: {"type":"response.output_text.delta","delta":"hello"}`, false},
		{false, `data: {"type":"response.output_text.delta","delta":"hello"}

event: response.failed
data: {"message":"interrupted"}

data: {"type":"response.completed","response":{}}`, false},
		{true, `data: {"choices":[{"delta":{"content":"hello"}}]}

event:error
data: {"message":"interrupted"}

data: [DONE]`, false},
		{true, `data: {"choices":[{"delta":{"content":"hello"},"finish_reason":"  "}]}`, false},
		{true, `data: {"choices":[{"delta":{"content":"hello"},"finish_reason":false}]}
data: [DONE]`, false},
		{false, `event: response.completed
data: {"type":"response.completed","response":{"output_text":"hello","error":null}}`, true},
		{false, `data: {"type":"response.output_text.delta","delta":"hello"}
data: {"error":{"message":"stream interrupted"}}
data: {"type":"response.completed","response":{}}`, false},
		{false, `data: {"type":"response.output_text.delta","delta":"hello"}
data: {"type":"response.completed","response":false}`, false},
		{false, `data: {"type":"response.completed","response":{"status":false,"output_text":"hello"}}`, false},
		{true, `data: {"choices":[{"delta":{"content":"hello"},"finish_reason":"error"}]}
data: [DONE]`, false},
		{true, `data: {"choices":[{"delta":{"content":"hello"}}]}
data: {"error":"stream interrupted"}
data: [DONE]`, false},
		{true, `data: {"choices":[{"message":{"content":"hello"},"finish_reason":"stop"}]}`, true},
		{true, `data: {"choices":[{"delta":{"role":"assistant"},"finish_reason":"stop"}]}`, false},
	} {
		for _, suffix := range []string{"", "\n"} {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/", nil)
			svc := &AccountTestService{}
			fn := svc.processOpenAIStream
			if tc.chat {
				fn = svc.processOpenAIChatCompletionsStream
			}
			err := fn(c, strings.NewReader(tc.payload+suffix))
			if !tc.ok {
				require.NotContains(t, w.Body.String(), "test_complete", tc.payload)
			}
			require.Equal(t, tc.ok, err == nil, tc.payload)
			if tc.ok {
				require.Equal(t, 1, strings.Count(w.Body.String(), "hello"))
				require.Equal(t, 1, strings.Count(w.Body.String(), "test_complete"))
			}
		}
	}
}

func TestEdgeOAuthTools032(t *testing.T) {
	for _, compat := range []bool{false, true} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
		a := &Account{ID: 1, Type: AccountTypeOAuth, Platform: PlatformOpenAI, Credentials: map[string]any{"access_token": "fixture", "chatgpt_account_id": "fixture"}, Extra: map[string]any{"openai_passthrough": true, "openai_responses_passthrough_compat": compat, "openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModePassthrough}}
		a.Concurrency = 1
		cfg := promptCacheBoostTestConfig()
		cfg.Gateway.OpenAIWS.Enabled = true
		cfg.Gateway.OpenAIWS.OAuthEnabled = true
		cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
		cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
		cfg.Gateway.OpenAIWS.IngressModeDefault = OpenAIWSIngressModeCtxPool
		svc := &OpenAIGatewayService{cfg: cfg}
		body := []byte(`{"type":"response.create","model":"gpt-5","stream":true,"tools":[null,{"type":"none"}],"max_tool_calls":3,"input":"hi"}`)
		ws, err := svc.BuildResponsesWSEdgePlan(context.Background(), c, a, body, "fixture")
		require.NoError(t, err)
		sse, err := svc.BuildChatGPTOAuthResponsesEdgePlan(context.Background(), c, a, body)
		require.NoError(t, err)
		for _, encoded := range []string{ws.Plan.BodyRawBase64, sse.Plan.BodyRawBase64} {
			raw, err := base64.StdEncoding.DecodeString(encoded)
			require.NoError(t, err)
			require.Equal(t, !compat, gjson.GetBytes(raw, "max_tool_calls").Exists(), string(raw))
			require.Equal(t, compat, len(gjson.GetBytes(raw, "tools").Array()) == 0, string(raw))
		}
	}
}

func TestClaude56History032(t *testing.T) {
	valid := []byte(`{"messages":[{"role":"assistant","content":[{"type":"thinking","signature":"sig"},{"type":"redacted_thinking","data":"opaque"},{"type":"text","text":"ok"}]}]}`)
	invalid := []byte(strings.Replace(string(valid), `"signature":"sig"`, `"signature":" "`, 1))
	for _, model := range []string{"global.anthropic.claude-opus-5-6", "claude-sonnet-5-6"} {
		require.Equal(t, valid, FilterThinkingBlocks(valid, model))
		filtered := FilterThinkingBlocks(invalid, model)
		require.Equal(t, "ok", gjson.GetBytes(filtered, "messages.0.content.0.text").String())
		require.NotContains(t, string(filtered), "thinking")
	}
	require.Equal(t, invalid, FilterThinkingBlocks(invalid, "kimi-k3"))
}
