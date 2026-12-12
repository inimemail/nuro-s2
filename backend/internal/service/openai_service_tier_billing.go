package service

import (
	"maps"
	"net/url"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

func isCustomOpenAIServiceTierEndpoint(baseURL string) bool {
	endpoint, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || endpoint.User != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") {
		return false
	}
	host := strings.TrimSuffix(endpoint.Hostname(), ".")
	return host != "" && !strings.EqualFold(host, "api.openai.com")
}

func ValidateOpenAIIgnoreDefaultServiceTierDowngradeExtra(platform, accountType string, extra map[string]any, baseURL string) error {
	if extra == nil {
		return nil
	}
	raw, exists := extra[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey]
	if !exists {
		return nil
	}
	enabled, ok := raw.(bool)
	if !ok {
		return invalidOpenAIRelayTierOverride()
	}
	if platform != PlatformOpenAI || accountType != AccountTypeAPIKey {
		return infraerrors.BadRequest(
			"OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_ACCOUNT_INVALID",
			"service-tier downgrade override is only supported for OpenAI API-key accounts",
		)
	}
	if enabled && !isCustomOpenAIServiceTierEndpoint(baseURL) {
		return infraerrors.BadRequest(
			"OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_ENDPOINT_INVALID",
			"service-tier downgrade override requires a custom HTTP(S) OpenAI base URL",
		)
	}
	return nil
}

func invalidOpenAIRelayTierOverride() error {
	return infraerrors.BadRequest(
		"OPENAI_IGNORE_DEFAULT_SERVICE_TIER_DOWNGRADE_INVALID",
		"openai_ignore_default_service_tier_downgrade must be a boolean",
	)
}

func normalizeOpenAIIgnoreDefaultServiceTierDowngradeExtra(platform, accountType string, extra map[string]any, baseURL string) (map[string]any, error) {
	if extra == nil {
		return nil, nil
	}
	if err := ValidateOpenAIIgnoreDefaultServiceTierDowngradeExtra(platform, accountType, extra, baseURL); err != nil {
		return nil, err
	}
	normalized := maps.Clone(extra)
	if normalized[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey] != true {
		delete(normalized, OpenAIIgnoreDefaultServiceTierDowngradeExtraKey)
	}
	return normalized, nil
}

func normalizeOpenAIIgnoreDefaultServiceTierDowngradeUpdateExtra(account *Account, accountType string, extra map[string]any, baseURL string) (map[string]any, error) {
	if extra == nil {
		return nil, nil
	}
	normalized := maps.Clone(extra)
	_, explicitlyProvided := normalized[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey]
	if !explicitlyProvided && account != nil && account.Extra != nil &&
		account.Extra[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey] == true &&
		account.Type == AccountTypeAPIKey && accountType == AccountTypeAPIKey &&
		isCustomOpenAIServiceTierEndpoint(account.GetOpenAIBaseURL()) &&
		strings.TrimSpace(account.GetOpenAIBaseURL()) == strings.TrimSpace(baseURL) {
		normalized[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey] = true
	}
	platform := ""
	if account != nil {
		platform = account.Platform
	}
	if !explicitlyProvided && normalized[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey] != true {
		delete(normalized, OpenAIIgnoreDefaultServiceTierDowngradeExtraKey)
	}
	if err := ValidateOpenAIIgnoreDefaultServiceTierDowngradeExtra(platform, accountType, normalized, baseURL); err != nil {
		return nil, err
	}
	if normalized[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey] != true {
		delete(normalized, OpenAIIgnoreDefaultServiceTierDowngradeExtraKey)
	}
	return normalized, nil
}
