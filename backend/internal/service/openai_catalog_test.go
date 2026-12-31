package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func catalogFixture(t *testing.T, n int, respond func(int64, *http.Request) (int, string)) (*OpenAIModelCatalog, *Group, []Account) {
	t.Helper()
	t.Setenv("OPENAI_LEGACY_MODEL_LIST", "")
	svc := newCodexModelsAPIKeyTestService(&codexModelsMemoryUpstream{do: func(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
		code, body := respond(id, req)
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	}})
	accounts := make([]Account, n)
	for i := range accounts {
		a := newCodexModelsAPIKeyTestAccount("https://mock.example/v1")
		a.ID = int64(i + 1)
		a.Name = fmt.Sprintf("source-%d", i+1)
		a.Schedulable = true
		a.Status = StatusActive
		accounts[i] = *a
	}
	svc.accountRepo = &modelsListAccountRepoStub{byGroup: map[int64][]Account{1: accounts, 2: accounts}}
	c := NewOpenAIModelCatalog(svc, nil)
	t.Cleanup(c.cancel)
	return c, &Group{ID: 1, Platform: PlatformOpenAI}, accounts
}

func TestModelCatalogMergeIsolationAndPins(t *testing.T) {
	var calls atomic.Int64
	c, g, accounts := catalogFixture(t, 5, func(id int64, r *http.Request) (int, string) {
		calls.Add(1)
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if id == 1 {
			return 200, `{"data":[{"id":"upstream"},{"id":"private"}]}`
		}
		return 200, `{"data":[{"id":"gpt-5.6"},{"id":"gpt-6"},{"id":"gpt-6"}]}`
	})
	accounts[0].Credentials["model_mapping"] = map[string]any{"gpt-5.6": "upstream", "bogus": "gpt-6"}
	accounts[2].Schedulable = false
	accounts[3].Platform = PlatformGemini
	until := time.Now().Add(time.Hour)
	accounts[4].RateLimitResetAt = &until
	list := func() *CatalogResult { r, e := c.List(t.Context(), g, "", false, 0); require.NoError(t, e); return r }
	result := list()
	require.Equal(t, []string{"gpt-5.6", "gpt-6"}, result.Models)
	require.Equal(t, []int64{1, 2}, result.Sources["gpt-5.6"])
	require.Equal(t, 2, result.Ready)
	g.CodexModelsManifestConfig = GroupCodexModelsManifestConfig{Enabled: true, AccountIDs: []int64{1, 1, 99}}
	require.Equal(t, []string{"gpt-5.6"}, list().Models)
	g.CodexModelsManifestConfig.AccountIDs = []int64{2, 1}
	require.Equal(t, result.Models, list().Models)
	g.ModelsListConfig = GroupModelsListConfig{Enabled: true, Models: []string{"gpt-6", "gpt-5*"}}
	require.Equal(t, []string{"gpt-6", "gpt-5.6"}, list().Models)
	g.ID = 2
	g.CodexModelsManifestConfig.AccountIDs = []int64{2}
	g.ModelsListConfig.Models = []string{"gpt-6"}
	require.Equal(t, []string{"gpt-6"}, list().Models)
	require.EqualValues(t, 2, calls.Load())
	accounts[1].Credentials["api_key"] = "rotated"
	c.Invalidate()
	list()
	require.EqualValues(t, 3, calls.Load())
	accounts[1].Schedulable = false
	c.Invalidate()
	require.Zero(t, list().Ready)
}

func TestModelCatalogFallbackAndRecovery(t *testing.T) {
	var code atomic.Int64
	code.Store(500)
	c, g, _ := catalogFixture(t, 2, func(id int64, r *http.Request) (int, string) {
		if id == 1 {
			return int(code.Load()), `{"data":[{"id":"a"}]}`
		}
		return 200, `{"data":[{"id":"b"}]}`
	})
	g.CodexModelsManifestConfig = GroupCodexModelsManifestConfig{Enabled: true, AccountIDs: []int64{1}}
	list := func() *CatalogResult { r, e := c.List(t.Context(), g, "", true, 0); require.NoError(t, e); return r }
	require.Zero(t, list().Ready)
	g.CodexModelsManifestConfig.FallbackToScheduler = true
	r := list()
	require.True(t, r.Fallback)
	require.Equal(t, []string{"b"}, r.Models)
	code.Store(200)
	require.Equal(t, []string{"a"}, list().Models)
	code.Store(502)
	r = list()
	require.Equal(t, "stale", r.Accounts[0].State)
	require.Equal(t, []string{"a"}, r.Models)
	code.Store(401)
	require.Equal(t, []string{"b"}, list().Models)
	code.Store(200)
	g.ModelsListConfig = GroupModelsListConfig{Enabled: true, Models: []string{"b"}}
	r = list()
	require.Empty(t, r.Models)
	require.False(t, r.Fallback)
	require.Equal(t, 1, r.Ready)
}

