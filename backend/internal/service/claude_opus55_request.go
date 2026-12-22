package service

import (
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func validateClaude56Fields(body []byte, model string) error {
	if claude.Claude56ModelID(model) == "" {
		return nil
	}
	for _, key := range []string{"temperature", "top_p", "top_k", "thinking.budget_tokens"} {
		if v := gjson.GetBytes(body, key); v.Exists() && v.Type != gjson.Null {
			return fmt.Errorf("Claude 5.6 does not support %s", key)
		}
	}
	if thinking := gjson.GetBytes(body, "thinking.type"); thinking.Exists() && thinking.Type != gjson.Null && thinking.String() != "adaptive" {
		return fmt.Errorf("Claude 5.6 requires adaptive thinking")
	}
	choice := gjson.GetBytes(body, "tool_choice")
	if choice.IsObject() {
		choice = choice.Get("type")
	}
	switch choice.String() {
	case "required", "any", "tool", "function":
		return fmt.Errorf("Claude 5.6 requires tool_choice auto or none")
	}
	return nil
}

func normalizeOpus55Request(body []byte, model string) ([]byte, error) {
	return normalizeClaudeAdaptiveRequest(body, model, false)
}

func normalizeClaudeAdaptiveRequest(body []byte, model string, allowSonnetBetweenTools bool) ([]byte, error) {
	if claude.IsClaude52(model) {
		return normalizeClaude52Request(body, model)
	}
	if claude.IsHaiku55(model) {
		return normalizeHaiku55Request(body, model)
	}
	if !claude.IsAdaptiveThinkingModel(model) {
		return body, nil
	}
	if err := validateClaude56Fields(body, model); err != nil {
		return nil, err
	}
	if claude.Claude56ModelID(model) != "" && gjson.GetBytes(body, "thinking.budget_tokens").Exists() {
		var err error
		body, err = sjson.DeleteBytes(body, "thinking.budget_tokens")
		if err != nil {
			return nil, err
		}
	}
	thinking := gjson.GetBytes(body, "thinking.type").String()
	if thinking != "" && thinking != "adaptive" && !(thinking == "between_tools" && allowSonnetBetweenTools && claude.IsSonnet55(model)) {
		return nil, fmt.Errorf("%s requires adaptive thinking", model)
	}
	if gjson.GetBytes(body, "thinking.budget_tokens").Exists() {
		return nil, fmt.Errorf("%s does not support thinking.budget_tokens", model)
	}
	if choice := gjson.GetBytes(body, "tool_choice.type").String(); choice == "any" || choice == "tool" {
		return nil, fmt.Errorf("%s requires tool_choice auto or none", model)
	}
	switch effort := gjson.GetBytes(body, "output_config.effort").String(); effort {
	case "", "low", "medium", "high", "xhigh", "max":
	default:
		return nil, fmt.Errorf("unsupported %s effort %q", model, effort)
	}
	out := body
	var err error
	if typ := gjson.GetBytes(out, "thinking.type"); !typ.Exists() || (typ.Type == gjson.Null && claude.Claude56ModelID(model) != "") {
		out, err = sjson.SetBytes(out, "thinking.type", "adaptive")
		if err != nil {
			return nil, err
		}
	}
	for _, key := range []string{"temperature", "top_p", "top_k"} {
		if gjson.GetBytes(out, key).Exists() {
			out, err = sjson.DeleteBytes(out, key)
			if err != nil {
				return nil, err
			}
		}
	}
	if claude.Claude56ModelID(model) != "" {
		out = FilterThinkingBlocks(out, model)
	}
	return out, nil
}

func normalizeHaiku55Request(body []byte, model string) ([]byte, error) {
	thinking := gjson.GetBytes(body, "thinking.type").String()
	if thinking != "" && thinking != "adaptive" && thinking != "disabled" {
		return nil, fmt.Errorf("%s supports adaptive or disabled thinking", model)
	}
	effort := gjson.GetBytes(body, "output_config.effort").String()
	switch effort {
	case "", "low", "medium", "high", "xhigh", "max":
	default:
		return nil, fmt.Errorf("unsupported %s effort %q", model, effort)
	}
	if thinking == "disabled" && (effort == "xhigh" || effort == "max") {
		return nil, fmt.Errorf("%s disabled thinking supports low, medium or high effort", model)
	}
	if gjson.GetBytes(body, "thinking.budget_tokens").Exists() || gjson.GetBytes(body, "top_k").Exists() {
		return nil, fmt.Errorf("%s does not support thinking.budget_tokens or top_k", model)
	}
	temperature, topP := gjson.GetBytes(body, "temperature"), gjson.GetBytes(body, "top_p")
	if temperature.Exists() && (temperature.Type != gjson.Number || temperature.Float() != 1) {
		return nil, fmt.Errorf("%s supports only temperature=1", model)
	}
	if topP.Exists() && (topP.Type != gjson.Number || topP.Float() != 0.99) {
		return nil, fmt.Errorf("%s supports only top_p=0.99", model)
	}
	if temperature.Exists() && topP.Exists() {
		return nil, fmt.Errorf("%s does not allow temperature and top_p together", model)
	}
	if thinking == "" {
		return sjson.SetBytes(body, "thinking.type", "adaptive")
	}
	return body, nil
}

// Apply the new model policy without changing any existing 5.5 parameter policy.
func normalizeClaude52Request(body []byte, model string) ([]byte, error) {
	if thinking := gjson.GetBytes(body, "thinking.type").String(); thinking != "" && thinking != "adaptive" {
		return nil, fmt.Errorf("%s requires adaptive thinking", model)
	}
	if gjson.GetBytes(body, "thinking.budget_tokens").Exists() {
		return nil, fmt.Errorf("%s does not support thinking.budget_tokens", model)
	}
	if choice := gjson.GetBytes(body, "tool_choice.type").String(); choice == "any" || choice == "tool" {
		return nil, fmt.Errorf("%s requires tool_choice auto or none", model)
	}
	// Sampling validation and adaptive insertion are shared with Haiku, but disabled is rejected above.
	out, err := normalizeHaiku55Request(body, model)
	if err != nil {
		return nil, err
	}
	if !gjson.GetBytes(out, "output_config.effort").Exists() {
		return sjson.SetBytes(out, "output_config.effort", "high")
	}
	return out, nil
}
