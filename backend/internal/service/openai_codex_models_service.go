package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
	"golang.org/x/net/http2"
	"golang.org/x/sync/singleflight"
)

// chatgptCodexModelsURL is the ChatGPT Codex models manifest endpoint.
// Package-level variable so tests can point it at a stub server.
var chatgptCodexModelsURL = "https://chatgpt.com/backend-api/codex/models"

const (
	codexModelsManifestCacheBodyLimit  = 1 << 20
	codexModelsManifestCacheMaxEntries = 64
	codexModelsManifestCacheTTL        = 30 * time.Second
	codexModelsManifestCacheStaleTTL   = 5 * time.Minute
	codexModelsManifestRequestTimeout  = 15 * time.Second
)

// CodexModelsManifest carries the raw upstream manifest payload plus caching metadata.
type CodexModelsManifest struct {
	Body         []byte
	ETag         string
	upstreamETag string
	NotModified  bool
}

type codexModelsManifestUpstreamError struct {
	err         error
	retryable   bool
	taskInvalid bool
	statusCode  int
	headers     http.Header
	body        []byte
}

func (e *codexModelsManifestUpstreamError) Error() string { return e.err.Error() }
func (e *codexModelsManifestUpstreamError) Unwrap() error { return e.err }

// IsRetryableCodexModelsManifestError reports whether the same manifest
// request may succeed on another account. Permanent 4xx and configuration
// failures are deliberately excluded.
func IsRetryableCodexModelsManifestError(err error) bool {
	var upstreamErr *codexModelsManifestUpstreamError
	return errors.As(err, &upstreamErr) && upstreamErr.retryable
}

func isRetryableCodexModelsManifestTransportError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	var goAwayErr http2.GoAwayError
	if errors.As(err, &goAwayErr) {
		return true
	}
	var streamErr http2.StreamError
	if errors.As(err, &streamErr) {
		return true
	}
	var connectionErr http2.ConnectionError
	if errors.As(err, &connectionErr) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}

	// net/http wraps some HTTP/2 failures in unexported error types.
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "http2:") &&
		(strings.Contains(message, "goaway") || strings.Contains(message, "refused_stream") ||
			strings.Contains(message, "frame too large")) {
		return true
	}
	if strings.Contains(message, "stream error: stream id ") {
		return true
	}
	for _, code := range []http2.ErrCode{
		http2.ErrCodeNo, http2.ErrCodeProtocol, http2.ErrCodeInternal,
		http2.ErrCodeFlowControl, http2.ErrCodeSettingsTimeout,
		http2.ErrCodeStreamClosed, http2.ErrCodeFrameSize,
		http2.ErrCodeRefusedStream, http2.ErrCodeCancel,
		http2.ErrCodeCompression, http2.ErrCodeConnect,
		http2.ErrCodeEnhanceYourCalm, http2.ErrCodeInadequateSecurity,
		http2.ErrCodeHTTP11Required,
	} {
		if strings.Contains(message, "connection error: "+strings.ToLower(code.String())) {
			return true
		}
	}
	return false
}

type codexModelsManifestRequest struct {
	discovery           bool
	url                 string
	headers             http.Header
	proxyURL            string
	accountID           int64
	credentialAccountID int64
	credentialAccount   *Account
	accountConcurrency  int
	useAPIKeyUpstream   bool
}

type codexModelsManifestCacheEntry struct {
	manifest   *CodexModelsManifest
	order      uint64
	expiresAt  time.Time
	staleUntil time.Time
}

type codexModelsManifestCacheState uint8

const (
	codexModelsManifestCacheMiss codexModelsManifestCacheState = iota
	codexModelsManifestCacheFresh
	codexModelsManifestCacheStale
)

type codexModelsManifestCache struct {
	mu        sync.Mutex
	entries   map[string]codexModelsManifestCacheEntry
	nextOrder uint64
	refresh   singleflight.Group
}

func (c *codexModelsManifestCache) get(key string, now time.Time) (*CodexModelsManifest, codexModelsManifestCacheState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return nil, codexModelsManifestCacheMiss
	}
	if !now.Before(entry.staleUntil) {
		delete(c.entries, key)
		return nil, codexModelsManifestCacheMiss
	}
	if now.Before(entry.expiresAt) {
		return entry.manifest, codexModelsManifestCacheFresh
	}
	return entry.manifest, codexModelsManifestCacheStale
}

func (c *codexModelsManifestCache) set(key string, manifest *CodexModelsManifest, now time.Time) {
	if manifest == nil || manifest.NotModified || len(manifest.Body) > codexModelsManifestCacheBodyLimit {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]codexModelsManifestCacheEntry)
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= codexModelsManifestCacheMaxEntries {
		oldestKey := ""
		var oldestOrder uint64
		for candidateKey, entry := range c.entries {
			if !now.Before(entry.staleUntil) {
				delete(c.entries, candidateKey)
				continue
			}
			if oldestKey == "" || entry.order < oldestOrder {
				oldestKey = candidateKey
				oldestOrder = entry.order
			}
		}
		if len(c.entries) >= codexModelsManifestCacheMaxEntries && oldestKey != "" {
			delete(c.entries, oldestKey)
		}
	}
	c.nextOrder++
	c.entries[key] = codexModelsManifestCacheEntry{
		manifest: manifest, order: c.nextOrder,
		expiresAt:  now.Add(codexModelsManifestCacheTTL),
		staleUntil: now.Add(codexModelsManifestCacheStaleTTL),
	}
}

// SelectCodexModelsManifestAccount selects an account capable of serving the
// Codex-specific manifest envelope.
func (s *OpenAIGatewayService) SelectCodexModelsManifestAccount(ctx context.Context, groupID *int64) (*Account, error) {
	return s.SelectCodexModelsManifestAccountWithExclusions(ctx, groupID, make(map[int64]struct{}))
}