func TestModelCatalogEmptyAndInvalid(t *testing.T) {
	for _, tc := range []struct {
		data  string
		ready int
	}{{`{"data":[]}`, 1}, {`{"data":null}`, 0}, {`{}`, 0}, {`{"error":{"message":"x"},"data":[]}`, 0}, {`{"data":[{}]}`, 0}} {
		c, g, _ := catalogFixture(t, 1, func(int64, *http.Request) (int, string) { return 200, tc.data })
		r, err := c.List(t.Context(), g, "", false, 0)
		require.NoError(t, err)
		require.Equal(t, tc.ready, r.Ready, tc.data)
		require.Empty(t, r.Models)
	}
}
func TestModelCatalogCodexOrderingCapabilityAndVersion(t *testing.T) {
	var calls atomic.Int64
	c, g, _ := catalogFixture(t, 2, func(id int64, r *http.Request) (int, string) {
		calls.Add(1)
		if r.URL.Query().Get("client_version") == "" {
			t.Error("missing version")
		}
		if id == 2 {
			time.Sleep(5 * time.Millisecond)
		}
		return 200, fmt.Sprintf(`{"models":[{"slug":"m%d"},{"slug":"shared","supports_search_tool":%t,"display_name":"from-%d"}]}`, id, id == 2, id)
	})
	g.CodexModelsManifestConfig = GroupCodexModelsManifestConfig{Enabled: true, AccountIDs: []int64{2, 1}}
	r, err := c.List(t.Context(), g, "1.0", false, 0)
	require.NoError(t, err)
	require.NotNil(t, r.Manifest)
	require.Equal(t, []string{"m2", "shared", "m1"}, r.Models)
	require.Equal(t, "from-2", gjson.GetBytes(r.Manifest.Body, "models.1.display_name").String())
	require.False(t, gjson.GetBytes(r.Manifest.Body, "models.1.supports_search_tool").Bool())
	require.Equal(t, CodexModelsManifestETag(r.Manifest.Body), r.Manifest.ETag)
	require.Empty(t, r.Manifest.upstreamETag)
	_, err = c.List(t.Context(), g, "2.0", false, 0)
	require.NoError(t, err)
	require.EqualValues(t, 4, calls.Load())
}
func TestModelCatalogCoalescing(t *testing.T) {
	for _, size := range []int{10, 100, 1000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			var calls, running, peak atomic.Int64
			c, g, _ := catalogFixture(t, size, func(id int64, r *http.Request) (int, string) {
				n := running.Add(1)
				defer running.Add(-1)
				for old := peak.Load(); old < n && !peak.CompareAndSwap(old, n); old = peak.Load() {
				}
				calls.Add(1)
				if id < 5 {
					time.Sleep(time.Millisecond)
				}
				return 200, `{"data":[{"id":"shared"}]}`
			})
			started := time.Now()
			var wg sync.WaitGroup
			for range 1000 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					r, err := c.List(t.Context(), g, "", false, 0)
					if err != nil || r.Ready != size || len(r.Models) != 1 {
						t.Errorf("incomplete result %v", err)
					}
				}()
			}
			wg.Wait()
			require.EqualValues(t, size, calls.Load())
			require.LessOrEqual(t, peak.Load(), int64(2))
			require.EqualValues(t, 1, c.svc.accountRepo.(*modelsListAccountRepoStub).listByGroupCalls.Load())
			t.Logf("1000 callers / %d synthetic sources: %v, peak per host %d", size, time.Since(started), peak.Load())
		})
	}
}
func TestModelCatalogSharedCacheAndBackoff(t *testing.T) {
	var calls atomic.Int64
	c, g, _ := catalogFixture(t, 1, func(int64, *http.Request) (int, string) { calls.Add(1); return 200, `{"data":[{"id":"a"}]}` })
	shared := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { shared.Close() })
	c.shared = shared
	second := NewOpenAIModelCatalog(c.svc, shared)
	defer second.cancel()
	for _, cat := range []*OpenAIModelCatalog{c, second} {
		r, e := cat.List(t.Context(), g, "", false, 0)
		require.NoError(t, e)
		require.Equal(t, 1, r.Ready)
	}
	require.EqualValues(t, 1, calls.Load())
	r := catalogFailure(nil, &codexModelsManifestUpstreamError{statusCode: 429, headers: http.Header{"Retry-After": {"300"}}})
	require.True(t, r.fresh(true))
	require.Greater(t, time.Until(r.Next), 4*time.Minute)
}
func TestModelCatalogPartialAndCancellation(t *testing.T) {
	stop := make(chan struct{})
	c, g, _ := catalogFixture(t, 2, func(id int64, r *http.Request) (int, string) {
		if id == 2 {
			select {
			case <-stop:
			case <-r.Context().Done():
			}
		}
		return 200, fmt.Sprintf(`{"data":[{"id":"%d"}]}`, id)
	})
	c.wait = 100 * time.Millisecond
	r, e := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, e)
	require.True(t, r.Refreshing)
	require.Equal(t, 1, r.Ready)
	close(stop)
	require.Eventually(t, func() bool {
		r, e = c.List(context.Background(), g, "", false, 0)
		return e == nil && !r.Refreshing && r.Ready == 2
	}, time.Second, time.Millisecond)
	data, err := json.Marshal(r)
	require.NoError(t, err)
	require.NotContains(t, string(data), "sk-upstream")
}

func TestModelCatalogChannelAndPinnedRestriction(t *testing.T) {
	c, g, a := catalogFixture(t, 2, func(id int64, _ *http.Request) (int, string) {
		if id == 1 {
			return 200, `{"data":[{"id":"blocked"}]}`
		}
		return 200, `{"data":[{"id":"permitted"}]}`
	})
	a[0].Credentials["model_mapping"] = map[string]any{"alias": "blocked"}
	a[1].Credentials["model_mapping"] = map[string]any{"alias": "permitted"}
	ch := Channel{ID: 7, Status: StatusActive, GroupIDs: []int64{1}, RestrictModels: true, BillingModelSource: BillingModelSourceUpstream,
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"permitted"}}}}
	c.svc.channelService = &ChannelService{}
	c.svc.channelService.cache.Store(populateChannelCache([]Channel{ch}, map[int64]string{1: PlatformOpenAI}))
	for _, version := range []string{"", "0.144.1"} {
		g.CodexModelsManifestConfig = GroupCodexModelsManifestConfig{Enabled: true, AccountIDs: []int64{1}, FallbackToScheduler: true}
		r, e := c.List(t.Context(), g, version, false, 0)
		require.NoError(t, e)
		require.Empty(t, r.Models)
		require.False(t, r.Fallback)
		g.CodexModelsManifestConfig.Enabled = false
		r, e = c.List(t.Context(), g, version, false, 0)
		require.NoError(t, e)
		require.Equal(t, []string{"alias"}, r.Models)
		require.Equal(t, []int64{2}, r.Sources["alias"])
	}
}

