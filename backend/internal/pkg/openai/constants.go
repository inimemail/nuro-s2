// Package openai provides helpers and types for OpenAI API integration.
package openai

import (
	_ "embed"
	"fmt"
	"strings"
)

// Model represents an OpenAI model
type Model struct {
	ID          string `json:"id"`
	Object      string `json:"object"`
	Created     int64  `json:"created"`
	OwnedBy     string `json:"owned_by"`
	Type        string `json:"type"`
	DisplayName string `json:"display_name"`
}

// DefaultModels OpenAI models list
var DefaultModels = []Model{
	{ID: "gpt-5.6", Object: "model", Created: 1780876800, OwnedBy: "openai", Type: "model", DisplayName: "GPT-5.6 (Sol)"},
	{ID: "gpt-5.6-sol", Object: "model", Created: 1780876800, OwnedBy: "openai", Type: "model", DisplayName: "GPT-5.6 Sol"},
	{ID: "gpt-5.6-terra", Object: "model", Created: 1780876800, OwnedBy: "openai", Type: "model", DisplayName: "GPT-5.6 Terra"},
	{ID: "gpt-5.6-luna", Object: "model", Created: 1780876800, OwnedBy: "openai", Type: "model", DisplayName: "GPT-5.6 Luna"},
	{ID: "gpt-6-sol", Object: "model", Created: 1790035200, OwnedBy: "openai", Type: "model", DisplayName: "GPT-6 Sol"},
	{ID: "gpt-6-luna", Object: "model", Created: 1790035200, OwnedBy: "openai", Type: "model", DisplayName: "GPT-6 Luna"},
	{ID: "gpt-6.1-terra", Object: "model", Created: 1792972800, OwnedBy: "openai", Type: "model", DisplayName: "GPT-6.1 Terra"},
	{ID: "gpt-6.1-sol", Object: "model", Created: 1790640000, OwnedBy: "openai", Type: "model", DisplayName: "GPT-6.1 Sol"},
	{ID: "gpt-6.2-sol", Object: "model", Created: 1794873600, OwnedBy: "openai", Type: "model", DisplayName: "GPT-6.2 Sol"},
	{ID: "gpt-6.2-astra", Object: "model", Created: 1794873600, OwnedBy: "openai", Type: "model", DisplayName: "GPT-6.2 Astra"},
	{ID: "gpt-6.3-astra", Object: "model", Created: 1796947200, OwnedBy: "openai", Type: "model", DisplayName: "GPT-6.3 Astra"},
	{ID: "gpt-6-astra", Object: "model", Created: 1788480000, OwnedBy: "openai", Type: "model", DisplayName: "GPT-6 Astra"},
	{ID: "gpt-6", Object: "model", Created: 1788480000, OwnedBy: "openai", Type: "model", DisplayName: "GPT-6 (Astra)"},
	{ID: "gpt-5.5", Object: "model", Created: 1776873600, OwnedBy: "openai", Type: "model", DisplayName: "GPT-5.5"},
	{ID: "gpt-5.4", Object: "model", Created: 1738368000, OwnedBy: "openai", Type: "model", DisplayName: "GPT-5.4"},
	{ID: "gpt-5.4-mini", Object: "model", Created: 1738368000, OwnedBy: "openai", Type: "model", DisplayName: "GPT-5.4 Mini"},
	{ID: "gpt-5.3-codex-spark", Object: "model", Created: 1735689600, OwnedBy: "openai", Type: "model", DisplayName: "GPT-5.3 Codex Spark"},
	{ID: "codex-auto-review", Object: "model", Created: 1776902400, OwnedBy: "openai", Type: "model", DisplayName: "Codex Auto Review"},
	{ID: "gpt-5.2", Object: "model", Created: 1733875200, OwnedBy: "openai", Type: "model", DisplayName: "GPT-5.2"},
	{ID: "gpt-image-1", Object: "model", Created: 1733875200, OwnedBy: "openai", Type: "model", DisplayName: "GPT Image 1"},
	{ID: "gpt-image-1.5", Object: "model", Created: 1735689600, OwnedBy: "openai", Type: "model", DisplayName: "GPT Image 1.5"},
	{ID: "gpt-image-2", Object: "model", Created: 1738368000, OwnedBy: "openai", Type: "model", DisplayName: "GPT Image 2"},
	{ID: "gpt-image-2.6-flare", Object: "model", Created: 1793923200, OwnedBy: "openai", Type: "model", DisplayName: "GPT Image 2.6 Flare"},
	{ID: "gpt-image-2.6-sunburst", Object: "model", Created: 1793923200, OwnedBy: "openai", Type: "model", DisplayName: "GPT Image 2.6 Sunburst"},
}

