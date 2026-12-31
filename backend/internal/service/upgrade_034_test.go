package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestManualProbeResolverIsolation(t *testing.T) {
	a := &Account{Type: AccountTypeAPIKey, Platform: PlatformOpenAI, Credentials: map[string]any{"model_mapping": map[string]any{"A": "B", "B": "gpt-image-2", "text-*": "gpt-5.4"}}, Extra: map[string]any{}}
	check := func(id, want string) {
		t.Helper()
		got, ok := NewOpenAIManualTestResolver(a)(id)
		require.Equal(t, want, got)
		require.Equal(t, want != "", ok)
	}
	check(" A ", "B")
	check("B", "gpt-image-2")
	check("text-abc", "gpt-5.4")
	check("unknown", "")
	check("text-*", "")
	check(" ", "")
	a.Extra["openai_passthrough"] = true
	check("A", "A")
	check("unknown", "unknown")
	a.Extra["openai_passthrough_model_filter"] = true
	check("unknown", "")
	check("A", "A")
	check("text-abc", "text-abc")
	require.Equal(t, "B", a.GetMappedModel("A"))
}

func TestGeminiConfirmedMirrors(t *testing.T) {
	inline := `{"inlineData":{"mimeType":"Image/PNG; q=1","data":"YQ=="}}`
	mirror := `{"file_data":{"mime_type":"image/png","file_uri":"data:image/png;base64,YQ=="}}`
	multi := func(parts string) string { return `{"content":{"parts":[` + parts + `]}}` }
	for _, tc := range []struct {
		candidates string
		want       int
	}{
		{multi(inline + "," + mirror), 1}, {multi(mirror + "," + inline + "," + inline), 2}, {multi(inline + "," + strings.Replace(mirror, "data:image/png;base64,YQ==", "https://example.invalid/file", 1)), 2},
		{multi(inline) + "," + multi(mirror), 2}, {multi(inline + "," + strings.ReplaceAll(mirror, "png", "jpeg")), 2},
		{multi(inline + "," + strings.Replace(mirror, "YQ==", "Yg==", 1)), 2}, {multi(inline + `,{"thought":true,"inlineData":{"mimeType":"image/png","data":"zzz"}}`), 1},
	} {
		body := []byte(`{"candidates":[` + tc.candidates + `]}`)
		require.Equal(t, tc.want, countGeminiImageOutputs(body))
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		observeGeminiImageCount(c, body)
		observeGeminiImageCount(c, body)
		require.Equal(t, tc.want, c.GetInt(geminiObservedImageCountKey))
	}
}

func TestMessagesSelectorConservative(t *testing.T) {
	s := &OpenAIGatewayService{}
	g := &Group{Platform: PlatformOpenAI}
	base := openai.DefaultModels[0].ID
	raw := base + "[1M][1m]"
	require.Equal(t, base, s.MessagesSelectorModel(g, raw))
	for _, v := range []string{"[1m]", "xyz[1m]", "aa[1m]bb[1m]"} {
		require.Equal(t, v, s.MessagesSelectorModel(g, v))
	}
	g.Platform = PlatformComposite
	require.Equal(t, raw, s.MessagesSelectorModel(g, raw))
	g.Platform = PlatformOpenAI
	g.ModelRouting = map[string][]int64{raw: {1}}
	require.Equal(t, raw, s.MessagesSelectorModel(g, raw))
	g.ModelRoutingEnabled = true
	g.ModelRouting = map[string][]int64{base + "[*": {1}, base: {2}}
	require.Equal(t, raw, s.MessagesSelectorModel(g, raw), "suffix-specific routing must survive")
	g.ModelRouting = nil
	s.channelService = &ChannelService{}
	require.Equal(t, raw, s.MessagesSelectorModel(g, raw))
}