func TestModelCatalogOAuthRetirementAndHidden(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-5.6","supports_search_tool":true},{"slug":"gpt-5.4"},{"slug":"gpt-5.5"},{"slug":"codex-auto-review","visibility":"hide"}]}`)
	}))
	defer srv.Close()
	original := chatgptCodexModelsURL
	chatgptCodexModelsURL = srv.URL
	defer func() { chatgptCodexModelsURL = original }()
	c, g, a := catalogFixture(t, 1, nil)
	a[0] = *newCodexModelsTestAccount()
	a[0].Status = StatusActive
	a[0].Schedulable = true
	r, e := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, e)
	require.Equal(t, []string{"gpt-5.6", "gpt-5.4"}, r.Models)
	require.False(t, c.svc.codexToolSearchCache.supports(a[0].ID, a[0].GetOpenAIAccessToken(), "gpt-5.6", time.Now()))
	g.ModelsListConfig = GroupModelsListConfig{Enabled: true, Models: []string{"gpt-5.6"}}
	g.CodexModelsManifestConfig.KeepHiddenAutoModes = true
	r, e = c.List(t.Context(), g, "0.144.1", false, 0)
	require.NoError(t, e)
	require.Equal(t, []string{"gpt-5.6", "codex-auto-review"}, r.Models)
	require.True(t, c.svc.codexToolSearchCache.supports(a[0].ID, a[0].GetOpenAIAccessToken(), "gpt-5.6", time.Now()))
	require.Equal(t, "hide", gjson.GetBytes(r.Manifest.Body, "models.1.visibility").String())
}

func TestModelCatalogRefreshDoesNotResurrectRemovedSource(t *testing.T) {
	var slow atomic.Bool
	stop := make(chan struct{})
	c, g, accounts := catalogFixture(t, 1, func(id int64, r *http.Request) (int, string) {
		if slow.Load() {
			select {
			case <-stop:
			case <-r.Context().Done():
			}
		}
		return 200, `{"data":[{"id":"cached"}]}`
	})
	c.wait = 120 * time.Millisecond
	r, e := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, e)
	require.Equal(t, 1, r.Ready)
	slow.Store(true)
	r, e = c.List(t.Context(), g, "", true, 0)
	require.NoError(t, e)
	require.True(t, r.Refreshing)
	require.Equal(t, []string{"cached"}, r.Models)
	accounts[0].Schedulable = false
	c.Invalidate()
	close(stop)
	r, e = c.List(t.Context(), g, "", false, 0)
	require.NoError(t, e)
	require.Zero(t, r.Ready)
	require.Empty(t, r.Models)
	require.Eventually(t, func() bool { c.mu.Lock(); defer c.mu.Unlock(); return len(c.active) == 0 }, time.Second, time.Millisecond)
	r, e = c.List(t.Context(), g, "", false, 0)
	require.NoError(t, e)
	require.Empty(t, r.Models)
}

func TestModelCatalogProxyAndDeclaredFallback(t *testing.T) {
	var requests atomic.Int64
	c, g, a := catalogFixture(t, 2, func(int64, *http.Request) (int, string) { requests.Add(1); return http.StatusMethodNotAllowed, "" })
	proxy := int64(10)
	a[0].ProxyID = &proxy
	a[1].Credentials["model_mapping"] = map[string]any{"explicit": "upstream", "ignored-*": "*"}
	r, err := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, err)
	require.Equal(t, []string{"explicit"}, r.Models)
	require.EqualValues(t, 1, requests.Load())
	require.Equal(t, "error", r.Accounts[0].State)
	require.Equal(t, "declared", r.Accounts[1].State)
	require.Equal(t, "upstream", r.Accounts[1].Mappings["explicit"])
}

func TestModelCatalogWildcardAndEmptyUpstream(t *testing.T) {
	c, g, a := catalogFixture(t, 2, func(id int64, _ *http.Request) (int, string) {
		if id == 1 {
			return 200, `{"data":[{"id":"gpt-new"},{"id":"private"}]}`
		}
		return 200, `{"data":[]}`
	})
	mapping := map[string]any{"gpt-*": "gpt-*", "my-*": "gpt-new"}
	a[0].Credentials["model_mapping"] = mapping
	g.ModelsListConfig = GroupModelsListConfig{Enabled: true, Models: []string{"my-alias", "gpt-*"}}
	for _, v := range []string{"", "0.144.1"} {
		r, e := c.List(t.Context(), g, v, false, 0)
		require.NoError(t, e)
		require.Equal(t, 2, r.Ready)
		require.Equal(t, []string{"my-alias", "gpt-new"}, r.Models)
		require.Len(t, mapping, 2)
	}
}

func TestModelCatalogSharedSourceRevokesPublishedResults(t *testing.T) {
	var status atomic.Int64
	status.Store(200)
	c, g, _ := catalogFixture(t, 1, func(_ int64, req *http.Request) (int, string) {
		if !HTTPUpstreamRedirectsDisabled(req.Context()) {
			t.Error("catalog requests must not follow redirects")
		}
		if status.Load() == 204 {
			return 200, `{"data":[]}`
		}
		return int(status.Load()), `{"data":[{"id":"shared"}]}`
	})
	other := *g
	other.ID = 2
	list := func(group *Group, version string, force bool) *CatalogResult {
		r, e := c.List(t.Context(), group, version, force, 0)
		require.NoError(t, e)
		return r
	}
	require.NotEmpty(t, list(g, "", false).Models)
	require.NotEmpty(t, list(&other, "", false).Models)
	status.Store(204)
	require.Empty(t, list(g, "", true).Models)
	require.Empty(t, list(&other, "", false).Models)
	status.Store(200)
	require.NotEmpty(t, list(g, "", true).Models)
	require.NotEmpty(t, list(&other, "1.2.3", false).Models)
	status.Store(403)
	require.Zero(t, list(g, "", true).Ready)
	require.Zero(t, list(&other, "1.2.3", false).Ready)
	require.Zero(t, list(&other, "", false).Ready)
}

