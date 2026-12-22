package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagetokens"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// ForwardAsResponses accepts an OpenAI Responses API request body, converts it
// to Anthropic Messages format, forwards to the Anthropic upstream, and converts
// the response back to Responses format. This enables OpenAI Responses API
// clients to access Anthropic models through Anthropic platform groups.
//
// The method follows the same pattern as OpenAIGatewayService.ForwardAsAnthropic
// but in reverse direction: Responses → Anthropic upstream → Responses.
func (s *GatewayService) ForwardAsResponses(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	parsed *ParsedRequest,
) (*ForwardResult, error) {
	ctx = captureClaudeCLIIdentity(ctx)
	beginUpstreamResponseModelObservation(c)
	defer auditAnthropicResponseTier(ctx, c, account)
	startTime := time.Now()

	// Normalize Codex additional_tools and namespace tools only when the request
	// structurally contains those carriers. Ordinary requests preserve the
	// original bytes and avoid an extra compatibility decode.
	adaptedBody, err := adaptResponsesRequestForAnthropic(c, body)
	if err != nil {
		return nil, fmt.Errorf("adapt responses tools for anthropic: %w", err)
	}

	// 1. Parse Responses request
	var responsesReq apicompat.ResponsesRequest
	if err := json.Unmarshal(adaptedBody, &responsesReq); err != nil {
		return nil, fmt.Errorf("parse responses request: %w", err)
	}
	originalModel := responsesReq.Model
	clientStream := responsesReq.Stream

	// 4. Model mapping
	mappedModel := originalModel
	reasoningEffort := ExtractResponsesReasoningEffortFromBody(body)
	if account.Type == AccountTypeAPIKey || account.Type == AccountTypeServiceAccount {
		mappedModel = account.GetMappedModel(originalModel)
	}
	if mappedModel == originalModel && account.Platform == PlatformAnthropic && account.Type == AccountTypeServiceAccount {
		normalized := normalizeVertexAnthropicModelID(claude.NormalizeModelID(originalModel))
		if normalized != originalModel {
			mappedModel = normalized
		}
	} else if mappedModel == originalModel && account.Platform == PlatformAnthropic && account.Type != AccountTypeAPIKey {
		normalized := claude.NormalizeModelID(originalModel)
		if normalized != originalModel {
			mappedModel = normalized
		}
	}
	responsesReq.Model = mappedModel
	if err := validateClaude56Fields(body, mappedModel); err != nil {
		writeResponsesError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, err
	}
	thinkingScope := anthropicThinkingAccountScope(account, mappedModel)
	responsesReq.ThinkingScope = thinkingScope

	// 2. Convert Responses → Anthropic
	anthropicReq, err := apicompat.ResponsesToAnthropicRequest(&responsesReq)
	if err != nil {
		return nil, fmt.Errorf("convert responses to anthropic: %w", err)
	}

	// 3. Force upstream streaming (Anthropic works best with streaming)
	anthropicReq.Stream = true
	reqStream := true

	anthropicReq.Model = mappedModel

	logger.L().Debug("gateway forward_as_responses: model mapping applied",
		zap.Int64("account_id", account.ID),
		zap.String("original_model", originalModel),
		zap.String("mapped_model", mappedModel),
		zap.Bool("client_stream", clientStream),
	)

	// 5. Marshal Anthropic request body
	anthropicBody, err := json.Marshal(anthropicReq)
	if err != nil {
		return nil, fmt.Errorf("marshal anthropic request: %w", err)
	}

	// 6. Apply Claude Code mimicry for OAuth accounts (non-Claude-Code endpoints).
	// OpenAI Responses 协议进来的请求永远不是 Claude Code 客户端，所以对 OAuth 账号
	// 必须完整执行 /v1/messages 主路径上的伪装链路（system 重写 + normalize + metadata 注入），
	// 否则会被 Anthropic 判为第三方应用并扣 extra usage。
	// 见 applyClaudeCodeOAuthMimicryToBody 的 godoc。
	isClaudeCode := false
	shouldMimicClaudeCode := shouldApplyClaudeCodeOAuthMimicry(account, isClaudeCode)

	if shouldMimicClaudeCode {
		anthropicBody = s.applyClaudeCodeOAuthMimicryToBody(ctx, c, account, anthropicBody, anthropicReq.System, mappedModel)
	}

	anthropicBody = s.applyAnthropicCacheBoostBody(ctx, account, anthropicBody)
	if account.IsAnthropicUpstreamStrongIsolationEnabled() {
		isolatedBody, isolated, isolationErr := applyAnthropicUpstreamStrongIsolationBody(anthropicBody)
		if isolationErr != nil {
			return nil, fmt.Errorf("apply anthropic upstream strong isolation: %w", isolationErr)
		}
		if isolated {
			anthropicBody = isolatedBody
		}
	}

	// 7. Enforce cache_control block limit
	anthropicBody = enforceCacheControlLimit(anthropicBody)
	if shouldMimicClaudeCode {
		anthropicBody = normalizeMimicCacheControlTTLOrder(anthropicBody)
	}

	// 8. Get access token
	token, tokenType, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, fmt.Errorf("get access token: %w", err)
	}

	// 9. Get proxy URL
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}

	// 10. Build upstream request
	upstreamCtx, releaseUpstreamCtx := detachStreamUpstreamContext(ctx, reqStream)
	upstreamReq, err := s.buildUpstreamRequest(upstreamCtx, c, account, anthropicBody, token, tokenType, mappedModel, reqStream, shouldMimicClaudeCode)
	releaseUpstreamCtx()
	if err != nil {
		return nil, fmt.Errorf("build upstream request: %w", err)
	}

	// 11. Send request
	resp, err := s.httpUpstream.DoWithTLS(upstreamReq, proxyURL, account.ID, account.Concurrency, s.tlsFPProfileService.ResolveTLSProfile(account))
	if err == nil && resp != nil && resp.StatusCode == http.StatusUnauthorized && time.Since(startTime) < maxRetryElapsed {
		if rotated := s.rotatedClaudeAccessToken(ctx, account, token, startTime.Add(maxRetryElapsed)); rotated != "" {
			_ = resp.Body.Close()
			retryCtx, release := detachStreamUpstreamContext(ctx, reqStream)
			retryReq, buildErr := s.buildUpstreamRequest(retryCtx, c, account, anthropicBody, rotated, tokenType, mappedModel, reqStream, shouldMimicClaudeCode)
			release()
			if buildErr != nil {
				return nil, buildErr
			}
			resp, err = s.httpUpstream.DoWithTLS(retryReq, proxyURL, account.ID, account.Concurrency, s.tlsFPProfileService.ResolveTLSProfile(account))
		}
	}

	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		safeErr := sanitizeUpstreamErrorMessage(err.Error())
		setOpsUpstreamError(c, 0, safeErr, "")
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
			ProxyID:            opsUpstreamProxyID(account),
			ProxyName:          opsUpstreamProxyName(account),
			Platform:           account.Platform,
			AccountID:          account.ID,
			AccountName:        account.Name,
			UpstreamStatusCode: 0,
			Kind:               "request_error",
			Message:            safeErr,
		})
		writeResponsesError(c, http.StatusBadGateway, "server_error", "Upstream request failed")
		return nil, fmt.Errorf("upstream request failed: %s", safeErr)
	}
	defer func() { _ = resp.Body.Close() }()

	// 12. Handle error response with failover
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(respBody))

		upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
		upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)

		if failoverErr, ok := s.maybeAnthropicPoolClientErrorFailover(ctx, resp, c, account, mappedModel, "[Anthropic Responses Compat]", false); ok {
			return nil, failoverErr
		}

		shouldDisable := false
		if !isAnthropicPoolAccount(account) && s.rateLimitService != nil {
			shouldDisable = s.rateLimitService.HandleUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, mappedModel)
		}
		if shouldDisable || s.shouldFailoverUpstreamError(resp.StatusCode) {
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:            opsUpstreamProxyID(account),
				ProxyName:          opsUpstreamProxyName(account),
				Platform:           account.Platform,
				AccountID:          account.ID,
				AccountName:        account.Name,
				UpstreamStatusCode: resp.StatusCode,
				UpstreamRequestID:  resp.Header.Get("x-request-id"),
				Kind:               "failover",
				Message:            upstreamMsg,
			})
			if isAnthropicPoolAccount(account) {
				s.handleFailoverSideEffects(ctx, resp, account, mappedModel)
			}
			return nil, &UpstreamFailoverError{
				StatusCode:   resp.StatusCode,
				ResponseBody: respBody,
			}
		}

		// Non-failover error: return Responses-formatted error to client
		writeResponsesError(c, mapUpstreamStatusCode(resp.StatusCode), "server_error", safeUpstreamErrorMessage)
		return nil, fmt.Errorf("upstream error: %d %s", resp.StatusCode, upstreamMsg)
	}

	// 13. Handle normal response (convert Anthropic → Responses)
	var result *ForwardResult
	var handleErr error
	if clientStream {
		result, handleErr = s.handleResponsesStreamingResponse(resp, c, originalModel, mappedModel, reasoningEffort, startTime, thinkingScope)
	} else {
		result, handleErr = s.handleResponsesBufferedStreamingResponse(resp, c, originalModel, mappedModel, reasoningEffort, startTime, thinkingScope)
	}
	if handleErr == nil && result != nil && !result.ClientDisconnect && !result.FailedOutcome && s.rateLimitService != nil && account.IsAnthropicOAuthOrSetupToken() {
		s.rateLimitService.samplePassiveUsageFromHeaders(ctx, account, resp.Header)
	}

	return result, handleErr
}

