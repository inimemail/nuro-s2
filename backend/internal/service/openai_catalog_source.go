package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
)

var errCatalogInvalid = errors.New("invalid upstream catalog")

// Registration can finish after an admin edit. Only persist the task ID
// against the credentials and proxy that started this catalog fetch.
type catalogAgentTaskRepo struct {
	AccountRepository
	accountID int64
	expected  map[string]any
	proxyID   *int64
}

func (r *catalogAgentTaskRepo) UpdateCredentials(ctx context.Context, id int64, credentials map[string]any) error {
	writer, ok := r.AccountRepository.(OpenAIOAuthRefreshSuccessRepository)
	if !ok || id != r.accountID {
		return errCatalogUnavailable
	}
	next := maps.Clone(r.expected)
	next["task_id"] = credentials["task_id"]
	applied, err := writer.UpdateOpenAIOAuthCredentialsIfUnchanged(ctx, id, r.expected, r.proxyID, next)
	if err != nil {
		return err
	}
	if !applied {
		return errCatalogUnavailable
	}
	r.expected = next
	return nil
}

// Keep the account's original transport, proxy and headers. The normal public
// list only needs IDs. Codex must retain descriptors and version-specific fields.
func (s *OpenAIGatewayService) discoverCatalog(ctx context.Context, a, cred *Account, version string) (*catalogRaw, error) {
	if a.ProxyID != nil && (a.Proxy == nil || a.Proxy.ID != *a.ProxyID || resolveAccountProxyURL(a) == "") {
		return nil, errCatalogInvalid
	}
	oauth := cred.IsOpenAIOAuthLike()
	if oauth || (version != "" && !isOfficialOpenAIModelsBaseURL(cred.GetOpenAIBaseURL())) {
		manifest, e := s.fetchCodexFromCredential(ctx, a, cred, version, "", true)
		if e != nil {
			var u *codexModelsManifestUpstreamError
			if !oauth && errors.As(e, &u) && (u.statusCode == 404 || u.statusCode == 405 || u.statusCode == 501) {
				return s.discoverOpenAIList(ctx, a, true)
			}
			return nil, e
		}
		if manifest == nil || validateCodexModelsManifestEnvelope(manifest.Body) != nil {
			return nil, errCatalogInvalid
		}
		items := gjson.GetBytes(manifest.Body, "models").Array()
		ids := make([]string, 0, len(items))
		for _, item := range items {
			value := item.Get("slug")
			slug := strings.TrimSpace(value.String())
			if value.Type != gjson.String || slug == "" || slug != value.String() {
				return nil, errCatalogInvalid
			}
			if strings.HasPrefix(slug, "codex-auto-") && strings.EqualFold(strings.TrimSpace(item.Get("visibility").String()), "hide") {
				continue
			}
			ids = append(ids, slug)
		}
		if version != "" {
			// Preserve native ToolSearch discovery for actual Codex clients only.
			if a.IsOpenAIOAuth() && !a.IsCredentialShadow() && !a.IsOpenAIAgentIdentity() {
				s.codexToolSearchCache.store(a.ID, strings.TrimSpace(cred.GetOpenAIAccessToken()), manifest, time.Now())
			}
			return &catalogRaw{Body: manifest.Body, Tag: manifest.upstreamETag}, nil
		}
		body, _ := json.Marshal(ids)
		return &catalogRaw{Body: body}, nil
	}
	return s.discoverOpenAIList(ctx, a, version != "")
}

func (s *OpenAIGatewayService) discoverOpenAIList(ctx context.Context, a *Account, codex bool) (*catalogRaw, error) {
	if !a.IsOpenAIApiKey() || s.httpUpstream == nil {
		return nil, errCatalogInvalid
	}
	client := AccountTestService{cfg: s.cfg, httpUpstream: s.httpUpstream, tlsFPProfileService: s.tlsFPProfileService}
	req, err := client.buildOpenAIUpstreamModelsRequest(WithHTTPUpstreamRedirectsDisabled(ctx), a)
	if err != nil {
		return nil, err
	}
	resp, err := client.doUpstreamModelsRequest(req, resolveAccountProxyURL(a), a)
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.Body == nil {
		return nil, errCatalogInvalid
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		// Only an explicitly unsupported endpoint may use administrator declarations.
		return &catalogRaw{Declared: true}, nil
	case http.StatusOK:
	default:
		return nil, &codexModelsManifestUpstreamError{statusCode: resp.StatusCode, headers: resp.Header}
	}
	limit := resolveModelsListReadLimit(s.cfg)
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit || !json.Valid(data) {
		return nil, errCatalogInvalid
	}
	ids, err := catalogListIDs(data)
	if err != nil {
		return nil, err
	}
	var body []byte
	if codex {
		ids = slices.DeleteFunc(ids, isOpenAIImageGenerationModel)
		body, err = buildCatalogManifest(ids)
	} else {
		body, err = json.Marshal(ids)
	}
	if err != nil {
		return nil, err
	}
	return &catalogRaw{Body: body}, nil
}

