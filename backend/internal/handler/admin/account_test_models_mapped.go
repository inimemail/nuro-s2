package admin

import (
	"sort"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Resolved names are admin-only picker metadata; requests retain the public ID.
type openAIAccountTestModel struct {
	openai.Model
	UpstreamModel string `json:"upstream_model,omitempty"`
}
type claudeAccountTestModel struct {
	claude.Model
	UpstreamModel string `json:"upstream_model,omitempty"`
}
type geminiAccountTestModel struct {
	geminicli.Model
	UpstreamModel string `json:"upstream_model,omitempty"`
}

func manualOpenAITestModels(account *service.Account) []openAIAccountTestModel {
	resolve := service.NewOpenAIManualTestResolver(account)
	defaults := make(map[string]openai.Model, len(openai.DefaultModels))
	mapping := account.GetModelMapping()
	pass := account.IsOpenAIPassthroughEnabled() && !account.IsShadow() && !account.IsImagePoolMode()
	filtered := len(mapping) > 0 && (!pass || account.IsOpenAIPassthroughModelFilterEnabled())
	ids := make([]string, 0, len(mapping)+len(openai.DefaultModels))
	hasPattern := false
	if filtered {
		for id := range mapping {
			if strings.ContainsAny(id, "*?") {
				hasPattern = true
				continue
			}
			ids = append(ids, strings.TrimSpace(id))
		}
	}
	for _, m := range openai.DefaultModels {
		defaults[m.ID] = m
		if !filtered || hasPattern {
			ids = append(ids, m.ID)
		}
	}
	if filtered {
		sort.Strings(ids)
	}
	seen := make(map[string]bool, len(ids))
	out := make([]openAIAccountTestModel, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		target, ok := resolve(id)
		if !ok {
			continue
		}
		model, ok := defaults[id]
		if !ok {
			model = openai.Model{ID: id, Object: "model", Type: "model", DisplayName: id}
		}
		if target == id {
			target = ""
		}
		out = append(out, openAIAccountTestModel{model, target})
	}
	return out
}

func mappedOpenAITestModels(models []openai.Model, mapping map[string]string) []openAIAccountTestModel {
	out := make([]openAIAccountTestModel, 0, len(models))
	for _, model := range models {
		out = append(out, openAIAccountTestModel{model, mapping[model.ID]})
	}
	if len(mapping) > 0 {
		sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	}
	return out
}
func mappedClaudeTestModels(models []claude.Model, mapping map[string]string) []claudeAccountTestModel {
	out := make([]claudeAccountTestModel, 0, len(models))
	for _, model := range models {
		out = append(out, claudeAccountTestModel{model, mapping[model.ID]})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func mappedGeminiTestModels(models []geminicli.Model, mapping map[string]string) []geminiAccountTestModel {
	out := make([]geminiAccountTestModel, 0, len(models))
	for _, model := range models {
		out = append(out, geminiAccountTestModel{model, mapping[model.ID]})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