func adaptResponsesRequestForAnthropic(c *gin.Context, body []byte) ([]byte, error) {
	if !responsesRequestNeedsAnthropicToolAdapt(body) {
		return body, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var requestBody map[string]any
	if err := decoder.Decode(&requestBody); err != nil {
		return body, err
	}
	changed := false
	if input, ok := requestBody["input"].([]any); ok {
		tools, _ := requestBody["tools"].([]any)
		kept := make([]any, 0, len(input))
		for _, raw := range input {
			item, ok := raw.(map[string]any)
			if !ok || strings.TrimSpace(fmt.Sprint(item["type"])) != "additional_tools" {
				kept = append(kept, raw)
				continue
			}
			additional, ok := item["tools"].([]any)
			if !ok {
				return body, fmt.Errorf("additional_tools.tools must be an array")
			}
			tools = append(tools, additional...)
			changed = true
		}
		if changed {
			requestBody["tools"] = tools
			requestBody["input"] = kept
		}
	}
	names, namespaceChanged, err := apicompat.FlattenResponsesNamespaces(requestBody)
	if err != nil {
		return body, err
	}
	if namespaceChanged && c != nil {
		c.Set(openAIResponsesNamespaceNamesContextKey, names)
	}
	if !changed && !namespaceChanged {
		return body, nil
	}
	return json.Marshal(requestBody)
}

func responsesRequestNeedsAnthropicToolAdapt(body []byte) bool {
	needsAdapt := false
	inspectTools := func(tools gjson.Result) bool {
		if !tools.IsArray() {
			return true
		}
		tools.ForEach(func(_, tool gjson.Result) bool {
			if strings.EqualFold(strings.TrimSpace(tool.Get("type").String()), "namespace") {
				needsAdapt = true
				return false
			}
			return true
		})
		return !needsAdapt
	}
	if !inspectTools(gjson.GetBytes(body, "tools")) {
		return true
	}
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return false
	}
	input.ForEach(func(_, item gjson.Result) bool {
		if !item.IsObject() {
			return true
		}
		if strings.EqualFold(strings.TrimSpace(item.Get("type").String()), "additional_tools") {
			needsAdapt = true
			return false
		}
		return inspectTools(item.Get("tools"))
	})
	return needsAdapt
}

