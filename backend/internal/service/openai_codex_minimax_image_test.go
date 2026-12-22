package service

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"io"
	"net/http"
	"strings"
	"testing"
)

type miniMaxRepo032 struct {
	AccountRepository
	members []Account
	updates map[string]any
}

func (r *miniMaxRepo032) ListByGroup(_ context.Context, group int64) ([]Account, error) {
	if group != 7 {
		return nil, nil
	}
	return append([]Account(nil), r.members...), nil
}
func (r *miniMaxRepo032) UpdateExtra(_ context.Context, id int64, updates map[string]any) error {
	r.updates = updates
	return nil
}
func miniMaxMember032(chat, responses string) Account {
	return Account{ID: 1, Status: StatusActive, Schedulable: true, Platform: PlatformMiniMax, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "fixture", "model_mapping": map[string]any{"vision": "MiniMax-M4-Highspeed"}},
		Extra:       map[string]any{cnAPIProtocolExtraKey: APIProtocolAdaptive, "cn_billing_mode": "coding_plan", cnAPIBaseURLsExtraKey: map[string]string{APIProtocolChatCompletions: chat, APIProtocolResponses: responses}}}
}
func TestMiniMaxCatalog032(t *testing.T) {
	const official = "https://api.minimax.cn/v1"
	const relay = "https://relay.example/v1"
	a, b := miniMaxMember032(relay, official), miniMaxMember032(official, relay)
	b.ID = 2
	repo := &miniMaxRepo032{members: []Account{a}}
	svc := &OpenAIGatewayService{accountRepo: repo}
	group := &Group{ID: 7, Platform: PlatformMiniMax}
	fetch := func(tag string) *CodexModelsManifest {
		m, err := svc.LocalCodexModelsManifest(context.Background(), group, tag)
		require.NoError(t, err)
		return m
	}
	first := fetch("")
	require.NotNil(t, first)
	require.Equal(t, "vision", gjson.GetBytes(first.Body, "models.0.slug").String())
	require.Contains(t, string(first.Body), `"image"`)
	require.True(t, fetch(first.ETag).NotModified)
	for _, members := range [][]Account{{a, b}, {b, a}, {b}} {
		repo.members = members
		next := fetch(first.ETag)
		require.NotNil(t, next)
		require.False(t, next.NotModified)
		require.NotContains(t, string(next.Body), `"image"`)
		require.Equal(t, CodexModelsManifestETag(next.Body), next.ETag)
		for _, order := range [][][]byte{{next.Body, first.Body}, {first.Body, next.Body}} {
			merged, err := mergePinnedCodexManifestBodies(order, members...)
			require.NoError(t, err)
			require.NotContains(t, string(merged), `"image"`)
		}
	}
	b.Extra["image_input_models"] = []string{"vision"}
	repo.members = []Account{b}
	require.Contains(t, string(fetch("").Body), `"image"`)
	b.Schedulable = false
	repo.members = []Account{b}
	require.Nil(t, fetch(""))
	for _, host := range []string{"api.minimaxi.com", "api.minimax.cn", "api.minimax.io", "api-us.minimax.io"} {
		account := Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://" + host + "/v1"}}
		for _, id := range []string{"MiniMax-M3", "MiniMax-M3.1-flash", "MiniMax-M4", "MiniMax-M4-Highspeed"} {
			_, ok := miniMaxImageRoute(&account, id)
			require.True(t, ok)
		}
		_, ok := miniMaxImageRoute(&account, "MiniMax-M4-other")
		require.False(t, ok)
	}
}

