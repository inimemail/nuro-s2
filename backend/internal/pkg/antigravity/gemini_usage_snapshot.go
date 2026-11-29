package antigravity

import (
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagetokens"
	"github.com/tidwall/gjson"
)

// Gemini sends cumulative counters. Later frames can omit individual counters,
// so retain their last reported values while allowing an explicit zero.
type GeminiUsageSnapshot struct {
	prompt, candidates, cached, thoughts, image int
}

func (previous *GeminiUsageSnapshot) Observe(usage gjson.Result) (ClaudeUsage, bool) {
	if !usage.IsObject() {
		return ClaudeUsage{}, false
	}
	prompt, hasPrompt := geminiUsageCount(usage.Get("promptTokenCount"))
	cand, hasCandidates := geminiUsageCount(usage.Get("candidatesTokenCount"))
	cached, hasCache := geminiUsageCount(usage.Get("cachedContentTokenCount"))
	thoughts, hasThoughts := geminiUsageCount(usage.Get("thoughtsTokenCount"))

	// 从 candidatesTokensDetails 提取 IMAGE 模态 token 数
	imageTokens := 0
	hasImage := false
	candidateDetails := usage.Get("candidatesTokensDetails")
	if candidateDetails.Exists() {
		candidateDetails.ForEach(func(_, detail gjson.Result) bool {
			if detail.Get("modality").String() == "IMAGE" {
				imageTokens, hasImage = geminiUsageCount(detail.Get("tokenCount"))
				return !hasImage
			}
			return true
		})
	}
	if !hasPrompt && !hasCandidates && !hasCache && !hasThoughts && !hasImage {
		return ClaudeUsage{}, false
	}
	next := *previous
	if hasPrompt {
		next.prompt = prompt
	}
	if hasCache {
		next.cached = cached
	}
	if hasCandidates {
		next.candidates = cand
	}
	if hasThoughts {
		next.thoughts = thoughts
	}
	if hasImage {
		next.image = imageTokens
	}
	output, valid := usagetokens.Add(next.candidates, next.thoughts)
	if !valid {
		return ClaudeUsage{}, false
	}

	*previous = next

	// 注意：Gemini 的 promptTokenCount 包含 cachedContentTokenCount，
	// 但 Claude 的 input_tokens 不包含 cache_read_input_tokens，需要减去
	return ClaudeUsage{
		InputTokens:          max(next.prompt-next.cached, 0),
		OutputTokens:         output,
		CacheReadInputTokens: next.cached,
		ImageOutputTokens:    next.image,
	}, true
}

// Metadata returns the last valid billing counters for the buffered Claude conversion.
func (snapshot *GeminiUsageSnapshot) Metadata() GeminiUsageMetadata {
	metadata := GeminiUsageMetadata{
		PromptTokenCount:        snapshot.prompt,
		CandidatesTokenCount:    snapshot.candidates,
		CachedContentTokenCount: snapshot.cached,
		ThoughtsTokenCount:      snapshot.thoughts,
	}
	if snapshot.image > 0 {
		metadata.CandidatesTokensDetails = []GeminiTokenDetail{{Modality: "IMAGE", TokenCount: snapshot.image}}
	}
	return metadata
}

func geminiUsageCount(value gjson.Result) (int, bool) {
	switch value.Type {
	case gjson.Number:
		return usagetokens.Parse(json.Number(value.Raw))
	case gjson.String:
		return usagetokens.Parse(value.Str)
	default:
		return 0, false
	}
}