func TestModelCatalogMalformedRefreshKeepsPriorSnapshot(t *testing.T) {
	for _, tc := range []struct{ version, malformed string }{
		{"", `{"data":[{"id":"leak"},{}]}`},
		{"1", `{"models":[{"slug":42}]}`},
		{"2", `{"data":[{"id":"leak"},{"id":""}]}`},
	} {
		var calls atomic.Int64
		c, g, _ := catalogFixture(t, 1, func(_ int64, req *http.Request) (int, string) {
			if calls.Add(1) == 1 {
				return 200, `{"data":[{"id":"previous"}]}`
			}
			return 200, tc.malformed
		})
		r, e := c.List(t.Context(), g, tc.version, false, 0)
		require.NoError(t, e)
		require.Equal(t, 1, r.Ready)
		r, e = c.List(t.Context(), g, tc.version, true, 0)
		require.NoError(t, e)
		require.Equal(t, []string{"previous"}, r.Models)
		require.Equal(t, "stale", r.Accounts[0].State)
	}
}

func TestModelCatalogHiddenIDsInCompatibleResponses(t *testing.T) {
	for _, data := range []string{
		`{"data":[{"id":"codex-auto-review","visibility":"hide"},{"id":"visible"}]}`,
		`{"models":[{"id":"alias","slug":"codex-auto-check","visibility":" HIDE "},{"slug":"visible"}]}`,
		`[{"id":"codex-auto-check","visibility":"hide"},{"name":"visible"}]`,
		`{"models":{"codex-auto-check":{"visibility":"hide"},"visible":{}}}`,
	} {
		ids, err := catalogListIDs([]byte(data))
		require.NoError(t, err)
		require.Equal(t, []string{"visible"}, ids)
	}
}

func TestModelCatalogRetryAfterAcrossVersions(t *testing.T) {
	var calls atomic.Int64
	c, g, _ := catalogFixture(t, 1, func(int64, *http.Request) (int, string) {
		calls.Add(1)
		return 429, ""
	})
	for _, version := range []string{"", "1.0", "1.1", ""} {
		r, err := c.List(t.Context(), g, version, true, 0)
		require.NoError(t, err)
		require.Zero(t, r.Ready)
		require.Equal(t, 429, r.Accounts[0].Status)
	}
	require.EqualValues(t, 1, calls.Load())
}

func TestModelCatalogExpiredSnapshotsStayExpired(t *testing.T) {
	b := newCatalogAggregate(&Group{}, "")
	b.ready = 1
	b.expires = time.Now().Add(-time.Second)
	for _, partial := range []bool{true, false} {
		r, err := b.result(partial)
		require.NoError(t, err)
		require.False(t, r.current())
	}
}

func TestModelCatalogCodexConservativeDescriptors(t *testing.T) {
	c, g, _ := catalogFixture(t, 2, func(id int64, _ *http.Request) (int, string) {
		if id == 1 {
			return 200, `{"accounts":["internal"],"sources":{"hidden":[1]},"models":[{"slug":"shared","context_window":200000,"supports_parallel_tool_calls":true,"default_reasoning_level":"high","supported_reasoning_levels":[{"effort":"medium"},{"effort":"high"}],"input_modalities":["text","image"]}]}`
		}
		return 200, `{"models":[{"slug":"shared","context_window":64000,"supports_parallel_tool_calls":false,"supported_reasoning_levels":[{"effort":"medium"}],"input_modalities":["text"]}]}`
	})
	r, err := c.List(t.Context(), g, "0.144.1", false, 0)
	require.NoError(t, err)
	require.Equal(t, 2, r.Ready)
	require.NotNil(t, r.Manifest)
	data := r.Manifest.Body
	require.False(t, gjson.GetBytes(data, "sources").Exists())
	require.False(t, gjson.GetBytes(data, "accounts").Exists())
	m := gjson.GetBytes(data, "models.0")
	require.EqualValues(t, 64000, m.Get("context_window").Int())
	require.False(t, m.Get("supports_parallel_tool_calls").Bool())
	require.Equal(t, "medium", m.Get("default_reasoning_level").String())
	require.EqualValues(t, 1, m.Get("supported_reasoning_levels.#").Int())
	require.JSONEq(t, `["text"]`, m.Get("input_modalities").Raw)
}

func TestModelCatalogImagePoolAndPassthrough(t *testing.T) {
	c, g, a := catalogFixture(t, 3, func(_ int64, _ *http.Request) (int, string) {
		return 200, `{"data":[{"id":"gpt-image-1"},{"id":"gpt-5.6"}]}`
	})
	a[0].Credentials["pool_mode"] = true
	a[0].Credentials["image_pool_mode"] = true
	a[1].Credentials["pool_mode"] = true
	a[2].Credentials["model_mapping"] = map[string]any{"alias": "gpt-5.6"}
	a[2].Extra = map[string]any{"openai_passthrough": true}
	for _, v := range []string{"", "0.144.1"} {
		r, e := c.List(t.Context(), g, v, false, 0)
		require.NoError(t, e)
		require.Equal(t, []int64{1, 3}, r.Sources["gpt-image-1"])
		require.Equal(t, []int64{2, 3}, r.Sources["gpt-5.6"])
		require.NotContains(t, r.Models, "alias")
	}
	a[2].Extra["openai_passthrough_model_filter"] = true
	c.Invalidate()
	r, e := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, e)
	require.Equal(t, []int64{1}, r.Sources["gpt-image-1"])
	require.Equal(t, []int64{2}, r.Sources["gpt-5.6"])
}

func TestModelCatalogCompatibleHiddenAutoModes(t *testing.T) {
	for _, field := range []string{"data", "models"} {
		c, g, _ := catalogFixture(t, 1, func(_ int64, _ *http.Request) (int, string) {
			return 200, fmt.Sprintf(`{"%s":[{"id":"codex-auto-review","visibility":"hide"},{"id":"visible"}]}`, field)
		})
		g.ModelsListConfig = GroupModelsListConfig{Enabled: true, Models: []string{"visible"}}
		g.CodexModelsManifestConfig.KeepHiddenAutoModes = true
		r, err := c.List(t.Context(), g, "1.0", false, 0)
		require.NoError(t, err)
		require.Equal(t, []string{"visible", "codex-auto-review"}, r.Models)
		require.Equal(t, "hide", gjson.GetBytes(r.Manifest.Body, "models.1.visibility").String())
	}
}