// A malformed entry must not turn a previous successful snapshot into a
// partial (or empty) success. Keep the existing provider ID precedence.
func catalogListIDs(data []byte) ([]string, error) {
	root := gjson.ParseBytes(data)
	list, models := root.Get("data"), root.Get("models")
	if root.Get("error").Type != gjson.Null || !(root.IsArray() || list.IsArray() || models.IsArray() || models.IsObject()) {
		return nil, errCatalogInvalid
	}
	invalid := false
	ids, err := extractUpstreamModelIDsWithSelector(data, func(entry upstreamModelEntry) string {
		id := upstreamModelEntryID(entry)
		if strings.TrimSpace(id) == "" {
			invalid = true
		}
		return id
	})
	if err != nil || invalid {
		return nil, errCatalogInvalid
	}
	hidden := map[string]bool{}
	hide := func(key, item gjson.Result) bool {
		if !strings.EqualFold(strings.TrimSpace(item.Get("visibility").String()), "hide") {
			return true
		}
		id := upstreamModelEntryID(upstreamModelEntry{ID: item.Get("id").String(), Slug: item.Get("slug").String(), Name: item.Get("name").String()})
		if key.Type == gjson.String {
			id = key.String()
		}
		if strings.HasPrefix(id, "codex-auto-") || strings.HasPrefix(strings.TrimSpace(item.Get("slug").String()), "codex-auto-") {
			hidden[id] = true
		}
		return true
	}
	if root.IsArray() {
		root.ForEach(hide)
	} else {
		list.ForEach(hide)
		models.ForEach(hide)
	}
	return slices.DeleteFunc(ids, func(id string) bool { return hidden[id] }), nil
}

// Native manifests retain their descriptors. For compatible data[] servers,
// validate every ID before conversion, including the legitimate empty list.
func convertCatalogCodexList(data []byte) ([]byte, error) {
	if !json.Valid(data) {
		return nil, errCatalogInvalid
	}
	root := gjson.ParseBytes(data)
	if root.Get("error").Type != gjson.Null {
		return nil, errCatalogInvalid
	}
	if list := root.Get("models"); list.IsArray() {
		// Some compatible providers wrap an OpenAI ID list in models[].
		if !list.Get("0.id").Exists() || list.Get("0.slug").Exists() {
			return convertOpenAIModelListToCodexManifest(data), nil
		}
		data = []byte(`{"data":` + list.Raw + `}`)
		root = gjson.ParseBytes(data)
	}
	if list := root.Get("data"); list.IsArray() {
		items := list.Array()
		if len(items) == 0 {
			return []byte(`{"models":[]}`), nil
		}
		var hidden []int
		for i, item := range items {
			id := item.Get("id")
			if id.Type != gjson.String || strings.TrimSpace(id.String()) == "" {
				return nil, errCatalogInvalid
			}
			if strings.EqualFold(strings.TrimSpace(item.Get("visibility").String()), "hide") {
				hidden = append(hidden, i)
			}
		}
		body := convertOpenAIModelListToCodexManifest(data)
		if len(hidden) == 0 {
			return body, nil
		}
		var converted struct {
			Models []map[string]json.RawMessage `json:"models"`
		}
		if json.Unmarshal(body, &converted) != nil || len(converted.Models) != len(items) {
			return nil, errCatalogInvalid
		}
		for _, index := range hidden {
			converted.Models[index]["visibility"] = json.RawMessage(`"hide"`)
		}
		return json.Marshal(converted)
	}
	ids, err := catalogListIDs(data)
	if err != nil {
		return nil, err
	}
	return buildCatalogManifest(ids)
}

// A synthetic descriptor is much larger than an ID. Cap expansion before
// allocating the per-model maps, even if the compact response fits the limit.
func buildCatalogManifest(ids []string) ([]byte, error) {
	if len(ids) > 4096 {
		return nil, errCatalogInvalid
	}
	return BuildCompositeCodexManifest(ids)
}

