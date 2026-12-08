package service

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gin-gonic/gin"
)

var ollamaCloudFallbackPrices = map[string][3]float64{
	"gpt-oss:120b":         {0.15, 0.60, 0.014},
	"gpt-oss:20b":          {0.07, 0.30, 0.035},
	"gemma4:31b":           {0.14, 0.40, 0.05},
	"mistral-large-3:675b": {0.50, 1.50, 0.50},
	"qwen3.5:397b":         {0.60, 3.60, 0.60},
	"nemotron-3-super":     {0.015, 0.60, 0.015},
	"nemotron-3-nano:30b":  {0.06, 0.24, 0.06},
	"nemotron-3-ultra":     {0.10, 3.00, 0.10},
}

type ollamaCloudPricingKey struct{}
type ollamaCloudResolvedPriceKey struct{}

type ollamaCloudPrice struct {
	model    string
	resolver *ModelPricingResolver
	resolved *ResolvedPricing
}

func (p *ollamaCloudPrice) attach(result **OpenAIForwardResult) {
	if p != nil && *result != nil {
		(*result).ollamaCloudPrice = p
	}
}

var ollamaCloudDefaultModels = []string{
	"nemotron-3-super", "glm-5.3", "gpt-oss:120b", "glm-5.3-flash",
	"kimi-k2.6", "kimi-k3", "deepseek-v4.1-flash", "minimax-m2.7",
	"mistral-large-3:675b", "glm-5.1", "glm-5.2", "gpt-oss:20b",
	"qwen3.5:397b", "kimi-k2.7-code", "nemotron-3-nano:30b", "minimax-m3",
	"gemma4:31b", "nemotron-3-ultra", "deepseek-v4-flash:0731", "deepseek-v4-pro:0813",
}

func ollamaCloudAllowedModels(account *Account) []string {
	var models []string
	switch configured := account.Extra["allowed_models"].(type) {
	case []any:
		models = make([]string, 0, len(configured))
		for _, item := range configured {
			model, ok := item.(string)
			if !ok {
				return nil
			}
			models = append(models, strings.TrimSpace(model))
		}
	case []string:
		models = make([]string, 0, len(configured))
		for _, model := range configured {
			models = append(models, strings.TrimSpace(model))
		}
	case nil:
		return slices.Clone(ollamaCloudDefaultModels)
	default:
		return nil
	}
	sort.Strings(models)
	return slices.Compact(models)
}

func validateOllamaCloudAccount(account *Account) error {
	mode := strings.TrimSpace(account.GetCredential("api_protocol"))
	if mode != "" && mode != APIProtocolAdaptive && !isNativeProviderProtocol(mode) {
		return infraerrors.BadRequest("INVALID_PROVIDER_PROTOCOL", "Unsupported upstream protocol")
	}
	for _, protocol := range []string{APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic} {
		endpoint, err := url.Parse(account.additionalProviderBaseURL(protocol))
		if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" ||
			endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || endpoint.Opaque != "" {
			return infraerrors.BadRequest("INVALID_PROVIDER_URL", "Configure a valid HTTPS endpoint for each protocol")
		}
	}
	switch account.GetCredential("account_mode") {
	case "", "ollama_legacy":
	case "ollama_credits":
		if raw, exists := account.Credentials["monthly_credit_usd"]; exists && raw != nil {
			credit, ok := cnParseF64(raw)
			if !ok || credit <= 0 || math.IsNaN(credit) || math.IsInf(credit, 0) {
				return infraerrors.BadRequest("INVALID_MONTHLY_CREDIT", "Enter a finite positive monthly credit amount")
			}
		}
	default:
		return infraerrors.BadRequest("INVALID_PROVIDER_ACCOUNT_MODE", "Unsupported quota mode")
	}
	return validateOllamaCloudModels(account)
}

func validateOllamaCloudModels(account *Account) error {
	models := ollamaCloudAllowedModels(account)
	if models == nil {
		return infraerrors.BadRequest("INVALID_PROVIDER_MODELS", "Configure upstream models as a list of exact model IDs")
	}
	if mapping := account.GetModelMapping(); len(mapping) > 0 {
		models = make([]string, 0, len(mapping))
		for _, model := range mapping {
			models = append(models, model)
		}
	}
	for _, model := range models {
		if model == "" || strings.ContainsAny(model, "*?") {
			return infraerrors.BadRequest("INVALID_PROVIDER_MODELS", "Use exact upstream model IDs")
		}
	}
	return nil
}

// Check against the same price calculation used by RecordUsage before making
// a paid text request. Only this platform applies the additional admission rule.
func (s *OpenAIGatewayService) preflightOllamaCloud(ctx context.Context, c *gin.Context, account *Account, requested, model string) (*ollamaCloudPrice, error) {
	if account.Platform != PlatformOllamaCloud {
		return nil, nil
	}
	message := ""
	if !account.IsModelSupported(AdditionalProviderRoutingModel(ctx, account.Platform, requested)) {
		message = "The requested model is unavailable"
	} else if c == nil || getAPIKeyFromContext(c) == nil || s.billingService == nil {
		message = "Pricing is unavailable for the requested model"
	} else {
		apiKey := getAPIKeyFromContext(c)
		pricingCtx := context.WithValue(ctx, ollamaCloudPricingKey{}, true)
		resolver := s.resolver
		if resolver == nil {
			resolver = NewModelPricingResolver(nil, s.billingService)
		}
		model = normalizeOpenAIModelForUpstream(account, model)
		input := PricingInput{Model: model, GroupID: apiKey.GroupID, Group: apiKey.Group}
		price := &ollamaCloudPrice{model: model, resolver: resolver, resolved: resolver.Resolve(pricingCtx, input)}
		cost, err := s.billingService.CalculateCostUnified(CostInput{
			Ctx: pricingCtx, Model: model, RateMultiplier: 1, RequestCount: 1,
			Tokens: UsageTokens{InputTokens: 1, OutputTokens: 1}, Resolver: resolver, Resolved: price.resolved,
		})
		if err != nil || cost == nil || cost.TotalCost <= 0 || math.IsNaN(cost.TotalCost) || math.IsInf(cost.TotalCost, 0) {
			message = "No billable price is configured for the requested model"
		} else {
			return price, nil
		}
	}
	if c != nil {
		payload := gin.H{"error": gin.H{"type": "invalid_request_error", "message": message}}
		if c.Request != nil && strings.HasSuffix(c.Request.URL.Path, "/messages") {
			payload["type"] = "error"
		}
		writeOpenAIErrorJSON(c, http.StatusBadRequest, payload)
		MarkResponseCommitted(c)
	}
	return nil, errors.New(message)
}