// SelectCodexModelsManifestAccountWithExclusions uses the existing account
// scheduler and only filters account types that cannot serve this endpoint.
func (s *OpenAIGatewayService) SelectCodexModelsManifestAccountWithExclusions(ctx context.Context, groupID *int64, excluded map[int64]struct{}) (*Account, error) {
	if s == nil {
		return nil, infraerrors.New(http.StatusInternalServerError, "OPENAI_CODEX_MODELS_SERVICE_UNAVAILABLE", "OpenAI gateway service is unavailable")
	}
	if excluded == nil {
		excluded = make(map[int64]struct{})
	}
	for {
		platform := PlatformOpenAI
		if group, ok := groupFromRoutingContext(ctx); ok && group != nil && group.Platform == PlatformCommandCode {
			platform = PlatformCommandCode
		}
		account, err := s.selectAccountForModelWithExclusions(s.withOpenAIQuotaAutoPauseContext(ctx), groupID, "", "", excluded, false, 0, "", "", platform)
		if err != nil {
			return nil, err
		}
		if account == nil || account.ID <= 0 {
			return nil, infraerrors.New(http.StatusServiceUnavailable, "OPENAI_CODEX_MODELS_ACCOUNT_UNAVAILABLE", "no compatible OpenAI account is available")
		}
		if s.codexModelsManifestAccountUsable(ctx, account) {
			return account, nil
		}
		excluded[account.ID] = struct{}{}
	}
}

func (s *OpenAIGatewayService) codexModelsManifestAccountUsable(ctx context.Context, account *Account) bool {
	if account == nil {
		return false
	}
	credAccount, err := resolveCredentialAccount(ctx, s.accountRepo, account)
	if err != nil || credAccount == nil {
		return false
	}
	switch {
	case credAccount.IsOpenAIOAuthLike():
		return credAccount.IsOpenAIAgentIdentity() || strings.TrimSpace(credAccount.GetOpenAIAccessToken()) != ""
	case credAccount.Platform == PlatformCommandCode:
		return credAccount.additionalProviderAPIKey() != "" && credAccount.additionalProviderOfficialHost() != ""
	case credAccount.IsOpenAIApiKey():
		baseURL := strings.TrimSpace(credAccount.GetCredential("base_url"))
		return strings.TrimSpace(credAccount.GetOpenAIApiKey()) != "" &&
			baseURL != "" && !isOfficialOpenAIModelsBaseURL(baseURL)
	default:
		return false
	}
}

// FetchCodexModelsManifest fetches the live Codex manifest from ChatGPT OAuth
// or a configured custom API key upstream. Only API key manifests use the
// isolated short-lived cache below.
func (s *OpenAIGatewayService) CompositeCodexCatalogModels(ctx context.Context, group *Group) []string {
	if s == nil || s.accountRepo == nil || group == nil {
		return nil
	}
	gateway := &GatewayService{accountRepo: s.accountRepo, channelService: s.channelService}
	models := gateway.GetCompositeCatalogModels(ctx, &group.ID, CompositeRouteEndpointResponses, false)
	if !group.CustomModelsListEnabled() {
		return models
	}
	filtered := make([]string, 0, len(models))
	for _, model := range models {
		if groupModelAllowed(group.ModelsListConfig.Models, model) {
			filtered = append(filtered, model)
		}
	}
	return filtered
}

func CodexModelsManifestETag(body []byte) string { return codexModelsManifestBodyETag(body) }

func (s *OpenAIGatewayService) LocalCodexModelsManifest(ctx context.Context, group *Group, ifNoneMatch string) (*CodexModelsManifest, error) {
	if s == nil || s.accountRepo == nil || group == nil || (group.Platform != PlatformOpenAI && group.Platform != PlatformMiniMax) {
		return nil, nil
	}
	accounts, err := s.accountRepo.ListByGroup(ctx, group.ID)
	if err != nil {
		return nil, err
	}
	accounts = slices.DeleteFunc(accounts, func(account Account) bool {
		return account.Platform != group.Platform || (group.Platform == PlatformMiniMax && (account.Type != AccountTypeAPIKey || !account.IsSchedulable() || strings.TrimSpace(account.GetCNAPIKey()) == ""))
	})
	if len(accounts) == 0 {
		return nil, nil
	}
	var candidates []string
	if group.CustomModelsListEnabled() {
		for _, model := range group.ModelsListConfig.Models {
			if model = strings.TrimSpace(model); model != "" && !strings.ContainsAny(model, "*?") {
				candidates = append(candidates, model)
			}
		}
	}
	if len(candidates) == 0 {
		unrestricted := false
		for i := range accounts {
			mapping := accounts[i].GetModelMapping()
			unrestricted = unrestricted || len(mapping) == 0
			for model := range mapping {
				candidates = append(candidates, model)
			}
		}
		if unrestricted && group.Platform == PlatformMiniMax {
			candidates = append(candidates, DefaultCNModelIDs(group.Platform)...)
		} else if unrestricted {
			candidates = append(candidates, openai.DefaultModelIDs()...)
		}
	}
	lk, err := s.channelService.listingPolicy(ctx, group.ID)
	if err != nil {
		return nil, err
	}
	models := make([]string, 0, len(candidates))
	for _, model := range filterRetiredOpenAIModelIDs(accounts, candidates) {
		if model == "" || strings.ContainsAny(model, "*?") || isOpenAIImageGenerationModel(model) ||
			(group.CustomModelsListEnabled() && !groupModelAllowed(group.ModelsListConfig.Models, model)) ||
			!lk.allowsListing(group.ID, group.Platform, model, accounts) {
			continue
		}
		if slices.ContainsFunc(accounts, func(account Account) bool { return account.IsModelSupported(model) }) {
			models = append(models, model)
		}
	}
	if len(models) == 0 && lk == nil {
		return nil, nil
	}
	sort.Strings(models)
	body, err := BuildCompositeCodexManifest(slices.Compact(models))
	if err != nil {
		return nil, err
	}
	if group.Platform == PlatformMiniMax {
		body = projectMiniMaxImages(body, accounts, true)
	} else {
		// Only active routes may add an inferred capability to the fallback.
		eligible := slices.DeleteFunc(slices.Clone(accounts), func(a Account) bool { return !a.IsSchedulable() })
		body = projectMiniMaxImages(body, eligible, true)
	}
	return codexModelsManifestForClient(&CodexModelsManifest{Body: body, ETag: codexModelsManifestBodyETag(body)}, ifNoneMatch), nil
}