func TestLiteBridgeRejectsInvalidFieldsBeforeForward(t *testing.T) {
	setGinTestMode()
	for _, kind := range []string{AccountTypeOAuth, AccountTypeAPIKey} {
		for _, shape := range []string{`"messages":[{"role":"user","content":"hi"}]`, `"input":"hi"`} {
			for _, fields := range []string{`"tools":[{"type":"function","name":123}]`, `"tools":[{"type":"function","name":"  "}]`, `"reasoning":{"effort":false}`} {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
				c.Request.Header.Set(responsesLiteHeader, "true")
				upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 400, Header: http.Header{}, Body: http.NoBody}}
				svc := &OpenAIGatewayService{httpUpstream: upstream, cfg: &config.Config{}}
				a := &Account{ID: 7, Platform: PlatformOpenAI, Type: kind, Concurrency: 1, Credentials: map[string]any{"access_token": "test", "api_key": "test"}, Extra: map[string]any{"openai_responses_supported": true}}
				body := []byte(`{"model":"gpt-5.4",` + shape + "," + fields + "}")
				_, err := svc.ForwardAsChatCompletions(t.Context(), c, a, body, "", "")
				require.Error(t, err)
				require.Equal(t, http.StatusBadRequest, rec.Code)
				require.Nil(t, upstream.lastReq, "%s %s %s", kind, shape, fields)
			}
		}
	}
}

func TestLiteBridgeKeepsOptionalEffortAndValidFunctions(t *testing.T) {
	body := []byte(`{"model":"gpt-5.4","input":"hi","tools":[{"type":"function","name":"lookup","parameters":{"type":"integer","const":9007199254740993}}],"reasoning":{"effort":null}}`)
	got, err := normalizeLiteBridgeFields(body)
	require.NoError(t, err)
	require.Equal(t, "null", gjson.GetBytes(got, "reasoning.effort").Raw)
	require.Equal(t, "lookup", gjson.GetBytes(got, "tools.0.name").String())
	require.Equal(t, "9007199254740993", gjson.GetBytes(got, "tools.0.parameters.const").Raw)
}

func TestLiteBridgeActualRequest(t *testing.T) {
	for _, kind := range []string{AccountTypeOAuth, AccountTypeAPIKey} {
		for _, shape := range []string{`"messages":[{"role":"user","content":"hi"}]`, `"input":[{"role":"user","content":"hi"},{"type":"additional_tools","role":"developer","tools":[{"type":"namespace","name":"lookup","tools":[{"type":"function","name":"find","parameters":{"type":"object","properties":{"id":{"const":9007199254740993}}}}]}]}]`} {
			setGinTestMode()
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			body := []byte(`{"model":"gpt-5.4","reasoning":{"effort":"high","summary":"detailed"},"parallel_tool_calls":false,"tools":[{"type":"namespace","name":"lookup","tools":[{"type":"function","name":"find","parameters":{"type":"object","properties":{"id":{"const":9007199254740993}}}}]},{"type":"custom","name":"run"}],` + shape + `}`)
			c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			c.Request.Header.Set(responsesLiteHeader, "true")
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 400, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"fixture"}}`))}}
			svc := &OpenAIGatewayService{httpUpstream: upstream, cfg: &config.Config{}}
			a := &Account{ID: 7, Platform: PlatformOpenAI, Type: kind, Concurrency: 1, Credentials: map[string]any{"access_token": "test", "api_key": "test"}, Extra: map[string]any{"openai_responses_supported": true}}
			_, err := svc.ForwardAsChatCompletions(context.Background(), c, a, body, "", "")
			require.Error(t, err)
			sent := gjson.ParseBytes(upstream.lastBody)
			require.Equal(t, "all_turns", sent.Get("reasoning.context").String(), "%s %v %s", kind, err, sent.Raw)
			require.Equal(t, "custom", sent.Get("tools.0.type").String())
			require.Equal(t, "high", sent.Get("reasoning.effort").String())
			require.Equal(t, "detailed", sent.Get("reasoning.summary").String())
			require.Equal(t, int64(1), sent.Get(`input.#(type=="additional_tools").tools.#`).Int(), sent.Raw)
			require.Equal(t, "9007199254740993", sent.Get(`input.#(type=="additional_tools").tools.0.tools.0.parameters.properties.id.const`).Raw, kind)
			require.Equal(t, gjson.False, sent.Get("parallel_tool_calls").Type)
		}
	}
}