// Responses configuration updates describe the requested effort for the
// active turn. Keep them separate from the root effort sent to the provider.
func latestResponsesRequestedEffort(body []byte) string {
	if !bytes.Contains(body, []byte("configuration_update")) && bytes.IndexByte(body, '\\') < 0 {
		return ""
	}
	input := gjson.Get(openAIWSPayloadStringView(body), "input")
	if !input.IsArray() {
		return ""
	}
	var effort string
	input.ForEach(func(_, item gjson.Result) bool {
		if item.Get("type").Str == "configuration_update" {
			value := normalizeReasoningEffortMappingSource(item.Get("reasoning.effort").Str)
			if value != "" {
				effort = value
			}
		}
		return true
	})
	return effort
}

// ExtractResponsesReasoningEffortFromBody reads Responses API reasoning.effort
// and normalizes it for usage logging.
func ExtractResponsesReasoningEffortFromBody(body []byte) *string {
	raw := strings.TrimSpace(gjson.GetBytes(body, "reasoning.effort").String())
	if raw == "" {
		return nil
	}
	normalized := normalizeOpenAIReasoningEffort(raw)
	if normalized == "" {
		return nil
	}
	return &normalized
}

func mergeAnthropicUsage(dst *ClaudeUsage, src apicompat.AnthropicUsage) {
	if dst == nil {
		return
	}
	dst.usageInvalid = dst.usageInvalid || src.UsageInvalid

	for _, n := range []int{src.InputTokens, src.OutputTokens, src.CacheReadInputTokens, src.CacheCreationInputTokens, src.PromptTokens, src.CachedTokens} {
		if n < 0 {
			dst.usageInvalid = true
		}
	}
	for _, n := range []*int{src.PromptCacheHitTokens, src.PromptCacheMissTokens} {
		if n != nil && *n < 0 {
			dst.usageInvalid = true
		}
	}
	if src.PromptTokensDetails != nil && src.PromptTokensDetails.CachedTokens < 0 {
		dst.usageInvalid = true
	}
	if src.CacheCreation != nil {
		for _, n := range []*int{src.CacheCreation.Ephemeral5mInputTokens, src.CacheCreation.Ephemeral1hInputTokens} {
			if n != nil && *n < 0 {
				dst.usageInvalid = true
			}
		}
	}
	cacheReadTokens := max(src.CacheReadInputTokens, 0)
	hasCacheReadTokens := src.CacheReadInputTokensPresent || src.CacheReadInputTokens != 0
	if !hasCacheReadTokens && (src.CachedTokensPresent || src.CachedTokens != 0) {
		cacheReadTokens = max(src.CachedTokens, 0)
		hasCacheReadTokens = true
	}
	if !hasCacheReadTokens && src.PromptTokensDetails != nil && (src.PromptTokensDetails.CachedTokensPresent || src.PromptTokensDetails.CachedTokens != 0) {
		cacheReadTokens = max(src.PromptTokensDetails.CachedTokens, 0)
		hasCacheReadTokens = true
	}
	if !hasCacheReadTokens && src.PromptCacheHitTokens != nil {
		cacheReadTokens = max(*src.PromptCacheHitTokens, 0)
		hasCacheReadTokens = true
	}
	mergeAnthropicCacheCreationUsage(dst, src)

	// Some Anthropic-compatible providers retain OpenAI-style prompt/cache
	// fields. Prefer those authoritative totals or hit/miss buckets over the
	// overloaded input_tokens field. This covers Kimi's changing stream
	// semantics as well as GLM/DeepSeek cache aliases.
	if src.PromptTokens <= 0 && src.PromptCacheMissTokens == nil && !dst.promptTotalPresent {
		// Without an authoritative prompt total or miss bucket, input_tokens is
		// provider-specific: it may already be the uncached bucket, or it may be
		// a total from an earlier event. Do not infer a subtraction merely because
		// a later event contains cache buckets; that would corrupt providers whose
		// stream uses independent input and cache fields.
		if src.InputTokens > 0 {
			dst.InputTokens = src.InputTokens
		}
	}
	if hasCacheReadTokens && (cacheReadTokens > 0 || dst.CacheReadInputTokens <= 0) {
		dst.CacheReadInputTokens = cacheReadTokens
	}
	normalizeAnthropicPromptTotal(dst, src.PromptTokens, src.PromptCacheMissTokens)
	if src.OutputTokens > 0 {
		dst.OutputTokens = src.OutputTokens
	}
}

