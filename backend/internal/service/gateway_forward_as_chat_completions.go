package service

import (
	"bufio"
	"bytes"
	"context"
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
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

func addChatCompletionsAutoCache(body []byte, policy *apicompat.AnthropicCacheControl) []byte {
	_, messages, tools, system := collectCacheControlPaths(body)
	if len(messages)+len(tools)+len(system) >= maxCacheControlBlocks {
		return body
	}
	if policy.TTL == cacheTTLTarget1h {
		for _, paths := range [][]string{tools, system, messages} {
			for _, path := range paths {
				if gjson.GetBytes(body, path+".ttl").String() != cacheTTLTarget1h {
					return body
				}
			}
		}
	}
	if updated, ok := setJSONValueBytes(body, "cache_control", policy); ok {
		return updated
	}
	return body
}

// ForwardAsChatCompletions accepts an OpenAI Chat Completions API request body,
// converts it to Anthropic Messages format (chained via Responses format),
// forwards to the Anthropic upstream, and converts the response back to Chat
// Completions format. This enables Chat Completions clients to access Anthropic
// models through Anthropic platform groups.
func (s *GatewayService) ForwardAsChatCompletions(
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

	// 1. Parse Chat Completions request
	var ccReq apicompat.ChatCompletionsRequest
	if err := json.Unmarshal(body, &ccReq); err != nil {
		return nil, fmt.Errorf("parse chat completions request: %w", err)
	}
	originalModel := ccReq.Model
	clientStream := ccReq.Stream
	includeUsage := ccReq.StreamOptions != nil && ccReq.StreamOptions.IncludeUsage

	// 4. Model mapping
	mappedModel := originalModel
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
	ccReq.Model = mappedModel
	thinkingScope := anthropicThinkingAccountScope(account, mappedModel)
	ccReq.ThinkingScope = thinkingScope
	if err := validateNewModelChatReasoningTools(mappedModel, ccReq.ReasoningEffort, len(ccReq.Tools) > 0); err != nil {
		writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, err
	}

	// 2. Convert CC → Responses → Anthropic (chained conversion)
	responsesReq, err := chatCompletionsToResponses(s.cfg, &ccReq)
	if err != nil {
		return nil, fmt.Errorf("convert chat completions to responses: %w", err)
	}
	responsesReq.ThinkingScope = thinkingScope

	anthropicReq, err := apicompat.ResponsesToAnthropicRequest(responsesReq)
	if err != nil {
		return nil, fmt.Errorf("convert responses to anthropic: %w", err)
	}

	// 3. Force upstream streaming
	anthropicReq.Stream = true
	reqStream := true

	anthropicReq.Model = mappedModel
	var autoCache *apicompat.AnthropicCacheControl
	if account.IsAnthropic() && account.Type == AccountTypeAPIKey && !account.IsShadow() &&
		strings.HasPrefix(strings.ToLower(lastOpenAIModelSegment(mappedModel)), "claude-") {
		if field := gjson.GetBytes(body, "cache_control"); field.IsObject() &&
			strings.TrimRight(getAnthropicGatewayBaseURL(account), "/") == "https://api.anthropic.com" {
			var policy apicompat.AnthropicCacheControl
			if json.Unmarshal([]byte(field.Raw), &policy) == nil && policy.Type == "ephemeral" &&
				(policy.TTL == "" || policy.TTL == "5m" || policy.TTL == "1h") {
				autoCache = &policy
			}
		}
	}

	logger.L().Debug("gateway forward_as_chat_completions: model mapping applied",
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

	// 6. Apply Claude Code mimicry for OAuth accounts.
	// Chat Completions 协议进来的请求永远不是 Claude Code 客户端，所以对 OAuth 账号
	// 必须完整执行 /v1/messages 主路径上的伪装链路（system 重写 + normalize + metadata 注入），
	// 否则会被 Anthropic 判为第三方应用并扣 extra usage。
	// 见 applyClaudeCodeOAuthMimicryToBody 的 godoc。
	isClaudeCode := false
	shouldMimicClaudeCode := shouldApplyClaudeCodeOAuthMimicry(account, isClaudeCode)

	if shouldMimicClaudeCode {
		anthropicBody = s.applyClaudeCodeOAuthMimicryToBody(ctx, c, account, anthropicBody, anthropicReq.System, mappedModel)
	}

	anthropicBody = withChatCompletionsMetadataUserID(body, anthropicBody)
	if account.Platform == PlatformAnthropic && account.Type == AccountTypeAPIKey && strings.HasPrefix(strings.ToLower(lastOpenAIModelSegment(mappedModel)), "claude-") {
		anthropicBody = withClaudeChatSessionFallback(c, anthropicBody)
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
	if autoCache != nil {
		anthropicBody = addChatCompletionsAutoCache(anthropicBody, autoCache)
	}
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
		writeGatewayCCError(c, http.StatusBadGateway, "server_error", "Upstream request failed")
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

		if failoverErr, ok := s.maybeAnthropicPoolClientErrorFailover(ctx, resp, c, account, mappedModel, "[Anthropic ChatCompletions Compat]", false); ok {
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

		writeGatewayCCError(c, mapUpstreamStatusCode(resp.StatusCode), "server_error", safeUpstreamErrorMessage)
		return nil, fmt.Errorf("upstream error: %d %s", resp.StatusCode, upstreamMsg)
	}

	// 13. Extract reasoning effort from CC request body
	reasoningEffort := extractCCReasoningEffortFromBody(body)

	// 14. Handle normal response
	// Read Anthropic SSE → convert to Responses events → convert to CC format
	var result *ForwardResult
	var handleErr error
	if clientStream {
		result, handleErr = s.handleCCStreamingFromAnthropic(resp, c, originalModel, mappedModel, reasoningEffort, startTime, includeUsage, thinkingScope)
	} else {
		result, handleErr = s.handleCCBufferedFromAnthropic(resp, c, originalModel, mappedModel, reasoningEffort, startTime, thinkingScope)
	}
	if handleErr == nil && result != nil && !result.ClientDisconnect && !result.FailedOutcome && s.rateLimitService != nil && account.IsAnthropicOAuthOrSetupToken() {
		s.rateLimitService.samplePassiveUsageFromHeaders(ctx, account, resp.Header)
	}

	return result, handleErr
}

// extractCCReasoningEffortFromBody reads reasoning effort from a Chat Completions
// request body. It checks both nested (reasoning.effort) and flat (reasoning_effort)
// formats used by OpenAI-compatible clients.
func extractCCReasoningEffortFromBody(body []byte) *string {
	raw := strings.TrimSpace(gjson.GetBytes(body, "reasoning.effort").String())
	if raw == "" {
		raw = strings.TrimSpace(gjson.GetBytes(body, "reasoning_effort").String())
	}
	if raw == "" {
		return nil
	}
	normalized := normalizeOpenAIReasoningEffort(raw)
	if normalized == "" {
		return nil
	}
	return &normalized
}

// handleCCBufferedFromAnthropic reads Anthropic SSE events, assembles the full
// response, then converts Anthropic → Responses → Chat Completions.
func (s *GatewayService) handleCCBufferedFromAnthropic(
	resp *http.Response,
	c *gin.Context,
	originalModel string,
	mappedModel string,
	reasoningEffort *string,
	startTime time.Time,
	thinkingScopes ...string,
) (*ForwardResult, error) {
	thinkingScope := ""
	if len(thinkingScopes) > 0 {
		thinkingScope = thinkingScopes[0]
	}
	requestID := resp.Header.Get("x-request-id")

	scanner := bufio.NewScanner(resp.Body)
	maxLineSize := defaultMaxLineSize
	if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
		maxLineSize = s.cfg.Gateway.MaxLineSize
	}
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineSize)

	var finalResp *apicompat.AnthropicResponse
	var usage ClaudeUsage
	sawMessageStop := false
	invalidStream := false

	for scanner.Scan() {
		line := scanner.Text()
		if _, ok := extractOpenAISSEEventLine(line); !ok {
			continue
		}

		if !scanner.Scan() {
			invalidStream = true
			break
		}
		dataLine := scanner.Text()
		payload, ok := extractOpenAISSEDataLine(dataLine)
		if !ok {
			invalidStream = true
			continue
		}

		if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
			observer.ObserveAnthropic([]byte(payload))
		}
		var event apicompat.AnthropicStreamEvent
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			invalidStream = true
			continue
		}
		if event.Type == "message_stop" {
			sawMessageStop = true
		}

		// message_start carries the initial response structure and cache usage
		if event.Type == "message_start" && event.Message != nil {
			finalResp = event.Message
			mergeAnthropicUsage(&usage, event.Message.Usage)
		}

		// message_delta carries final usage and stop_reason
		if event.Type == "message_delta" {
			if event.Usage != nil {
				mergeAnthropicUsage(&usage, *event.Usage)
			}
			if event.Delta != nil && event.Delta.StopReason != "" && finalResp != nil {
				finalResp.StopReason = apicompat.AnthropicStopReasonPtr(event.Delta.StopReason)
			}
		}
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
				case "input_json_delta":
					finalResp.Content[idx].Input = appendRawJSON(finalResp.Content[idx].Input, event.Delta.PartialJSON)
				}
			}
		}
	}

	if err := scanner.Err(); err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			logger.L().Warn("forward_as_cc buffered: read error",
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

	// Chain: Anthropic → Responses → Chat Completions
	responsesResp := apicompat.AnthropicToResponsesResponse(finalResp, thinkingScope)
	ccResp := apicompat.ResponsesToChatCompletionsWithAnthropicThinking(responsesResp, originalModel, thinkingScope)

	if s.responseHeaderFilter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	}
	c.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	// Marshal then bytes-replace so tool name mapping is reversed at byte level
	// (parity with Parrot non-stream flow that marshals → restore → emit).
	if respBytes, err := json.Marshal(ccResp); err == nil {
		respBytes = reverseToolNamesIfPresent(c, respBytes)
		c.Data(http.StatusOK, "application/json; charset=utf-8", respBytes)
	} else {
		c.JSON(http.StatusOK, ccResp)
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

// handleCCStreamingFromAnthropic reads Anthropic SSE events, converts each
// to Responses events, then to Chat Completions chunks, and writes them.
func (s *GatewayService) handleCCStreamingFromAnthropic(
	resp *http.Response,
	c *gin.Context,
	originalModel string,
	mappedModel string,
	reasoningEffort *string,
	startTime time.Time,
	includeUsage bool,
	thinkingScopes ...string,
) (*ForwardResult, error) {
	thinkingScope := ""
	if len(thinkingScopes) > 0 {
		thinkingScope = thinkingScopes[0]
	}
	requestID := resp.Header.Get("x-request-id")

	if s.responseHeaderFilter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	}
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)

	// Use Anthropic→Responses state machine, then convert Responses→CC
	anthState := apicompat.NewAnthropicEventToResponsesState()
	anthState.Model = originalModel
	anthState.PreserveThinkingSignatures = thinkingScope != ""
	anthState.ThinkingScope = thinkingScope
	ccState := apicompat.NewResponsesEventToChatState()
	ccState.Model = originalModel
	ccState.IncludeUsage = includeUsage
	ccState.AnthropicThinkingScope = thinkingScope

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
			FailedOutcome:                 !clientDisconnected && anthState.StopReason == "max_tokens",
		}
	}

	writeChunk := func(chunk apicompat.ChatCompletionsChunk) bool {
		if gatewayCompatClientContext(c).Err() != nil {
			markDisconnected()
		}
		if clientDisconnected {
			return false
		}
		sse, err := apicompat.ChatChunkToSSE(chunk)
		if err != nil {
			return false
		}
		// Reverse tool name mapping: fake → real, per-chunk bytes.Replace.
		// c 可能持有请求侧注入的 ToolNameRewrite；无则仅做静态前缀还原。
		out := string(reverseToolNamesIfPresent(c, []byte(sse)))
		if _, err := fmt.Fprint(c.Writer, out); err != nil {
			markDisconnected()
			return false
		}
		return false
	}

	processAnthropicEvent := func(event *apicompat.AnthropicStreamEvent) bool {
		if event.Type == "ping" {
			if clientDisconnected {
				return false
			}
			if _, err := fmt.Fprint(c.Writer, ": ping\n\n"); err != nil {
				markDisconnected()
				return false
			}
			c.Writer.Flush()
			return false
		}

		// Extract usage from message_delta
		if event.Type == "message_delta" && event.Usage != nil {
			mergeAnthropicUsage(&usage, *event.Usage)
		}
		// Also capture usage from message_start (carries cache fields)
		if event.Type == "message_start" && event.Message != nil {
			mergeAnthropicUsage(&usage, event.Message.Usage)
		}

		// Chain: Anthropic event → Responses events → CC chunks
		normalizeAnthropicEventUsageForResponses(event, usage)
		syncAnthropicResponsesUsage(anthState, usage)
		responsesEvents := apicompat.AnthropicEventToResponsesEvents(event, anthState)
		for _, resEvt := range responsesEvents {
			ccChunks := apicompat.ResponsesEventToChatChunks(&resEvt, ccState)
			for _, chunk := range ccChunks {
				if disconnected := writeChunk(chunk); disconnected {
					return true
				}
			}
		}
		if !clientDisconnected {
			c.Writer.Flush()
		}
		return false
	}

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
		if event.Type == "message_stop" && !anthState.CreatedSent {
			invalidStream = true
			break
		}
		if firstChunk && anthropicCompatStartsRealOutput(&event) {
			firstChunk = false
			ms := int(time.Since(startTime).Milliseconds())
			firstTokenMs = &ms
		}
		toolNames.forward(&event, processAnthropicEvent)
		if anthState.CompletedSent {
			break
		}
	}

	if err := readErr; err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			logger.L().Warn("forward_as_cc stream: read error",
				zap.Error(err),
				zap.String("request_id", requestID),
			)
		}
		if !clientDisconnected {
			writeSafeGatewayStreamFailure(c, false)
		}
		result := resultWithUsage()
		result.FailedOutcome = !clientDisconnected
		return result, fmt.Errorf("read upstream stream: %w", err)
	}

	if invalidStream || !anthState.CompletedSent {
		if !clientDisconnected {
			writeSafeGatewayStreamFailure(c, false)
		}
		result := resultWithUsage()
		result.FailedOutcome = !clientDisconnected
		return result, errors.New("upstream stream ended without a valid message_stop")
	}

	if clientDisconnected {
		return resultWithUsage(), nil
	}
	finalCCChunks := apicompat.FinalizeResponsesChatStream(ccState)
	for _, chunk := range finalCCChunks {
		if writeChunk(chunk) {
			return resultWithUsage(), nil
		}
	}

	if clientDisconnected || gatewayCompatClientContext(c).Err() != nil {
		clientDisconnected = true
		return resultWithUsage(), nil
	}
	// Write [DONE] marker
	if _, err := fmt.Fprint(c.Writer, "data: [DONE]\n\n"); err != nil {
		clientDisconnected = true
		return resultWithUsage(), nil
	}
	c.Writer.Flush()

	return resultWithUsage(), nil
}

// writeGatewayCCError writes an error in OpenAI Chat Completions format for
// the Anthropic-upstream CC forwarding path.
func writeGatewayCCError(c *gin.Context, statusCode int, errType, message string) {
	MarkResponseCommitted(c)
	if WriteGatewayCommittedError(c, "chat", errType, message) {
		return
	}
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	})
}
