package service

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
	"github.com/tidwall/gjson"
)

// UpstreamModelSyncErrorKind classifies model sync failures for safe HTTP mapping.
type UpstreamModelSyncErrorKind string

const (
	// UpstreamModelSyncErrorConfiguration means the account or server configuration cannot perform the sync.
	UpstreamModelSyncErrorConfiguration UpstreamModelSyncErrorKind = "configuration"
	// UpstreamModelSyncErrorUnsupported means the account format is intentionally unsupported for live model sync.
	UpstreamModelSyncErrorUnsupported UpstreamModelSyncErrorKind = "unsupported"
	// UpstreamModelSyncErrorUpstream means the configured upstream failed or returned an unusable response.
	UpstreamModelSyncErrorUpstream UpstreamModelSyncErrorKind = "upstream"
)

// UpstreamModelSyncError keeps internal failure details wrapped while exposing a safe client message.
type UpstreamModelSyncError struct {
	Kind    UpstreamModelSyncErrorKind
	Message string
	Err     error
}

func (e *UpstreamModelSyncError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return e.Message
	}
	return e.Message + ": " + e.Err.Error()
}

func (e *UpstreamModelSyncError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// SafeMessage returns the sanitized message that can be sent to API clients.
func (e *UpstreamModelSyncError) SafeMessage() string {
	if e == nil || strings.TrimSpace(e.Message) == "" {
		return "Failed to sync upstream models"
	}
	return e.Message
}

func newUpstreamModelSyncConfigError(message string, err error) error {
	return &UpstreamModelSyncError{Kind: UpstreamModelSyncErrorConfiguration, Message: message, Err: err}
}

func newUpstreamModelSyncUnsupportedError(message string, err error) error {
	return &UpstreamModelSyncError{Kind: UpstreamModelSyncErrorUnsupported, Message: message, Err: err}
}

func newUpstreamModelSyncUpstreamError(message string, err error) error {
	return &UpstreamModelSyncError{Kind: UpstreamModelSyncErrorUpstream, Message: message, Err: err}
}

const AnthropicModelContextWindowsExtraKey = "anthropic_model_context_windows"

type anthropicModelCatalogStore interface {
	SaveAnthropicModelContextWindows(context.Context, int64, time.Time, time.Time, map[string]int) (bool, error)
}

// UpstreamModelCatalog exposes fetched capabilities as advisory metadata.
type UpstreamModelCatalog struct {
	Models         []string                          `json:"models"`
	Metadata       map[string]AntigravityModelDetail `json:"metadata,omitempty"`
	ContextWindows map[string]int                    `json:"context_windows,omitempty"`
}

func (s *AccountTestService) FetchUpstreamModelCatalog(ctx context.Context, account *Account) (*UpstreamModelCatalog, error) {
	if s != nil && account != nil && account.Platform == PlatformAntigravity && account.Type != AccountTypeAPIKey {
		return s.fetchAntigravityOAuthModelCatalog(ctx, account)
	}
	started := time.Now().UTC()
	var windows map[string]int
	models, err := s.fetchUpstreamSupportedModels(ctx, account, &windows)
	if s != nil && account != nil && account.Platform == PlatformGrok {
		if persistErr := s.persistGrokCatalog(ctx, account, started, models, err); persistErr != nil && err == nil {
			return nil, newUpstreamModelSyncUpstreamError("Model catalog could not be saved safely; retry sync", persistErr)
		}
	}
	if err != nil {
		return nil, err
	}
	if store, ok := s.accountRepo.(anthropicModelCatalogStore); ok && account != nil && account.IsAnthropic() && account.ID > 0 && windows != nil {
		saved, err := store.SaveAnthropicModelContextWindows(ctx, account.ID, account.UpdatedAt, started, windows)
		if err != nil {
			return nil, newUpstreamModelSyncUpstreamError("Model catalog could not be saved safely; retry sync", err)
		}
		if !saved {
			return nil, newUpstreamModelSyncUpstreamError("Account or model catalog changed during sync", nil)
		}
	}
	return &UpstreamModelCatalog{Models: models, ContextWindows: windows}, nil
}

// FetchUpstreamSupportedModels fetches the live model list from the account's upstream API format.
func (s *AccountTestService) FetchUpstreamSupportedModels(ctx context.Context, account *Account) ([]string, error) {
	return s.fetchUpstreamSupportedModels(ctx, account, nil)
}

func (s *AccountTestService) fetchUpstreamSupportedModels(ctx context.Context, account *Account, windows *map[string]int) ([]string, error) {
	if s == nil {
		return nil, newUpstreamModelSyncConfigError("Account test service is not configured", nil)
	}
	if account == nil {
		return nil, newUpstreamModelSyncConfigError("Account is required", nil)
	}

	if account.Platform == PlatformAntigravity && account.Type != AccountTypeAPIKey {
		return s.fetchAntigravityOAuthUpstreamModels(ctx, account)
	}

	if s.httpUpstream == nil {
		return nil, newUpstreamModelSyncConfigError("Upstream HTTP client is not configured", nil)
	}
	if account.IsGemini() && account.IsVertexServiceAccount() {
		return s.fetchVertexGeminiUpstreamModels(ctx, account)
	}

	if (account.IsCNProvider() || IsAdditionalAPIKeyProvider(account.Platform)) &&
		account.ProxyID != nil && (account.Proxy == nil || account.Proxy.ID != *account.ProxyID) {
		return nil, newUpstreamModelSyncConfigError("Account proxy is unavailable", nil)
	}
	started := time.Now().UTC()
	req, err := s.buildUpstreamModelsRequest(ctx, account)
	if err != nil {
		return nil, err
	}

	proxyURL := upstreamModelsProxyURL(account)
	resp, err := s.doUpstreamModelsRequest(req, proxyURL, account)
	if err != nil {
		return nil, newUpstreamModelSyncUpstreamError("Failed to request upstream model list", err)
	}
	defer func() { _ = resp.Body.Close() }()

	bodyLimit := resolveModelsListReadLimit(s.cfg)
	body, err := io.ReadAll(io.LimitReader(resp.Body, bodyLimit+1))
	if err != nil {
		return nil, newUpstreamModelSyncUpstreamError("Failed to read upstream model list", err)
	}
	if int64(len(body)) > bodyLimit {
		return nil, newUpstreamModelSyncUpstreamError("Upstream model list response is too large", fmt.Errorf("response exceeds %d bytes", bodyLimit))
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, newUpstreamModelSyncUpstreamError(
			fmt.Sprintf("Upstream model list request failed with HTTP %d", resp.StatusCode),
			fmt.Errorf("upstream model list returned HTTP %d", resp.StatusCode),
		)
	}

	extractModels := extractUpstreamModelIDs
	if account.IsGrok() {
		extractModels = extractGrokUpstreamModelIDs
	}
	models, err := extractModels(body)
	if err != nil {
		return nil, newUpstreamModelSyncUpstreamError("Upstream model list response was not valid JSON", err)
	}
	// Keep raw upstream discovery exact. Only the enriched catalog includes locally supported image tools.
	if windows != nil && len(models) > 0 && account.IsOpenAIOAuthLike() && account.Platform == PlatformOpenAI {
		seen := make(map[string]bool, len(models))
		for _, m := range models {
			seen[m] = true
		}
		for _, m := range openai.DefaultModels {
			if !seen[m.ID] && isOpenAIImageGenerationModel(m.ID) && account.IsModelSupported(m.ID) && isOpenAIImageGenerationModel(account.GetMappedModel(m.ID)) {
				models = append(models, m.ID)
				seen[m.ID] = true
			}
		}
		if windows != nil {
			for _, m := range gjson.GetBytes(body, "models").Array() {
				id := strings.TrimSpace(m.Get("slug").String())
				n := m.Get("context_window")
				if id != "" && seen[id] && n.Type == gjson.Number && n.Int() > 0 && n.Int() <= 1<<31-1 && float64(n.Int()) == n.Float() {
					if *windows == nil {
						*windows = make(map[string]int)
					}
					(*windows)[id] = int(n.Int())
				}
			}
		}
	}
	if account.Platform == PlatformCline {
		models = s.appendClineRecommendedModels(req, account, models)
	}
	if len(models) == 0 {
		return nil, newUpstreamModelSyncUpstreamError("Upstream returned no supported models", nil)
	}
	if store, ok := s.accountRepo.(additionalProviderUsageRepository); ok && windows != nil && account.ID > 0 && IsAdditionalAPIKeyProvider(account.Platform) {
		ids := make([]string, 0, min(len(models), 1024))
		for _, model := range models {
			if len(model) <= 160 && !strings.Contains(model, "*") {
				ids = append(ids, model)
			}
			if len(ids) == 1024 {
				break
			}
		}
		updates := map[string]any{
			account.Platform + "_model_ids":          ids,
			account.Platform + "_catalog_updated_at": started.Format(time.RFC3339Nano),
		}
		if account.Platform == PlatformCommandCode && account.additionalProviderOfficialHost() != "" {
			updates["command_code_model_protocols"] = commandCodeModelProtocols(gjson.ParseBytes(body))
		}
		persisted, err := store.UpdateAdditionalProviderUsage(ctx, account, updates)
		if err != nil {
			return nil, newUpstreamModelSyncUpstreamError("Model catalog could not be saved safely; retry sync", err)
		}
		if !persisted {
			return nil, newUpstreamModelSyncUpstreamError("Account or model catalog changed during sync", nil)
		}
	}

	if windows != nil && account.IsAnthropic() {
		var envelope struct {
			Data []struct {
				ID             string          `json:"id"`
				ContextWindow  json.RawMessage `json:"context_window"`
				MaxInputTokens json.RawMessage `json:"max_input_tokens"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &envelope) == nil {
			*windows = make(map[string]int)
			for _, entry := range envelope.Data {
				if len(*windows) >= 1000 {
					break
				}
				window := 0
				if len(entry.ContextWindow) > 0 && json.Unmarshal(entry.ContextWindow, &window) != nil {
					continue
				}
				if window <= 0 {
					if json.Unmarshal(entry.MaxInputTokens, &window) != nil {
						continue
					}
				}
				if entry.ID != "" && len(entry.ID) <= 256 && window >= 900000 && window <= 100000000 {
					(*windows)[entry.ID] = window
				}
			}
		}
	}
	return models, nil
}

func (s *AccountTestService) buildUpstreamModelsRequest(ctx context.Context, account *Account) (*http.Request, error) {
	switch {
	case account.Platform == PlatformAntigravity:
		return s.buildAntigravityAPIKeyModelsRequest(ctx, account)
	case account.IsGrok():
		return s.buildGrokUpstreamModelsRequest(ctx, account)
	case account.IsOpenAI() || account.IsCNProvider() || IsAdditionalAPIKeyProvider(account.Platform):
		return s.buildOpenAIUpstreamModelsRequest(ctx, account)
	case account.IsGemini():
		return s.buildGeminiUpstreamModelsRequest(ctx, account)
	case account.IsAnthropic():
		return s.buildAnthropicUpstreamModelsRequest(ctx, account)
	default:
		return nil, newUpstreamModelSyncUnsupportedError(
			fmt.Sprintf("Unsupported platform for upstream model sync: %s", account.Platform), nil,
		)
	}
}

func (s *AccountTestService) buildGrokUpstreamModelsRequest(ctx context.Context, account *Account) (*http.Request, error) {
	if account == nil {
		return nil, newUpstreamModelSyncConfigError("Account is required", nil)
	}
	var token, baseURL string
	if account.Type == AccountTypeOAuth {
		if s.grokTokenProvider == nil {
			return nil, newUpstreamModelSyncConfigError("Grok token provider is not configured", nil)
		}
		accessToken, err := s.grokTokenProvider.GetAccessTokenForManualTest(ctx, account)
		if err != nil {
			return nil, newUpstreamModelSyncUpstreamError("Failed to get Grok access token", err)
		}
		token = strings.TrimSpace(accessToken)
		baseURL = account.GetGrokBaseURL()
	} else if account.Type == AccountTypeAPIKey {
		token = strings.TrimSpace(account.GetCredential("api_key"))
		baseURL = strings.TrimSpace(account.GetCredential("base_url"))
	} else {
		return nil, newUpstreamModelSyncUnsupportedError(
			fmt.Sprintf("Unsupported Grok account type for upstream model sync: %s", account.Type), nil,
		)
	}
	if token == "" {
		return nil, newUpstreamModelSyncConfigError("No Grok access token is available", nil)
	}
	if baseURL == "" {
		baseURL = "https://api.x.ai"
	}
	normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid Grok base URL", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, buildOpenAIModelsURL(normalizedBaseURL), nil)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid Grok model list URL", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	if account.IsGrokOAuth() {
		applyGrokOAuthIdentityHeaders(req.Header, req.URL.String(), true)
		if isGrokCLIProxyTarget(req.URL.String()) {
			if sub := strings.TrimSpace(account.GetCredential("sub")); sub != "" {
				req.Header.Set("X-UserID", sub)
			}
			if email := strings.TrimSpace(account.GetCredential("email")); email != "" {
				req.Header.Set("X-Email", email)
			}
		}
	}
	account.ApplyHeaderOverrides(req.Header)
	return req, nil
}

func (s *AccountTestService) buildAnthropicUpstreamModelsRequest(ctx context.Context, account *Account) (*http.Request, error) {
	if account.IsBedrock() || account.Type == AccountTypeServiceAccount {
		return nil, newUpstreamModelSyncUnsupportedError(
			fmt.Sprintf("Unsupported Anthropic account type for upstream model sync: %s", account.Type), nil,
		)
	}

	baseURL := "https://api.anthropic.com"
	authToken := ""
	betaHeader := ""

	if account.IsOAuth() {
		accessToken := strings.TrimSpace(account.GetCredential("access_token"))
		if accessToken == "" && s.claudeTokenProvider != nil {
			token, tokenErr := s.claudeTokenProvider.GetAccessToken(ctx, account)
			if tokenErr != nil {
				return nil, newUpstreamModelSyncUpstreamError("Failed to get Anthropic access token", tokenErr)
			}
			accessToken = strings.TrimSpace(token)
		}
		if accessToken == "" {
			return nil, newUpstreamModelSyncConfigError("No Anthropic access token is available", nil)
		}
		authToken = accessToken
		betaHeader = claude.DefaultBetaHeader
	} else if account.Type == AccountTypeAPIKey {
		apiKey := strings.TrimSpace(account.GetCredential("api_key"))
		if apiKey == "" {
			return nil, newUpstreamModelSyncConfigError("No Anthropic API key is available", nil)
		}
		baseURL = account.GetBaseURL()
		if strings.TrimSpace(baseURL) == "" {
			baseURL = "https://api.anthropic.com"
		}
		authToken = apiKey
		betaHeader = claude.APIKeyBetaHeader
	} else {
		return nil, newUpstreamModelSyncUnsupportedError(
			fmt.Sprintf("Unsupported Anthropic account type for upstream model sync: %s", account.Type), nil,
		)
	}

	normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid Anthropic base URL", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, buildV1ModelsURL(normalizedBaseURL), nil)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid Anthropic model list URL", err)
	}
	for key, value := range claude.DefaultHeaders {
		req.Header.Set(key, value)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("anthropic-beta", betaHeader)
	if account.IsOAuth() {
		req.Header.Set("Authorization", "Bearer "+authToken)
	} else {
		setAnthropicAPIKeyAuthHeader(req.Header, account, authToken)
	}
	// 账号级请求头覆写：模型列表探测与真实转发保持一致的最终头
	account.ApplyHeaderOverrides(req.Header)
	return req, nil
}

func (s *AccountTestService) buildAntigravityAPIKeyModelsRequest(ctx context.Context, account *Account) (*http.Request, error) {
	if account.Type != AccountTypeAPIKey {
		return nil, newUpstreamModelSyncUnsupportedError(
			fmt.Sprintf("Unsupported Antigravity account type for upstream model sync: %s", account.Type), nil,
		)
	}
	apiKey := strings.TrimSpace(account.GetCredential("api_key"))
	if apiKey == "" {
		return nil, newUpstreamModelSyncConfigError("No Antigravity API key is available", nil)
	}

	baseURL := strings.TrimRight(strings.TrimSpace(account.GetCredential("base_url")), "/")
	if baseURL == "" {
		return nil, newUpstreamModelSyncConfigError("Antigravity API-key base URL is required for upstream model sync", nil)
	}
	if !strings.HasSuffix(strings.ToLower(baseURL), "/antigravity") {
		return nil, newUpstreamModelSyncUnsupportedError(
			"Antigravity API-key upstream model sync requires a compatible gateway base URL ending in /antigravity; use Antigravity OAuth for official Cloud Code upstreams",
			nil,
		)
	}
	normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid Antigravity base URL", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, buildV1ModelsURL(normalizedBaseURL), nil)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid Antigravity model list URL", err)
	}
	for key, value := range claude.DefaultHeaders {
		req.Header.Set(key, value)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("anthropic-beta", claude.APIKeyBetaHeader)
	req.Header.Set("x-api-key", apiKey)
	return req, nil
}

func (s *AccountTestService) buildOpenAIUpstreamModelsRequest(ctx context.Context, account *Account) (*http.Request, error) {
	if account.IsOpenAIOAuthLike() {
		return s.buildOpenAIOAuthUpstreamModelsRequest(ctx, account)
	}
	if account.Type != AccountTypeAPIKey {
		return nil, newUpstreamModelSyncUnsupportedError(
			fmt.Sprintf("Unsupported OpenAI account type for upstream model sync: %s", account.Type), nil,
		)
	}
	apiKey := strings.TrimSpace(account.GetOpenAIProtocolAPIKey())
	if account.IsCNProvider() || IsAdditionalAPIKeyProvider(account.Platform) {
		ctx = WithHTTPUpstreamRedirectsDisabled(ctx)
	}
	if apiKey == "" {
		return nil, newUpstreamModelSyncConfigError("No OpenAI API key is available", nil)
	}

	protocol := APIProtocolChatCompletions
	baseURL := account.GetOpenAIFormatBaseURL()
	switch {
	case account.IsCNProvider():
		if mode := account.GetAPIProtocol(); isNativeProviderProtocol(mode) {
			protocol = mode
		}
		baseURL = account.GetCNProtocolBaseURL(protocol)
	case account.Platform == PlatformCommandCode:
		if mode := strings.TrimSpace(account.GetCredential("api_protocol")); isNativeProviderProtocol(mode) {
			protocol = mode
		}
		baseURL = account.additionalProviderBaseURL(protocol)
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.openai.com"
	}
	normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid OpenAI base URL", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, buildOpenAIModelsURL(normalizedBaseURL), nil)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid OpenAI model list URL", err)
	}
	req.Header.Set("Accept", "application/json")
	if protocol == APIProtocolAnthropic {
		req.Header.Set("anthropic-version", "2023-06-01")
		setAnthropicAPIKeyAuthHeader(req.Header, account, apiKey)
	} else {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	// 账号级请求头覆写：模型列表探测与真实转发保持一致的最终头
	account.ApplyHeaderOverrides(req.Header)
	return req, nil
}

// buildOpenAIOAuthUpstreamModelsRequest uses the existing Codex manifest path.
// OAuth subscriptions do not expose the public /v1/models endpoint.
func (s *AccountTestService) buildOpenAIOAuthUpstreamModelsRequest(ctx context.Context, account *Account) (*http.Request, error) {
	credentialAccount, err := resolveCredentialAccount(ctx, s.accountRepo, account)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Failed to resolve OpenAI account credentials", err)
	}
	if credentialAccount == nil || !credentialAccount.IsOpenAIOAuthLike() {
		return nil, newUpstreamModelSyncUnsupportedError("Unsupported OpenAI account type for upstream model sync", nil)
	}

	modelsURL, err := buildCodexModelsManifestURL(chatgptCodexModelsURL, false, codexCLIVersion)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid OpenAI Codex model list URL", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL.String(), nil)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid OpenAI Codex model list request", err)
	}

	if credentialAccount.IsOpenAIAgentIdentity() {
		authHeaders, authErr := buildAgentIdentityAuthenticationHeaders(ctx, s.accountRepo, s.agentIdentityWS, &s.agentIdentityTaskMu, credentialAccount)
		if authErr != nil {
			return nil, newUpstreamModelSyncUpstreamError("Failed to build OpenAI Agent Identity authentication", authErr)
		}
		for key, values := range authHeaders {
			for _, value := range values {
				req.Header.Add(key, value)
			}
		}
	} else {
		accessToken := strings.TrimSpace(credentialAccount.GetOpenAIAccessToken())
		// Setup-token credentials have no refresh lifecycle and the OAuth token
		// provider intentionally rejects them; use their static access token
		// directly. Only regular OAuth accounts may go through the provider.
		if credentialAccount.IsOpenAIOAuth() && s.openAITokenProvider != nil {
			accessToken, err = s.openAITokenProvider.GetAccessToken(ctx, credentialAccount)
		}
		if err != nil {
			return nil, newUpstreamModelSyncUpstreamError("Failed to get OpenAI access token", err)
		}
		if strings.TrimSpace(accessToken) == "" {
			return nil, newUpstreamModelSyncConfigError("No OpenAI access token is available", nil)
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(accessToken))
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("Originator", "codex_cli_rs")
	req.Header.Set("Version", codexCLIVersion)
	req.Header.Set("User-Agent", codexCLIUserAgent)
	setOpenAIChatGPTAccountHeaders(req.Header, credentialAccount)
	credentialAccount.ApplyHeaderOverrides(req.Header)
	enforceCodexIdentityHeaders(req.Header)
	return req, nil
}

func (s *AccountTestService) buildGeminiUpstreamModelsRequest(ctx context.Context, account *Account) (*http.Request, error) {
	baseURL := account.GetGeminiBaseURL(geminicli.AIStudioBaseURL)
	if strings.TrimSpace(baseURL) == "" {
		baseURL = geminicli.AIStudioBaseURL
	}
	normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid Gemini base URL", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, buildGeminiModelsURL(normalizedBaseURL), nil)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid Gemini model list URL", err)
	}
	req.Header.Set("Accept", "application/json")

	switch account.Type {
	case AccountTypeAPIKey:
		apiKey := strings.TrimSpace(account.GetCredential("api_key"))
		if apiKey == "" {
			return nil, newUpstreamModelSyncConfigError("No Gemini API key is available", nil)
		}
		req.Header.Set("x-goog-api-key", apiKey)
	case AccountTypeOAuth:
		if strings.TrimSpace(account.GetCredential("project_id")) != "" {
			return nil, newUpstreamModelSyncUnsupportedError("Gemini Code Assist model listing is not supported by this sync button", nil)
		}
		if s.geminiTokenProvider == nil {
			return nil, newUpstreamModelSyncConfigError("Gemini token provider is not configured", nil)
		}
		accessToken, tokenErr := s.geminiTokenProvider.GetAccessToken(ctx, account)
		if tokenErr != nil {
			return nil, newUpstreamModelSyncUpstreamError("Failed to get Gemini access token", tokenErr)
		}
		accessToken = strings.TrimSpace(accessToken)
		if accessToken == "" {
			return nil, newUpstreamModelSyncConfigError("No Gemini access token is available", nil)
		}
		req.Header.Set("Authorization", "Bearer "+accessToken)
	default:
		return nil, newUpstreamModelSyncUnsupportedError(
			fmt.Sprintf("Unsupported Gemini account type for upstream model sync: %s", account.Type), nil,
		)
	}

	return req, nil
}

func (s *AccountTestService) fetchAntigravityOAuthUpstreamModels(ctx context.Context, account *Account) ([]string, error) {
	catalog, err := s.fetchAntigravityOAuthModelCatalog(ctx, account)
	if err != nil {
		return nil, err
	}
	return catalog.Models, nil
}

func (s *AccountTestService) fetchAntigravityOAuthModelCatalog(ctx context.Context, account *Account) (*UpstreamModelCatalog, error) {
	if s.antigravityGatewayService == nil || s.antigravityGatewayService.GetTokenProvider() == nil {
		return nil, newUpstreamModelSyncConfigError("Antigravity token provider is not configured", nil)
	}

	accessToken, err := s.antigravityGatewayService.GetTokenProvider().GetAccessToken(ctx, account)
	if err != nil {
		return nil, newUpstreamModelSyncUpstreamError("Failed to get Antigravity access token", err)
	}
	accessToken = strings.TrimSpace(accessToken)
	if accessToken == "" {
		return nil, newUpstreamModelSyncConfigError("No Antigravity access token is available", nil)
	}

	client, err := antigravity.NewClient(upstreamModelsProxyURL(account))
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Failed to configure Antigravity client", err)
	}
	modelsResp, _, err := client.FetchAvailableModelsFromURL(ctx, resolveAntigravityForwardBaseURL(account), accessToken, strings.TrimSpace(account.GetCredential("project_id")), resolveModelsListReadLimit(s.cfg))
	if err != nil {
		return nil, newUpstreamModelSyncUpstreamError("Failed to fetch Antigravity available models", err)
	}
	if modelsResp == nil || len(modelsResp.Models) == 0 {
		return nil, newUpstreamModelSyncUpstreamError("Upstream returned no supported models", nil)
	}

	models := make([]string, 0, len(modelsResp.Models))
	metadata := make(map[string]AntigravityModelDetail, len(modelsResp.Models))
	for modelID, info := range modelsResp.Models {
		modelID = strings.TrimSpace(modelID)
		if modelID == "" {
			continue
		}
		models = append(models, modelID)
		metadata[modelID] = AntigravityModelDetail{
			DisplayName: info.DisplayName, SupportsImages: info.SupportsImages,
			SupportsThinking: info.SupportsThinking, ThinkingBudget: info.ThinkingBudget,
			Recommended: info.Recommended, MaxTokens: info.MaxTokens,
			MaxOutputTokens: info.MaxOutputTokens, SupportedMimeTypes: info.SupportedMimeTypes,
		}
	}
	return &UpstreamModelCatalog{Models: dedupeAndSortModelIDs(models), Metadata: metadata}, nil
}

func (s *AccountTestService) doUpstreamModelsRequest(req *http.Request, proxyURL string, account *Account) (*http.Response, error) {
	if s.tlsFPProfileService == nil {
		return s.httpUpstream.DoWithTLS(req, proxyURL, account.ID, account.Concurrency, nil)
	}
	return s.httpUpstream.DoWithTLS(req, proxyURL, account.ID, account.Concurrency, s.tlsFPProfileService.ResolveTLSProfile(account))
}

func upstreamModelsProxyURL(account *Account) string {
	if account != nil && account.ProxyID != nil && account.Proxy != nil {
		return account.Proxy.URL()
	}
	return ""
}

func buildV1ModelsURL(base string) string {
	normalized := strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(normalized, "/v1/models") {
		return normalized
	}
	if strings.HasSuffix(normalized, "/v1") {
		return normalized + "/models"
	}
	return normalized + "/v1/models"
}

func buildOpenAIModelsURL(base string) string {
	return buildOpenAIEndpointURL(base, "/v1/models")
}

func buildGeminiModelsURL(base string) string {
	normalized := strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(normalized, "/v1beta/models") {
		return normalized
	}
	if strings.HasSuffix(normalized, "/v1beta") {
		return normalized + "/models"
	}
	return normalized + "/v1beta/models"
}

type upstreamModelEntry struct {
	ID           string          `json:"id"`
	Slug         string          `json:"slug"`
	Model        string          `json:"model"`
	ModelID      string          `json:"modelId"`
	ModelIDSnake string          `json:"model_id"`
	Name         string          `json:"name"`
	Meta         json.RawMessage `json:"_meta"`
}

func extractUpstreamModelIDs(body []byte) ([]string, error) {
	return extractUpstreamModelIDsWithSelector(body, upstreamModelEntryID)
}

func extractGrokUpstreamModelIDs(body []byte) ([]string, error) {
	return extractUpstreamModelIDsWithSelector(body, grokUpstreamModelEntryID)
}

func extractUpstreamModelIDsWithSelector(body []byte, selector func(upstreamModelEntry) string) ([]string, error) {
	var response struct {
		Data   []upstreamModelEntry `json:"data"`
		Models json.RawMessage      `json:"models"`
	}
	var entries []upstreamModelEntry
	if err := json.Unmarshal(body, &response); err != nil {
		if err := json.Unmarshal(body, &entries); err != nil {
			return nil, fmt.Errorf("parse upstream model list: %w", err)
		}
	} else {
		entries = append(entries, response.Data...)
		if len(response.Models) > 0 && string(response.Models) != "null" {
			var list []upstreamModelEntry
			if err := json.Unmarshal(response.Models, &list); err == nil {
				entries = append(entries, list...)
			} else {
				var keyed map[string]json.RawMessage
				if err := json.Unmarshal(response.Models, &keyed); err != nil {
					return nil, fmt.Errorf("parse upstream keyed model list: %w", err)
				}
				// Keyed Cloud Code catalogs use the key as the exact generation ID;
				// displayName and nested IDs must never replace it.
				for id := range keyed {
					entries = append(entries, upstreamModelEntry{ID: id})
				}
			}
		}
	}
	models := make([]string, 0, len(entries))
	for _, entry := range entries {
		models = append(models, selector(entry))
	}
	return dedupeAndSortModelIDs(models), nil
}

func upstreamModelEntryID(entry upstreamModelEntry) string {
	modelID := strings.TrimSpace(entry.ID)
	if modelID == "" {
		modelID = strings.TrimSpace(entry.Slug)
	}
	if modelID == "" {
		modelID = strings.TrimSpace(entry.Name)
	}
	return strings.TrimPrefix(modelID, "models/")
}

func grokUpstreamModelEntryID(entry upstreamModelEntry) string {
	candidates := []string{entry.Model, entry.ModelID, entry.ModelIDSnake, entry.ID}
	if len(entry.Meta) > 0 {
		var meta upstreamModelEntry
		if json.Unmarshal(entry.Meta, &meta) == nil {
			candidates = append(candidates, meta.Model, meta.ModelID, meta.ModelIDSnake, meta.ID, meta.Name)
		}
	}
	candidates = append(candidates, entry.Name)
	for _, candidate := range candidates {
		if modelID := strings.TrimSpace(candidate); modelID != "" {
			return strings.TrimPrefix(modelID, "models/")
		}
	}
	return ""
}

func dedupeAndSortModelIDs(models []string) []string {
	seen := make(map[string]struct{}, len(models))
	result := make([]string, 0, len(models))
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if _, exists := seen[model]; exists {
			continue
		}
		seen[model] = struct{}{}
		result = append(result, model)
	}
	sort.Strings(result)
	return result
}

// Model sync metadata is advisory and is tied to the account endpoint.
func accountSupportsAnthropicLongContext(account *Account, model string) bool {
	snapshot, _ := account.Extra[AnthropicModelContextWindowsExtraKey].(map[string]any)
	revision, _ := snapshot["account_revision"].(string)
	if revision != account.UpdatedAt.UTC().Format(time.RFC3339Nano) {
		return false
	}
	if windows, ok := snapshot["windows"].(map[string]int); ok {
		return windows[model] >= 900000 && windows[model] <= 100000000
	}
	windows, _ := snapshot["windows"].(map[string]any)
	switch value := windows[model].(type) {
	case float64:
		return value >= 900000 && value <= 100000000
	case int:
		return value >= 900000 && value <= 100000000
	}
	return false
}

// appendClineRecommendedModels 为指向官方主机的 Cline 账号补上 recommended-models 中的
// ClinePass 与免费模型。补充请求复制模型列表请求（认证头、头覆写、代理与响应大小上限
// 都相同）；补充请求失败只记日志，原列表原样返回。自定义中转端点不发补充请求。
func (s *AccountTestService) appendClineRecommendedModels(listReq *http.Request, account *Account, models []string) []string {
	if listReq == nil || listReq.URL == nil || listReq.URL.Scheme != "https" || !strings.EqualFold(listReq.URL.Host, "api.cline.bot") {
		return models
	}
	target, err := url.Parse(DefaultClineBaseURL + "/ai/cline/recommended-models")
	if err != nil {
		return models
	}
	req := listReq.Clone(listReq.Context())
	req.URL = target
	req.Host = target.Host
	req = req.WithContext(WithHTTPUpstreamRedirectsDisabled(req.Context()))
	resp, err := s.doUpstreamModelsRequest(req, upstreamModelsProxyURL(account), account)
	if err != nil {
		return models
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return models
	}
	limit := resolveModelsListReadLimit(s.cfg)
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(body)) > limit {
		return models
	}
	var payload struct {
		ClinePass []struct {
			ID string `json:"id"`
		} `json:"clinePass"`
		Free []struct {
			ID string `json:"id"`
		} `json:"free"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return models
	}
	merged := append([]string(nil), models...)
	for _, entry := range append(payload.ClinePass, payload.Free...) {
		merged = append(merged, entry.ID)
	}
	return dedupeAndSortModelIDs(merged)
}