func normalizeAnthropicPromptTotal(usage *ClaudeUsage, promptTokens int, promptCacheMissTokens *int) {
	if promptCacheMissTokens != nil {
		usage.promptTotalPresent = false
		usage.InputTokens = max(*promptCacheMissTokens, 0)
		return
	}
	if promptTokens > 0 {
		usage.promptTotalTokens = promptTokens
		usage.promptTotalPresent = true
	}
	if usage.promptTotalPresent {
		usage.InputTokens = max(usagetokens.Remainder(usage.promptTotalTokens, usage.CacheReadInputTokens, usage.CacheCreationInputTokens), 0)
	}
}

func mergeAnthropicCacheCreationUsage(dst *ClaudeUsage, src apicompat.AnthropicUsage) {
	if src.HasCacheCreationInputTokens() && (src.CacheCreationInputTokens > 0 || dst.CacheCreationInputTokens <= 0) {
		dst.CacheCreationInputTokens = max(src.CacheCreationInputTokens, 0)
		dst.cacheCreationInputTokensPresent = true
		dst.cacheCreationInputTokensFromDetails = false
	}
	if src.CacheCreation != nil {
		if src.CacheCreation.Ephemeral5mInputTokens != nil {
			dst.CacheCreation5mTokens = max(*src.CacheCreation.Ephemeral5mInputTokens, 0)
		}
		if src.CacheCreation.Ephemeral1hInputTokens != nil {
			dst.CacheCreation1hTokens = max(*src.CacheCreation.Ephemeral1hInputTokens, 0)
		}
		if (!dst.cacheCreationInputTokensPresent || dst.cacheCreationInputTokensFromDetails || dst.CacheCreationInputTokens <= 0) && (src.CacheCreation.Ephemeral5mInputTokens != nil || src.CacheCreation.Ephemeral1hInputTokens != nil) {
			total, invalid := sumUsageCounts(dst.CacheCreation5mTokens, dst.CacheCreation1hTokens)
			dst.CacheCreationInputTokens = total
			dst.usageInvalid = dst.usageInvalid || invalid
			dst.cacheCreationInputTokensFromDetails = true
		}
	}
}