func TestLiteBridgeDistinctToolCallsOnWire(t *testing.T) {
	setGinTestMode()
	const chat = `"messages":[
		{"role":"assistant","tool_calls":[{"type":"function","id":"call_1","function":{"name":"one","arguments":"{}"}},{"type":"function","id":"fc_1","function":{"name":"two","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"fc_1","content":"second"},{"role":"tool","tool_call_id":"call_1","content":"first"}]`
	const input = `"input":[
		{"type":"custom_tool_call","name":"one","id":"fc_a","call_id":"call_1","input":"A"},
		{"type":"mcp_tool_call","name":"two","id":"fc_b","call_id":"fc_1","arguments":"{}"},
		{"type":"mcp_tool_call_output","call_id":"fc_1","output":"second"},
		{"type":"custom_tool_call_output","call_id":"call_1","output":"first"}]`
	ordinary := strings.ReplaceAll(chat, "call_1", "call_2")
	for _, tc := range []struct {
		name, kind, model, shape, header, wantFirst string
	}{
		{"oauth-chat", AccountTypeOAuth, "gpt-5.4", chat, "true", "call_1"},
		{"oauth-responses", AccountTypeOAuth, "gpt-5.4", input, "true", "call_1"},
		{"key-chat", AccountTypeAPIKey, "gpt-5.4", chat, "true", "call_1"},
		{"key-responses", AccountTypeAPIKey, "gpt-5.4", input, "true", "call_1"},
		{"ordinary-oauth", AccountTypeOAuth, "gpt-5.4", ordinary, "", "fc_2"},
		{"ordinary-collision", AccountTypeOAuth, "gpt-5.4", chat, "", "call_1"},
		{"ordinary-custom-mcp-collision", AccountTypeOAuth, "gpt-5.4", input, "", "call_1"},
		{"unsupported-collision", AccountTypeOAuth, "gpt-5.5", chat, "true", "call_1"},
		{"unsupported-oauth", AccountTypeOAuth, "gpt-5.5", ordinary, "true", "fc_2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			if tc.header != "" {
				c.Request.Header.Set(responsesLiteHeader, tc.header)
			}
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 400, Header: http.Header{}, Body: http.NoBody}}
			svc := &OpenAIGatewayService{httpUpstream: upstream, cfg: &config.Config{}}
			a := &Account{ID: 7, Platform: PlatformOpenAI, Type: tc.kind, Concurrency: 1, Credentials: map[string]any{"access_token": "test", "api_key": "test"}, Extra: map[string]any{"openai_responses_supported": true}}
			body := []byte(`{"model":"` + tc.model + `",` + tc.shape + `}`)
			_, err := svc.ForwardAsChatCompletions(t.Context(), c, a, body, "", "")
			require.Error(t, err)
			require.NotNil(t, upstream.lastReq)
			sent := gjson.ParseBytes(upstream.lastBody)
			require.Equal(t, tc.header != "" && tc.model != "gpt-5.5", sent.Get("reasoning.context").String() == "all_turns")
			calls := sent.Get("input.#.call_id").Array()
			require.Len(t, calls, 4)
			require.Equal(t, []string{tc.wantFirst, "fc_1", "fc_1", tc.wantFirst}, []string{calls[0].String(), calls[1].String(), calls[2].String(), calls[3].String()})
			outputs := sent.Get("input.#.output").Array()
			require.Len(t, outputs, 2)
			require.Equal(t, "second", outputs[0].String())
			require.Equal(t, "first", outputs[1].String())
			if tc.shape == input {
				require.Equal(t, "fc_a", sent.Get(`input.#(type=="custom_tool_call").id`).String())
				require.Equal(t, "fc_b", sent.Get(`input.#(type=="mcp_tool_call").id`).String())
			}
		})
	}
}

func TestLiteBridgeLegacyCallComparison(t *testing.T) {
	call := map[string]any{"type": "function_call", "call_id": "call_x", "id": "fc_first"}
	check := func(want bool, items ...any) {
		t.Helper()
		require.Equal(t, want, chatBridgeCallIDsCollide(map[string]any{"input": items}))
	}
	check(false, call)
	check(false, call, call, map[string]any{"type": "function_call_output", "call_id": "fc_x"})
	check(false, call, map[string]any{"type": "message", "id": "fc_x"})
	check(false, call, map[string]any{"type": "custom_tool_call", "call_id": "call_y", "id": "fc_x"})
	check(true, call, map[string]any{"type": "custom_tool_call", "id": "fc_x"})
	check(true, call, map[string]any{"type": "mcp_tool_call", "call_id": "x"})
}

