package apicompat

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

func prepareGeminiChatAudio(req *ChatCompletionsRequest) (*ChatCompletionsRequest, error) {
	if req == nil {
		return nil, newInputAudioValidationError("invalid chat request")
	}
	if req.ambiguousInputAudio {
		return nil, newInputAudioValidationError("invalid input_audio: duplicate message or content fields")
	}
	converted := *req
	converted.Messages = append([]ChatMessage(nil), req.Messages...)
	for messageIndex := range converted.Messages {
		message := &converted.Messages[messageIndex]
		var rawParts []json.RawMessage
		if json.Unmarshal(message.Content, &rawParts) != nil {
			continue
		}
		hasAudio, ambiguous := chatContentAudioStatus(message.Content)
		if !hasAudio {
			continue
		}
		if message.Role != "user" {
			return nil, newInputAudioValidationError("input_audio is only supported in user messages")
		}
		if ambiguous {
			return nil, newInputAudioValidationError("invalid input_audio: duplicate content fields")
		}
		if err := validateChatAudioParts(rawParts); err != nil {
			return nil, newInputAudioValidationError("invalid input_audio message content: %v", err)
		}
		parts := make([]ChatContentPart, len(rawParts))
		if err := json.Unmarshal(message.Content, &parts); err != nil {
			return nil, newInputAudioValidationError("invalid input_audio content: %v", err)
		}
		for partIndex := range parts {
			part := &parts[partIndex]
			if part.Type != "input_audio" {
				continue
			}
			var audio struct {
				Data   string `json:"data"`
				Format string `json:"format"`
			}
			var audioFields map[string]json.RawMessage
			if err := json.Unmarshal(part.InputAudio, &audioFields); err != nil || audioFields == nil {
				return nil, newInputAudioValidationError("invalid input_audio: expected an object with data and format")
			}
			for key := range audioFields {
				if !strings.EqualFold(key, "data") && !strings.EqualFold(key, "format") {
					return nil, newInputAudioValidationError("invalid input_audio: unsupported field %q", key)
				}
			}
			if err := json.Unmarshal(part.InputAudio, &audio); err != nil || strings.TrimSpace(audio.Data) == "" || strings.TrimSpace(audio.Format) == "" {
				return nil, newInputAudioValidationError("invalid input_audio: expected non-empty data and format")
			}
			if len(audio.Data) > 24<<20 {
				return nil, newInputAudioValidationError("input_audio data exceeds the supported size limit")
			}
			format := strings.ToLower(strings.TrimSpace(audio.Format))
			mimeType := map[string]string{
				"wav": "audio/wav", "mp3": "audio/mpeg", "ogg": "audio/ogg",
				"flac": "audio/flac", "aac": "audio/aac", "mp4": "audio/mp4", "m4a": "audio/mp4",
			}[format]
			if mimeType == "" {
				return nil, newInputAudioValidationError("unsupported input_audio format %q", audio.Format)
			}
			decoded, err := base64.StdEncoding.Strict().DecodeString(audio.Data)
			if err != nil || len(decoded) == 0 || len(decoded) > 16<<20 {
				return nil, newInputAudioValidationError("invalid input_audio data: expected non-empty base64")
			}
			part.Type = "file"
			part.InputAudio = nil
			part.File = &ChatFile{FileData: "data:" + mimeType + ";base64," + audio.Data}
		}
		content, err := json.Marshal(parts)
		if err != nil {
			return nil, fmt.Errorf("marshal converted chat audio: %w", err)
		}
		message.Content = content
	}
	return &converted, nil
}

type InputAudioValidationError struct {
	cause error
}

func (validationErr *InputAudioValidationError) Error() string {
	return validationErr.cause.Error()
}

func (validationErr *InputAudioValidationError) Unwrap() error {
	return validationErr.cause
}

func newInputAudioValidationError(format string, args ...any) error {
	return &InputAudioValidationError{cause: fmt.Errorf(format, args...)}
}

type chatJSONField struct {
	name  string
	value json.RawMessage
}

func chatJSONFields(raw json.RawMessage) []chatJSONField {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return nil
	}
	var fields []chatJSONField
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return nil
		}
		name, ok := key.(string)
		if !ok {
			return nil
		}
		fields = append(fields, chatJSONField{name: name, value: value})
	}
	return fields
}

func chatDuplicateFields(fields []chatJSONField, names ...string) bool {
	seen := make(map[string]bool)
	for _, field := range fields {
		for _, name := range names {
			if strings.EqualFold(field.name, name) {
				if seen[name] {
					return true
				}
				seen[name] = true
			}
		}
	}
	return false
}

func chatContentAudioStatus(raw json.RawMessage) (bool, bool) {
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return false, false
	}
	hasAudio, duplicate := false, false
	for _, part := range parts {
		fields := chatJSONFields(part)
		duplicate = duplicate || chatDuplicateFields(fields, "type", "text", "image_url", "file", "input_audio", "prompt_cache_breakpoint")
		for _, field := range fields {
			switch {
			case strings.EqualFold(field.name, "type"):
				var partType string
				if json.Unmarshal(field.value, &partType) == nil && partType == "input_audio" {
					hasAudio = true
				}
			case strings.EqualFold(field.name, "input_audio"):
				duplicate = duplicate || chatDuplicateFields(chatJSONFields(field.value), "data", "format")
			case strings.EqualFold(field.name, "image_url"):
				duplicate = duplicate || chatDuplicateFields(chatJSONFields(field.value), "url", "detail")
			case strings.EqualFold(field.name, "file"):
				duplicate = duplicate || chatDuplicateFields(chatJSONFields(field.value), "file_data", "file_id", "filename")
			}
		}
	}
	return hasAudio, hasAudio && duplicate
}

func chatRequestHasAmbiguousAudio(raw []byte) bool {
	fields := chatJSONFields(raw)
	hasAudio, ambiguous := false, false
	for _, field := range fields {
		if !strings.EqualFold(field.name, "messages") {
			continue
		}
		var messages []json.RawMessage
		if json.Unmarshal(field.value, &messages) != nil {
			continue
		}
		for _, message := range messages {
			messageFields := chatJSONFields(message)
			messageAudio := false
			for _, messageField := range messageFields {
				if strings.EqualFold(messageField.name, "content") {
					contentAudio, contentAmbiguous := chatContentAudioStatus(messageField.value)
					messageAudio = messageAudio || contentAudio
					ambiguous = ambiguous || contentAmbiguous
				}
			}
			hasAudio = hasAudio || messageAudio
			ambiguous = ambiguous || (messageAudio && chatDuplicateFields(messageFields, "content", "role"))
		}
	}
	return ambiguous || (hasAudio && chatDuplicateFields(fields, "messages"))
}

func (request *ChatCompletionsRequest) UnmarshalJSON(data []byte) error {
	type plainChatRequest ChatCompletionsRequest
	if err := json.Unmarshal(data, (*plainChatRequest)(request)); err != nil {
		return err
	}
	request.ambiguousInputAudio = chatRequestHasAmbiguousAudio(data)
	return nil
}