func (s *OpenAIGatewayService) FetchCodexModelsManifest(ctx context.Context, account *Account, clientVersion, ifNoneMatch string) (*CodexModelsManifest, error) {
	return s.FetchCodexModelsManifestForGroup(ctx, account, nil, clientVersion, ifNoneMatch)
}

func (s *OpenAIGatewayService) FetchCodexModelsManifestForGroup(ctx context.Context, account *Account, group *Group, clientVersion, ifNoneMatch string) (*CodexModelsManifest, error) {
	manifest, err := s.fetchRawCodexModelsManifest(ctx, account, clientVersion, "")
	if err != nil || manifest == nil {
		return manifest, err
	}
	return s.projectCatalogManifest(ctx, account, group, manifest, ifNoneMatch, true)
}

func (s *OpenAIGatewayService) projectCatalogManifest(ctx context.Context, account *Account, group *Group, manifest *CodexModelsManifest, ifNoneMatch string, filterChannel bool) (*CodexModelsManifest, error) {
	body, err := projectCodexManifestForAccount(manifest.Body, account)
	// Apply the optional passthrough whitelist above before dropping saved
	// targets for capabilities, retirement and channel listing, as in multi-source catalogs.
	account = catalogPassthroughView(account)
	if err == nil && account.IsOpenAIApiKey() && len(account.GetModelMapping()) > 0 {
		body, err = adjustAPIKeyCodexModelsManifest(body, account)
	}
	if err == nil && group != nil && group.CustomModelsListEnabled() {
		body, err = filterCodexManifestForGroup(body, group)
	}
	if err != nil {
		return nil, infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_UPSTREAM_INVALID", "invalid Codex models manifest")
	}
	if body, _, err = filterRetiredOpenAIPublicModelsBody(body, []Account{*account}, true); err != nil {
		return nil, err
	}
	if filterChannel {
		body, err = s.filterChannelManifest(ctx, group, account, body)
		if err != nil {
			return nil, err
		}
	}
	if account.Platform == PlatformOpenAI && account.IsOpenAIApiKey() {
		body = projectMiniMaxImages(body, []Account{*account}, false)
	}
	projected := *manifest
	if !bytes.Equal(body, manifest.Body) {
		projected.Body = body
		projected.ETag = codexModelsManifestBodyETag(body)
	}
	return codexModelsManifestForClient(&projected, ifNoneMatch), nil
}

func (s *OpenAIGatewayService) fetchRawCodexModelsManifest(ctx context.Context, account *Account, clientVersion, ifNoneMatch string) (*CodexModelsManifest, error) {
	if s == nil || account == nil {
		return nil, infraerrors.New(http.StatusInternalServerError, "OPENAI_CODEX_MODELS_ACCOUNT_REQUIRED", "account is required")
	}
	credAccount, err := resolveCredentialAccount(ctx, s.accountRepo, account)
	if err != nil {
		return nil, infraerrors.Newf(http.StatusInternalServerError, "OPENAI_CODEX_MODELS_CREDENTIALS_FAILED", "resolve credential account: %v", err)
	}
	return s.fetchCodexFromCredential(ctx, account, credAccount, clientVersion, ifNoneMatch, false)
}

