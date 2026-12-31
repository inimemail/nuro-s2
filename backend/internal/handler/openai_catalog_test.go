package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type catalogTestTransport struct {
	*codexModelsFailoverHTTPUpstream
}

func (u catalogTestTransport) DoWithTLS(req *http.Request, proxy string, id int64, n int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, n)
}
func TestOpenAIModelCatalogEndpoints(t *testing.T) {
	t.Setenv("OPENAI_LEGACY_MODEL_LIST", "0")
	repo := &gatewayModelsAccountRepoStub{byGroup: map[int64][]service.Account{1: {
		{ID: 1, Name: "admin-only", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Credentials: map[string]any{"api_key": "secret", "base_url": "https://mock.example/v1"}},
		{ID: 2, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Credentials: map[string]any{"api_key": "secret", "base_url": "https://second.example/v1"}},
	}}}
	upstream := catalogTestTransport{&codexModelsFailoverHTTPUpstream{firstBody: `{"data":[{"id":"gpt-6"},{"id":"extra"}]}`}}
	svc := service.ProvideOpenAIGatewayService(repo, nil, nil, nil, nil, nil, nil, &config.Config{}, nil, nil, nil, nil, nil, upstream, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	defer svc.CloseOpenAIWSPool()
	h := &OpenAIGatewayHandler{gatewayService: svc}
	g := &service.Group{ID: 1, Platform: service.PlatformOpenAI}
	call := func(path, etag string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("GET", path, nil)
		c.Request.Header.Set("If-None-Match", etag)
		tail := strings.TrimPrefix(strings.TrimPrefix(c.Request.URL.Path, "/v1"), "/models")
		if tail != "" {
			c.Params = gin.Params{{Key: "model", Value: tail}}
		}
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 9, GroupID: &g.ID, Group: g})
		require.Equal(t, g.Platform == service.PlatformOpenAI, h.HandleCatalog(c, tail != ""))
		c.Writer.WriteHeaderNow() // Flush status-only responses as gin.Engine does.
		require.NotContains(t, rec.Body.String(), "admin-only")
		require.NotContains(t, rec.Body.String(), "secret")
		return rec
	}
	for _, root := range []string{"/v1/models", "/models"} {
		resp := call(root, "")
		require.Equal(t, 200, resp.Code)
		require.EqualValues(t, 3, gjson.Get(resp.Body.String(), "data.#").Int())
		for _, row := range gjson.Get(resp.Body.String(), "data").Array() {
			require.Equal(t, "model", row.Get("object").String())
			require.Equal(t, "openai", row.Get("owned_by").String())
			require.Positive(t, row.Get("created").Int())
		}
		require.Equal(t, 200, call(root+"/extra", "").Code)
		require.Equal(t, 200, call(root+"/%20extra%20", "").Code)
		redirect := call(root+"/extra/?client_version=1", "")
		require.Equal(t, 301, redirect.Code)
		require.Equal(t, root+"/extra?client_version=1", redirect.Header().Get("Location"))
		require.Equal(t, 404, call(root+"/unlisted", "").Code)
		m := call(root+"?client_version=0.144.1", "")
		require.EqualValues(t, 3, gjson.Get(m.Body.String(), "models.#").Int())
		require.NotEmpty(t, m.Header().Get("ETag"))
		require.Equal(t, 304, call(root+"?client_version=0.144.1", m.Header().Get("ETag")).Code)
	}
	direct := httptest.NewRecorder()
	directCtx, _ := gin.CreateTestContext(direct)
	directCtx.Request = httptest.NewRequest("GET", "/backend-api/codex/models", nil)
	directCtx.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 9, GroupID: &g.ID, Group: g})
	h.CodexModels(directCtx)
	require.EqualValues(t, 3, gjson.Get(direct.Body.String(), "models.#").Int())
	g.CodexModelsManifestConfig = service.GroupCodexModelsManifestConfig{Enabled: true, AccountIDs: []int64{2}}
	require.Equal(t, 404, call("/models/extra", "").Code)
	require.EqualValues(t, 1, gjson.Get(call("/v1/models", "").Body.String(), "data.#").Int())
	g.CodexModelsManifestConfig.AccountIDs = []int64{3}
	require.Equal(t, 503, call("/models", "").Code)
	require.Equal(t, 404, call("/models/%20", "").Code)
	g.Platform = service.PlatformGemini
	call("/models", "")
	t.Setenv("OPENAI_LEGACY_MODEL_LIST", "1")
	require.Nil(t, service.NewOpenAIModelCatalog(svc, nil))
}