func declaredCatalogIDs(a *Account) []string {
	var ids []string
	for alias, target := range a.GetModelMapping() {
		if a.IsOpenAIPassthroughModelFilterEnabled() {
			target = alias
		}
		if target != "" && !strings.ContainsAny(target, "*?") {
			ids = append(ids, target)
		}
	}
	return dedupeAndSortModelIDs(ids)
}

// Map against each account's own discovery before taking the union. In
// particular an alias cannot borrow an upstream target from another account.
func publicCatalogIDs(ctx context.Context, a *Account, r *catalogRaw, g *Group, policy *channelLookup) ([]string, error) {
	var ids []string
	if r.Declared {
		if a.IsOpenAIPassthroughEnabled() && !a.IsOpenAIPassthroughModelFilterEnabled() {
			return nil, errCatalogInvalid
		}
		ids = declaredCatalogIDs(a)
		if len(ids) == 0 {
			return nil, errCatalogInvalid
		}
	} else if err := json.Unmarshal(r.Body, &ids); err != nil {
		return nil, err
	}
	passthrough := a.IsOpenAIPassthroughEnabled()
	listing := catalogPassthroughView(a)
	mapping := a.GetModelMapping()
	if (a.IsOpenAIOAuthLike() || a.IsShadow()) && len(ids) > 0 && (a.IsImagePoolMode() || len(mapping) > 0 || g.CustomModelsListEnabled()) {
		// ChatGPT subscriptions expose image generation as a local tool, not a Codex slug.
		imageTargets := make(map[string]bool)
		if !passthrough {
			for _, target := range mapping {
				if isOpenAIImageGenerationModel(target) {
					imageTargets[target] = true
				}
			}
		}
		for _, id := range openai.DefaultModelIDs() {
			if !isOpenAIImageGenerationModel(id) {
				continue
			}
			// Add a local tool as an available target, not a public grant.
			// The normal per-account mapping checks below still select aliases.
			if imageTargets[id] {
				ids = append(ids, id)
				continue
			}
			_, explicit := a.ResolveMappedModel(id)
			if !a.IsImagePoolMode() && !explicit && !(g.CustomModelsListEnabled() && slices.Contains(g.ModelsListConfig.Models, id)) {
				continue
			}
			if a.IsModelSupported(id) && isOpenAIImageGenerationModel(a.GetMappedModel(id)) {
				ids = append(ids, id)
			}
		}
	}
	available := make(map[string]bool, len(ids))
	for _, id := range ids {
		available[id] = true
	}
	if !passthrough && len(mapping) > 0 {
		aliases := make([]string, 0, len(mapping))
		for alias := range mapping {
			aliases = append(aliases, alias)
		}
		slices.Sort(aliases)
		ids = append(ids, aliases...)
		if g.CustomModelsListEnabled() {
			ids = append(ids, g.ModelsListConfig.Models...)
		}
	}
	seen := map[string]bool{}
	models := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || strings.ContainsAny(id, "*?") {
			continue
		}
		seen[id] = true
		target := id
		if !passthrough {
			if !a.IsModelSupported(id) {
				continue
			}
			target = a.GetMappedModel(id)
		} else if a.IsOpenAIPassthroughModelFilterEnabled() && !a.IsModelSupported(id) {
			continue
		}
		if strings.Contains(target, "*") && matchModelPattern(target, id) {
			target = id
		}
		if !available[target] || isRetiredOpenAISubscriptionModel(a, target) {
			continue
		}
		if !a.MatchesOpenAIImagePoolRequest(ctx, id, "") || !a.IsSchedulableForModelWithContext(ctx, id) {
			continue
		}
		if passthrough && a.IsOpenAIOAuthLike() && !a.IsShadow() && !a.IsImagePoolMode() && isClearlyForeignOpenAIOAuthTarget(target) {
			continue
		}
		if g.CustomModelsListEnabled() && !groupModelAllowed(g.ModelsListConfig.Models, id) {
			continue
		}
		if policy != nil && !policy.allowsListing(g.ID, PlatformOpenAI, id, []Account{*listing}) {
			continue
		}
		models = append(models, id)
	}
	return models, nil
}

// Passthrough sends the requested slug unchanged. Keep the saved mapping
// for the optional whitelist, but never use its targets for retirement,
// upstream channel restrictions or native descriptor capabilities.
func catalogPassthroughView(a *Account) *Account {
	if !a.IsOpenAIPassthroughEnabled() || a.Credentials["model_mapping"] == nil {
		return a
	}
	view := *a
	view.Credentials = maps.Clone(a.Credentials)
	delete(view.Credentials, "model_mapping")
	return &view
}