func TestLiteBridgeCacheFieldsPreserveToolNumbers(t *testing.T) {
	setGinTestMode()
	for _, tc := range []struct {
		name, shape string
		boost       bool
	}{
		{"explicit-key", `"messages":[{"role":"user","content":"hi"}]`, false},
		{"retention", `"input":"hi","prompt_cache_key":"pc-keep"`, true},
		{"both", `"messages":[{"role":"user","content":"hi"}]`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			c.Request.Header.Set(responsesLiteHeader, "true")
			c.Set("api_key", &APIKey{ID: 42})
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 400, Header: http.Header{}, Body: http.NoBody}}
			svc := &OpenAIGatewayService{httpUpstream: upstream, cfg: &config.Config{}}
			a := &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
				Credentials: map[string]any{"api_key": "test", "pool_mode": true, "prompt_cache_boost_enabled": tc.boost},
				Extra:       map[string]any{"openai_responses_supported": true}}
			body := []byte(`{"model":"gpt-5.4","tools":[{"type":"namespace","name":"lookup","tools":[{"type":"function","name":"find","parameters":{"type":"object","properties":{"id":{"const":9007199254740993}}}}]}],` + tc.shape + "}")
			_, err := svc.ForwardAsChatCompletions(t.Context(), c, a, body, "pc-keep", "")
			require.Error(t, err)
			require.NotNil(t, upstream.lastReq)
			sent := gjson.ParseBytes(upstream.lastBody)
			require.Equal(t, "pc-keep", sent.Get("prompt_cache_key").String())
			require.Equal(t, generateSessionUUID(isolateOpenAISessionID(42, "pc-keep")), upstream.lastReq.Header.Get("session_id"))
			if tc.boost {
				require.Equal(t, "24h", sent.Get("prompt_cache_retention").String())
			} else {
				require.False(t, sent.Get("prompt_cache_retention").Exists())
			}
			require.Equal(t, "9007199254740993", sent.Get(`input.#(type=="additional_tools").tools.0.tools.0.parameters.properties.id.const`).Raw)
		})
	}
}

func TestLitePreservesToolIDsAndPrecision(t *testing.T) {
	body := []byte(`{"input":[{"type":"function_call","id":"fc_a","call_id":"a","arguments":"{}"},{"type":"function_call_output","call_id":"a","output":"OK"}],"tools":[{"type":"namespace","name":"one"},{"type":"function","name":"run"}],"reasoning":{"effort":"high"},"other":9007199254740993}`)
	got, err := normalizeLiteBridgeFields(body)
	require.NoError(t, err)
	for k, v := range map[string]string{"other": "9007199254740993", "reasoning.effort": "high", "input.0.id": "fc_a", "input.1.call_id": "a", "input.2.type": "additional_tools", "tools.0.type": "function"} {
		require.Equal(t, v, gjson.GetBytes(got, k).String())
	}
	_, err = normalizeLiteBridgeFields([]byte(`{"tools":[{"type":"namespace"}],"input":123}`))
	require.Error(t, err)
}