func syncAnthropicResponsesUsage(state *apicompat.AnthropicEventToResponsesState, usage ClaudeUsage) {
	state.InputTokens = usage.InputTokens
	state.OutputTokens = usage.OutputTokens
	state.CacheReadInputTokens = usage.CacheReadInputTokens
	state.CacheCreationInputTokens = usage.CacheCreationInputTokens
	state.UsageInvalid = state.UsageInvalid || usage.usageInvalid
}

func normalizeAnthropicEventUsageForResponses(event *apicompat.AnthropicStreamEvent, usage ClaudeUsage) {
	normalize := func(dst *apicompat.AnthropicUsage) {
		if dst == nil {
			return
		}
		dst.InputTokens = usage.InputTokens
		dst.OutputTokens = usage.OutputTokens
		dst.CacheReadInputTokens = usage.CacheReadInputTokens
		dst.CacheCreationInputTokens = usage.CacheCreationInputTokens
		dst.CacheCreationInputTokensPresent = true
		dst.CacheReadInputTokensPresent = true
		dst.UsageInvalid = usage.usageInvalid
		dst.PromptTokens, dst.CachedTokens = 0, 0
		dst.CachedTokensPresent = false
		dst.PromptTokensDetails, dst.PromptCacheHitTokens, dst.PromptCacheMissTokens = nil, nil, nil
		dst.CacheCreation = nil
	}
	normalize(event.Usage)
	if event.Message != nil {
		normalize(&event.Message.Usage)
	}
}

// parseAnthropicSSEField accepts both valid SSE spellings: "field: value" and
// the compact "field:value" form. Upstream-compatible Anthropic gateways use
// both, so the bridge must not make the optional space a protocol requirement.
func parseAnthropicSSEField(line, field string) (string, bool) {
	prefix := field + ":"
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(line, prefix)), true
}

