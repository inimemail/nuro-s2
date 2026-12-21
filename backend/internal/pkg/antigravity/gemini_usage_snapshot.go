package antigravity

import (
	"encoding/json"
	"strings"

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
	prompt, hasPrompt := geminiUsageCount(geminiUsageField(usage, "promptTokenCount", "prompt_token_count", "total_input_tokens", "totalInputTokens"))
	cand, hasCandidates := geminiUsageCount(geminiUsageField(usage, "candidatesTokenCount", "candidates_token_count", "total_output_tokens", "totalOutputTokens"))
	cached, hasCache := geminiUsageCount(geminiUsageField(usage, "cachedContentTokenCount", "cached_content_token_count", "total_cached_tokens", "totalCachedTokens"))
	thoughts, hasThoughts := geminiUsageCount(geminiUsageField(usage, "thoughtsTokenCount", "thoughts_token_count", "total_thought_tokens", "totalThoughtTokens"))

	// 从 candidatesTokensDetails 提取 IMAGE 模态 token 数
	imageTokens := 0
	hasImage := false
	candidateDetails := geminiUsageField(usage, "candidatesTokensDetails", "candidates_tokens_details", "output_tokens_by_modality", "outputTokensByModality")
	if candidateDetails.Exists() {
		candidateDetails.ForEach(func(_, detail gjson.Result) bool {
			if strings.EqualFold(strings.TrimSpace(detail.Get("modality").String()), "IMAGE") {
				imageTokens, hasImage = geminiUsageCount(geminiUsageField(detail, "tokenCount", "token_count", "tokens"))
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

func geminiUsageField(obj gjson.Result, keys ...string) gjson.Result {
	for _, key := range keys {
		if v := obj.Get(key); v.Exists() && v.Type != gjson.Null {
			return v
		}
	}
	return gjson.Result{}
}