func TestCatalogPassthroughIgnoresSavedAstraTarget(t *testing.T) {
	const raw = `{"models":[{"slug":"local","use_responses_lite":true},{"slug":"other"}]}`
	svc := &OpenAIGatewayService{}
	for _, filter := range []bool{false, true} {
		a := &Account{
			Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Credentials: map[string]any{"model_mapping": map[string]any{"local": "gpt-6.3-astra"}},
			Extra:       map[string]any{"openai_passthrough": true, "openai_passthrough_model_filter": filter, "openai_responses_supported": true},
		}
		src := &CodexModelsManifest{Body: []byte(raw), ETag: codexModelsManifestBodyETag([]byte(raw))}
		got, err := svc.projectCatalogManifest(context.Background(), a, nil, src, "", false)
		require.NoError(t, err)
		want := 2
		if filter {
			want = 1
		}
		require.Equal(t, int64(want), gjson.GetBytes(got.Body, "models.#").Int())
		require.Equal(t, "local", gjson.GetBytes(got.Body, "models.0.slug").String())
		require.True(t, gjson.GetBytes(got.Body, "models.0.use_responses_lite").Bool())
		require.False(t, gjson.GetBytes(got.Body, "models.0.base_instructions").Exists())
		require.Equal(t, codexModelsManifestBodyETag(got.Body), got.ETag)
		cached, err := svc.projectCatalogManifest(context.Background(), a, nil, src, got.ETag, false)
		require.NoError(t, err)
		require.True(t, cached.NotModified)
		require.Equal(t, raw, string(src.Body))
		require.Equal(t, "gpt-6.3-astra", a.GetMappedModel("local"))
	}
}

func TestCatalogPassthroughSingleSourceUsesActualSlug(t *testing.T) {
	svc := &OpenAIGatewayService{}
	a := newCodexModelsTestAccount()
	a.Extra = map[string]any{"openai_passthrough": true, "openai_passthrough_model_filter": true}
	a.Credentials["model_mapping"] = map[string]any{"gpt-5.5": "gpt-5.6", "gpt-5.6": "gpt-5.5"}
	src := &CodexModelsManifest{Body: []byte(`{"models":[{"slug":"gpt-5.5"},{"slug":"gpt-5.6"},{"slug":"gpt-5.4"}]}`)}
	got, err := svc.projectCatalogManifest(t.Context(), a, nil, src, "", true)
	require.NoError(t, err)
	require.JSONEq(t, `["gpt-5.6"]`, gjson.GetBytes(got.Body, "models.#.slug").Raw)

	a = &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Extra:       map[string]any{"openai_passthrough": true, "openai_passthrough_model_filter": true},
		Credentials: map[string]any{"model_mapping": map[string]any{"allowed": "blocked", "blocked": "allowed"}},
	}
	ch := Channel{ID: 7, Status: StatusActive, GroupIDs: []int64{1}, RestrictModels: true, BillingModelSource: BillingModelSourceUpstream,
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"allowed", "other"}}}}
	svc.channelService = &ChannelService{}
	svc.channelService.cache.Store(populateChannelCache([]Channel{ch}, map[int64]string{1: PlatformOpenAI}))
	src = &CodexModelsManifest{Body: []byte(`{"models":[{"slug":"allowed"},{"slug":"blocked"},{"slug":"other"}]}`)}
	got, err = svc.projectCatalogManifest(t.Context(), a, &Group{ID: 1, Platform: PlatformOpenAI}, src, "", true)
	require.NoError(t, err)
	require.JSONEq(t, `["allowed"]`, gjson.GetBytes(got.Body, "models.#.slug").Raw)
	require.Equal(t, "blocked", a.GetMappedModel("allowed"))
}

func TestCatalogInstructionsScopedAndBounded(t *testing.T) {
	generated := convertOpenAIModelListToCodexManifest([]byte(`{"data":[{"id":"custom"}]}`))
	require.Equal(t, gjson.String, gjson.GetBytes(generated, "models.0.base_instructions").Type)
	native := []byte(`{"models":[{"slug":"custom","model_messages":{"instructions_template":"native"}}]}`)
	require.Equal(t, native, convertOpenAIModelListToCodexManifest(native))
	raw := convertOpenAIModelListToCodexManifest([]byte(`{"data":[{"id":"gpt-6.3-astra"}]}`))
	body, err := adjustAPIKeyCodexModelsManifest(raw)
	require.NoError(t, err)
	template := gjson.GetBytes(body, "models.0.model_messages.instructions_template").String()
	require.NotEmpty(t, template)
	require.Equal(t, template, gjson.GetBytes(body, "models.0.base_instructions").String())
	for _, raw := range []string{`""`, `"existing"`, `123`, `null`} {
		orig := []byte(`{"models":[{"slug":"gpt-6.3-astra","base_instructions":` + raw + `}]}`)
		got, err := adjustAPIKeyCodexModelsManifest(orig)
		require.NoError(t, err)
		require.Equal(t, raw, gjson.GetBytes(got, "models.0.base_instructions").Raw)
	}
	model := map[string]json.RawMessage{"model_messages": json.RawMessage(`{"instructions_template":"hello"}`)}
	left := len(`,"base_instructions":"hello"`)
	added, err := completeCatalogInstructions(model, left-1)
	require.ErrorIs(t, err, errCatalogInvalid)
	require.False(t, added)
	added, err = completeCatalogInstructions(model, left)
	require.NoError(t, err)
	require.True(t, added)
	_, err = buildCatalogManifest(make([]string, 4097))
	require.Error(t, err)
}