func TestModelCatalogRedisReconnectAfterDenial(t *testing.T) {
	var status atomic.Int64
	status.Store(200)
	c, g, _ := catalogFixture(t, 1, func(_ int64, _ *http.Request) (int, string) {
		return int(status.Load()), `{"data":[{"id":"previous"}]}`
	})
	shared := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	defer shared.Close()
	c.shared = shared
	r, err := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, err)
	require.Equal(t, 1, r.Ready)
	c.shared = nil
	status.Store(401)
	r, err = c.List(t.Context(), g, "", true, 0)
	require.NoError(t, err)
	require.Zero(t, r.Ready)
	c.shared = shared
	status.Store(502)
	r, err = c.List(t.Context(), g, "", true, 0)
	require.NoError(t, err)
	require.Zero(t, r.Ready)
	require.Empty(t, r.Models)
}

func TestModelCatalogOverlappingManualRefreshes(t *testing.T) {
	var calls [4]atomic.Int64
	release := make(chan struct{})
	c, g, _ := catalogFixture(t, 3, func(id int64, req *http.Request) (int, string) {
		n := calls[id].Add(1)
		if id == 1 && n == 2 {
			select {
			case <-release:
			case <-req.Context().Done():
			}
		}
		return 200, fmt.Sprintf(`{"data":[{"id":"m%d-v%d"}]}`, id, n)
	})
	_, err := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, err)
	c.wait = 70 * time.Millisecond
	for _, id := range []int64{1, 2, 2} {
		r, err := c.List(t.Context(), g, "", true, id)
		require.NoError(t, err)
		require.True(t, r.Refreshing)
	}
	close(release)
	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.active) == 0
	}, time.Second, time.Millisecond)
	r, err := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, err)
	require.Equal(t, []string{"m1-v2", "m2-v2", "m3-v1"}, r.Models)
	require.EqualValues(t, 2, calls[2].Load())
	require.EqualValues(t, 1, calls[3].Load())
}

func TestModelCatalogGroupInvalidationAfterRawEviction(t *testing.T) {
	var empty atomic.Bool
	c, g, _ := catalogFixture(t, 1, func(_ int64, _ *http.Request) (int, string) {
		if empty.Load() {
			return 200, `{"data":[]}`
		}
		return 200, `{"data":[{"id":"removed"}]}`
	})
	// Simulate a large Codex body being evicted before its group result.
	c.raw.limit = 1
	other := *g
	other.ID = 2
	r, err := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, err)
	require.Equal(t, []string{"removed"}, r.Models)
	empty.Store(true)
	_, err = c.List(t.Context(), &other, "", true, 0)
	require.NoError(t, err)
	r, err = c.List(t.Context(), g, "", false, 0)
	require.NoError(t, err)
	require.Empty(t, r.Models)
	require.Equal(t, 1, r.Ready)
}

func TestModelCatalogExplicitOAuthImageAlias(t *testing.T) {
	a := newCodexModelsTestAccount()
	a.Schedulable = true
	a.Status = StatusActive
	a.Credentials["model_mapping"] = map[string]any{"my-image": "gpt-image-1", "other": "unavailable"}
	g := &Group{ID: 1, Platform: PlatformOpenAI}
	r := &catalogRaw{Body: []byte(`["gpt-5.6"]`)}
	ids, err := publicCatalogIDs(t.Context(), a, r, g, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"my-image"}, ids)
	r.Body = []byte(`[]`)
	ids, err = publicCatalogIDs(t.Context(), a, r, g, nil)
	require.NoError(t, err)
	require.Empty(t, ids)
}

func TestModelCatalogForcedRefreshJoinsColdFetch(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int64
	c, g, _ := catalogFixture(t, 1, func(_ int64, req *http.Request) (int, string) {
		calls.Add(1)
		select {
		case <-release:
		case <-req.Context().Done():
		}
		return 200, `{"data":[{"id":"fresh"}]}`
	})
	c.wait = 75 * time.Millisecond
	for _, force := range []bool{false, true} {
		r, err := c.List(t.Context(), g, "", force, 0)
		require.NoError(t, err)
		require.True(t, r.Refreshing)
	}
	close(release)
	require.Eventually(t, func() bool {
		r, e := c.List(t.Context(), g, "", false, 0)
		return e == nil && !r.Refreshing && r.Ready == 1
	}, time.Second, time.Millisecond)
	require.EqualValues(t, 1, calls.Load())
}

func TestModelCatalogRefreshRetainsSettledRowsAfterRevocation(t *testing.T) {
	var refreshing atomic.Bool
	release := make(chan struct{})
	c, g, _ := catalogFixture(t, 2, func(id int64, req *http.Request) (int, string) {
		if refreshing.Load() && id == 2 {
			select {
			case <-release:
			case <-req.Context().Done():
			}
			return 403, ""
		}
		return 200, fmt.Sprintf(`{"data":[{"id":"model-%d"}]}`, id)
	})
	_, e := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, e)
	c.wait = 150 * time.Millisecond
	refreshing.Store(true)
	preview, e := c.List(t.Context(), g, "", true, 0)
	require.NoError(t, e)
	require.True(t, preview.Refreshing)
	require.Equal(t, []string{"model-1", "model-2"}, preview.Models)
	c.mu.Lock()
	var run *catalogRun
	for _, current := range c.active {
		run = current
	}
	c.mu.Unlock()
	require.NotNil(t, run)
	close(release)
	select {
	case <-run.done:
	case <-time.After(time.Second):
		t.Fatal("refresh did not complete")
	}
	// Examine the last published preview independently of wall-clock races
	// between the collector receiving the denied result and returning.
	require.False(t, preview.current())
	r := run.preview()
	require.NotNil(t, r)
	require.Equal(t, []string{"model-1"}, r.Models)
	require.Equal(t, []string{"model-1"}, run.result.Models)
}

