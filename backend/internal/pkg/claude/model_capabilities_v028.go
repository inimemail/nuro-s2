package claude

import "strings"

// normalize55Model accepts provider prefixes and the documented date/thinking
// spellings while keeping model matching exact after normalization.
func normalize55Model(model string) string {
	id := strings.ToLower(strings.TrimSpace(model))
	id = strings.TrimPrefix(id, "models/")
	id = strings.TrimPrefix(id, "anthropic/")
	for _, prefix := range []string{"us.", "eu.", "apac.", "global."} {
		id = strings.TrimPrefix(id, prefix)
	}
	id = strings.TrimPrefix(id, "anthropic.")
	id = strings.TrimSuffix(id, "-v1:0")
	id = strings.ReplaceAll(id, "@", "-")
	id = strings.TrimSuffix(id, "-thinking")
	if len(id) >= 9 {
		suffix := id[len(id)-9:]
		digits := suffix[0] == '-'
		for _, r := range suffix[1:] {
			if r < '0' || r > '9' {
				digits = false
			}
		}
		if digits {
			id = id[:len(id)-9]
		}
	}
	return id
}

// IsOpus55 accepts only the fixed model and documented provider/date/thinking
// spellings, never another model whose name happens to share a prefix.
func IsOpus55(model string) bool {
	return normalize55Model(model) == "claude-opus-5-5"
}

func IsSonnet55(model string) bool {
	return normalize55Model(model) == "claude-sonnet-5-5"
}

func IsHaiku55(model string) bool {
	return normalize55Model(model) == "claude-haiku-5-5"
}

// Claude56ModelID canonicalizes only the published Opus/Sonnet IDs.
func Claude56ModelID(model string) string {
	if !strings.Contains(model, "5-6") && !strings.Contains(model, "5.6") {
		return ""
	}
	id := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	for _, p := range []string{"jp.", "au.", "us-gov."} {
		id = strings.TrimPrefix(id, p)
	}
	switch normalize55Model(id) {
	case "claude-opus-5-6", "claude-opus-5.6":
		return "claude-opus-5-6"
	case "claude-sonnet-5-6", "claude-sonnet-5.6":
		return "claude-sonnet-5-6"
	}
	return ""
}

// IsAdaptiveThinkingModel identifies Claude models that require the
// adaptive-thinking request and Responses conversion rules.
func IsAdaptiveThinkingModel(model string) bool {
	return Claude56ModelID(model) != "" || IsOpus55(model) || IsSonnet55(model) || IsHaiku55(model) || IsClaude52(model)
}

func IsFable52(model string) bool  { return normalize52Model(model) == "claude-fable-5-2" }
func IsMythos52(model string) bool { return normalize52Model(model) == "claude-mythos-5-2" }
func IsClaude52(model string) bool { return IsFable52(model) || IsMythos52(model) }

func normalize52Model(model string) string {
	id := strings.ToLower(strings.TrimSpace(model))
	// Restrict provider spellings to known Claude providers; never substring-match arbitrary aliases.
	for _, p := range []string{"anthropic/", "bedrock/", "vertex_ai/"} {
		id = strings.TrimPrefix(id, p)
	}
	for _, p := range []string{"jp.", "au.", "us-gov."} {
		id = strings.TrimPrefix(id, p)
	}
	return normalize55Model(id)
}