// handleResponsesBufferedStreamingResponse reads all Anthropic SSE events from
// the upstream streaming response, assembles them into a complete Anthropic
// response, converts to Responses API JSON format, and writes it to the client.
func (s *GatewayService) handleResponsesBufferedStreamingResponse(
	resp *http.Response,
	c *gin.Context,
	originalModel string,
	mappedModel string,
	reasoningEffort *string,
	startTime time.Time,
	thinkingScopes ...string,
) (*ForwardResult, error) {
	requestID := resp.Header.Get("x-request-id")

	scanner := bufio.NewScanner(resp.Body)
	maxLineSize := defaultMaxLineSize
	if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
		maxLineSize = s.cfg.Gateway.MaxLineSize
	}
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineSize)

	// Accumulate the final Anthropic response from streaming events
	var finalResp *apicompat.AnthropicResponse
	var usage ClaudeUsage
	sawMessageStop := false
	invalidStream := false

	for scanner.Scan() {
		line := scanner.Text()
		eventType, ok := parseAnthropicSSEField(line, "event")
		if !ok {
			continue
		}

		// Read the data line
		if !scanner.Scan() {
			invalidStream = true
			break
		}
		dataLine := scanner.Text()
		payload, ok := parseAnthropicSSEField(dataLine, "data")
		if !ok {
			invalidStream = true
			continue
		}

		if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
			observer.ObserveAnthropic([]byte(payload))
		}
		var event apicompat.AnthropicStreamEvent
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			logger.L().Warn("forward_as_responses buffered: failed to parse event",
				zap.Error(err),
				zap.String("request_id", requestID),
				zap.String("event_type", eventType),
			)
			invalidStream = true
			continue
		}
		// Compatible Anthropic gateways may carry the event type only in the
		// SSE envelope. Preserve that protocol information before assembling
		// the buffered response, otherwise message_start/message_stop events
		// are silently ignored and the bridge reports a false stream failure.
		if strings.TrimSpace(event.Type) == "" {
			event.Type = strings.TrimSpace(eventType)
		}
		if event.Type == "message_stop" {
			sawMessageStop = true
		}

		// message_start carries the initial response structure
		if event.Type == "message_start" && event.Message != nil {
			finalResp = event.Message
			mergeAnthropicUsage(&usage, event.Message.Usage)
		}

		// message_delta carries final usage and stop_reason
		if event.Type == "message_delta" {
			if event.Usage != nil {
				mergeAnthropicUsage(&usage, *event.Usage)
				if finalResp != nil && event.Usage.ThinkingTokens != nil {
					finalResp.Usage.ThinkingTokens = event.Usage.ThinkingTokens
				}
			}
			if event.Delta != nil && event.Delta.StopReason != "" && finalResp != nil {
				finalResp.StopReason = apicompat.AnthropicStopReasonPtr(event.Delta.StopReason)
			}
		}

		// Accumulate content blocks
		if event.Type == "content_block_start" && event.ContentBlock != nil && finalResp != nil {
			finalResp.Content = append(finalResp.Content, *event.ContentBlock)
		}
		if event.Type == "content_block_delta" && event.Delta != nil && finalResp != nil && event.Index != nil {
			idx := *event.Index
			if idx >= 0 && idx < len(finalResp.Content) {
				switch event.Delta.Type {
				case "text_delta":
					finalResp.Content[idx].Text += event.Delta.Text
				case "thinking_delta":
					finalResp.Content[idx].Thinking += event.Delta.Thinking
				case "signature_delta":
					finalResp.Content[idx].Signature += event.Delta.Signature
				case "input_json_delta":
					finalResp.Content[idx].Input = appendRawJSON(finalResp.Content[idx].Input, event.Delta.PartialJSON)
				}
			}
		}
	}

	if err := scanner.Err(); err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			logger.L().Warn("forward_as_responses buffered: read error",
				zap.Error(err),
				zap.String("request_id", requestID),
			)
		}
		return nil, fmt.Errorf("read upstream stream: %w", err)
	}

	if finalResp == nil || invalidStream || !sawMessageStop {
		return nil, fmt.Errorf("upstream stream ended without a valid message_stop")
	}

	normalizeAnthropicEventUsageForResponses(&apicompat.AnthropicStreamEvent{Message: finalResp}, usage)

	// Convert to Responses format
	if claude.Claude56ModelID(mappedModel) != "" && finalResp.Model == "" {
		finalResp.Model = mappedModel
	}
	responsesResp := apicompat.AnthropicToResponsesResponse(finalResp, thinkingScopes...)
	responsesResp.Model = originalModel // Use original model name

	if s.responseHeaderFilter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	}
	c.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	if respBytes, err := json.Marshal(responsesResp); err == nil {
		respBytes = reverseToolNamesIfPresent(c, respBytes)
		respBytes, err = restoreOpenAIResponsesNamespacePayload(c, respBytes)
		if err != nil {
			return nil, fmt.Errorf("restore responses namespace tools: %w", err)
		}
		c.Data(http.StatusOK, "application/json; charset=utf-8", respBytes)
	} else {
		c.JSON(http.StatusOK, responsesResp)
	}

	return &ForwardResult{
		RequestID:                     requestID,
		Usage:                         usage,
		Model:                         originalModel,
		UpstreamModel:                 mappedModel,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		ReasoningEffort:               reasoningEffort,
		Stream:                        false,
		Duration:                      time.Since(startTime),
	}, nil
}