func TestMiniMaxUpstreamModalities032(t *testing.T) {
	account := Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://api.minimax.cn/v1"}}
	project := func(id, fields string) []byte {
		body := convertOpenAIModelListToCodexManifest([]byte(`{"data":[{"id":"` + id + `"` + fields + `}]}`))
		return projectMiniMaxImages(body, []Account{account}, false)
	}
	inferred := project("MiniMax-M4", "")
	require.JSONEq(t, `["text","image"]`, gjson.GetBytes(inferred, "models.0.input_modalities").Raw)
	for _, modalities := range []string{`[]`, `["text"]`, `["text","image"]`} {
		body := project("MiniMax-M4", `,"input_modalities":`+modalities)
		require.JSONEq(t, modalities, gjson.GetBytes(body, "models.0.input_modalities").Raw)
		if !strings.Contains(modalities, "image") {
			require.NotEqual(t, CodexModelsManifestETag(inferred), CodexModelsManifestETag(body))
			for _, order := range [][][]byte{{body, inferred}, {inferred, body}} {
				merged, err := mergePinnedCodexManifestBodies(order, account, account)
				require.NoError(t, err)
				require.NotContains(t, string(merged), `"image"`)
			}
		}
	}
	require.False(t, gjson.GetBytes(project("other", `,"input_modalities":[]`), "models.0.input_modalities").Exists())
	for _, invalid := range []string{`null`, `"text"`, `["unsupported"]`} {
		require.NotContains(t, string(project("MiniMax-M4", `,"input_modalities":`+invalid)), `"image"`)
	}
	account.Credentials["model_mapping"] = map[string]any{"vision": "MiniMax-M4"}
	raw := convertOpenAIModelListToCodexManifest([]byte(`{"data":[{"id":"MiniMax-M4","input_modalities":[]}]}`))
	aliases, err := projectCodexManifestForAccount(raw, &account)
	require.NoError(t, err)
	require.Equal(t, "vision", gjson.GetBytes(aliases, "models.0.slug").String())
	require.NotContains(t, string(projectMiniMaxImages(aliases, []Account{account}, false)), `"image"`)
	account.Extra = map[string]any{"image_input_models": []string{"MiniMax-M4"}}
	require.Contains(t, string(applyAccountImageInputCatalog(raw, account.GetOpenAIBaseURL(), &account)), `"image"`)
}

func TestMiniMaxPinnedPassthrough032(t *testing.T) {
	a := Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"model_mapping": map[string]any{"alias": "unrelated"}},
		Extra:       map[string]any{"openai_passthrough": true}}
	project := func(modalities string) []byte {
		body := []byte(`{"models":[{"slug":"MiniMax-M4","input_modalities":` + modalities + `}]}`)
		projected, err := projectCodexManifestForAccount(body, &a)
		require.NoError(t, err)
		return projected
	}
	vision, text := project(`["text","image"]`), project(`["text"]`)
	require.Equal(t, "MiniMax-M4", gjson.GetBytes(vision, "models.0.slug").String())
	for _, order := range [][][]byte{{vision, text}, {text, vision}} {
		merged, err := mergePinnedCodexManifestBodies(order, a, a)
		require.NoError(t, err)
		require.JSONEq(t, `["text"]`, gjson.GetBytes(merged, "models.0.input_modalities").Raw)
	}
	a.Extra["openai_passthrough_model_filter"] = true
	require.Empty(t, gjson.GetBytes(project(`["text"]`), "models").Array())
}

