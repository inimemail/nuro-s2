package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const geminiResponsesHistoryLimit = 256 << 10
const geminiResponsesHistoryTTL = 15 * time.Minute
const geminiResponsesHistoryVersion = 1

type geminiResponsesStore interface {
	LoadGeminiResponsesHistory(context.Context, int64, int64, string) ([]byte, error)
	SaveGeminiResponsesHistory(context.Context, int64, int64, string, []byte, time.Duration) error
}

type geminiResponsesHistory struct {
	responseID     string
	Version        int               `json:"version"`
	AccountID      int64             `json:"account_id"`
	Model          string            `json:"model"`
	Input          []json.RawMessage `json:"input"`
	ToolSignatures map[string]string `json:"tool_signatures,omitempty"`
}

type geminiResponsesRequest struct {
	store     geminiResponsesStore
	keyID     int64
	groupID   int64
	history   geminiResponsesHistory
	format    json.RawMessage
	tools     apicompat.ResponsesClientToolMapping
	grounding geminiResponsesGrounding
}

func (s *GeminiMessagesCompatService) LoadResponsesHistory(ctx context.Context, key *APIKey, id string) (context.Context, int64, error) {
	if key == nil || key.GroupID == nil || !isSafeCompatResponseID(id) {
		return ctx, 0, errors.New("previous response not found")
	}
	store, ok := s.cache.(geminiResponsesStore)
	if !ok {
		return ctx, 0, errors.New("previous response not found")
	}
	loadCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	raw, err := store.LoadGeminiResponsesHistory(loadCtx, *key.GroupID, key.ID, id)
	var history geminiResponsesHistory
	if err != nil || len(raw) > geminiResponsesHistoryLimit || json.Unmarshal(raw, &history) != nil ||
		history.Version != geminiResponsesHistoryVersion || history.AccountID <= 0 || history.Model == "" {
		return ctx, 0, errors.New("previous response not found")
	}
	history.responseID = id
	return context.WithValue(ctx, geminiResponsesHistoryKey{}, &history), history.AccountID, nil
}

type geminiResponsesHistoryKey struct{}

func WriteGeminiPreviousResponseNotFound(c *gin.Context) {
	const code = "previous_response_not_found"
	const message = "Previous response not found"
	MarkResponseCommitted(c)
	if WriteGatewayCommittedError(c, "responses", code, message) {
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{
		"type": "invalid_request_error", "code": code, "param": "previous_response_id", "message": message,
	}})
}

func (s *GeminiMessagesCompatService) ForwardAsResponses(ctx context.Context, c *gin.Context, account *Account, body []byte) (*ForwardResult, error) {
	resetGeminiResponseSignal(c)
	start := time.Now()
	var request apicompat.ResponsesRequest
	if json.Unmarshal(body, &request) != nil || strings.TrimSpace(request.Model) == "" {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "A valid request with a model is required")
	}
	input, err := geminiResponsesInputItems(request.Input)
	if err != nil {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "Invalid input")
	}
	model := account.GetMappedModel(request.Model)
	var signatures map[string]string
	if request.PreviousResponseID != "" {
		previous, _ := ctx.Value(geminiResponsesHistoryKey{}).(*geminiResponsesHistory)
		if previous == nil || previous.responseID != request.PreviousResponseID || previous.AccountID != account.ID || previous.Model != model {
			WriteGeminiPreviousResponseNotFound(c)
			return &ForwardResult{NeutralOutcome: true}, errors.New("previous response not found")
		}
		input = append(append([]json.RawMessage(nil), previous.Input...), input...)
		signatures = previous.ToolSignatures
	}
	if !gjson.GetBytes(body, "input").IsArray() || request.PreviousResponseID != "" {
		if input == nil {
			input = []json.RawMessage{}
		}
		resolved, err := json.Marshal(input)
		if err != nil || (request.PreviousResponseID != "" && len(resolved) > geminiResponsesHistoryLimit) {
			return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "The conversation history is too large")
		}
		body, err = sjson.SetRawBytes(body, "input", resolved)
		if err == nil && request.PreviousResponseID != "" {
			body, err = sjson.DeleteBytes(body, "previous_response_id")
		}
		if err != nil {
			return nil, err
		}
	}
	adapted, tools, err := adaptResponsesClientToolsForAnthropic(body)
	if err != nil || json.Unmarshal(adapted, &request) != nil {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "Invalid tools or conversation input")
	}
	claude, err := apicompat.GeminiResponsesToAnthropicRequest(&request)
	if err != nil {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "Unable to convert the request")
	}
	claude.Stream = request.Stream
	if err := applyGeminiHistorySignatures(claude, signatures); err != nil {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "Invalid conversation history")
	}
	encoded, err := json.Marshal(claude)
	if err != nil {
		return nil, err
	}
	options := &geminiResponsesRequest{tools: tools, history: geminiResponsesHistory{Version: geminiResponsesHistoryVersion, AccountID: account.ID, Model: model, Input: input}}
	for id, signature := range signatures {
		options.recordToolSignature(id, signature)
	}
	if request.Text != nil {
		options.format = request.Text.Format
	}
	key := getAPIKeyFromContext(c)
	if (request.Store == nil || *request.Store) && key != nil && key.GroupID != nil {
		options.store, _ = s.cache.(geminiResponsesStore)
		options.keyID, options.groupID = key.ID, *key.GroupID
	}
	return s.forwardClaudeBodyAsChatCompletions(ctx, c, account, encoded, request.Model, request.Stream, false, start, nil, options)
}