// handleResponsesStreamingResponse reads Anthropic SSE events from upstream,
// converts each to Responses SSE events, and writes them to the client.
func (s *GatewayService) handleResponsesStreamingResponse(
	resp *http.Response,
	c *gin.Context,
	originalModel string,
	mappedModel string,
	reasoningEffort *string,
	startTime time.Time,
	thinkingScopes ...string,
) (*ForwardResult, error) {
	requestID := resp.Header.Get("x-request-id")

	if s.responseHeaderFilter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	}
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)

	state := apicompat.NewAnthropicEventToResponsesState()
	state.Model = originalModel
	state.PreserveThinkingSignatures = claude.IsAdaptiveThinkingModel(mappedModel)
	if len(thinkingScopes) > 0 {
		state.ThinkingScope = thinkingScopes[0]
	}
	var usage ClaudeUsage
	var firstTokenMs *int
	firstChunk := true
	clientDisconnected := false

	scanner := bufio.NewScanner(resp.Body)
	maxLineSize := defaultMaxLineSize
	if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
		maxLineSize = s.cfg.Gateway.MaxLineSize
	}
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineSize)
	pump := newAnthropicNativeLinePump(scanner, s.compatStreamInterval())
	defer func() { pump.stop(); _ = resp.Body.Close() }()
	markDisconnected := func() { clientDisconnected = true; pump.beginDrain() }
	pump.watchClient(gatewayCompatClientContext(c), markDisconnected)

	resultWithUsage := func() *ForwardResult {
		return &ForwardResult{
			RequestID:                     requestID,
			Usage:                         usage,
			Model:                         originalModel,
			UpstreamModel:                 mappedModel,
			UpstreamResponseModel:         observedUpstreamResponseModel(c),
			UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
			ReasoningEffort:               reasoningEffort,
			Stream:                        true,
			Duration:                      time.Since(startTime),
			FirstTokenMs:                  firstTokenMs,
			ClientDisconnect:              clientDisconnected,
			FailedOutcome:                 !clientDisconnected && state.StopReason == "max_tokens",
		}
	}

	// processEvent handles a single parsed Anthropic SSE event.
	processEvent := func(event *apicompat.AnthropicStreamEvent) bool {

		// Extract usage from message_delta
		if event.Type == "message_delta" && event.Usage != nil {
			mergeAnthropicUsage(&usage, *event.Usage)
		}
		// Also capture usage from message_start
		if event.Type == "message_start" && event.Message != nil {
			mergeAnthropicUsage(&usage, event.Message.Usage)
		}

		// Normalize the per-turn snapshot before conversion; retain signed thinking/tool state.
		normalizeAnthropicEventUsageForResponses(event, usage)
		syncAnthropicResponsesUsage(state, usage)
		events := apicompat.AnthropicEventToResponsesEvents(event, state)
		for _, evt := range events {
			if clientDisconnected {
				break
			}
			payload, err := json.Marshal(evt)
			if err != nil {
				logger.L().Warn("forward_as_responses stream: failed to marshal event",
					zap.Error(err),
					zap.String("request_id", requestID),
				)
				continue
			}
			payload = reverseToolNamesIfPresent(c, payload)
			payload, err = restoreOpenAIResponsesNamespacePayload(c, payload)
			if err != nil {
				logger.L().Warn("forward_as_responses stream: failed to restore namespace tools", zap.Error(err), zap.String("request_id", requestID))
				continue
			}
			eventType := gjson.GetBytes(payload, "type").String()
			if _, err := fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", eventType, payload); err != nil {
				logger.L().Info("forward_as_responses stream: client disconnected",
					zap.String("request_id", requestID),
				)
				markDisconnected()
				return false
			}
		}
		if !clientDisconnected && len(events) > 0 {
			c.Writer.Flush()
		}
		return false
	}

	// Read Anthropic SSE events
	invalidStream := false
	toolNames := newToolNameStreamRestorer(toolNameRewriteFromContext(c))
	var readErr error
	for {
		eventType, payload, err := nextAnthropicCompatFrame(pump, maxLineSize)
		if gatewayCompatClientContext(c).Err() != nil {
			markDisconnected()
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				readErr = err
			}
			break
		}
		if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
			observer.ObserveAnthropic([]byte(payload))
		}
		var event apicompat.AnthropicStreamEvent
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			invalidStream = true
			break
		}
		if event.Type == "" {
			event.Type = eventType
		}
		if event.Type == "error" || (eventType != "" && event.Type != eventType) {
			invalidStream = true
			break
		}
		if event.Type == "message_stop" && !state.CreatedSent {
			invalidStream = true
			break
		}
		if firstChunk && anthropicCompatStartsRealOutput(&event) {
			firstChunk = false
			ms := int(time.Since(startTime).Milliseconds())
			firstTokenMs = &ms
		}
		toolNames.forward(&event, processEvent)
		if state.CompletedSent {
			break
		}
	}

	if err := readErr; err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			logger.L().Warn("forward_as_responses stream: read error",
				zap.Error(err),
				zap.String("request_id", requestID),
			)
		}
		if !clientDisconnected {
			writeSafeGatewayStreamFailure(c, true, state)
		}
		result := resultWithUsage()
		result.FailedOutcome = !clientDisconnected
		return result, fmt.Errorf("read upstream stream: %w", err)
	}

	if invalidStream || !state.CompletedSent {
		if !clientDisconnected {
			writeSafeGatewayStreamFailure(c, true, state)
		}
		result := resultWithUsage()
		result.FailedOutcome = !clientDisconnected
		return result, errors.New("upstream stream ended without a valid message_stop")
	}
	return resultWithUsage(), nil
}

