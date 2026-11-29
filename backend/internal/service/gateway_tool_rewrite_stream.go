package service

import (
	"maps"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
)

// Keep at most a short possible alias prefix per open content block.
const maxToolNameStreamBlocks = 64

type toolNameStreamRestorer struct {
	aliases []string
	pending map[int]apicompat.AnthropicDelta
}

func newToolNameStreamRestorer(rewrite *ToolNameRewrite) *toolNameStreamRestorer {
	if rewrite == nil || len(rewrite.ReverseOrdered) == 0 {
		return nil
	}
	restorer := &toolNameStreamRestorer{pending: make(map[int]apicompat.AnthropicDelta)}
	for _, pair := range rewrite.ReverseOrdered {
		if pair[0] != "" && pair[0] != pair[1] && len(pair[0]) <= 128 {
			restorer.aliases = append(restorer.aliases, pair[0])
		}
	}
	for _, alias := range staticToolNameRewrites {
		restorer.aliases = append(restorer.aliases, alias)
	}
	return restorer
}

func toolRewriteDeltaText(delta *apicompat.AnthropicDelta) *string {
	switch delta.Type {
	case "text_delta":
		return &delta.Text
	case "input_json_delta":
		return &delta.PartialJSON
	default:
		return nil
	}
}

func (r *toolNameStreamRestorer) forward(event *apicompat.AnthropicStreamEvent, emit func(*apicompat.AnthropicStreamEvent) bool) {
	if r == nil {
		emit(event)
		return
	}
	if event.Type == "message_stop" && len(r.pending) > 0 {
		for _, index := range slices.Sorted(maps.Keys(r.pending)) {
			pending := r.pending[index]
			emit(&apicompat.AnthropicStreamEvent{Type: "content_block_delta", Index: &index, Delta: &pending})
		}
		clear(r.pending)
	}
	if event.Index == nil {
		emit(event)
		return
	}
	index := *event.Index
	pending, hasPending := r.pending[index]
	if event.Type == "content_block_stop" {
		if hasPending {
			delete(r.pending, index)
			emit(&apicompat.AnthropicStreamEvent{Type: "content_block_delta", Index: event.Index, Delta: &pending})
		}
		emit(event)
		return
	}
	if event.Type != "content_block_delta" || event.Delta == nil || toolRewriteDeltaText(event.Delta) == nil {
		emit(event)
		return
	}
	text := toolRewriteDeltaText(event.Delta)
	if hasPending {
		delete(r.pending, index)
		if pending.Type == event.Delta.Type {
			*text = *toolRewriteDeltaText(&pending) + *text
		} else {
			emit(&apicompat.AnthropicStreamEvent{Type: "content_block_delta", Index: event.Index, Delta: &pending})
		}
	}
	if len(r.pending) < maxToolNameStreamBlocks {
		if split := r.aliasPrefixStart(*text); split < len(*text) {
			held := apicompat.AnthropicDelta{Type: event.Delta.Type}
			*toolRewriteDeltaText(&held) = strings.Clone((*text)[split:])
			r.pending[index] = held
			*text = (*text)[:split]
			if *text == "" {
				return
			}
		}
	}
	emit(event)
}

// Existing downstream rewriting handles complete aliases. Never split one
// across two events while retaining a possible prefix of another alias.
func (r *toolNameStreamRestorer) aliasPrefixStart(text string) int {
	end := len(text)
	afterLastComplete := 0
	for _, alias := range r.aliases {
		if at := strings.LastIndex(text, alias); at >= 0 {
			afterLastComplete = max(afterLastComplete, at+len(alias))
		}
	}
	start := end
	for _, alias := range r.aliases {
		for n := min(len(alias)-1, end-afterLastComplete); n > end-start; n-- {
			if strings.HasSuffix(text, alias[:n]) {
				start = end - n
				break
			}
		}
	}
	return start
}