type probeIdentityCache struct {
	IdentityCache
	fp     *Fingerprint
	writes int
}

func (c *probeIdentityCache) GetFingerprint(context.Context, int64) (*Fingerprint, error) {
	return c.fp, nil
}
func (c *probeIdentityCache) SetFingerprint(_ context.Context, _ int64, fp *Fingerprint) error {
	c.writes++
	c.fp = fp
	return nil
}
func TestAccountIdentityKeepsSessionAndTTL(t *testing.T) {
	cache := &probeIdentityCache{fp: &Fingerprint{ClientID: "stable", UpdatedAt: time.Now().Unix(), UserAgent: "unrelated/20.1.2", StainlessLang: "go"}}
	s := NewIdentityService(cache)
	fp, err := s.GetOrCreateFingerprint(context.Background(), 7, http.Header{"User-Agent": {"claude-cli/2.1.8 (external, cli)"}, "X-Stainless-Lang": {"python"}})
	require.NoError(t, err)
	require.Equal(t, "stable", fp.ClientID)
	require.Equal(t, "js", fp.StainlessLang)
	require.Zero(t, cache.writes)
	require.Equal(t, "go", cache.fp.StainlessLang)
	require.True(t, validCLIIdentity("claude-cli/2.1.8 (external, cli)", "js", "2.1.1"))
	require.False(t, validCLIIdentity("claude-cli/99.1.1", "js", "2.1.1"))
}

type silenceScopeRepo struct {
	opsRepoMock
	filters map[string]any
	err     error
	saved   int
}

func (r *silenceScopeRepo) GetAlertRuleScope(context.Context, int64) (map[string]any, time.Time, error) {
	return r.filters, time.Unix(1, 0), r.err
}
func (r *silenceScopeRepo) CreateAlertSilence(_ context.Context, input *OpsAlertSilence, v time.Time) (*OpsAlertSilence, error) {
	if v.Unix() != 1 {
		return nil, errors.New("stale")
	}
	r.saved++
	return input, nil
}
func TestSilenceUsesCurrentRuleOnly(t *testing.T) {
	r := &silenceScopeRepo{}
	s := &OpsService{opsRepo: r}
	ctx := context.Background()
	in := &OpsAlertSilence{RuleID: 4, Platform: "forged", Until: time.Now().Add(time.Hour)}
	got, err := s.CreateAlertSilence(ctx, in)
	require.NoError(t, err)
	require.Empty(t, got.Platform)
	require.Equal(t, "forged", in.Platform)
	r.filters = map[string]any{"platform": "openai", "group_id": float64(24), "region": " a "}
	got, err = s.CreateAlertSilence(ctx, in)
	require.NoError(t, err)
	require.Equal(t, int64(24), *got.GroupID)
	require.Equal(t, "a", *got.Region)
	for _, bad := range []map[string]any{{"platform": true}, {"region": strings.Repeat("中", 65)}, {"group_id": 1.5}, {"group_id": "x"}} {
		r.filters = bad
		_, err = s.CreateAlertSilence(ctx, in)
		require.Error(t, err)
	}
	r.err = sql.ErrNoRows
	_, err = s.CreateAlertSilence(ctx, in)
	require.Error(t, err)
	require.Equal(t, 2, r.saved)
}

