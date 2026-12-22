package service

import (
	"bytes"
	"maps"
	"net/http"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func placeholderToolType(t any) bool {
	if t == nil {
		return true
	}
	s, ok := t.(string)
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "none", "null":
		return true
	}
	return false
}

func placeholderTool(tool any) bool {
	if tool == nil {
		return true
	}
	obj, _ := tool.(map[string]any)
	typ, present := obj["type"]
	return present && placeholderToolType(typ)
}

// Only splice the top-level array. Keep all other raw fields, including
// escaped property names and large numbers, byte-for-byte intact.
func filterResponsesTools(body []byte) []byte {
	if !bytes.Contains(body, []byte("tools")) && !bytes.Contains(body, []byte(`\u`)) {
		return body
	}
	arr := gjson.GetBytes(body, "tools")
	if !arr.IsArray() || arr.Index <= 0 {
		return body
	}
	drop := func(v gjson.Result) bool {
		if v.Type == gjson.Null {
			return true
		}
		if !v.IsObject() {
			return false
		}
		t := v.Get("type")
		return t.Exists() && (t.Type == gjson.Null || t.Type == gjson.String && placeholderToolType(t.Str))
	}
	found := false
	arr.ForEach(func(_, v gjson.Result) bool { found = drop(v); return !found })
	if !found {
		return body
	}
	out := make([]byte, 0, len(body))
	out = append(out, body[:arr.Index+1]...)
	kept := false
	arr.ForEach(func(_, v gjson.Result) bool {
		if drop(v) {
			return true
		}
		if kept {
			out = append(out, ',')
		}
		out = append(out, v.Raw...)
		kept = true
		return true
	})
	return append(out, body[arr.Index+len(arr.Raw)-1:]...)
}

// A cached parse may be reused by another account after failover.
func accountResponsesMap(req map[string]any) map[string]any {
	if _, hasLimit := req["max_tool_calls"]; hasLimit {
		req = maps.Clone(req)
	}
	tools, _ := req["tools"].([]any)
	for i, t := range tools {
		if !placeholderTool(t) {
			continue
		}
		out := make([]any, i, len(tools))
		copy(out, tools[:i])
		for _, v := range tools[i+1:] {
			if !placeholderTool(v) {
				out = append(out, v)
			}
		}
		req = maps.Clone(req)
		req["tools"] = out
		break
	}
	return req
}

var httpRejectedParameter = regexp.MustCompile(`(?i)(?:unknown|unsupported)[ _-]+parameter\s*(?::|=|is)?\s*["'` + "`" + `]?([a-zA-Z0-9_.\[\]-]+)`)

// This exception must stay local to HTTP. WS and Edge use the shared
// rejection classifier, and no capability is learned for future requests.
func normalizeHTTPRejectedField(account *Account, responses bool, status int, body, rejection []byte) ([]byte, string, bool, error) {
	const field = "max_tool_calls"
	if status == http.StatusBadRequest && responses && account != nil && account.Platform == PlatformOpenAI && account.IsOpenAIApiKey() && gjson.GetBytes(body, field).Exists() {
		code := strings.ToLower(openAIResponsesRejectedErrorField(rejection, "code"))
		msg := strings.ToLower(openAIResponsesRejectedErrorField(rejection, "message"))
		param := strings.ToLower(openAIResponsesRejectedErrorField(rejection, "param"))
		if match := httpRejectedParameter.FindStringSubmatchIndex(msg); len(match) == 4 {
			name := msg[match[2]:match[3]]
			// A sentence-ending period is punctuation. Dotted names, array
			// indices and path suffixes must not trigger a top-level retry.
			if match[3] == len(msg) || strings.ContainsAny(msg[match[3]:match[3]+1], " \t\r\n") {
				name = strings.TrimSuffix(name, ".")
			}
			if name == field && match[3] < len(msg) && !strings.ContainsAny(msg[match[3]:match[3]+1], " \t\r\n\"'`:,;)") {
				return nil, "", false, nil
			}
			if param != "" && param != name && (param == field || name == field) {
				return nil, "", false, nil
			}
			param = name
		}
		if param == field && isExplicitOpenAIResponsesFieldRejection(code, msg) {
			next, err := sjson.DeleteBytes(body, field)
			return next, field, err == nil && !bytes.Equal(body, next), err
		}
	}
	return normalizeOpenAIResponsesRejectedFieldRetryBody(status, body, rejection)
}