func writeSafeGatewayStreamFailure(c *gin.Context, responses bool, states ...*apicompat.AnthropicEventToResponsesState) {
	if c == nil || c.Writer == nil || (c.Request != nil && gatewayCompatClientContext(c).Err() != nil) {
		return
	}
	const failureKey = "gateway_compat_failure_sent"
	if value, ok := c.Get(failureKey); ok && value == true {
		return
	}
	var state *apicompat.AnthropicEventToResponsesState
	if len(states) > 0 {
		state = states[0]
	}
	if state != nil && state.CompletedSent {
		return
	}
	c.Set(failureKey, true)
	c.Set("gateway_error_terminal_sent", true)
	payload := `data: {"error":{"type":"upstream_error","message":"Upstream request failed"}}` + "\n\ndata: [DONE]\n\n"
	if responses {
		id := "resp_" + uuid.NewString()
		seq := 0
		if state != nil {
			if isSafeCompatResponseID(state.ResponseID) {
				id = state.ResponseID
			}
			seq = state.SequenceNumber
			state.SequenceNumber++
			state.CompletedSent = true
		}
		encoded, _ := json.Marshal(map[string]any{
			"type": "response.failed", "sequence_number": seq,
			"response": map[string]any{"id": id, "object": "response", "status": "failed", "output": []any{},
				"error": map[string]string{"code": "upstream_error", "type": "upstream_error", "message": "Upstream request failed"}},
		})
		payload = "event: response.failed\ndata: " + string(encoded) + "\n\n"
	}
	if _, err := fmt.Fprint(c.Writer, payload); err == nil {
		c.Writer.Flush()
	}
	MarkResponseCommitted(c)
}

func isSafeCompatResponseID(id string) bool {
	if len(id) > 128 || !(strings.HasPrefix(id, "resp_") || strings.HasPrefix(id, "msg_")) {
		return false
	}
	for _, char := range id {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_' || char == '-') {
			return false
		}
	}
	return true
}

// appendRawJSON appends a JSON fragment string to existing raw JSON.
func appendRawJSON(existing json.RawMessage, fragment string) json.RawMessage {
	if len(existing) == 0 {
		return json.RawMessage(fragment)
	}
	return json.RawMessage(string(existing) + fragment)
}

// writeResponsesError writes an error response in OpenAI Responses API format.
func writeResponsesError(c *gin.Context, statusCode int, code, message string) {
	if WriteGatewayCommittedError(c, "responses", code, message) {
		return
	}
	MarkResponseCommitted(c)
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"code":    code,
			"message": message,
		},
	})
}

// mapUpstreamStatusCode maps upstream HTTP status codes to appropriate client-facing codes.
func mapUpstreamStatusCode(code int) int {
	if code >= 500 {
		return http.StatusBadGateway
	}
	return code
}

// Credential-bound MAC material stays server-side; credential replacement
// invalidates old envelopes without a session store or request-time query.
func anthropicThinkingAccountScope(account *Account, model string) string {
	if account == nil || !claude.IsAdaptiveThinkingModel(model) {
		return ""
	}
	credentials, _ := json.Marshal(account.Credentials)
	hash := sha256.New()
	_, _ = fmt.Fprintf(hash, "%d\x00%s\x00", account.ID, model)
	_, _ = hash.Write(credentials)
	return hex.EncodeToString(hash.Sum(nil))
}