func TestModelCatalogReprojectsChangedSourceDuringBuild(t *testing.T) {
	var empty atomic.Bool
	waiting, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	c, g, _ := catalogFixture(t, 2, func(id int64, req *http.Request) (int, string) {
		if id == 2 {
			if calls.Add(1) == 1 {
				close(waiting)
				select {
				case <-release:
				case <-req.Context().Done():
				}
			}
			return 200, `{"data":[{"id":"keep"}]}`
		}
		if empty.Load() {
			return 200, `{"data":[]}`
		}
		return 200, `{"data":[{"id":"removed"}]}`
	})
	other := *g
	other.ID = 2
	other.CodexModelsManifestConfig = GroupCodexModelsManifestConfig{Enabled: true, AccountIDs: []int64{1}}
	_, e := c.List(t.Context(), &other, "", false, 0)
	require.NoError(t, e)
	type response struct {
		r *CatalogResult
		e error
	}
	done := make(chan response, 1)
	go func() {
		r, e := c.List(t.Context(), g, "", false, 0)
		done <- response{r, e}
	}()
	select {
	case <-waiting:
	case <-time.After(time.Second):
		t.Fatal("second account was not requested")
	}
	empty.Store(true)
	_, e = c.List(t.Context(), &other, "", true, 0)
	close(release)
	require.NoError(t, e)
	result := <-done
	require.NoError(t, result.e)
	require.Equal(t, []string{"keep"}, result.r.Models)
	require.EqualValues(t, 1, calls.Load())
}

func TestModelCatalogCancelledWorkerDoesNotBackOff(t *testing.T) {
	started := make(chan struct{})
	var calls atomic.Int64
	c, g, a := catalogFixture(t, 1, func(_ int64, req *http.Request) (int, string) {
		if calls.Add(1) == 1 {
			close(started)
			<-req.Context().Done()
			return 200, ""
		}
		return 200, `{"data":[{"id":"ready"}]}`
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	source := catalogSourceKey(&a[0], &a[0])
	key := catalogRawKey(source, a[0].ID, "")
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.refresh(ctx, g.ID, &a[0], &a[0], "", key, source, false)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("refresh did not start")
	}
	cancel()
	<-done
	r, err := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, err)
	require.Equal(t, []string{"ready"}, r.Models)
	require.EqualValues(t, 2, calls.Load())
}

func TestModelCatalogReplicaRefresh(t *testing.T) {
	for _, kind := range []string{"empty", "denied-other-version", "limited-other-version"} {
		t.Run(kind, func(t *testing.T) {
			var calls atomic.Int64
			var status atomic.Int64
			status.Store(200)
			first, g, _ := catalogFixture(t, 1, func(_ int64, _ *http.Request) (int, string) {
				calls.Add(1)
				switch status.Load() {
				case 200:
					return 200, `{"data":[{"id":"previous"}]}`
				case 204:
					return 200, `{"data":[]}`
				default:
					return int(status.Load()), ""
				}
			})
			shared := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
			t.Cleanup(func() { _ = shared.Close() })
			first.shared = shared
			second := NewOpenAIModelCatalog(first.svc, shared)
			defer second.cancel()
			version := ""
			if kind == "denied-other-version" {
				version = "0.144.1"
			}
			if kind != "limited-other-version" {
				r, err := second.List(t.Context(), g, version, false, 0)
				require.NoError(t, err)
				require.Equal(t, []string{"previous"}, r.Models)
			}
			switch kind {
			case "empty":
				status.Store(204)
			case "denied-other-version":
				status.Store(403)
			case "limited-other-version":
				status.Store(429)
				version = "1.0"
			}
			_, err := first.List(t.Context(), g, "", true, 0)
			require.NoError(t, err)
			// Rebuild the group while this replica still has warm account data.
			second.Invalidate()
			if kind == "denied-other-version" {
				status.Store(502)
			}
			r, err := second.List(t.Context(), g, version, false, 0)
			require.NoError(t, err)
			require.Empty(t, r.Models)
			switch kind {
			case "limited-other-version":
				require.EqualValues(t, 1, calls.Load())
				require.Equal(t, 429, r.Accounts[0].Status)
			case "empty":
				require.Equal(t, 1, r.Ready)
				require.EqualValues(t, 2, calls.Load())
			case "denied-other-version":
				require.Zero(t, r.Ready)
			}
		})
	}
}

func TestModelCatalogPassthroughUsesActualSlugForRetirement(t *testing.T) {
	a := newCodexModelsTestAccount()
	a.Status = StatusActive
	a.Schedulable = true
	a.Extra = map[string]any{"openai_passthrough": true}
	a.Credentials["model_mapping"] = map[string]any{"gpt-5.5": "gpt-5.6", "gpt-5.6": "gpt-5.5"}
	c, g, _ := catalogFixture(t, 1, nil)
	agg := newCatalogAggregate(g, "1.0")
	agg.rows = []CatalogAccount{{ID: a.ID}}
	err := agg.add(t.Context(), c.svc, nil, 0, a, &catalogRaw{At: time.Now(), Body: []byte(`{"models":[{"slug":"gpt-5.5"},{"slug":"gpt-5.6"}]}`)})
	require.NoError(t, err)
	r, err := agg.result(false)
	require.NoError(t, err)
	require.Equal(t, []string{"gpt-5.6"}, r.Models)
}