func TestOpenAIErrorEvidenceAndWriteRelease(t *testing.T) {
	require.Equal(t, "invalid_value", messagesCompatErrorCode([]byte(`{"error":{"code":"invalid_value"}}`)))
	for _, raw := range []string{`{"error":{"code":"unsafe detail"}}`, `{"error":{"code":"invalid_value","type":"content_filter"}}`} {
		require.Empty(t, messagesCompatErrorCode([]byte(raw)))
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	a := &Account{Platform: PlatformOpenAI}
	observeUpstreamRefusal(c, a, "", []byte(`{"error":{"code":"invalid_prompt","message":"bad field"}}`))
	require.Empty(t, c.GetString(refusalActionKey))
	observeUpstreamRefusal(c, a, "", []byte(`{"type":"error","code":"invalid_prompt","message":"flagged by our safety system"}`))
	require.Equal(t, invalidPromptCategory, c.GetString(refusalActionKey))
	observeUpstreamRefusal(c, a, "", []byte(`{"error":{"code":"content_filter"}}`))
	require.Equal(t, "safety_refusal", c.GetString(refusalActionKey))
	require.True(t, isGeminiThinkingTierBaseResponse("gemini-4-helium-high", "models/gemini-helium"))
	require.False(t, isGeminiThinkingTierBaseResponse("gemini-4-helium-high", "gemini-helium-low"))
	for _, status := range []int{404, 405, 426, 501} {
		require.True(t, unsupportedWSHandshake(status))
	}
	for _, status := range []int{0, 401, 403, 408, 429, 500, 503, 529} {
		require.False(t, unsupportedWSHandshake(status))
	}
	type k struct{}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), k{}, "held"))
	scope := newWSWriteScope(ctx)
	require.Equal(t, "held", scope.Value(k{}))
	cancel()
	require.ErrorIs(t, scope.Err(), context.Canceled)
	scope.release()
	require.Nil(t, scope.Value(k{}))
	require.Nil(t, scope.Done())
}

func TestRateLimitEvidenceRejectsTempAndMixedCauses(t *testing.T) {
	future := time.Now().Add(15 * time.Second)
	acct := Account{Status: StatusActive, Schedulable: true, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, RateLimitResetAt: &future}
	check := func(want bool) {
		t.Helper()
		wait, limited := persistedAccountCooldown(context.Background(), &acct, "gpt-5.4")
		require.Positive(t, wait)
		require.Equal(t, want, limited)
	}
	check(true)
	acct.TempUnschedulableUntil = &future
	check(false)
	acct.RateLimitResetAt = nil
	check(false)
	acct.OverloadUntil = &future
	acct.TempUnschedulableUntil = nil
	check(false)
}

func TestMessagesCompatFinalSafetySignals(t *testing.T) {
	for _, raw := range []string{
		`{"error":{"code":"invalid_value","type":" safety_error "}}`,
		`{"error":{"code":"invalid_value"},"response":{"error":{"code":"content_policy_violation"}}}`,
		`{"error":{"code":"invalid_value"},"incomplete_details":{"reason":"content_filter"}}`,
	} {
		require.Empty(t, messagesCompatErrorCode([]byte(raw)))
	}
	require.Equal(t, "invalid_value", messagesCompatErrorCode([]byte(`{"error":{"type":"invalid_request_error","code":"invalid_value","message":"content_filter"}}`)))
}

