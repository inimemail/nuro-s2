package service

import (
	"encoding/json"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/tidwall/gjson"
)

type geminiGroundingSource struct {
	Type  string `json:"type"`
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
}

type geminiResponsesGrounding struct {
	query    string
	sources  []geminiGroundingSource
	metadata gjson.Result
}

func (g *geminiResponsesGrounding) observe(payload []byte) {
	metadata := geminiPrimaryCandidate(payload).Get("groundingMetadata")
	if len(metadata.Raw) == 0 || len(metadata.Raw) > 128<<10 {
		return
	}
	if query := metadata.Get("webSearchQueries.0"); query.Type == gjson.String && len(query.String()) <= 1024 {
		g.query = query.String()
	}
	if chunks := metadata.Get("groundingChunks"); chunks.IsArray() {
		g.metadata = gjson.Parse(strings.Clone(metadata.Raw))
		g.sources = g.sources[:0]
		seen := make(map[string]bool)
		chunks.ForEach(func(_, chunk gjson.Result) bool {
			source := readGeminiGroundingSource(chunk)
			if source.URL != "" && !seen[source.URL] {
				g.sources = append(g.sources, source)
				seen[source.URL] = true
			}
			return len(g.sources) < 32
		})
	}
}

func readGeminiGroundingSource(chunk gjson.Result) geminiGroundingSource {
	uri, title := chunk.Get("web.uri").String(), chunk.Get("web.title").String()
	if len(uri) > 2048 || len(title) > 1024 {
		return geminiGroundingSource{}
	}
	address, err := url.Parse(uri)
	if err != nil || (address.Scheme != "https" && address.Scheme != "http") || address.Hostname() == "" || address.User != nil {
		return geminiGroundingSource{}
	}
	return geminiGroundingSource{Type: "url", URL: uri, Title: title}
}

func (g *geminiResponsesGrounding) apply(response *apicompat.ResponsesResponse) *apicompat.ResponsesOutput {
	if g.query == "" && len(g.sources) == 0 {
		return nil
	}
	for i := range response.Output {
		item := &response.Output[i]
		if item.Type == "message" && len(item.Content) == 1 && item.Content[0].Type == "output_text" {
			item.Content[0].Annotations = g.annotations(item.Content[0].Text)
			break
		}
	}
	var sources json.RawMessage
	if len(g.sources) != 0 {
		sources, _ = json.Marshal(g.sources)
	}
	item := apicompat.ResponsesOutput{
		Type: "web_search_call", ID: "ws_" + randomHex(12), Status: "completed",
		Action: &apicompat.WebSearchAction{Type: "search", Query: g.query, Sources: sources},
	}
	response.Output = append(response.Output, item)
	return &item
}

func (g *geminiResponsesGrounding) annotations(text string) []apicompat.ResponsesAnnotation {
	chunks := g.metadata.Get("groundingChunks").Array()
	var annotations []apicompat.ResponsesAnnotation
	g.metadata.Get("groundingSupports").ForEach(func(_, support gjson.Result) bool {
		segment := support.Get("segment")
		start, end := segment.Get("startIndex").Int(), segment.Get("endIndex").Int()
		if start < 0 || start >= end || end > int64(len(text)) ||
			(segment.Get("text").Exists() && segment.Get("text").String() != text[start:end]) ||
			!utf8.RuneStart(text[start]) || (end < int64(len(text)) && !utf8.RuneStart(text[end])) {
			return true
		}
		startRune := utf8.RuneCountInString(text[:start])
		endRune := startRune + utf8.RuneCountInString(text[start:end])
		support.Get("groundingChunkIndices").ForEach(func(_, index gjson.Result) bool {
			idx := index.Int()
			if index.Type == gjson.Number && idx >= 0 && idx < int64(len(chunks)) {
				if source := readGeminiGroundingSource(chunks[idx]); source.URL != "" {
					annotations = append(annotations, apicompat.ResponsesAnnotation{Type: "url_citation", URL: source.URL, Title: source.Title, StartIndex: startRune, EndIndex: endRune})
				}
			}
			return len(annotations) < 64
		})
		return len(annotations) < 64
	})
	return annotations
}
