package service

import (
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"testing"
)

func TestUpgradeCompactIsolation(t *testing.T) {
	a := &Account{Platform: "deepseek"}
	require.Equal(t, "local", resolveOpenAICompactForwardModelWithFallback(a, "local", "gpt-6.2-sol"))
}
func TestUpgradeCodexPrefix(t *testing.T) {
	for _, model := range []string{"gpt-6.2-sol", "gpt-6.3-astra"} {
		system := map[string]any{"role": "system", "content": "rules"}
		body := map[string]any{"model": model, "input": []any{map[string]any{"type": "configuration_update"}, system, map[string]any{"role": "user", "content": "hi"}}}
		applyCodexOAuthTransform(body, true, false)
		require.Equal(t, "developer", system["role"])
		require.Equal(t, "", body["instructions"])
		require.Len(t, body["input"], 3)
	}
}
func TestUpgradeGeminiModelAudit(t *testing.T) {
	require.False(t, *upstreamModelMismatch("models/gemini-4-neon-high", "gemini-4-neon"))
	require.True(t, *upstreamModelMismatch("gemini-4-neon-high", "gemini-4-neon-low"))
}

func TestUpgradeEffortPolicyPerTurn(t *testing.T) {
	body := []byte(`{"model":"gpt-6.2-sol","reasoning":{"effort":"low"},"input":[{"type":"configuration_update","reasoning":{"effort":"high"}},{"type":"configuration_update","reasoning":{"effort":"xhigh"}},{"type":"configuration_update","reasoning":{"effort":"unknown"}}]}`)
	_, _, err := ApplyOpenAIReasoningEffortPolicyWithAction(body, "medium", nil, ReasoningEffortOverLimitDeny)
	require.Error(t, err)
	out, changed, err := ApplyOpenAIReasoningEffortPolicyWithAction(body, "medium", nil, ReasoningEffortOverLimitDowngrade)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, "high", gjson.GetBytes(out, "input.0.reasoning.effort").Str)
	require.Equal(t, "medium", gjson.GetBytes(out, "input.1.reasoning.effort").Str)
	require.Equal(t, "unknown", gjson.GetBytes(out, "input.2.reasoning.effort").Str)
	require.Equal(t, "medium", optionalStringValue(extractOpenAIReasoningEffortFromBody(out, "gpt-6.2-sol")))
}

func TestUpgradeVideoGates(t *testing.T) {
	key := CodexVideoReadBridgeExtraKey
	require.NoError(t, validateChannelVideoConfig(map[string]any{key: map[string]any{PlatformOpenAI: true}}))
	require.Error(t, validateChannelVideoConfig(map[string]any{key: map[string]any{PlatformGemini: true}}))
	require.Error(t, validateVideoOverride(&Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, map[string]any{PlatformOpenAI: map[string]any{key: true}}))
	for _, credentials := range []map[string]any{{"base_url": "https://relay.invalid"}, {"auth_mode": OpenAIAuthModeAgentIdentity}, {"image_pool_mode": true}} {
		account := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: credentials}
		require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead))
	}
}