func TestMiniMaxQuota032(t *testing.T) {
	for _, url := range []string{"https://api.minimax.cn.other/v1", "https://me@api.minimax.cn", "https://api.minimax.cn:8443", "http://api.minimax.cn", "https://relay.example"} {
		require.Empty(t, miniMaxQuotaURL(url))
	}
	account := miniMaxMember032("https://api.minimax.cn:443/v1?test=1", "https://relay.example")
	repo := &miniMaxRepo032{}
	probe := func(json string) *CNProviderQuotaProbeResult {
		repo.updates = nil
		client := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(json))}}
		svc := &CNProviderQuotaService{accountRepo: repo, httpUpstream: client, cfg: &config.Config{}}
		result, err := svc.queryUsageForAccount(context.Background(), &account)
		require.NoError(t, err)
		require.Equal(t, "https://api.minimax.cn/backend/account/token_plan/remains_percent", client.lastReq.URL.String())
		return result
	}
	result := probe(`{"model_remains":[{"model_name":"video","current_interval_used_percent":99},{"model_name":"general","current_interval_status":1,"current_interval_used_percent":"12.5%","current_interval_remaining_percent":80,"end_time":"1800000000000","current_weekly_status":2,"current_weekly_reset_time":1800000000}]}`)
	require.True(t, result.Success, result.Error)
	require.Len(t, result.Tiers, 2)
	require.Equal(t, 12.5, result.Tiers[0].UsedPercent)
	require.Equal(t, 100., result.Tiers[1].UsedPercent)
	require.Equal(t, "2027-01-15T08:00:00Z", result.Tiers[0].ResetAt)
	require.Equal(t, result.Tiers[0].ResetAt, result.Tiers[1].ResetAt)
	result = probe(`{"model_remains":[{"model_name":"general","current_interval_status":3}]}`)
	require.True(t, result.Success)
	require.Empty(t, result.Tiers)
	require.Equal(t, []string{"5h"}, result.UnlimitedWindows)
	require.Equal(t, true, repo.updates["minimax_5h_unlimited"])
	require.Contains(t, repo.updates, "minimax_5h_used_percent")
	require.Nil(t, repo.updates["minimax_5h_used_percent"])
	require.NotContains(t, repo.updates, "minimax_weekly_used_percent")
	result = probe(`{"model_remains":[{"model_name":"general","current_interval_remaining_percent":"100%"}]}`)
	require.True(t, result.Success)
	require.Zero(t, result.Tiers[0].UsedPercent)
	require.Contains(t, repo.updates, "minimax_5h_unlimited")
	require.Nil(t, repo.updates["minimax_5h_unlimited"])
	require.Contains(t, repo.updates, "minimax_5h_reset_at")
	require.Nil(t, repo.updates["minimax_5h_reset_at"])
	require.NotContains(t, repo.updates, "minimax_weekly_reset_at")
	result = probe(`{"model_remains":[{"model_name":"general","current_interval_used_percent":5,"end_time":null,"current_interval_reset_time":"1800000000"}]}`)
	require.True(t, result.Success)
	require.Equal(t, "2027-01-15T08:00:00Z", result.Tiers[0].ResetAt)
	require.Equal(t, result.Tiers[0].ResetAt, repo.updates["minimax_5h_reset_at"])
	result = probe(`{"model_remains":[{"model_name":"general","current_interval_used_percent":5,"end_time":"1800000000000000","current_interval_reset_time":"1800000000"}]}`)
	require.Equal(t, "2027-01-15T08:00:00Z", result.Tiers[0].ResetAt)
	for _, fields := range []string{
		`"current_interval_status":3,"current_weekly_status":null`,
		`"current_interval_status":"","current_interval_used_percent":50`,
		`"current_interval_status":null,"current_interval_used_percent":50`,
		`"current_interval_status":1,"current_interval_used_percent":"0x1p2"`,
	} {
		result = probe(`{"model_remains":[{"model_name":"general",` + fields + `}]}`)
		require.False(t, result.Success, fields)
		require.Nil(t, repo.updates, fields)
	}
	for _, payload := range []string{`{"model_remains":[{"model_name":"general","current_weekly_status":1,"current_weekly_used_percent":"NaN%","current_interval_status":3}]}`, `{"model_remains":[{"model_name":"video","current_interval_status":2}]}`, `{"base_resp":{"status_code":1,"status_msg":"provider-internal"}}`} {
		result = probe(payload)
		require.False(t, result.Success)
		require.Nil(t, repo.updates)
		require.NotContains(t, result.Error, "provider-internal")
	}
}
func TestAntigravityEndpoint032(t *testing.T) {
	t.Setenv(antigravityForwardBaseURLEnv, "")
	require.Equal(t, antigravity.BaseURLs[0], resolveAntigravityForwardBaseURL(nil))
	for _, plan := range []string{" FrEe ", "FREE-tier", "plus", "pro", "ultra", "unknown", ""} {
		a := &Account{Credentials: map[string]any{"plan_type": plan}}
		want := "https://daily-cloudcode-pa.googleapis.com"
		if plan == "unknown" || plan == "" {
			want = antigravity.BaseURLs[0]
		}
		require.Equal(t, want, resolveAntigravityForwardBaseURL(a))
	}
	for _, mode := range []string{"sandbox", "daily", "prod"} {
		t.Setenv(antigravityForwardBaseURLEnv, mode)
		want := antigravity.BaseURLs[1]
		if mode == "prod" {
			want = antigravity.BaseURLs[0]
		}
		require.Equal(t, want, resolveAntigravityForwardBaseURL(&Account{Credentials: map[string]any{"plan_type": "free"}}))
	}
}
