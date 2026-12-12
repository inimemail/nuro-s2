package service

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGPT63RelayManifestResolvesAliasWithoutReplacingCustomTemplate(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"model_mapping": map[string]any{"local": "gpt-6.3-astra", "custom": "gpt-6.3-astra"},
	}}
	body, err := json.Marshal(map[string]any{"models": []any{
		map[string]any{"slug": "local", "use_responses_lite": true, "model_messages": map[string]any{
			"instructions_template": openai.CodexBaseInstructionsForModel("gpt-5.5"), "permissions": "keep",
		}},
		map[string]any{"slug": "custom", "input_modalities": []string{"text", "audio"}, "model_messages": map[string]any{
			"instructions_template": "relay-specific",
		}},
	}})
	require.NoError(t, err)
	got, err := adjustAPIKeyCodexModelsManifest(body, account)
	require.NoError(t, err)
	require.Equal(t, openai.CodexBaseInstructionsForModel("gpt-6.3-astra"), gjson.GetBytes(got, "models.0.model_messages.instructions_template").String())
	require.Equal(t, "keep", gjson.GetBytes(got, "models.0.model_messages.permissions").String())
	require.Equal(t, "false", gjson.GetBytes(got, "models.0.use_responses_lite").Raw)
	require.Equal(t, "relay-specific", gjson.GetBytes(got, "models.1.model_messages.instructions_template").String())
	require.Equal(t, "audio", gjson.GetBytes(got, "models.1.input_modalities.1").String())
}

func TestNormalizeGPT63ResponsesRequestIsModelScoped(t *testing.T) {
	original := []byte(`{"model":"gpt-6.3-astra-2026-12-01","reasoning":{"effort":"high"},"temperature":0.4,"top_p":0.8,"top_logprobs":2,"logprobs":true,"include":["message.output_text.logprobs","reasoning.encrypted_content"]}`)
	got, err := normalizeGPT63ResponsesRequest(original, "gpt-6.3-astra-2026-12-01")
	require.NoError(t, err)
	require.Equal(t, "gpt-6.3-astra-2026-12-01", gjson.GetBytes(got, "model").String())
	require.Equal(t, "high", gjson.GetBytes(got, "reasoning.effort").String())
	for _, field := range []string{"temperature", "top_p", "top_logprobs", "logprobs"} {
		require.False(t, gjson.GetBytes(got, field).Exists(), field)
	}
	require.Equal(t, []string{"reasoning.encrypted_content"}, []string{gjson.GetBytes(got, "include.0").String()})

	otherModel := []byte(`{"model":"gpt-5.6","temperature":0.4,"top_p":0.8}`)
	unchanged, err := normalizeGPT63ResponsesRequest(otherModel, "gpt-5.6")
	require.NoError(t, err)
	require.Equal(t, otherModel, unchanged)
}

func TestNormalizeGPT63ResponsesRequestRejectsUnsupportedEffort(t *testing.T) {
	for _, effort := range []string{"none", "minimal", "ultra"} {
		body := []byte(`{"model":"gpt-6.3-astra","reasoning":{"effort":"` + effort + `"}}`)
		_, err := normalizeGPT63ResponsesRequest(body, "gpt-6.3-astra")
		require.Error(t, err, effort)
	}
}

func TestGPT63CompatibilityNormalizationPreservesDatedSnapshots(t *testing.T) {
	require.Equal(t, "gpt-6.3-astra-2026-12-01", NormalizeOpenAICompatRequestedModel("openai/gpt-6.3-astra-2026-12-01"))
	require.Equal(t, "gpt-6.3-astra", NormalizeOpenAICompatRequestedModel("gpt-6.3-astra-high"))
}

func TestGPT63ValidatesLatestConfigurationUpdate(t *testing.T) {
	body := []byte(`{"model":"gpt-6.3-astra","input":[{"type":"configuration_update","reasoning":{"effort":"high"}},{"type":"configuration_update","reasoning":{"effort":"ultra"}}]}`)
	_, err := normalizeGPT63ResponsesRequest(body, "gpt-6.3-astra")
	require.True(t, IsGPT63RequestError(err))

	history := []byte(`{"model":"gpt-6.3-astra","input":[{"type":"configuration_update","reasoning":{"effort":"ultra"}},{"type":"configuration_update","reasoning":{"effort":"high"}}]}`)
	normalized, err := normalizeGPT63ResponsesRequest(history, "gpt-6.3-astra")
	require.NoError(t, err)
	require.Equal(t, history, normalized)
}
