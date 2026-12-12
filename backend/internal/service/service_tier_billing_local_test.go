package service

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResolveBillingServiceTierOnlyDowngrades(t *testing.T) {
	require.Equal(t, "default", ResolveBillingServiceTier("priority", "default"))
	require.Equal(t, "priority", ResolveBillingServiceTier("priority", "priority"))
	require.Equal(t, "default", ResolveBillingServiceTier("default", "priority"))
	require.Equal(t, "priority", ResolveBillingServiceTier("priority", "unknown"))
}

func TestCustomRelayTierBillingRequiresOptInAndTerminalEvidence(t *testing.T) {
	extra := map[string]any{OpenAIIgnoreDefaultServiceTierDowngradeExtraKey: true}
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: extra,
		Credentials: map[string]any{"base_url": "https://relay.example/v1"}}
	require.Equal(t, "priority", ResolveBillingServiceTierForAccount(account, "fast", "default"))
	require.Equal(t, "ultrafast", ResolveBillingServiceTierForAccount(account, "ultrafast", "default"))
	require.Equal(t, "flex", ResolveBillingServiceTierForAccount(account, "priority", "flex"))
	require.Equal(t, "default", ResolveBillingServiceTierForAccount(account, "default", "priority"))

	c := &gin.Context{}
	observer := beginUpstreamResponseModelObservation(c)
	observer.ObserveOpenAI([]byte(`{"type":"response.created","response":{"service_tier":"flex"}}`), "response.created")
	require.Empty(t, observedUpstreamResponseServiceTier(c, true))
	observer.ObserveOpenAI([]byte(`{"type":"response.completed","response":{"service_tier":"flex"}}`), "response.completed")
	requested := "priority"
	result := &OpenAIForwardResult{ServiceTier: &requested}
	ApplyObservedOpenAIServiceTierForAccount(account, c, result)
	require.Equal(t, "flex", *result.ServiceTier)
	require.Empty(t, observedUpstreamResponseServiceTier(c, false))

	observer.resetServiceTiers()
	observer.ObserveOpenAI([]byte(`{"type":"response.completed","response":{"model":"gpt-6.3-astra"}}`), "response.completed")
	result.ServiceTier = &requested
	ApplyObservedOpenAIServiceTierForAccount(account, c, result)
	require.Equal(t, "priority", *result.ServiceTier)

	account.Credentials["base_url"] = "https://API.OPENAI.COM./v1"
	require.False(t, account.IsOpenAIIgnoreDefaultServiceTierDowngradeEnabled())
	require.Error(t, ValidateOpenAIIgnoreDefaultServiceTierDowngradeExtra(account.Platform, account.Type, extra, account.GetOpenAIBaseURL()))
	require.Equal(t, "default", ResolveBillingServiceTierForAccount(account, "priority", "default"))
}