func TestMessagesCompatFinalErrorBody(t *testing.T) {
	for _, messages := range []bool{false, true} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("POST", "/", nil)
		resp := &http.Response{StatusCode: 400, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"invalid_function_parameters","message":"private diagnostic"}}`))}
		svc := &OpenAIGatewayService{}
		account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
		if messages {
			_, _ = svc.handleAnthropicErrorResponseWithoutAccountState(resp, c, account)
		} else {
			_, _ = svc.handleChatCompletionsErrorResponseWithoutAccountState(resp, c, account)
		}
		require.Equal(t, 400, rec.Code)
		require.Equal(t, messages, gjson.Get(rec.Body.String(), "error.code").Exists(), rec.Body.String())
		require.NotContains(t, rec.Body.String(), "private diagnostic")
	}
}

func TestCacheCancellationPreservesMixedFailures(t *testing.T) {
	require.True(t, isOnlyCacheCancellation(context.Canceled))
	require.False(t, isOnlyCacheCancellation(context.DeadlineExceeded))
	require.False(t, isOnlyCacheCancellation(errors.Join(context.Canceled, io.ErrUnexpectedEOF)))
}

func BenchmarkOpenAIWSWriteScope(b *testing.B) {
	ctx := context.Background()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s := newWSWriteScope(ctx)
		_ = s.Done()
		s.release()
	}
}

type lastUsedBatchFailure struct {
	AccountRepository
	onFlush func()
}

func (r lastUsedBatchFailure) BatchUpdateLastUsed(context.Context, map[int64]time.Time) error {
	r.onFlush()
	return errors.New("batch failed")
}
func TestDeferredFailureKeepsNewestUpdate(t *testing.T) {
	s := &DeferredService{}
	s.accountRepo = lastUsedBatchFailure{onFlush: func() { s.mergeLastUsed(3, time.Unix(30, 0)) }}
	s.mergeLastUsed(3, time.Unix(10, 0))
	s.flushLastUsed()
	got, ok := s.lastUsedUpdates.Load(int64(3))
	require.True(t, ok)
	require.Equal(t, time.Unix(30, 0), got)
}

type manualProbeRepo struct {
	AccountRepository
	account *Account
}

func (r manualProbeRepo) GetByID(context.Context, int64) (*Account, error) { return r.account, nil }
func TestManualProbeMissingModelWithPreview(t *testing.T) {
	setGinTestMode()
	a := &Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": "https://image-upstream.example/v1", "api_key": "fixture", "model_mapping": map[string]any{openai.DefaultTestModel: "gpt-image-2"},
	}}
	upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"aGVsbG8="}]}`))}}
	s := &AccountTestService{accountRepo: manualProbeRepo{account: a}, httpUpstream: upstream, cfg: &config.Config{}}
	run := func(preview bool) error {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/test", nil)
		if preview {
			c.Set(AccountTestExpectedImageKey, false)
		}
		return s.TestAccountConnection(c, a.ID, "", "", "default")
	}
	require.Error(t, run(true))
	require.Nil(t, upstream.lastReq)
	require.NoError(t, run(false), "legacy requests without a preview keep their default model")
	require.NotNil(t, upstream.lastReq)
	require.Equal(t, "gpt-image-2", gjson.GetBytes(upstream.lastBody, "model").String())
}

func TestManualProbeAliasUsesImageTransport(t *testing.T) {
	setGinTestMode()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/test", nil)
	a := &Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": "https://image-upstream.example/v1", "api_key": "fixture", "model_mapping": map[string]any{"art": "gpt-image-2", "gpt-image-2": "other"},
	}}
	upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"aGVsbG8="}]}`))}}
	s := &AccountTestService{accountRepo: manualProbeRepo{account: a}, httpUpstream: upstream, cfg: &config.Config{}}
	stale, _ := gin.CreateTestContext(httptest.NewRecorder())
	stale.Request = httptest.NewRequest("POST", "/test", nil)
	stale.Set(AccountTestExpectedImageKey, false)
	require.Error(t, s.TestAccountConnection(stale, a.ID, "art", "", "default"))
	require.Nil(t, upstream.lastReq, "a stale text preview must not trigger image generation")
	require.NoError(t, s.TestAccountConnection(c, a.ID, "art", "draw", "default"))
	require.NotNil(t, upstream.lastReq)
	require.Equal(t, "/v1/images/generations", upstream.lastReq.URL.Path)
	require.Equal(t, "gpt-image-2", gjson.GetBytes(upstream.lastBody, "model").String())
	require.Equal(t, HTTPUpstreamProfileOpenAIMedia, HTTPUpstreamProfileFromContext(upstream.lastReq.Context()))
}

func TestWebSocketCloseLogNoPeerText(t *testing.T) {
	status, reason := summarizeOpenAIWSReadCloseError(websocket.CloseError{Code: websocket.StatusProtocolError, Reason: "private diagnostic"})
	require.Contains(t, status, "1002")
	require.NotContains(t, reason, "private")
}