func applyGeminiHistorySignatures(request *apicompat.AnthropicRequest, signatures map[string]string) error {
	if len(signatures) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(signatures))
	for i := range request.Messages {
		message := &request.Messages[i]
		if message.Role != "assistant" {
			continue
		}
		var blocks []apicompat.AnthropicContentBlock
		if json.Unmarshal(message.Content, &blocks) != nil {
			continue
		}
		updated := false
		for j := range blocks {
			block := &blocks[j]
			if signature := signatures[block.ID]; block.Type == "tool_use" && signature != "" {
				if seen[block.ID] {
					return errors.New("duplicate historical tool call ID")
				}
				seen[block.ID] = true
				block.Signature = signature
				updated = true
			}
		}
		if updated {
			var err error
			message.Content, err = json.Marshal(blocks)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (o *geminiResponsesRequest) recordToolSignature(id, signature string) {
	if o == nil || id == "" || signature == "" || len(signature) > 8<<10 || len(o.history.ToolSignatures) >= 32 {
		return
	}
	if o.history.ToolSignatures == nil {
		o.history.ToolSignatures = make(map[string]string)
	}
	o.history.ToolSignatures[id] = signature
}

func geminiResponsesInputItems(raw json.RawMessage) ([]json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		item, err := json.Marshal(map[string]string{"role": "user", "content": text})
		return []json.RawMessage{item}, err
	}
	var items []json.RawMessage
	err := json.Unmarshal(raw, &items)
	return items, err
}

func (o *geminiResponsesRequest) save(ctx context.Context, response *apicompat.ResponsesResponse) {
	if o.store == nil || response.Status != "completed" || !isSafeCompatResponseID(response.ID) || ctx.Err() != nil {
		return
	}
	history := o.history
	size := 0
	for _, item := range history.Input {
		size += len(item) + 1
		if size >= geminiResponsesHistoryLimit {
			return
		}
	}
	history.Input = append([]json.RawMessage(nil), history.Input...)
	for _, item := range response.Output {
		switch item.Type {
		case "message", "function_call", "custom_tool_call", "mcp_call":
			encoded, err := json.Marshal(item)
			size += len(encoded) + 1
			if err != nil || size >= geminiResponsesHistoryLimit {
				return
			}
			history.Input = append(history.Input, encoded)
		}
	}
	raw, err := json.Marshal(history)
	if err != nil || len(raw) > geminiResponsesHistoryLimit {
		return
	}
	saveCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	_ = o.store.SaveGeminiResponsesHistory(saveCtx, o.groupID, o.keyID, response.ID, raw, geminiResponsesHistoryTTL)
}

func (s *GeminiMessagesCompatService) writeGeminiCompatResponse(c *gin.Context, upstream map[string]any, model string, raw []byte, override *ClaudeUsage, options *geminiResponsesRequest) (*ClaudeUsage, error) {
	response, usage, err := geminiResponseAsResponses(upstream, model, raw, override, options.recordToolSignature)
	if err != nil {
		return nil, err
	}
	if options == nil {
		c.JSON(http.StatusOK, apicompat.ResponsesToChatCompletions(response, model))
		return usage, nil
	}
	options.grounding.observe(raw)
	options.grounding.apply(response)
	body, err := json.Marshal(response)
	if err != nil {
		return nil, err
	}
	restored, changed, err := apicompat.RestoreResponsesClientToolPayload(body, options.tools)
	if err != nil {
		return nil, err
	}
	if changed {
		body = restored
		if err := json.Unmarshal(body, response); err != nil {
			return nil, fmt.Errorf("decode restored tool response: %w", err)
		}
	}
	options.save(c.Request.Context(), response)
	c.Data(http.StatusOK, "application/json", body)
	return usage, nil
}