func TestModelCatalogPassthroughFilterAndChannelUseSlug(t *testing.T) {
	for _, declared := range []bool{false, true} {
		c, g, a := catalogFixture(t, 1, func(int64, *http.Request) (int, string) {
			if declared {
				return 404, ""
			}
			return 200, `{"data":[{"id":"allowed"},{"id":"blocked"},{"id":"other"}]}`
		})
		a[0].Extra = map[string]any{"openai_passthrough": true, "openai_passthrough_model_filter": true}
		a[0].Credentials["model_mapping"] = map[string]any{"allowed": "blocked", "blocked": "allowed"}
		ch := Channel{ID: 7, Status: StatusActive, GroupIDs: []int64{1}, RestrictModels: true, BillingModelSource: BillingModelSourceUpstream,
			ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"allowed", "other"}}}}
		c.svc.channelService = &ChannelService{}
		c.svc.channelService.cache.Store(populateChannelCache([]Channel{ch}, map[int64]string{1: PlatformOpenAI}))
		for _, v := range []string{"", "1.0"} {
			r, e := c.List(t.Context(), g, v, false, 0)
			require.NoError(t, e)
			require.Equal(t, []string{"allowed"}, r.Models)
			require.Equal(t, "blocked", a[0].GetMappedModel("allowed"))
		}
	}
}

type catalogParentRepo struct {
	*modelsListAccountRepoStub
	parent *Account
}

func (r *catalogParentRepo) GetByIDs(context.Context, []int64) ([]*Account, error) {
	return []*Account{r.parent}, nil
}

func TestModelCatalogParentAndProxyEligibility(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		t.Error("paused parent should not be probed")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer upstream.Close()
	original := chatgptCodexModelsURL
	chatgptCodexModelsURL = upstream.URL
	defer func() { chatgptCodexModelsURL = original }()
	c, g, a := catalogFixture(t, 3, func(id int64, _ *http.Request) (int, string) {
		if id != 3 {
			t.Errorf("unexpected request for %d", id)
		}
		return 200, `{"data":[{"id":"fallback"}]}`
	})
	parent := newCodexModelsTestAccount()
	parent.ID = 11
	parent.Status = StatusActive
	later := time.Now().Add(time.Minute)
	parent.TempUnschedulableUntil = &later
	c.svc.accountRepo = &catalogParentRepo{c.svc.accountRepo.(*modelsListAccountRepoStub), parent}
	a[0].ParentAccountID = &parent.ID
	proxyID := int64(7)
	a[1].ProxyID = &proxyID
	c.svc.openaiProxyStreamCircuitOnce.Do(func() {
		c.svc.openaiProxyStreamCircuit = newOpenAIProxyStreamCircuit(openAIProxyStreamCircuitSettings{enabled: true, failureThreshold: 1})
	})
	c.svc.openaiProxyStreamCircuit.recordFailure(proxyID, time.Now())
	g.CodexModelsManifestConfig = GroupCodexModelsManifestConfig{Enabled: true, AccountIDs: []int64{1, 2}, FallbackToScheduler: true}
	r, err := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, err)
	require.True(t, r.Fallback)
	require.Equal(t, []string{"fallback"}, r.Models)
	require.Len(t, r.Accounts, 2)
	require.Equal(t, "error", r.Accounts[0].State)
	require.True(t, c.svc.isOpenAIProxyStreamQuarantined(&a[1]))
}

func TestModelCatalogReplicaBatchedMetadata(t *testing.T) {
	const count = 513
	c, g, accounts := catalogFixture(t, count, func(int64, *http.Request) (int, string) {
		t.Error("unchanged warm sources must not be fetched")
		return 500, ""
	})
	shared := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = shared.Close() })
	c.shared = shared
	now := time.Now()
	for i := range accounts {
		a := &accounts[i]
		sourceKey := catalogSourceKey(a, a)
		key := catalogRawKey(sourceKey, a.ID, "")
		source := &catalogSource{}
		rev := &catalogRevision{source: source, checked: now.UnixNano(), snapshot: now.UnixNano()}
		raw := &catalogRaw{Checked: now, At: now, Next: now.Add(time.Minute), Body: []byte(`["same"]`), revision: rev}
		c.sources.put(sourceKey, source, 64)
		c.revisions.put(key, rev, 40)
		c.raw.put(key, raw, 300)
		if i == count-1 {
			updated := *raw
			updated.Checked = now.Add(time.Millisecond)
			updated.Body = []byte(`["new"]`)
			encoded, err := json.Marshal(updated)
			require.NoError(t, err)
			require.NoError(t, shared.MSet(t.Context(), key, encoded, key+":checked", updated.Checked.UnixNano()).Err())
		}
	}
	r, e := c.List(t.Context(), g, "", false, 0)
	require.NoError(t, e)
	require.Equal(t, count, r.Ready)
	require.Len(t, r.Sources["same"], count-1)
	require.Equal(t, []int64{count}, r.Sources["new"])
}

func TestModelCatalogReplicaLeaseReleasedOnCancellation(t *testing.T) {
	server := miniredis.RunT(t)
	shared := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer shared.Close()
	c, _, _ := catalogFixture(t, 0, nil)
	c.shared = shared
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	key := catalogRawKey("cancelled", 1, "")
	c.sharedFetch(ctx, key, "cancelled", &catalogSource{}, nil, false, func(*catalogRaw) *catalogRaw {
		require.True(t, server.Exists(key+":refresh"))
		cancel()
		return &catalogRaw{Failures: 1, Next: time.Now().Add(time.Minute)}
	})
	require.False(t, server.Exists(key+":refresh"))
	require.False(t, server.Exists(key))
	require.False(t, server.Exists(key+":checked"))
}

