package service

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

func isMiniMaxImageModel(model string) bool {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "minimax-m3", "minimax-m3.1-flash", "minimax-m4", "minimax-m4-highspeed":
		return true
	}
	return false
}

// Only infer image input for a model on the endpoint used by Responses.
// An adaptive account may have an unrelated Chat endpoint.
func miniMaxImageRoute(a *Account, slug string) (target, supported bool) {
	if a == nil || a.Type != AccountTypeAPIKey || (a.Platform != PlatformMiniMax && a.Platform != PlatformOpenAI) {
		return false, false
	}
	model := slug
	if !a.IsOpenAIPassthroughEnabled() {
		model = a.GetMappedModel(slug)
	}
	model = strings.TrimSpace(model)
	if !isMiniMaxImageModel(model) {
		return false, false
	}
	if values, ok := a.Extra["image_input_models"]; ok && values != nil {
		var ids []string
		raw, _ := json.Marshal(values)
		if json.Unmarshal(raw, &ids) != nil || len(ids) > 64 {
			return true, false
		}
		for _, id := range ids {
			if strings.EqualFold(strings.TrimSpace(id), slug) || strings.EqualFold(strings.TrimSpace(id), model) {
				return true, true
			}
		}
		return true, false
	}
	endpoint := a.GetOpenAIBaseURL()
	if a.Platform == PlatformMiniMax {
		protocol := a.GetAPIProtocol()
		if protocol == APIProtocolAdaptive {
			protocol = APIProtocolResponses
		}
		endpoint = a.GetCNProtocolBaseURL(protocol)
	}
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return true, false
	}
	switch strings.ToLower(u.Hostname()) {
	case "api.minimaxi.com", "api.minimax.cn", "api.minimax.io", "api-us.minimax.io":
		return true, true
	}
	return true, false
}

// Local manifests synthesize text-only metadata. Upstream manifests can
// explicitly restrict modalities, which takes precedence over inference.
func projectMiniMaxImages(body []byte, accounts []Account, local bool) []byte {
	var env map[string]json.RawMessage
	var models []map[string]json.RawMessage
	if json.Unmarshal(body, &env) != nil || json.Unmarshal(env["models"], &models) != nil {
		return body
	}
	changed := false
	for _, m := range models {
		var slug string
		if json.Unmarshal(m["slug"], &slug) != nil || slug == "" {
			continue
		}
		if _, declared := m["input_modalities"]; declared && !local {
			continue
		}
		matched, all := false, true
		for i := range accounts {
			a := &accounts[i]
			if !a.IsModelSupported(slug) {
				continue
			}
			target, ok := miniMaxImageRoute(a, slug)
			matched = matched || target
			all = all && ok
		}
		if matched && all {
			m["input_modalities"] = json.RawMessage(`["text","image"]`)
			changed = true
		}
	}
	if !changed {
		return body
	}
	env["models"], _ = json.Marshal(models)
	out, _ := json.Marshal(env)
	return out
}

// Restrict the pinned intersection to slugs whose routes include MiniMax.
// Other model metadata keeps its existing merge semantics.
func intersectMiniMaxImages(first, next json.RawMessage) json.RawMessage {
	var a, b map[string]json.RawMessage
	var x, y []string
	if json.Unmarshal(first, &a) != nil || json.Unmarshal(next, &b) != nil {
		return first
	}
	_ = json.Unmarshal(a["input_modalities"], &x)
	_ = json.Unmarshal(b["input_modalities"], &y)
	if !slices.Contains(x, "image") || slices.Contains(y, "image") {
		return first
	}
	x = slices.DeleteFunc(x, func(s string) bool { return s == "image" })
	if len(x) == 0 {
		x = []string{"text"}
	}
	a["input_modalities"], _ = json.Marshal(x)
	out, _ := json.Marshal(a)
	return out
}