// Expand only concrete version-specific slugs and explicitly configured
// aliases. Do not mutate the credentials used by the chat scheduler.
func catalogProjectionAccount(a *Account, g *Group, body []byte) *Account {
	if a.IsOpenAIPassthroughEnabled() {
		return catalogPassthroughView(a)
	}
	mapping := a.GetModelMapping()
	wildcard := false
	for pattern := range mapping {
		if strings.HasSuffix(pattern, "*") {
			wildcard = true
			break
		}
	}
	if !wildcard {
		return a
	}
	expanded := map[string]any{}
	for k, v := range mapping {
		expanded[k] = v
	}
	add := func(id string) {
		if id == "" || strings.ContainsAny(id, "*?") {
			return
		}
		target, ok := a.ResolveMappedModel(id)
		if !ok {
			return
		}
		if strings.Contains(target, "*") && matchModelPattern(target, id) {
			target = id
		}
		expanded[id] = target
	}
	for _, item := range gjson.GetBytes(body, "models").Array() {
		add(item.Get("slug").String())
	}
	if g.CustomModelsListEnabled() {
		for _, id := range g.ModelsListConfig.Models {
			add(id)
		}
	}
	out := *a
	out.Credentials = maps.Clone(a.Credentials)
	out.Credentials["model_mapping"] = expanded
	return &out
}

// Merge capabilities only for the new multi-source catalog. The highest-ranked
// account supplies display metadata. Other accounts can only narrow capabilities.
func intersectCatalogDescriptors(first, next json.RawMessage) (json.RawMessage, error) {
	if bytes.Equal(first, next) {
		return first, nil
	}
	merged, err := intersectCodexManifestCapabilities(first, next)
	if err != nil {
		return nil, err
	}
	merged = intersectMiniMaxImages(merged, next)
	var a, b map[string]json.RawMessage
	if err := json.Unmarshal(merged, &a); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(next, &b); err != nil {
		return nil, err
	}
	// Providers may declare different subsets of these fields. Keep each
	// declared limit within the preceding one, without inventing missing fields.
	var ceiling int64
	var bound json.RawMessage
	for _, field := range []string{"max_context_window", "context_window", "auto_compact_token_limit"} {
		var x, y int64
		_ = json.Unmarshal(a[field], &x)
		if json.Unmarshal(b[field], &y) == nil && y > 0 && (x <= 0 || y < x) {
			a[field], x = b[field], y
		}
		if x <= 0 {
			continue
		}
		if ceiling > 0 && x > ceiling {
			a[field] = bound
		} else {
			ceiling, bound = x, a[field]
		}
	}
	for _, field := range []string{"supports_parallel_tool_calls", "supports_image_detail_original", "supports_reasoning_summary_parameter", "support_verbosity"} {
		if string(a[field]) == "true" && string(b[field]) != "true" {
			a[field] = json.RawMessage("false")
		}
	}
	if string(a["service_tiers"]) == "[]" && a["default_service_tier"] != nil {
		a["default_service_tier"] = json.RawMessage("null")
	}
	if strings.EqualFold(strings.TrimSpace(gjson.GetBytes(next, "visibility").String()), "hide") {
		a["visibility"] = json.RawMessage(`"hide"`)
	}
	if levels := a["supported_reasoning_levels"]; levels != nil {
		allowed := map[string]bool{}
		for _, level := range gjson.ParseBytes(b["supported_reasoning_levels"]).Array() {
			allowed[level.Get("effort").String()] = true
		}
		kept := []json.RawMessage{}
		var preferred string
		for _, level := range gjson.ParseBytes(levels).Array() {
			effort := level.Get("effort").String()
			if effort != "" && allowed[effort] {
				kept = append(kept, json.RawMessage(level.Raw))
				if preferred == "" || effort == gjson.ParseBytes(a["default_reasoning_level"]).String() {
					preferred = effort
				}
			}
		}
		a["supported_reasoning_levels"], _ = json.Marshal(kept)
		if a["default_reasoning_level"] != nil {
			if preferred == "" {
				a["default_reasoning_level"] = json.RawMessage("null")
			} else {
				a["default_reasoning_level"], _ = json.Marshal(preferred)
			}
		}
	}
	return json.Marshal(a)
}
