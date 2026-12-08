package service

import (
	"context"
	"slices"
	"sort"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	DefaultCommandCodeBaseURL          = "https://api.commandcode.ai/provider/v1"
	DefaultCommandCodeAnthropicBaseURL = "https://api.commandcode.ai/provider"
	DefaultClineBaseURL                = "https://api.cline.bot/api/v1"
	DefaultOllamaCloudBaseURL          = "https://ollama.com/v1"
)

func IsAdditionalAPIKeyProvider(platform string) bool {
	return platform == PlatformCommandCode || platform == PlatformCline || platform == PlatformOllamaCloud
}

// AdditionalProviderRoutingModel keeps Composite aliases out of the account
// allowlist and wallet checks, which use the routed model.
func AdditionalProviderRoutingModel(ctx context.Context, platform, requested string) string {
	if IsAdditionalAPIKeyProvider(platform) {
		if model, ok := ResolvedUpstreamModelFromContext(ctx); ok {
			return model
		}
	}
	return requested
}

func WithAdditionalProviderPublicModel(ctx context.Context, model string) context.Context {
	return context.WithValue(ctx, compositeContextKey("additional_provider_public_model"), model)
}

func additionalProviderPublicModel(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	model, _ := ctx.Value(compositeContextKey("additional_provider_public_model")).(string)
	return model
}

// Carry the Composite target through the shared protocol adapters. Keep the
// credentials intact because cooldown writes compare the stored credentials.
func (a *Account) forAdditionalProviderForward(ctx context.Context, requested string) *Account {
	routed := AdditionalProviderRoutingModel(ctx, a.Platform, requested)
	if requested == routed {
		return a
	}
	account := *a
	account.additionalProviderRoutedModel = routed
	return &account
}

func validateAdditionalProviderAccount(account *Account) error {
	if !IsAdditionalAPIKeyProvider(account.Platform) {
		return nil
	}
	if account.additionalProviderAPIKey() == "" {
		return infraerrors.BadRequest("INVALID_PROVIDER_ACCOUNT", "This platform requires an API Key account with a nonempty key")
	}
	if account.Platform == PlatformOllamaCloud {
		return validateOllamaCloudAccount(account)
	}
	if mode := strings.TrimSpace(account.GetCredential("api_protocol")); mode != "" && mode != APIProtocolAdaptive &&
		mode != APIProtocolChatCompletions && (account.Platform != PlatformCommandCode || !isNativeProviderProtocol(mode)) {
		return infraerrors.BadRequest("INVALID_PROVIDER_PROTOCOL", "The platform does not support this protocol")
	}
	if rules := account.Credentials[openCodeGoProtocolRulesKey]; account.Platform == PlatformCommandCode && rules != nil {
		if _, err := parseOpenCodeProtocolRules(rules); err != nil {
			return infraerrors.BadRequest("INVALID_PROVIDER_PROTOCOL_RULES", err.Error())
		}
	}
	return nil
}

func (a *Account) additionalProviderAPIKey() string {
	if a.Type != AccountTypeAPIKey {
		return ""
	}
	return strings.TrimSpace(a.GetCredential("api_key"))
}

func (a *Account) additionalProviderBaseURL(protocol string) string {
	base := strings.TrimRight(strings.TrimSpace(a.GetCredential("base_url")), "/")
	if a.Platform == PlatformOllamaCloud {
		if configured := strings.TrimRight(strings.TrimSpace(cnStringMap(a.Credentials["api_base_urls"])[protocol]), "/"); configured != "" {
			base = configured
		}
		if base == "" {
			base = DefaultOllamaCloudBaseURL
		}
		if protocol == APIProtocolAnthropic {
			return strings.TrimSuffix(base, "/v1")
		}
		return base
	}
	if a.Platform == PlatformCommandCode {
		mode := strings.TrimSpace(a.GetCredential("api_protocol"))
		if mode == protocol && base != "" {
			if protocol == APIProtocolAnthropic {
				return strings.TrimSuffix(base, "/v1")
			}
			return base
		}
		if configured := strings.TrimRight(strings.TrimSpace(cnStringMap(a.Credentials["api_base_urls"])[protocol]), "/"); configured != "" {
			if protocol == APIProtocolAnthropic {
				return strings.TrimSuffix(configured, "/v1")
			}
			return configured
		}
		if isNativeProviderProtocol(mode) && additionalProviderOfficialHost(a.Platform, base) != "" {
			base = ""
		}
	}
	if a.Platform == PlatformCline {
		if base != "" {
			return base
		}
		return DefaultClineBaseURL
	}
	if protocol == APIProtocolAnthropic {
		if base != "" {
			return strings.TrimSuffix(base, "/v1")
		}
		return DefaultCommandCodeAnthropicBaseURL
	}
	if base != "" {
		return base
	}
	return DefaultCommandCodeBaseURL
}

func (a *Account) additionalProviderProtocol(model, inbound string) string {
	if a.Platform == PlatformOllamaCloud {
		if protocol := a.GetCredential("api_protocol"); isNativeProviderProtocol(protocol) {
			return protocol
		}
		if isNativeProviderProtocol(inbound) {
			return inbound
		}
	}
	if a.Platform == PlatformCommandCode {
		if protocol := strings.TrimSpace(a.GetCredential("api_protocol")); isNativeProviderProtocol(protocol) {
			return protocol
		}
		if rawRules := a.Credentials[openCodeGoProtocolRulesKey]; rawRules != nil {
			if rules, err := parseOpenCodeProtocolRules(rawRules); err == nil {
				for _, rule := range rules {
					if openCodePatternMatches(rule.Pattern, model) {
						return rule.selectProtocol(inbound)
					}
				}
			}
		}
		if a.additionalProviderOfficialHost() != "" {
			raw, _ := a.Extra["command_code_model_protocols"].(map[string]any)
			if protocols, _ := raw[model].(string); protocols != "" {
				list := strings.Split(protocols, ",")
				if slices.Contains(list, inbound) {
					return inbound
				}
				for _, protocol := range list {
					switch protocol {
					case APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic:
						return protocol
					}
				}
			}
		}
		model = strings.ToLower(lastOpenAIModelSegment(strings.TrimSpace(model)))
		switch {
		case strings.HasPrefix(model, "claude-"):
			return APIProtocolAnthropic
		case strings.HasPrefix(model, "gpt-"):
			if inbound == APIProtocolChatCompletions {
				return APIProtocolChatCompletions
			}
			return APIProtocolResponses
		}
	}
	return APIProtocolChatCompletions
}

func (a *Account) AdditionalProviderModelIDs() []string {
	mapping := a.GetModelMapping()
	if a.Platform == PlatformOllamaCloud && len(mapping) == 0 {
		return ollamaCloudAllowedModels(a)
	}
	models := make([]string, 0, len(mapping))
	for model := range mapping {
		if !strings.Contains(model, "*") {
			models = append(models, model)
		}
	}
	if len(mapping) == 0 {
		switch catalog := a.Extra[a.Platform+"_model_ids"].(type) {
		case []string:
			models = append(models, catalog...)
		case []any:
			for _, entry := range catalog {
				if model, ok := entry.(string); ok && model != "" {
					models = append(models, model)
				}
			}
		}
		if len(models) == 0 && a.Platform == PlatformCommandCode && a.additionalProviderOfficialHost() != "" {
			catalog, _ := a.Extra["command_code_model_protocols"].(map[string]any)
			for model := range catalog {
				models = append(models, model)
			}
		}
		if len(models) == 0 {
			models = append(models, "deepseek/deepseek-v4-flash")
		}
	}
	sort.Strings(models)
	return models
}
