package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGPT63ModelIDAndReasoningValidation(t *testing.T) {
	tests := []struct {
		model string
		want  string
	}{
		{"gpt-6.3-astra", "gpt-6.3-astra"},
		{"openai/gpt-6.3-astra-2026-12-01", "gpt-6.3-astra"},
		{"gpt_6.3_astra-xhigh", "gpt-6.3-astra"},
		{"gpt-6.3-astra-openai-compact", "gpt-6.3-astra"},
		{"gpt-6.3-astra-unknown", ""},
		{"gpt-6.30-astra", ""},
	}
	for _, test := range tests {
		t.Run(test.model, func(t *testing.T) {
			require.Equal(t, test.want, GPT63ModelID(test.model))
		})
	}

	for _, effort := range []string{"none", "minimal", "ultra"} {
		require.Error(t, ValidateGPT63ReasoningEffort("gpt-6.3-astra", effort))
	}
	for _, effort := range []string{"low", "medium", "high", "xhigh", "max", "disabled"} {
		require.NoError(t, ValidateGPT63ReasoningEffort("gpt-6.3-astra", effort))
	}
	require.Error(t, ValidateGPT63ModelRequest("gpt-6.3-astra-minimal", ""))
	require.Equal(t, "max", GPT63AliasEffort("gpt-6.3-astra-max"))
}

func TestGPT63InstructionsAreLoadedFromDescriptor(t *testing.T) {
	require.NotEmpty(t, instructionsGPT63)
	require.Contains(t, instructionsGPT63, "GPT-6")
}
