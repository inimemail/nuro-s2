package service

import (
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"os"
	"testing"
)

func TestClaude56Protocol032(t *testing.T) {
	for _, model := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		for _, invalid := range []string{`{"temperature":0}`, `{"top_k":1}`, `{"top_p":0}`, `{"thinking":{"budget_tokens":0}}`, `{"thinking":{"type":"disabled"}}`, `{"thinking":{"type":"between_tools"}}`, `{"thinking":{"type":"enabled"}}`, `{"tool_choice":{"type":"tool"}}`, `{"tool_choice":"required"}`} {
			_, err := normalizeClaudeAdaptiveRequest([]byte(invalid), model, true)
			require.Error(t, err, invalid)
		}
		valid, err := normalizeClaudeAdaptiveRequest([]byte(`{"temperature":null,"top_p":null,"top_k":null,"thinking":{"budget_tokens":null}}`), model, false)
		require.NoError(t, err)
		require.Equal(t, "adaptive", gjson.GetBytes(valid, "thinking.type").String())
		for _, key := range []string{"temperature", "top_p", "top_k", "thinking.budget_tokens"} {
			require.False(t, gjson.GetBytes(valid, key).Exists(), key)
		}
		for _, raw := range []string{`{"thinking":null}`, `{"thinking":{"type":null,"budget_tokens":null}}`} {
			out, err := normalizeClaudeAdaptiveRequest([]byte(raw), model, false)
			require.NoError(t, err)
			require.Equal(t, "adaptive", gjson.GetBytes(out, "thinking.type").String(), raw)
		}
		profile := "global.anthropic." + model
		for _, region := range []string{"eu-west-1", "us-east-1", "ap-southeast-1", "ap-northeast-1", "ap-southeast-2"} {
			require.Equal(t, profile, AdjustBedrockModelRegionPrefix(profile, region))
			for _, stream := range []bool{false, true} {
				u := BuildBedrockURL(region, profile, stream)
				require.Contains(t, u, region)
				require.Contains(t, u, profile)
				require.Equal(t, stream, len(u) > 0 && u[len(u)-6:] == "stream")
			}
		}
		body, err := PrepareBedrockRequestBodyWithTokens([]byte(`{"messages":[],"output_config":{"effort":"high","unknown":true},"thinking":{"type":"enabled","budget_tokens":4096}}`), profile, nil, false)
		require.NoError(t, err)
		require.Equal(t, "adaptive", gjson.GetBytes(body, "thinking.type").String())
		require.False(t, gjson.GetBytes(body, "thinking.budget_tokens").Exists())
		require.JSONEq(t, `{"effort":"high"}`, gjson.GetBytes(body, "output_config").Raw)
	}
}

func TestClaude56Billing032(t *testing.T) {
	data, err := os.ReadFile("../../resources/model-pricing/model_prices_and_context_window.json")
	require.NoError(t, err)
	current := &PricingService{}
	current.pricingData, err = current.parsePricingData(data)
	require.NoError(t, err)
	old := &PricingService{}
	old.pricingData, err = old.parsePricingData([]byte(`{"claude-opus-5-5":{"input_cost_per_token":9,"output_cost_per_token":9}}`))
	require.NoError(t, err)
	tokens := UsageTokens{InputTokens: 1000, OutputTokens: 1000, CacheReadTokens: 1000, CacheCreationTokens: 2000, CacheCreation5mTokens: 1000, CacheCreation1hTokens: 1000}
	for index, p := range []*PricingService{nil, old, current} {
		b := NewBillingService(&config.Config{}, p)
		for _, tc := range []struct {
			model, tier string
			want        float64
		}{{"claude-opus-5-6", "", .0372}, {"global.anthropic.claude-opus-5-6", "priority", .0744}, {"claude-opus-5-6", "fast", .0744}, {"claude-sonnet-5-6", "", .0186}} {
			cost, err := b.CalculateCostWithServiceTier(tc.model, tokens, 1.5, tc.tier)
			require.NoError(t, err)
			require.InDelta(t, tc.want, cost.TotalCost, 1e-9, "%d %+v %+v", index, tc, cost)
			require.InDelta(t, tc.want*1.5, cost.ActualCost, 1e-9)
			unified, err := b.CalculateCostUnified(CostInput{Ctx: t.Context(), Resolver: NewModelPricingResolver(nil, b), Model: tc.model, Tokens: tokens, RateMultiplier: 1.5, ServiceTier: tc.tier})
			require.NoError(t, err)
			require.InDelta(t, cost.ActualCost, unified.ActualCost, 1e-9)
		}
	}
}

func TestDomesticPrices032(t *testing.T) {
	data, err := os.ReadFile("../../resources/model-pricing/model_prices_and_context_window.json")
	require.NoError(t, err)
	catalog := &PricingService{}
	catalog.pricingData, err = catalog.parsePricingData(data)
	require.NoError(t, err)
	billing := []*BillingService{NewBillingService(&config.Config{}, nil), NewBillingService(&config.Config{}, catalog)}
	for id, prices := range map[string][3]float64{
		"kimi-k3.1-pro": {2, 10, .2}, "kimi-k3.1-pro-highspeed": {4, 20, .2}, "k3-256k": {3, 15, .3}, "kimi-k2.7-code": {.95, 4, .19}, "kimi-k2.7-code-highspeed": {1.9, 8, .38}, "kimi-for-coding-highspeed": {1.9, 8, .38}, "kimi-k2.6": {.95, 4, .16}, "kimi-for-coding": {.95, 4, .15}, "glm-4.6v": {.3, .9, .05}, "glm-4.6v-flashx": {.04, .4, .004}, "glm-4.6v-flash": {}, "glm-4.5v": {.6, 1.8, .11}, "MiniMax-M4": {.8, 3.1, .05}, "MiniMax-M4-Highspeed": {1.6, 6.2, .1},
	} {
		t.Run(id, func(t *testing.T) {
			for _, b := range billing {
				p, err := b.GetModelPricing(id)
				require.NoError(t, err)
				for i, price := range []float64{p.InputPricePerToken, p.OutputPricePerToken, p.CacheReadPricePerToken} {
					require.InDelta(t, prices[i], price*1e6, 1e-8)
				}
			}
		})
	}
}