// DefaultModelIDs returns the default model ID list
func DefaultModelIDs() []string {
	ids := make([]string, len(DefaultModels))
	for i, m := range DefaultModels {
		ids[i] = m.ID
	}
	return ids
}

// DefaultTestModel default model for testing OpenAI accounts
const DefaultTestModel = "gpt-5.4"

// DefaultInstructions default instructions for non-Codex CLI requests.
// 内容为真实 Codex CLI 的 GPT-5-Codex base prompt（codex 系模型默认）。
//
//go:embed instructions.txt
var DefaultInstructions string

// instructionsGPT51 / instructionsGPT52 / instructionsGPT55 为 gpt-5.1 / gpt-5.2 / gpt-5.5
// 非 codex 模型对应的真实 Codex 编码 agent base prompt，用于模型感知的 instructions 选择。
// GPT-5.5 同时作为最新版本的 fallback（覆盖 5.3 / 5.4 等未单独维护 prompt 的版本）。
//
//go:embed instructions_gpt5_1.txt
var instructionsGPT51 string

//go:embed instructions_gpt5_2.txt
var instructionsGPT52 string

//go:embed instructions_gpt5_5.txt
var instructionsGPT55 string

//go:embed codex_gpt63_astra.json
var CodexGPT63AstraMetadata []byte

// latestCodexInstructions 返回当前已知最新版本的 Codex base instructions，
// 当前为 GPT-5.5；若 5.5 prompt 意外为空则回退到 DefaultInstructions 保证非空。
func latestCodexInstructions() string {
	if v := strings.TrimSpace(instructionsGPT55); v != "" {
		return instructionsGPT55
	}
	return DefaultInstructions
}

// CodexBaseInstructionsForModel 按模型返回最匹配的真实 Codex base instructions：
//   - 含 "codex" 的模型（gpt-5-codex / gpt-5.x-codex / codex-max / spark 等）→ GPT-5-Codex prompt
//   - gpt-5.5 系非 codex 模型 → GPT-5.5 prompt
//   - gpt-5.2 系非 codex 模型 → GPT-5.2 prompt
//   - gpt-5.1 系非 codex 模型 → GPT-5.1 prompt
//   - 其它（含 gpt-5.3 / gpt-5.4 / 裸 gpt-5 / 未知模型）→ 回退到最新版本（当前 GPT-5.5）
//
// 任一专用 prompt 意外为空时回退链最终落到 DefaultInstructions，保证返回非空。
func CodexBaseInstructionsForModel(model string) string {
	if GPT63ModelID(model) == "gpt-6.3-astra" {
		return instructionsGPT63
	}
	switch GPT62ModelID(model) {
	case "gpt-6.2-sol":
		return instructionsGPT62Sol
	case "gpt-6.2-astra":
		return instructionsGPT62Astra
	}
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "codex"):
		return DefaultInstructions
	case strings.HasPrefix(m, "gpt-5.5"):
		return latestCodexInstructions()
	case strings.HasPrefix(m, "gpt-5.2"):
		if v := strings.TrimSpace(instructionsGPT52); v != "" {
			return instructionsGPT52
		}
	case strings.HasPrefix(m, "gpt-5.1"):
		if v := strings.TrimSpace(instructionsGPT51); v != "" {
			return instructionsGPT51
		}
	}
	return latestCodexInstructions()
}