func TestModelCatalogRevocationDuringFailedRefresh(t *testing.T) {
	for _, timing := range []string{"local", "redis", "late"} {
		t.Run(timing, func(t *testing.T) {
			server := miniredis.RunT(t)
			var sourceKey string
			var calls atomic.Int64
			var source *catalogSource
			var cutoff int64
			c, g, accounts := catalogFixture(t, 1, func(int64, *http.Request) (int, string) {
				if calls.Add(1) == 1 {
					return 200, `{"data":[{"id":"previous"}]}`
				}
				switch timing {
				case "local":
					source.revoke(cutoff)
				case "redis":
					// Another instance received a denial for a different version
					// after this instance acquired the refresh lease.
					if err := server.Set(catalogReplicaPrefix(sourceKey)+":revoked", fmt.Sprint(cutoff)); err != nil {
						t.Error(err)
					}
				}
				return 502, ""
			})
			shared := redis.NewClient(&redis.Options{Addr: server.Addr()})
			t.Cleanup(func() { _ = shared.Close() })
			c.shared = shared
			r, err := c.List(t.Context(), g, "", false, 0)
			require.NoError(t, err)
			require.Equal(t, []string{"previous"}, r.Models)
			sourceKey = catalogSourceKey(&accounts[0], &accounts[0])
			source = r.revisions[0].source
			cutoff = time.Now().UnixNano()
			r, err = c.List(t.Context(), g, "", true, 0)
			require.NoError(t, err)
			require.EqualValues(t, 2, calls.Load())
			require.Equal(t, 502, r.Accounts[0].Status)
			if timing == "late" {
				require.Equal(t, "stale", r.Accounts[0].State)
				require.True(t, r.current())
				source.revoke(cutoff)
				require.False(t, r.current(), "a later failed check cannot renew a revoked snapshot")
				return
			}
			require.Zero(t, r.Ready)
			require.Empty(t, r.Models)
			key := catalogRawKey(sourceKey, accounts[0].ID, "")
			var stored catalogRaw
			data, err := shared.Get(t.Context(), key).Bytes()
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(data, &stored))
			require.Empty(t, stored.Body)
			require.True(t, stored.At.IsZero())
			require.True(t, stored.fresh(false), "keep the failed refresh backoff")
		})
	}
}

func TestModelCatalogCancelledBeforeList(t *testing.T) {
	c, g, _ := catalogFixture(t, 1, func(int64, *http.Request) (int, string) { return 200, `{"data":[]}` })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := c.List(ctx, g, "0.144.1", true, 0)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, c.versions.get("1"), "cancelled callers must not start a group refresh")
}

func TestModelCatalogMergedWindowBounds(t *testing.T) {
	full := json.RawMessage(`{"context_window":200000,"max_context_window":300000,"auto_compact_token_limit":180000}`)
	for _, other := range []string{`{"max_context_window":64000}`, `{"context_window":64000}`} {
		for _, reverse := range []bool{false, true} {
			first, next := full, json.RawMessage(other)
			if reverse {
				first, next = next, first
			}
			data, err := intersectCatalogDescriptors(first, next)
			require.NoError(t, err)
			require.EqualValues(t, 64000, gjson.GetBytes(data, "context_window").Int())
			require.EqualValues(t, 64000, gjson.GetBytes(data, "auto_compact_token_limit").Int())
		}
	}
}

type catalogTaskTestRepo struct {
	agentIdentityCredentialsRepo
	changed bool
	checks  int
}

func (r *catalogTaskTestRepo) UpdateOpenAIOAuthCredentialsIfUnchanged(ctx context.Context, id int64, expected map[string]any, proxy *int64, next map[string]any) (bool, error) {
	r.checks++
	if r.changed || expected["task_id"] == next["task_id"] {
		return false, nil
	}
	return true, r.UpdateCredentials(ctx, id, next)
}

func TestModelCatalogAgentTaskIsolation(t *testing.T) {
	key, privateKey := newTestAgentIdentityKey(t)
	var registrations atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.Method == http.MethodPost {
			registrations.Add(1)
			_, _ = io.WriteString(w, `{"task_id":"renewed"}`)
			return
		}
		if registrations.Load() == 0 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"code":"invalid_task_id"}`)
			return
		}
		_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-5.6"}]}`)
	}))
	defer srv.Close()
	oldBase, oldModels := openAIAgentIdentityAuthAPIBaseURL, chatgptCodexModelsURL
	openAIAgentIdentityAuthAPIBaseURL, chatgptCodexModelsURL = srv.URL, srv.URL+"/models"
	defer func() { openAIAgentIdentityAuthAPIBaseURL, chatgptCodexModelsURL = oldBase, oldModels }()
	for _, task := range []string{"", "expired"} {
		for _, mode := range []string{"ordinary", "codex", "changed", "legacy"} {
			t.Run(mode+"/"+task, func(t *testing.T) {
				registrations.Store(0)
				account := &Account{ID: 77, Type: AccountTypeOAuth, Platform: PlatformOpenAI, Credentials: map[string]any{
					"auth_mode": OpenAIAuthModeAgentIdentity, "agent_runtime_id": key.runtimeID, "agent_private_key": privateKey, "task_id": task,
				}}
				repo := &catalogTaskTestRepo{changed: mode == "changed"}
				s := &OpenAIGatewayService{accountRepo: repo, openaiWSPool: &openAIWSConnPool{}}
				pool := s.openaiWSPool.getOrCreateAccountPool(account.ID)
				pool.pinnedConns["active"] = 1
				if mode == "legacy" {
					_, err := s.fetchRawCodexModelsManifest(t.Context(), account, "1.0", "")
					require.NoError(t, err)
					require.EqualValues(t, 1, registrations.Load())
					require.Empty(t, pool.pinnedConns)
					return
				}
				version := ""
				if mode == "codex" {
					version = "1.0"
				}
				raw, err := s.discoverCatalog(t.Context(), account, account, version)
				require.Equal(t, 1, pool.pinnedConns["active"])
				require.Equal(t, task, account.GetCredential("task_id"))
				require.Equal(t, 1, repo.checks)
				if mode == "changed" {
					require.Error(t, err)
					require.Nil(t, raw)
					require.Nil(t, repo.credentials)
					return
				}
				// First use of an imported account without a task ID must work
				// for ordinary clients as well as native Codex clients.
				require.NoError(t, err)
				require.Contains(t, string(raw.Body), "gpt-5.6")
				require.EqualValues(t, 1, registrations.Load())
				require.Equal(t, "renewed", repo.credentials["task_id"])
			})
		}
	}
}
