package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Every whole-body transform on the Lite bridge, including cache field
// injection, must preserve integer IDs and schema constants beyond 2^53.
func decodeChatBridgeBody(body []byte, dst *map[string]any, lite bool) error {
	if !lite {
		return json.Unmarshal(body, dst)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	return decoder.Decode(dst)
}

func chatBridgeSupportsLite(a *Account, original, target string) bool {
	if a.IsOpenAIPassthroughEnabled() {
		return false
	}
	if a.IsOpenAIOAuthLike() {
		return target != "gpt-5.5"
	}
	if !a.IsOpenAIApiKey() || !shouldForwardAPIKeyChatViaResponses(a) {
		return false
	}
	_, aliasDenied := apiKeyCodexModelsWithoutResponsesLite[original]
	_, targetDenied := apiKeyCodexModelsWithoutResponsesLite[target]
	return !aliasDenied && !targetDenied && openai.GPT63ModelID(target) == ""
}

func writeLiteChatValidationError(c *gin.Context) error {
	const msg = "Invalid Responses Lite tools or reasoning"
	if !WriteGatewayCommittedError(c, "chat", "invalid_request_error", msg) && !c.Writer.Written() {
		writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", msg)
	}
	return errors.New(msg)
}

func restoreLiteChatFields(original, converted []byte) ([]byte, error) {
	if nested := gjson.GetBytes(original, "reasoning"); nested.IsObject() {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(nested.Raw), &fields); err != nil {
			return nil, err
		}
		for _, key := range []string{"effort", "summary"} {
			if _, exists := fields[key]; !exists {
				if defaultValue := gjson.GetBytes(converted, "reasoning."+key); defaultValue.Exists() {
					fields[key] = json.RawMessage(defaultValue.Raw)
				}
			}
		}
		var err error
		converted, err = sjson.SetBytes(converted, "reasoning", fields)
		if err != nil {
			return nil, err
		}
	}
	raw := gjson.GetBytes(original, "tools")
	if raw.Type == gjson.Null {
		return converted, nil
	}
	if !raw.IsArray() {
		return nil, errors.New("invalid tools")
	}
	mapped := gjson.GetBytes(converted, "tools").Array()
	next := 0
	var tools []json.RawMessage
	for _, tool := range raw.Array() {
		switch tool.Get("type").String() {
		case "function":
			if !tool.Get("function").Exists() && strings.TrimSpace(tool.Get("name").String()) != "" {
				tools = append(tools, json.RawMessage(tool.Raw))
				continue
			}
			if next >= len(mapped) || !tool.Get("function").IsObject() || strings.TrimSpace(tool.Get("function.name").String()) == "" {
				return nil, errors.New("invalid function")
			}
			tools = append(tools, json.RawMessage(mapped[next].Raw))
			next++
		case "namespace", "custom", "tool_search":
			tools = append(tools, json.RawMessage(tool.Raw))
		default:
			return nil, errors.New("invalid Lite tool type")
		}
	}
	for _, legacy := range mapped[next:] {
		tools = append(tools, json.RawMessage(legacy.Raw))
	}
	if len(tools) == 0 {
		return converted, nil
	}
	return sjson.SetBytes(converted, "tools", tools)
}

// Validate the final Responses shape for both Chat conversions and raw
// input envelopes. Use the decoded fields so tool arguments stay untouched.
func normalizeLiteChatRequest(obj map[string]any) (bool, error) {
	if reasoning, ok := obj["reasoning"].(map[string]any); ok {
		if effort := reasoning["effort"]; effort != nil {
			if _, valid := effort.(string); !valid {
				return false, errors.New("invalid Lite reasoning effort")
			}
		}
	}
	if tools, ok := obj["tools"].([]any); ok {
		for _, entry := range tools {
			tool, ok := entry.(map[string]any)
			if !ok || firstNonEmptyString(tool["type"]) != "function" {
				continue
			}
			name, _ := tool["name"].(string)
			if strings.TrimSpace(name) == "" {
				return false, errors.New("invalid Lite function name")
			}
		}
	}
	return normalizeOpenAIResponsesLiteTools(obj)
}

// Preserve unrelated fields and exact number spelling outside of the Lite contract.
func normalizeLiteBridgeFields(body []byte) ([]byte, error) {
	obj := make(map[string]any, 3)
	fields := []string{"tools", "reasoning", "input"}
	needInput := false
	for _, field := range fields {
		if field == "input" && !needInput {
			continue
		}
		raw := gjson.GetBytes(body, field)
		if !raw.Exists() {
			continue
		}
		var value any
		dec := json.NewDecoder(bytes.NewBufferString(raw.Raw))
		dec.UseNumber()
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		obj[field] = value
		if field == "tools" {
			if tools, ok := value.([]any); ok {
				for _, v := range tools {
					if tool, ok := v.(map[string]any); ok && strings.TrimSpace(firstNonEmptyString(tool["type"])) == "namespace" {
						needInput = true
						break
					}
				}
			}
		}
	}
	changed, err := normalizeLiteChatRequest(obj)
	if !changed || err != nil {
		return body, err
	}
	for _, field := range fields {
		if value, ok := obj[field]; ok {
			body, err = sjson.SetBytes(body, field, value)
		} else if field == "tools" {
			body, err = sjson.DeleteBytes(body, field)
		}
		if err != nil {
			return nil, err
		}
	}
	return body, nil
}