// Discovery has its own bounded cache and never invokes scheduler failure handling.
func (s *OpenAIGatewayService) fetchCodexFromCredential(ctx context.Context, account, credAccount *Account, clientVersion, ifNoneMatch string, discovery bool) (*CodexModelsManifest, error) {
	clientVersion = strings.TrimSpace(clientVersion)
	if clientVersion == "" {
		clientVersion = openAICodexProbeVersion
	}

	var err error
	requestEndpoint := chatgptCodexModelsURL
	authToken := ""
	useAPIKeyUpstream := false
	appendModelsPath := false
	switch {
	case credAccount.IsOpenAIOAuthLike():
		authToken = strings.TrimSpace(credAccount.GetOpenAIAccessToken())
		if authToken == "" && !credAccount.IsOpenAIAgentIdentity() {
			return nil, infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_TOKEN_MISSING", "account has no Codex backend access token")
		}
	case credAccount.Platform == PlatformCommandCode && credAccount.additionalProviderOfficialHost() != "":
		authToken = credAccount.additionalProviderAPIKey()
		if authToken == "" {
			return nil, infraerrors.BadRequest("PROVIDER_API_KEY_REQUIRED", "Command Code account requires an API key")
		}
		requestEndpoint, err = s.validateUpstreamBaseURL(credAccount.GetOpenAIBaseURL())
		if err != nil {
			return nil, err
		}
		useAPIKeyUpstream = true
		appendModelsPath = true
	case credAccount.IsOpenAIApiKey():
		baseURL := strings.TrimSpace(credAccount.GetCredential("base_url"))
		if baseURL == "" || isOfficialOpenAIModelsBaseURL(baseURL) {
			return nil, infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_API_KEY_UPSTREAM_UNSUPPORTED", "Codex models manifest requires a custom API key upstream")
		}
		authToken = strings.TrimSpace(credAccount.GetOpenAIApiKey())
		if authToken == "" {
			return nil, infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_API_KEY_MISSING", "account has no API key for the Codex models upstream")
		}
		normalizedBaseURL, validateErr := s.validateUpstreamBaseURL(baseURL)
		if validateErr != nil {
			return nil, infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_API_KEY_UPSTREAM_INVALID", "invalid Codex models upstream base URL")
		}
		requestEndpoint = normalizedBaseURL
		useAPIKeyUpstream = true
		appendModelsPath = true
	default:
		return nil, infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_ACCOUNT_TYPE_UNSUPPORTED", "account cannot fetch the Codex models manifest")
	}

	requestURL, err := buildCodexModelsManifestURL(requestEndpoint, appendModelsPath, clientVersion)
	if err != nil {
		return nil, infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_REQUEST_FAILED", "invalid Codex models request URL")
	}

	headers := make(http.Header)
	var taskRepo *catalogAgentTaskRepo
	if useAPIKeyUpstream {
		headers.Set("Authorization", "Bearer "+authToken)
		credAccount.ApplyHeaderOverrides(headers)
	} else {
		var authHeaders http.Header
		if discovery && credAccount.IsOpenAIAgentIdentity() {
			if s.accountRepo == nil {
				return nil, errCatalogUnavailable
			}
			// A refresh can overlap a preview reading this account or a sibling
			// using the same parent. Task registration replaces Credentials.
			// Keep the shared registration lock and persistence, but never
			// clear the live conversation pool from a catalog request.
			local := *credAccount
			credAccount = &local
			taskRepo = &catalogAgentTaskRepo{
				AccountRepository: s.accountRepo, accountID: local.ID,
				expected: local.Credentials, proxyID: local.ProxyID,
			}
			authHeaders, err = buildAgentIdentityAuthenticationHeaders(ctx, taskRepo, nil, &s.agentIdentityTaskMu, credAccount)
		} else {
			authHeaders, err = s.buildOpenAIAuthenticationHeaders(ctx, credAccount, authToken)
		}
		if err != nil {
			return nil, infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_AUTH_FAILED", "failed to build Codex models authentication")
		}
		for key, values := range authHeaders {
			for _, value := range values {
				headers.Add(key, value)
			}
		}
		setOpenAIChatGPTAccountHeaders(headers, credAccount)
	}
	headers.Set("Accept", "application/json")
	headers.Set("Originator", "codex_cli_rs")
	headers.Set("Version", clientVersion)
	headers.Set("User-Agent", codexCLIUserAgent)

	proxyURL := resolveAccountProxyURL(account)
	if account.ProxyID != nil && proxyURL == "" {
		return nil, &codexModelsManifestUpstreamError{
			err:       infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_PROXY_UNAVAILABLE", "account proxy is unavailable"),
			retryable: true,
		}
	}
	request := codexModelsManifestRequest{
		discovery: discovery,
		url:       requestURL.String(), headers: headers, proxyURL: proxyURL,
		accountID: account.ID, credentialAccountID: credAccount.ID,
		credentialAccount: credAccount, accountConcurrency: account.Concurrency,
		useAPIKeyUpstream: useAPIKeyUpstream,
	}
	if useAPIKeyUpstream && !discovery {
		return s.fetchCachedAPIKeyCodexModelsManifest(ctx, request, ifNoneMatch)
	}
	manifest, fetchErr := s.fetchCodexModelsManifestUpstream(ctx, request, ifNoneMatch)
	// Only a real Codex request may warm the existing Messages ToolSearch
	// cache. Ordinary list discovery (including admin refresh) must not.
	if !discovery && fetchErr == nil && account.IsOpenAIOAuth() && !account.IsCredentialShadow() && !account.IsOpenAIAgentIdentity() && authToken != "" {
		s.codexToolSearchCache.store(account.ID, authToken, manifest, time.Now())
	}
	var upstreamErr *codexModelsManifestUpstreamError
	if !discovery && errors.As(fetchErr, &upstreamErr) && upstreamErr.statusCode == http.StatusUnauthorized && !credAccount.IsOpenAIAgentIdentity() {
		s.handleOpenAIAccountUpstreamError(ctx, account, upstreamErr.statusCode, upstreamErr.headers, upstreamErr.body)
	}
	if !credAccount.IsOpenAIAgentIdentity() || agentIdentityTaskRecoveryWasTried(ctx) ||
		!errors.As(fetchErr, &upstreamErr) || !upstreamErr.taskInvalid {
		return manifest, fetchErr
	}
	expectedTaskID := credAccount.GetCredential("task_id")
	if taskRepo != nil {
		if err := ensureAgentIdentityTaskForAccount(ctx, taskRepo, nil, &s.agentIdentityTaskMu, credAccount, expectedTaskID); err != nil {
			return nil, fetchErr
		}
		return s.fetchCodexFromCredential(markAgentIdentityTaskRecoveryTried(ctx), account, credAccount, clientVersion, ifNoneMatch, true)
	}
	if recoveryErr := s.recoverAgentIdentityTask(ctx, credAccount, expectedTaskID); recoveryErr != nil {
		return nil, infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_AUTH_FAILED", "Agent Identity task recovery failed")
	}
	return s.fetchRawCodexModelsManifest(markAgentIdentityTaskRecoveryTried(ctx), account, clientVersion, ifNoneMatch)
}

type codexToolSearchKey struct {
	accountID int64
	tokenHash [sha256.Size]byte
}

type codexToolSearchEntry struct {
	models    map[string]bool
	expiresAt time.Time
}

// OAuth capability discovery has its own capacity so it cannot evict API-key
// manifests or cause the Messages path to parse the same catalog on each turn.
type codexToolSearchCache struct {
	mu      sync.Mutex
	entries map[codexToolSearchKey]codexToolSearchEntry
}