// Terra supports disabled reasoning; Sol validation deliberately remains separate.
func IsGPT61TerraModelSpelling(model string) bool {
	id := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(model)), "_", "-")
	id = strings.TrimPrefix(strings.TrimPrefix(id, "openai/"), "models/")
	if id == "gpt-6.1-terra" {
		return true
	}
	suffix, ok := strings.CutPrefix(id, "gpt-6.1-terra-")
	if !ok {
		return false
	}
	switch suffix {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "openai-compact":
		return true
	}
	return false
}

func RequiresResponsesForToolCalls(model string) bool {
	return GPT63ModelID(model) != "" || GPT62ModelID(model) != "" || IsGPT61TerraModelSpelling(model) || IsGPT61SolModelSpelling(model)
}

func IsGPT61SolModelSpelling(model string) bool {
	id := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(model)), "_", "-")
	id = strings.TrimPrefix(id, "openai/")
	id = strings.TrimPrefix(id, "models/")
	if id == "gpt-6.1-sol" {
		return true
	}
	suffix, ok := strings.CutPrefix(id, "gpt-6.1-sol-")
	if !ok {
		return false
	}
	switch suffix {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "openai-compact":
		return true
	}
	return false
}

// GPT61SolModelAliasReasoningEffort returns the reasoning effort encoded by a
// GPT-6.1 Sol model alias. The canonical model (without a suffix) returns an
// empty string. Unknown suffixes are deliberately ignored so callers can keep
// treating those model IDs as ordinary upstream names.
func GPT61SolModelAliasReasoningEffort(model string) string {
	id := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(model)), "_", "-")
	id = strings.TrimPrefix(id, "openai/")
	id = strings.TrimPrefix(id, "models/")
	suffix, ok := strings.CutPrefix(id, "gpt-6.1-sol-")
	if !ok {
		return ""
	}
	switch suffix {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		return suffix
	default:
		return ""
	}
}

// ValidateGPT61SolModelRequest validates both an explicit reasoning effort and
// the effort encoded in a GPT-6.1 Sol model alias. Alias validation is kept
// separate from ValidateGPT61SolReasoningEffort because an omitted explicit
// effort is valid for the canonical model but must still reject aliases that
// request unsupported `none` or `minimal` modes.
func ValidateGPT61SolModelRequest(model, effort string) error {
	switch aliasEffort := GPT61SolModelAliasReasoningEffort(model); aliasEffort {
	case "none", "minimal":
		return fmt.Errorf("gpt-6.1-sol does not support reasoning effort %q", aliasEffort)
	}
	return ValidateGPT61SolReasoningEffort(model, effort)
}

func ValidateGPT61SolReasoningEffort(model, effort string) error {
	if IsGPT61SolModelSpelling(model) {
		switch strings.ToLower(strings.TrimSpace(effort)) {
		case "none", "minimal":
			return fmt.Errorf("gpt-6.1-sol does not support reasoning effort %q", effort)
		}
	}
	return nil
}

// ValidateGPT61TerraModelRequest also validates effort suffixes before alias normalization.
func ValidateGPT61TerraModelRequest(model, effort string) error {
	if !IsGPT61TerraModelSpelling(model) {
		return nil
	}
	id := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(model)), "_", "-")
	id = strings.TrimPrefix(strings.TrimPrefix(id, "openai/"), "models/")
	if id == "gpt-6.1-terra-minimal" || strings.EqualFold(strings.TrimSpace(effort), "minimal") {
		return fmt.Errorf("gpt-6.1-terra does not support reasoning effort minimal; use none, low, medium, high, xhigh or max")
	}
	if strings.EqualFold(strings.TrimSpace(effort), "ultra") {
		return fmt.Errorf("gpt-6.1-terra API reasoning effort ultra is a Codex client level; use none, low, medium, high, xhigh or max")
	}
	return nil
}
