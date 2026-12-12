package openai

import (
	"encoding/json"
	"fmt"
	"strings"
)

// GPT63ModelID recognizes the published GPT-6.3 Astra model and supported
// effort, compact, and dated spellings. Unknown suffixes remain untouched.
func GPT63ModelID(model string) string {
	id := canonicalGPT63ModelSpelling(model)
	if id == "gpt-6.3-astra" {
		return id
	}
	suffix, ok := strings.CutPrefix(id, "gpt-6.3-astra-")
	if !ok {
		return ""
	}
	switch suffix {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "openai-compact":
		return "gpt-6.3-astra"
	}
	if isGPT63DateSuffix(suffix) {
		return "gpt-6.3-astra"
	}
	return ""
}

func canonicalGPT63ModelSpelling(model string) string {
	id := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(model)), "_", "-")
	if index := strings.LastIndexByte(id, '/'); index >= 0 {
		id = id[index+1:]
	}
	return id
}

func isGPT63DateSuffix(suffix string) bool {
	if len(suffix) != 10 || suffix[4] != '-' || suffix[7] != '-' {
		return false
	}
	for index, value := range suffix {
		if index == 4 || index == 7 {
			continue
		}
		if value < '0' || value > '9' {
			return false
		}
	}
	return true
}

// GPT63AliasEffort returns the effort encoded in a model spelling.
func GPT63AliasEffort(model string) string {
	if GPT63ModelID(model) == "" {
		return ""
	}
	id := canonicalGPT63ModelSpelling(model)
	suffix, _ := strings.CutPrefix(id, "gpt-6.3-astra-")
	switch suffix {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		return suffix
	default:
		return ""
	}
}

// ValidateGPT63ReasoningEffort enforces the public API effort scale.
func ValidateGPT63ReasoningEffort(model, effort string) error {
	if GPT63ModelID(model) == "" {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "none", "minimal", "ultra":
		return fmt.Errorf("gpt-6.3-astra does not support API reasoning effort %q; use low, medium, high, xhigh or max", effort)
	}
	return nil
}

func ValidateGPT63ModelRequest(model, effort string) error {
	if aliasEffort := GPT63AliasEffort(model); aliasEffort == "none" || aliasEffort == "minimal" {
		return fmt.Errorf("gpt-6.3-astra does not support reasoning effort %q", aliasEffort)
	}
	return ValidateGPT63ReasoningEffort(model, effort)
}

func gpt63Instructions(raw []byte) string {
	var descriptor struct {
		BaseInstructions string `json:"base_instructions"`
		ModelMessages    struct {
			InstructionsTemplate string `json:"instructions_template"`
		} `json:"model_messages"`
	}
	if err := json.Unmarshal(raw, &descriptor); err != nil {
		panic("invalid embedded GPT-6.3 descriptor: " + err.Error())
	}
	if value := strings.TrimSpace(descriptor.ModelMessages.InstructionsTemplate); value != "" {
		return value
	}
	if value := strings.TrimSpace(descriptor.BaseInstructions); value != "" {
		return value
	}
	panic("missing embedded GPT-6.3 instructions")
}

var instructionsGPT63 = gpt63Instructions(CodexGPT63AstraMetadata)