func (c *codexToolSearchCache) store(accountID int64, accessToken string, manifest *CodexModelsManifest, now time.Time) {
	if manifest == nil || manifest.NotModified {
		return
	}
	var models map[string]bool
	var catalog struct {
		Models []struct {
			Slug           string `json:"slug"`
			SupportsSearch bool   `json:"supports_search_tool"`
		} `json:"models"`
	}
	if len(manifest.Body) <= codexModelsManifestCacheBodyLimit && json.Unmarshal(manifest.Body, &catalog) == nil {
		models = make(map[string]bool, len(catalog.Models))
		for _, entry := range catalog.Models {
			if _, exists := models[entry.Slug]; !exists {
				models[entry.Slug] = entry.SupportsSearch
			}
		}
	}
	key := codexToolSearchKey{accountID, sha256.Sum256([]byte(accessToken))}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(models) == 0 {
		delete(c.entries, key)
		return
	}
	if c.entries == nil {
		c.entries = make(map[codexToolSearchKey]codexToolSearchEntry)
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= codexModelsManifestCacheMaxEntries {
		var oldest codexToolSearchKey
		var expiry time.Time
		for candidate, entry := range c.entries {
			if expiry.IsZero() || entry.expiresAt.Before(expiry) {
				oldest, expiry = candidate, entry.expiresAt
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[key] = codexToolSearchEntry{models: models, expiresAt: now.Add(codexModelsManifestCacheTTL)}
}

func (c *codexToolSearchCache) supports(accountID int64, accessToken, model string, now time.Time) bool {
	key := codexToolSearchKey{accountID, sha256.Sum256([]byte(accessToken))}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return false
	}
	if !now.Before(entry.expiresAt) {
		delete(c.entries, key)
		return false
	}
	return entry.models[model]
}

func (s *OpenAIGatewayService) fetchCachedAPIKeyCodexModelsManifest(ctx context.Context, request codexModelsManifestRequest, ifNoneMatch string) (*CodexModelsManifest, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cacheKey := buildCodexModelsManifestCacheKey(request)
	manifest, state := s.codexModelsManifestCache.get(cacheKey, time.Now())
	if state == codexModelsManifestCacheFresh {
		return codexModelsManifestForClient(manifest, ifNoneMatch), nil
	}
	resultCh := s.refreshCachedAPIKeyCodexModelsManifest(cacheKey, request)
	if state == codexModelsManifestCacheStale {
		return codexModelsManifestForClient(manifest, ifNoneMatch), nil
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-resultCh:
		if result.Err != nil {
			return nil, result.Err
		}
		manifest, ok := result.Val.(*CodexModelsManifest)
		if !ok || manifest == nil {
			return nil, infraerrors.New(http.StatusInternalServerError, "OPENAI_CODEX_MODELS_REQUEST_FAILED", "invalid shared Codex models manifest result")
		}
		return codexModelsManifestForClient(manifest, ifNoneMatch), nil
	}
}

func (s *OpenAIGatewayService) refreshCachedAPIKeyCodexModelsManifest(cacheKey string, request codexModelsManifestRequest) <-chan singleflight.Result {
	return s.codexModelsManifestCache.refresh.DoChan(cacheKey, func() (any, error) {
		cached, state := s.codexModelsManifestCache.get(cacheKey, time.Now())
		if state == codexModelsManifestCacheFresh {
			return cached, nil
		}
		ifNoneMatch := ""
		if cached != nil {
			ifNoneMatch = cached.upstreamETag
		}
		manifest, err := s.fetchCodexModelsManifestUpstream(context.Background(), request, ifNoneMatch)
		if err != nil {
			return nil, err
		}
		if manifest.NotModified && cached != nil {
			s.codexModelsManifestCache.set(cacheKey, cached, time.Now())
			return cached, nil
		}
		if !manifest.NotModified {
			s.codexModelsManifestCache.set(cacheKey, manifest, time.Now())
		}
		return manifest, nil
	})
}

func (s *OpenAIGatewayService) fetchCodexModelsManifestUpstream(ctx context.Context, request codexModelsManifestRequest, ifNoneMatch string) (*CodexModelsManifest, error) {
	reqCtx, cancel := context.WithTimeout(ctx, codexModelsManifestRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, request.url, nil)
	if err != nil {
		return nil, infraerrors.New(http.StatusInternalServerError, "OPENAI_CODEX_MODELS_REQUEST_FAILED", "create Codex models request failed")
	}
	if request.discovery {
		req = req.WithContext(WithHTTPUpstreamRedirectsDisabled(req.Context()))
	}
	req.Header = request.headers.Clone()
	if ifNoneMatch = strings.TrimSpace(ifNoneMatch); ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}

	var resp *http.Response
	if request.useAPIKeyUpstream {
		if s.httpUpstream == nil {
			return nil, infraerrors.New(http.StatusInternalServerError, "OPENAI_CODEX_MODELS_UPSTREAM_NOT_CONFIGURED", "Codex models upstream is not configured")
		}
		req = req.WithContext(WithHTTPUpstreamProfile(req.Context(), HTTPUpstreamProfileOpenAI))
		resp, err = s.httpUpstream.Do(req, request.proxyURL, request.accountID, request.accountConcurrency)
	} else {
		client, clientErr := httpclient.GetClient(httpclient.Options{
			ProxyURL: request.proxyURL, Timeout: codexModelsManifestRequestTimeout,
			ResponseHeaderTimeout: 10 * time.Second,
		})
		if clientErr != nil {
			return nil, infraerrors.New(http.StatusInternalServerError, "OPENAI_CODEX_MODELS_PROXY_INVALID", "invalid proxy configuration")
		}
		if request.discovery {
			local := *client
			local.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
			client = &local
		}
		resp, err = client.Do(req)
	}
	if err != nil {
		return nil, &codexModelsManifestUpstreamError{
			err:       infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_UPSTREAM_FAILED", "Codex models manifest request failed"),
			retryable: isRetryableCodexModelsManifestTransportError(err),
		}
	}
	if resp == nil || resp.Body == nil {
		return nil, &codexModelsManifestUpstreamError{
			err:       infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_UPSTREAM_FAILED", "Codex models manifest request failed"),
			retryable: true,
		}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		return &CodexModelsManifest{ETag: resp.Header.Get("ETag"), NotModified: true}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		taskInvalid := request.credentialAccount != nil && request.credentialAccount.IsOpenAIAgentIdentity() &&
			isAgentIdentityTaskInvalidHTTPResponse(resp.StatusCode, body)
		_ = redactAgentIdentitySensitiveBodyForAccount(reqCtx, s.accountRepo, request.credentialAccount, body)
		return nil, &codexModelsManifestUpstreamError{
			err: infraerrors.Newf(http.StatusBadGateway, "OPENAI_CODEX_MODELS_UPSTREAM_FAILED", "Codex models manifest upstream returned status %d", resp.StatusCode),
			retryable: (resp.StatusCode == http.StatusUnauthorized && !request.useAPIKeyUpstream) || resp.StatusCode == http.StatusTooManyRequests ||
				(resp.StatusCode >= http.StatusInternalServerError && resp.StatusCode < 600),
			taskInvalid: taskInvalid,
			statusCode:  resp.StatusCode,
			headers:     resp.Header.Clone(),
			body:        body,
		}
	}

	bodyLimit := resolveModelsListReadLimit(s.cfg)
	body, err := io.ReadAll(io.LimitReader(resp.Body, bodyLimit+1))
	if err != nil {
		return nil, &codexModelsManifestUpstreamError{
			err:       infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_UPSTREAM_FAILED", "read Codex models manifest response failed"),
			retryable: isRetryableCodexModelsManifestTransportError(err),
		}
	}
	if int64(len(body)) > bodyLimit {
		return nil, &codexModelsManifestUpstreamError{
			err:       infraerrors.Newf(http.StatusBadGateway, "OPENAI_CODEX_MODELS_UPSTREAM_FAILED", "codex models manifest response exceeds %d bytes", bodyLimit),
			retryable: true,
		}
	}
	upstreamBody := body
	if request.useAPIKeyUpstream {
		if request.discovery {
			body, err = convertCatalogCodexList(body)
			if err != nil {
				return nil, err
			}
		} else {
			body = convertOpenAIModelListToCodexManifest(body)
		}
		body = applyAccountImageInputCatalog(body, request.url, request.credentialAccount)
	}
	if err := validateCodexModelsManifestEnvelope(body); err != nil {
		return nil, &codexModelsManifestUpstreamError{
			err:       infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_INVALID_RESPONSE", "Codex models manifest response is invalid"),
			retryable: true,
		}
	}
	if request.useAPIKeyUpstream {
		body, err = adjustAPIKeyCodexModelsManifest(body)
		if err != nil {
			return nil, &codexModelsManifestUpstreamError{
				err:       infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_MODELS_INVALID_RESPONSE", "Codex models manifest response is invalid"),
				retryable: true,
			}
		}
	}
	etag := resp.Header.Get("ETag")
	manifest := &CodexModelsManifest{Body: body, ETag: etag, upstreamETag: etag}
	if request.useAPIKeyUpstream {
		if !bytes.Equal(body, upstreamBody) {
			manifest.ETag = codexModelsManifestBodyETag(body)
		}
	}
	return manifest, nil
}

func codexModelsManifestBodyETag(body []byte) string {
	sum := sha256.Sum256(body)
	return fmt.Sprintf(`"%x"`, sum)
}

var apiKeyCodexModelsWithoutResponsesLite = map[string]struct{}{
	"gpt-6.3-astra": {},
	"gpt-6.2-sol":   {},
	"gpt-6.2-astra": {},
	"gpt-6.1-terra": {},
	"gpt-6-sol":     {},
	"gpt-6.1-sol":   {},
	"gpt-6-luna":    {},
	"gpt-6-astra":   {},
	"gpt-5.6-sol":   {},
	"gpt-5.6-terra": {},
	"gpt-5.6-luna":  {},
}

// adjustAPIKeyCodexModelsManifest keeps web.run available for GPT-6 Astra and
// the GPT-5.6 Codex models
// Codex models on custom API-key providers. OAuth manifests remain byte-identical.
func adjustAPIKeyCodexModelsManifest(body []byte, accounts ...*Account) ([]byte, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("decode JSON object: %w", err)
	}
	var models []json.RawMessage
	if err := json.Unmarshal(envelope["models"], &models); err != nil {
		return nil, fmt.Errorf("decode top-level models array: %w", err)
	}
	remaining := (16 << 20) - len(body)
	changed := false
	for i, rawModel := range models {
		var model map[string]json.RawMessage
		if err := json.Unmarshal(rawModel, &model); err != nil || model == nil {
			continue
		}
		var slug string
		if err := json.Unmarshal(model["slug"], &slug); err != nil {
			continue
		}
		target := slug
		if len(accounts) > 0 && accounts[0] != nil {
			target = accounts[0].GetMappedModel(slug)
		}
		modelChanged := false
		if openai.GPT63ModelID(target) != "" {
			var err error
			modelChanged, err = completeAstraRelayDescriptor(model, target)
			if err != nil {
				return nil, fmt.Errorf("complete Astra relay descriptor %q: %w", slug, err)
			}
			added, err := completeCatalogInstructions(model, remaining)
			if err != nil {
				return nil, err
			}
			modelChanged = modelChanged || added
		}
		_, existingTarget := apiKeyCodexModelsWithoutResponsesLite[slug]
		if (existingTarget || openai.GPT63ModelID(target) != "") && bytes.Equal(bytes.TrimSpace(model["use_responses_lite"]), []byte("true")) {
			model["use_responses_lite"] = json.RawMessage("false")
			modelChanged = true
		}
		if !modelChanged {
			continue
		}
		adjusted, err := json.Marshal(model)
		if err != nil {
			return nil, fmt.Errorf("encode model %q: %w", slug, err)
		}
		remaining -= len(adjusted) - len(rawModel)
		if remaining < 0 {
			return nil, errCatalogInvalid
		}
		models[i] = adjusted
		changed = true
	}
	if !changed {
		return body, nil
	}
	adjustedModels, err := json.Marshal(models)
	if err != nil {
		return nil, fmt.Errorf("encode top-level models array: %w", err)
	}
	envelope["models"] = adjustedModels
	encoded, err := json.Marshal(envelope)
	if err == nil && len(encoded) > 16<<20 {
		return nil, errCatalogInvalid
	}
	return encoded, err
}

// Only complement a locally generated descriptor. Provider fields, including
// explicit empty strings, remain authoritative.
func completeCatalogInstructions(model map[string]json.RawMessage, remaining int) (bool, error) {
	if _, exists := model["base_instructions"]; exists {
		return false, nil
	}
	template := gjson.GetBytes(model["model_messages"], "instructions_template")
	if template.Type != gjson.String || strings.TrimSpace(template.String()) == "" {
		return false, nil
	}
	if len(template.Raw)+len(`,"base_instructions":`) > remaining {
		return false, errCatalogInvalid
	}
	model["base_instructions"] = json.RawMessage(template.Raw)
	return true, nil
}

func completeAstraRelayDescriptor(model map[string]json.RawMessage, target string) (bool, error) {
	changed := fillGPT62CodexCapabilities(model, target)
	var messages map[string]json.RawMessage
	if raw := model["model_messages"]; len(raw) > 0 && json.Unmarshal(raw, &messages) != nil {
		return changed, nil
	}
	var template string
	if raw := messages["instructions_template"]; len(raw) > 0 && json.Unmarshal(raw, &template) != nil {
		return changed, nil
	}
	if template != "" && template != openai.CodexBaseInstructionsForModel("gpt-5.5") {
		return changed, nil
	}
	if messages == nil {
		messages = make(map[string]json.RawMessage)
	}
	encoded, err := json.Marshal(openai.CodexBaseInstructionsForModel(target))
	if err != nil {
		return false, err
	}
	messages["instructions_template"] = encoded
	model["model_messages"], err = json.Marshal(messages)
	return true, err
}

func convertOpenAIModelListToCodexManifest(body []byte) []byte {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil || envelope == nil {
		return body
	}
	if raw, ok := envelope["models"]; ok {
		var models []map[string]json.RawMessage
		if json.Unmarshal(raw, &models) != nil {
			return body
		}
		changed := false
		for _, model := range models {
			var slug string
			_ = json.Unmarshal(model["slug"], &slug)
			if fillGPT62CodexCapabilities(model, slug) {
				changed = true
			}
			if fillTerraCodexCapabilities(model, slug) {
				changed = true
			}
			if _, exists := model["context_window"]; !exists && openai.IsGPT61SolModelSpelling(slug) {
				model["context_window"] = json.RawMessage("500000")
				changed = true
			}
		}
		if !changed {
			return body
		}
		encoded, err := json.Marshal(models)
		if err != nil {
			return body
		}
		envelope["models"] = encoded
		converted, err := json.Marshal(envelope)
		if err != nil {
			return body
		}
		return converted
	}
	raw, ok := envelope["data"]
	if !ok {
		return body
	}
	var entries []struct {
		ID              string          `json:"id"`
		ContextWindow   *int            `json:"context_window"`
		InputModalities json.RawMessage `json:"input_modalities"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return body
	}
	models := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		if id := strings.TrimSpace(entry.ID); id != "" {
			model := map[string]any{"slug": id}
			// Astra descriptors acquire their template in adjustAPIKeyCodexModelsManifest.
			// For generated IDs without a template old clients still require a string.
			if openai.GPT63ModelID(id) == "" {
				model["base_instructions"] = ""
			}
			if isKimiK31Model(id) {
				model["default_reasoning_level"] = "high"
				model["supported_reasoning_levels"] = []map[string]string{
					{"effort": "low", "description": "Faster reasoning"},
					{"effort": "high", "description": "More thorough reasoning"},
					{"effort": "max", "description": "Maximum reasoning"},
				}
			}
			for key, value := range gpt62CodexCapabilities(id) {
				model[key] = value
			}
			if openai.IsGPT61TerraModelSpelling(id) {
				for key, value := range terraCodexCapabilities() {
					model[key] = value
				}
			}
			var inputModalities []string
			// An explicit but empty or unusable declaration must not enable
			// MiniMax image inference when converting the data[] format.
			if len(entry.InputModalities) != 0 && isMiniMaxImageModel(id) {
				model["input_modalities"] = []string{}
			}
			if json.Unmarshal(entry.InputModalities, &inputModalities) == nil && len(inputModalities) > 0 {
				modalities := make([]string, 0, len(inputModalities))
				seen := make(map[string]struct{})
				for _, modality := range inputModalities {
					modality = strings.ToLower(strings.TrimSpace(modality))
					if modality != "text" && modality != "image" && modality != "audio" {
						continue
					}
					if _, exists := seen[modality]; !exists {
						modalities = append(modalities, modality)
						seen[modality] = struct{}{}
					}
				}
				if len(modalities) > 0 {
					model["input_modalities"] = modalities
				}
			}
			if entry.ContextWindow != nil {
				model["context_window"] = *entry.ContextWindow
			} else if openai.IsGPT61SolModelSpelling(id) {
				model["context_window"] = 500000
			}
			models = append(models, model)
		}
	}
	if len(models) == 0 {
		return body
	}
	converted, err := json.Marshal(map[string]any{"models": models})
	if err != nil {
		return body
	}
	return converted
}

// isClaudeCodexImageInputFallbackModel reports whether a mapped upstream model
// name is an actual Claude model, rather than merely being routed through a
// provider-qualified Anthropic-compatible endpoint. Account declarations and
// synced metadata are checked before this fallback.
func isClaudeCodexImageInputFallbackModel(modelID string) bool {
	normalized := strings.ToLower(strings.TrimSpace(modelID))
	for {
		previous := normalized
		for _, prefix := range []string{"models/", "anthropic/", "claude/", "anthropic."} {
			if strings.HasPrefix(normalized, prefix) {
				normalized = normalized[len(prefix):]
				break
			}
		}
		for _, prefix := range bedrockCrossRegionPrefixes {
			if strings.HasPrefix(normalized, prefix) {
				normalized = normalized[len(prefix):]
				break
			}
		}
		if normalized == previous {
			break
		}
	}
	return strings.HasPrefix(normalized, "claude-")
}

func applyAccountImageInputCatalog(body []byte, endpoint string, account *Account) []byte {
	u, err := url.Parse(endpoint)
	official := err == nil && u.Scheme == "https" && u.User == nil &&
		strings.EqualFold(u.Hostname(), "api.commandcode.ai") && (u.Port() == "" || u.Port() == "443")
	var declared map[string]struct{}
	if account != nil && (account.IsOpenAIApiKey() || account.Platform == PlatformCommandCode || account.Platform == PlatformAnthropic) {
		raw, _ := json.Marshal(account.Extra["image_input_models"])
		var values []string
		if json.Unmarshal(raw, &values) == nil && len(values) > 0 && len(values) <= 64 {
			declared = make(map[string]struct{}, len(values))
			for _, value := range values {
				value = strings.ToLower(strings.TrimSpace(value))
				if value != "" && len(value) <= 160 {
					declared[value] = struct{}{}
				}
			}
		}
	}
	claude := account != nil && account.Platform == PlatformAnthropic
	if !official && !claude && len(declared) == 0 {
		return body
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(body, &envelope) != nil {
		return body
	}
	var models []map[string]json.RawMessage
	if json.Unmarshal(envelope["models"], &models) != nil {
		return body
	}
	changed := false
	for _, model := range models {
		var slug string
		if json.Unmarshal(model["slug"], &slug) != nil {
			continue
		}
		slug = strings.ToLower(strings.TrimSpace(slug))
		_, explicit := declared[slug]
		_, present := model["input_modalities"]
		if claude && !present && isClaudeCodexImageInputFallbackModel(slug) {
			explicit = true
		}
		if !explicit && (present || !official || strings.TrimPrefix(slug, "deepseek/") != "deepseek-v4.1-flash") {
			continue
		}
		var modalities []string
		_ = json.Unmarshal(model["input_modalities"], &modalities)
		if slices.Contains(modalities, "image") {
			continue
		}
		if len(modalities) == 0 {
			modalities = []string{"text"}
		}
		model["input_modalities"], _ = json.Marshal(append(modalities, "image"))
		changed = true
	}
	if !changed {
		return body
	}
	encoded, err := json.Marshal(models)
	if err != nil {
		return body
	}
	envelope["models"] = encoded
	result, err := json.Marshal(envelope)
	if err != nil {
		return body
	}
	return result
}

func validateCodexModelsManifestEnvelope(body []byte) error {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return errors.New("expected a JSON object")
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &envelope); err != nil || envelope == nil {
		return errors.New("expected a JSON object")
	}
	if rawError, ok := envelope["error"]; ok && string(bytes.TrimSpace(rawError)) != "null" {
		return errors.New("manifest contains an error")
	}
	models, ok := envelope["models"]
	if !ok {
		return errors.New("missing top-level models array")
	}
	models = bytes.TrimSpace(models)
	if len(models) == 0 || models[0] != '[' {
		return errors.New("top-level models field is not an array")
	}
	return nil
}

func buildCodexModelsManifestCacheKey(request codexModelsManifestRequest) string {
	hasher := sha256.New()
	_, _ = fmt.Fprintf(hasher, "%d\n%d\n%s\n%s\n", request.accountID, request.credentialAccountID, request.proxyURL, request.url)
	if request.useAPIKeyUpstream && request.credentialAccount != nil {
		if declaration, err := json.Marshal(request.credentialAccount.Extra["image_input_models"]); err == nil && len(declaration) <= 16<<10 {
			_, _ = fmt.Fprintf(hasher, "image_input_models:%s\n", declaration)
		}
	}
	headerNames := make([]string, 0, len(request.headers))
	for name := range request.headers {
		headerNames = append(headerNames, name)
	}
	sort.Strings(headerNames)
	for _, name := range headerNames {
		_, _ = fmt.Fprintf(hasher, "%s\n", strings.ToLower(name))
		for _, value := range request.headers[name] {
			_, _ = fmt.Fprintf(hasher, "%s\n", value)
		}
	}
	return fmt.Sprintf("%x", hasher.Sum(nil))
}

func codexModelsManifestForClient(manifest *CodexModelsManifest, ifNoneMatch string) *CodexModelsManifest {
	if manifest == nil {
		return nil
	}
	if codexModelsManifestETagMatches(ifNoneMatch, manifest.ETag) {
		return &CodexModelsManifest{ETag: manifest.ETag, upstreamETag: manifest.upstreamETag, NotModified: true}
	}
	return manifest
}

func codexModelsManifestETagMatches(ifNoneMatch, etag string) bool {
	etag = strings.TrimSpace(etag)
	if etag == "" {
		return false
	}
	normalize := func(value string) string {
		value = strings.TrimSpace(value)
		if len(value) >= 2 && strings.EqualFold(value[:2], "W/") {
			value = strings.TrimSpace(value[2:])
		}
		return value
	}
	want := normalize(etag)
	for _, candidate := range strings.Split(ifNoneMatch, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || normalize(candidate) == want {
			return true
		}
	}
	return false
}

// CodexModelsManifestETagMatches applies the HTTP If-None-Match comparison
// rules used by both scheduler and pinned-account manifest handlers.
func CodexModelsManifestETagMatches(ifNoneMatch, etag string) bool {
	return codexModelsManifestETagMatches(ifNoneMatch, etag)
}

func isOfficialOpenAIModelsBaseURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSuffix(parsed.Hostname(), "."), "api.openai.com")
}

func buildCodexModelsManifestURL(endpoint string, appendModelsPath bool, clientVersion string) (*url.URL, error) {
	requestURL, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	if requestURL.Fragment != "" {
		return nil, errors.New("URL fragments are not supported")
	}
	query := requestURL.Query()
	requestURL.RawQuery = ""
	requestURL.ForceQuery = false
	if appendModelsPath {
		requestURL, err = url.Parse(buildOpenAIModelsURL(requestURL.String()))
		if err != nil {
			return nil, err
		}
	}
	query.Set("client_version", clientVersion)
	requestURL.RawQuery = query.Encode()
	return requestURL, nil
}
