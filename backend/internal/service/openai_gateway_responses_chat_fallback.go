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
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

const OpenAIResponsesToolsUnsupportedReason GatewayFailureReason = "openai_responses_tools_unsupported"

const OpenAIResponsesToolsUnsupportedMessage = "The selected model requires a Responses-capable account for tool calls"

// forwardResponsesViaRawChatCompletions serves /v1/responses clients through an
// upstream that only supports /v1/chat/completions.
func (s *OpenAIGatewayService) forwardResponsesViaRawChatCompletions(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
) (*OpenAIForwardResult, error) {
	startTime := time.Now()

	// Keep the legacy Responses alias compatible with the native Responses
	// path before decoding into the typed bridge request. Otherwise
	// `max_tokens` is silently discarded by json.Unmarshal and the fallback
	// request loses the caller's output limit.
	if normalizedBody, changed, normalizeErr := normalizeOpenAIAPIKeyResponsesUnsupportedParamsBody(body); normalizeErr != nil {
		return nil, fmt.Errorf("normalize responses fallback parameters: %w", normalizeErr)
	} else if changed {
		body = normalizedBody
	}

	var responsesReq apicompat.ResponsesRequest
	if err := json.Unmarshal(body, &responsesReq); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{
				"type":    "invalid_request_error",
				"message": "Failed to parse request body",
			},
		})
		return nil, fmt.Errorf("parse responses request: %w", err)
	}
	originalModel := strings.TrimSpace(responsesReq.Model)
	if originalModel == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{
				"type":    "invalid_request_error",
				"message": "model is required",
			},
		})
		return nil, fmt.Errorf("missing model in request")
	}

	billingModel := resolveOpenAIForwardModel(account, originalModel, "")
	upstreamModel := normalizeOpenAIModelForUpstream(account, billingModel)
	if account.IsOpenAI() && openai.GPT63ModelID(upstreamModel) != "" {
		prepared, policyErr := prepareGPT63UpstreamRequest(ctx, account, upstreamModel, body)
		if policyErr != nil {
			writeGPT63RequestError(c, policyErr)
			return nil, policyErr
		}
		if !bytes.Equal(prepared, body) {
			responsesReq = apicompat.ResponsesRequest{}
			if err := json.Unmarshal(prepared, &responsesReq); err != nil {
				return nil, fmt.Errorf("parse prepared responses request: %w", err)
			}
			body = prepared
		}
	}

	clientStream := responsesReq.Stream
	serviceTier := extractOpenAIServiceTierFromBody(body)
	effectiveTools, err := apicompat.EffectiveResponsesTools(&responsesReq)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{
				"type":    "invalid_request_error",
				"message": err.Error(),
			},
		})
		return nil, fmt.Errorf("resolve responses tools: %w", err)
	}
	customTools := apicompat.CustomToolNames(effectiveTools)
	toolSearchDeclared := apicompat.HasToolSearchTool(effectiveTools)
	namespaceTools := apicompat.NamespaceToolNames(effectiveTools)

	chatReq, err := apicompat.ResponsesToChatCompletionsRequest(&responsesReq)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{
				"type":    "invalid_request_error",
				"message": err.Error(),
			},
		})
		return nil, fmt.Errorf("convert responses to chat completions: %w", err)
	}

	if err := validateGPT61SolRequestBody(body, originalModel, billingModel, upstreamModel); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{
			"type": "invalid_request_error", "message": err.Error(), "param": "reasoning.effort",
		}})
		return nil, err
	}
	reasoningEffort := extractOpenAIReasoningEffortFromBody(body, upstreamModel, billingModel, originalModel)
	if err := openai.ValidateGPT62ModelRequest(upstreamModel, optionalStringValue(reasoningEffort)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": err.Error()}})
		return nil, err
	}
	if len(effectiveTools) > 0 && openai.RequiresResponsesForToolCalls(upstreamModel) && s.accountRepo != nil {
		return nil, &UpstreamFailoverError{
			StatusCode:                http.StatusBadRequest,
			Scope:                     GatewayFailureScopeRequest,
			Reason:                    OpenAIResponsesToolsUnsupportedReason,
			NextAccountAction:         NextAccountRetry,
			SkipPoolSoftCooldown:      true,
			SkipSchedulePenalty:       true,
			SkipStickySessionEviction: true,
			SkipPromptCacheAvoidance:  true,
		}
	}
	if err := validateNewModelChatReasoningTools(upstreamModel, optionalStringValue(reasoningEffort), len(effectiveTools) > 0); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": err.Error()}})
		return nil, err
	}
	chatReq.Model = upstreamModel
	applyAIStudioChatHistorySignatures(account, chatReq)
	if clientStream {
		chatReq.StreamOptions = &apicompat.ChatStreamOptions{IncludeUsage: true}
	}

	chatBody, err := json.Marshal(chatReq)
	if err != nil {
		return nil, fmt.Errorf("marshal chat completions fallback request: %w", err)
	}
	if normalized, changed := NormalizeGLMOpenAIReasoningEffort(chatBody, upstreamModel); changed {
		chatBody = normalized
	}
	reasoningEffort = extractOpenAIReasoningEffortFromBody(chatBody, upstreamModel, billingModel, originalModel)
	chatBody, err = s.applyOpenAIFastPolicyToBody(ctx, account, upstreamModel, chatBody)
	if err != nil {
		writeGPT63RequestError(c, err)
		var blocked *OpenAIFastBlockedError
		if errors.As(err, &blocked) {
			writeOpenAIFastPolicyBlockedResponse(c, blocked)
		}
		return nil, err
	}
	optimizedBody, cacheCreationOptimization, optimizeErr := s.ApplyOpenAIPromptCacheCreationOptimizationBody(account, upstreamModel, chatBody)
	if optimizeErr != nil {
		return nil, optimizeErr
	}
	chatBody = optimizedBody
	if serviceTier == nil {
		serviceTier = extractOpenAIServiceTierFromBody(chatBody)
	}
	if account.IsOpenAIUpstreamStrongIsolationEnabled() {
		isolatedBody, isolated, isolationErr := applyOpenAIUpstreamStrongIsolationBody(chatBody, false)
		if isolationErr != nil {
			return nil, fmt.Errorf("apply upstream strong isolation: %w", isolationErr)
		}
		if isolated {
			chatBody = isolatedBody
		}
	}

	logger.L().Debug("openai responses: forwarding via raw chat completions",
		zap.Int64("account_id", account.ID),
		zap.String("original_model", originalModel),
		zap.String("billing_model", billingModel),
		zap.String("upstream_model", upstreamModel),
		zap.Bool("stream", clientStream),
	)

	apiKey := account.GetOpenAIProtocolAPIKey()
	if apiKey == "" {
		return nil, fmt.Errorf("account %d missing api_key", account.ID)
	}
	baseURL := account.GetOpenAIBaseURL()
	if baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	validatedURL, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid base_url: %w", err)
	}
	targetURL := buildOpenAIChatCompletionsURL(validatedURL)
	chatBody, err = normalizeStrictChatRequest(account, targetURL, chatBody)
	if err != nil {
		return nil, err
	}
	relayTierOverride := account.IsOpenAIIgnoreDefaultServiceTierDowngradeEnabled()

	trackAttempt := account != nil && account.Platform == PlatformOpenAI
	var attempt *OpenAIUpstreamAttempt
	attemptCtx := ctx
	if trackAttempt {
		attempt = newOpenAIUpstreamAttempt()
		attemptCtx = withOpenAIUpstreamAttempt(ctx, attempt)
	}
	upstreamCtx, releaseUpstreamCtx := openAIUpstreamRequestContext(attemptCtx, c)
	upstreamReq, err := http.NewRequestWithContext(upstreamCtx, http.MethodPost, targetURL, bytes.NewReader(chatBody))
	releaseUpstreamCtx()
	if err != nil {
		return nil, fmt.Errorf("build upstream request: %w", err)
	}
	if trackAttempt {
		trackOpenAIRequestBody(upstreamReq, upstreamCtx)
		applyOpenAIStableClientRequestID(upstreamReq, upstreamCtx)
	}
	profile := HTTPUpstreamProfileOpenAI
	if clientStream {
		profile = HTTPUpstreamProfileLongStream
	}
	upstreamReq = upstreamReq.WithContext(WithHTTPUpstreamProfile(upstreamReq.Context(), profile))
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("Authorization", "Bearer "+apiKey)
	if clientStream {
		upstreamReq.Header.Set("Accept", "text/event-stream")
	} else {
		upstreamReq.Header.Set("Accept", "application/json")
	}
	for key, values := range c.Request.Header {
		lowerKey := strings.ToLower(key)
		if openaiCCRawAllowedHeaders[lowerKey] {
			for _, v := range values {
				upstreamReq.Header.Add(key, v)
			}
		}
	}
	if customUA := account.GetOpenAIUserAgent(); customUA != "" {
		upstreamReq.Header.Set("user-agent", customUA)
	}
	// 账号级请求头覆写（仅 openai api_key 账号启用时生效）
	account.ApplyHeaderOverrides(upstreamReq.Header)
	if account.IsOpenAIUpstreamStrongIsolationEnabled() {
		applyOpenAIUpstreamStrongIsolationHeaders(upstreamReq)
	}

	proxyURL := ""
	if account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	resp, err := s.httpUpstream.DoWithTLS(upstreamReq, proxyURL, account.ID, account.Concurrency, s.resolveTLSProfile(account))
	if err != nil {
		if failoverErr := s.newOpenAIPoolRequestFailoverError(c, account, upstreamReq, err, false); failoverErr != nil {
			return nil, failoverErr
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
		c.JSON(http.StatusBadGateway, gin.H{
			"error": gin.H{
				"type":    "upstream_error",
				"message": "Upstream request failed",
			},
		})
		return nil, fmt.Errorf("upstream request failed: %s", safeErr)
	}
	if trackAttempt {
		attempt.markResponse(resp.StatusCode, strings.TrimSpace(resp.Header.Get("x-request-id")))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(respBody))

		upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
		upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
		if cacheCreationOptimization.Applied && isOpenAIPromptCacheCreationOptimizationUnsupportedError(resp.StatusCode, upstreamMsg, respBody) {
			s.RecordOpenAIPromptCacheCreationOptimizationUnsupported(account, cacheCreationOptimization.CompatibilityScope)
			logger.L().Info("openai responses chat fallback: cache creation optimization unsupported, retrying with the account default request policy",
				zap.Int64("account_id", account.ID),
				zap.Int("upstream_status", resp.StatusCode),
			)
			return s.forwardResponsesViaRawChatCompletions(ctx, c, openAIPromptCacheCreationOptimizationFallbackAccount(account), body)
		}
		if s.shouldFailoverOpenAIAccountResponse(ctx, account, resp.StatusCode, upstreamMsg, respBody) {
			upstreamDetail := ""
			if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
				maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
				if maxBytes <= 0 {
					maxBytes = 2048
				}
				upstreamDetail = truncateString(string(respBody), maxBytes)
			}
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
				Detail:             upstreamDetail,
			})
			s.handleOpenAIAccountUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, upstreamModel)
			decision := s.classifyOpenAIPoolFailover(ctx, account, resp.StatusCode, upstreamMsg, respBody)
			return nil, annotateOpenAIAttemptFailover(upstreamReq, &UpstreamFailoverError{
				StatusCode:             resp.StatusCode,
				ResponseBody:           respBody,
				RetryableOnSameAccount: decision.RetryableOnSameAccount,
				RetryRuleKey:           decision.RetryRuleKey,
				RetryRuleLimit:         decision.RetryRuleLimit,
				SkipPoolSoftCooldown:   decision.SkipSoftCooldown,
			})
		}
		return s.handleErrorResponse(ctx, resp, c, account, chatBody, billingModel)
	}

	attemptCtx = withOpenAICacheCreationServiceTier(attemptCtx, account, openAICacheCreationServiceTier(serviceTier))
	var result *OpenAIForwardResult
	var forwardErr error
	if clientStream {
		result, forwardErr = s.streamChatCompletionsAsResponses(attemptCtx, c, resp, account, originalModel, billingModel, upstreamModel, reasoningEffort, serviceTier, customTools, toolSearchDeclared, namespaceTools, startTime, apicompat.FunctionToolNames(effectiveTools))
	} else {
		result, forwardErr = s.bufferChatCompletionsAsResponses(attemptCtx, c, resp, account, originalModel, billingModel, upstreamModel, reasoningEffort, serviceTier, customTools, toolSearchDeclared, namespaceTools, startTime, apicompat.FunctionToolNames(effectiveTools))
	}
	if result != nil && trackAttempt {
		result.AttemptID = attempt.ID
		result.UpstreamRequestBodyStarted = OpenAIUpstreamAttemptBodyStarted(attemptCtx)
	}
	if result != nil && relayTierOverride {
		result.ServiceTier = extractOpenAIServiceTierFromBody(chatBody)
	}
	return result, forwardErr
}

func applyAIStudioChatHistorySignatures(account *Account, request *apicompat.ChatCompletionsRequest) {
	if account == nil || account.Type != AccountTypeAPIKey {
		return
	}
	target, err := url.Parse(account.GetOpenAIBaseURL())
	if err != nil || !strings.EqualFold(target.Scheme, "https") || target.User != nil ||
		!strings.EqualFold(target.Hostname(), "generativelanguage.googleapis.com") ||
		target.Port() != "" && target.Port() != "443" {
		return
	}
	for i := range request.Messages {
		message := &request.Messages[i]
		if message.Role != "assistant" {
			continue
		}
		for j := range message.ToolCalls {
			call := &message.ToolCalls[j]
			if len(call.ExtraContent) == 0 {
				call.ExtraContent = json.RawMessage(`{"google":{"thought_signature":"` + geminiDummyThoughtSignature + `"}}`)
			}
		}
	}
}

func (s *OpenAIGatewayService) bufferChatCompletionsAsResponses(
	ctx context.Context,
	c *gin.Context,
	resp *http.Response,
	account *Account,
	originalModel string,
	billingModel string,
	upstreamModel string,
	reasoningEffort *string,
	serviceTier *string,
	customTools map[string]bool,
	toolSearchDeclared bool,
	namespaceTools map[string]apicompat.NamespacedToolName,
	startTime time.Time,
	functionTools ...map[string]bool,
) (*OpenAIForwardResult, error) {
	requestID := resp.Header.Get("x-request-id")
	respBody, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		if !errors.Is(err, ErrUpstreamResponseBodyTooLarge) {
			c.JSON(http.StatusBadGateway, gin.H{
				"error": gin.H{
					"type":    "api_error",
					"message": "Failed to read upstream response",
				},
			})
		}
		return nil, fmt.Errorf("read upstream body: %w", err)
	}
	if failoverErr := s.newOpenAIPoolEmbeddedFailoverError(ctx, c, account, resp, respBody, upstreamModel, false); failoverErr != nil {
		return nil, failoverErr
	}

	var ccResp apicompat.ChatCompletionsResponse
	if !isOpenAIChatCompletionsSuccessPayload(respBody) {
		c.JSON(http.StatusBadGateway, gin.H{
			"error": gin.H{
				"type":    "upstream_error",
				"message": safeUpstreamErrorMessage,
			},
		})
		return nil, errors.New("invalid upstream chat completions response")
	}
	if err := json.Unmarshal(respBody, &ccResp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"error": gin.H{
				"type":    "api_error",
				"message": "Failed to parse upstream response",
			},
		})
		return nil, fmt.Errorf("parse chat completions response: %w", err)
	}
	if err := apicompat.ValidateChatToolCalls(&ccResp, customTools, toolSearchDeclared, namespaceTools, functionTools...); err != nil {
		writeResponsesError(c, http.StatusBadGateway, "upstream_error", "Invalid tool arguments from upstream")
		return nil, err
	}
	responsesResp := apicompat.ChatCompletionsResponseToResponses(&ccResp, originalModel, customTools, toolSearchDeclared, namespaceTools, functionTools...)
	if account.IsOpenAIIgnoreDefaultServiceTierDowngradeEnabled() {
		upstreamResponseModelObserverFromContext(c).observeOpenAIServiceTier(ccResp.ServiceTier, false)
	}
	if IsOpenAIResponsesHealthProbe(c) {
		responsesBody, err := json.Marshal(responsesResp)
		if err != nil {
			return nil, fmt.Errorf("marshal responses fallback response: %w", err)
		}
		if failoverErr := newOpenAIHealthProbeEmptyFailoverError(c, account, resp, responsesBody); failoverErr != nil {
			return nil, failoverErr
		}
	}

	usage := OpenAIUsage{}
	if parsed, ok := extractOpenAIUsageFromJSONBytes(respBody); ok {
		usage = parsed
	}
	if responsesResp != nil && responsesResp.Usage != nil {
		responsesResp.Usage = cloneOpenAIResponsesUsage(responsesResp.Usage)
		normalizeOpenAIResponsesUsageForDownstreamWithMarkup(
			responsesResp.Usage,
			openAIDownstreamCacheUsageModeForContext(ctx, account, upstreamModel),
			s.openAIDownstreamCacheMarkupPolicyForContext(ctx, account, upstreamModel, originalModel),
			ccResp.ServiceTier,
		)
	}

	if s.responseHeaderFilter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	}
	c.JSON(http.StatusOK, responsesResp)

	return &OpenAIForwardResult{
		RequestID:         requestID,
		Usage:             usage,
		Model:             originalModel,
		BillingModel:      billingModel,
		UpstreamModel:     upstreamModel,
		ReasoningEffort:   reasoningEffort,
		ServiceTier:       serviceTier,
		Stream:            false,
		TerminalEventType: openAIResponseStatusTerminalEventType(responsesResp.Status),
		Duration:          time.Since(startTime),
	}, nil
}

func (s *OpenAIGatewayService) streamChatCompletionsAsResponses(
	ctx context.Context,
	c *gin.Context,
	resp *http.Response,
	account *Account,
	originalModel string,
	billingModel string,
	upstreamModel string,
	reasoningEffort *string,
	serviceTier *string,
	customTools map[string]bool,
	toolSearchDeclared bool,
	namespaceTools map[string]apicompat.NamespacedToolName,
	startTime time.Time,
	functionTools ...map[string]bool,
) (result *OpenAIForwardResult, forwardErr error) {
	requestID := resp.Header.Get("x-request-id")
	downstreamCacheUsageMode := openAIDownstreamCacheUsageModeForContext(ctx, account, upstreamModel)
	downstreamCacheMarkup := s.openAIDownstreamCacheMarkupPolicyForContext(ctx, account, upstreamModel, originalModel)
	headersWritten := false
	writeStreamHeaders := func() {
		if headersWritten {
			return
		}
		headersWritten = true
		if s.responseHeaderFilter != nil {
			responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
		}
		c.Writer.Header().Set("Content-Type", "text/event-stream")
		c.Writer.Header().Set("Cache-Control", "no-cache")
		c.Writer.Header().Set("Connection", "keep-alive")
		c.Writer.Header().Set("X-Accel-Buffering", "no")
		c.Writer.WriteHeader(http.StatusOK)
	}

	state := apicompat.NewChatCompletionsToResponsesStreamState(originalModel)
	state.CustomTools = customTools
	if len(functionTools) > 0 {
		state.FunctionTools = functionTools[0]
	}
	state.ToolSearchDeclared = toolSearchDeclared
	state.NamespaceTools = namespaceTools
	var usage OpenAIUsage
	var firstTokenMs *int
	clientDisconnected := false
	defer func() {
		if result != nil {
			result.ClientDisconnect = clientDisconnected
			if forwardErr != nil {
				result.TerminalEventType = "error"
			}
		}
		if forwardErr == nil || clientDisconnected {
			return
		}
		if !headersWritten {
			writeResponsesError(c, http.StatusBadGateway, "upstream_error", "Upstream chat stream failed or ended before completion")
			return
		}
		payload, _ := json.Marshal(gin.H{"type": "response.failed", "sequence_number": state.SequenceNumber, "response": gin.H{"id": state.ResponseID, "model": originalModel, "object": "response", "created_at": state.Created, "status": "failed", "output": []any{}, "error": gin.H{"code": "upstream_error", "message": "Upstream chat stream failed or ended before completion"}}})
		_, _ = fmt.Fprintf(c.Writer, "event: response.failed\ndata: %s\n\n", payload)
		c.Writer.Flush()
	}()
	sawDone := false
	streamInvalid := false

	writeEvents := func(events []apicompat.ResponsesStreamEvent) {
		if clientDisconnected || len(events) == 0 {
			return
		}
		writeStreamHeaders()
		for _, event := range events {
			sse, err := apicompat.ResponsesEventToSSE(event)
			if err != nil {
				logger.L().Warn("openai responses chat fallback: failed to marshal stream event",
					zap.Error(err),
					zap.String("request_id", requestID),
				)
				continue
			}
			if _, err := fmt.Fprint(c.Writer, sse); err != nil {
				clientDisconnected = true
				logger.L().Debug("openai responses chat fallback: client disconnected, continuing to drain upstream for billing",
					zap.Error(err),
					zap.String("request_id", requestID),
				)
				return
			}
		}
		c.Writer.Flush()
	}

	scanner := bufio.NewScanner(resp.Body)
	maxLineSize := defaultMaxLineSize
	if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
		maxLineSize = s.cfg.Gateway.MaxLineSize
	}
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineSize)

	pump := newAnthropicNativeLinePump(scanner, s.anthropicNativeStreamInterval())
	defer pump.stop()
	defer resp.Body.Close()
	var scanErr error
	observedTier := ""
	observeTier := account.IsOpenAIIgnoreDefaultServiceTierDowngradeEnabled()
	for {
		line, err := pump.next()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				scanErr = err
			}
			break
		}
		payload, ok := extractOpenAISSEDataLine(line)
		if !ok {
			continue
		}
		payload = strings.TrimSpace(payload)
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			sawDone = true
			break
		}

		if u := extractCCStreamUsage(payload); u != nil {
			usage = *u
		}

		var chunk apicompat.ChatCompletionsChunk
		if !isOpenAIChatCompletionsSuccessPayload([]byte(payload)) {
			streamInvalid = true
			continue
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			streamInvalid = true
			logger.L().Warn("openai responses chat fallback: failed to parse chat stream chunk",
				zap.Error(err),
				zap.String("request_id", requestID),
			)
			continue
		}
		if observeTier && strings.TrimSpace(chunk.ServiceTier) != "" && (chunk.Usage != nil || slices.ContainsFunc(chunk.Choices, func(choice apicompat.ChatChunkChoice) bool {
			return choice.FinishReason != nil && *choice.FinishReason != ""
		})) {
			observedTier = chunk.ServiceTier
		}
		if firstTokenMs == nil && !isOpenAIChatUsageOnlyStreamChunk(payload) && chatChunkStartsResponsesOutput(&chunk) {
			ms := int(time.Since(startTime).Milliseconds())
			firstTokenMs = &ms
		}
		writeEvents(apicompat.ChatCompletionsChunkToResponsesEvents(&chunk, state))
	}

	if err := scanErr; err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			logger.L().Warn("openai responses chat fallback: stream read error",
				zap.Error(err),
				zap.String("request_id", requestID),
			)
		}
		return &OpenAIForwardResult{
			RequestID:       requestID,
			Usage:           usage,
			Model:           originalModel,
			BillingModel:    billingModel,
			UpstreamModel:   upstreamModel,
			ReasoningEffort: reasoningEffort,
			ServiceTier:     serviceTier,
			Stream:          true,
			Duration:        time.Since(startTime),
			FirstTokenMs:    firstTokenMs,
		}, fmt.Errorf("stream usage incomplete: %w", err)
	}

	if streamInvalid || (!sawDone && strings.TrimSpace(state.FinishReason) == "") {
		return &OpenAIForwardResult{
			RequestID: requestID, Usage: usage, Model: originalModel, BillingModel: billingModel,
			UpstreamModel: upstreamModel, ReasoningEffort: reasoningEffort, ServiceTier: serviceTier,
			Stream: true, Duration: time.Since(startTime), FirstTokenMs: firstTokenMs,
		}, errors.New("upstream chat stream ended before a terminal event")
	}
	if err := state.ValidateToolCallArguments(); err != nil {
		return &OpenAIForwardResult{RequestID: requestID, Usage: usage, Model: originalModel, BillingModel: billingModel, UpstreamModel: upstreamModel, Stream: true, Duration: time.Since(startTime), FirstTokenMs: firstTokenMs}, fmt.Errorf("invalid tool call arguments from upstream: %w", err)
	}

	finalEvents := apicompat.FinalizeChatCompletionsResponsesStream(state)
	if observeTier {
		upstreamResponseModelObserverFromContext(c).observeOpenAIServiceTier(observedTier, false)
	}
	terminalEventType := ""
	for i := range finalEvents {
		event := &finalEvents[i]
		if isOpenAICompatResponsesTerminalEvent(event.Type) {
			terminalEventType = event.Type
		}
		normalizeOpenAIResponsesStreamEventForDownstreamWithMarkup(event, downstreamCacheUsageMode, downstreamCacheMarkup, openAICacheCreationServiceTier(serviceTier))
	}
	writeEvents(finalEvents)
	if !clientDisconnected {
		writeStreamHeaders()
		if _, err := fmt.Fprint(c.Writer, "data: [DONE]\n\n"); err != nil {
			clientDisconnected = true
		}
		if !clientDisconnected {
			c.Writer.Flush()
		}
	}
	return &OpenAIForwardResult{
		RequestID:         requestID,
		Usage:             usage,
		Model:             originalModel,
		BillingModel:      billingModel,
		UpstreamModel:     upstreamModel,
		ReasoningEffort:   reasoningEffort,
		ServiceTier:       serviceTier,
		Stream:            true,
		TerminalEventType: terminalEventType,
		ClientDisconnect:  clientDisconnected,
		Duration:          time.Since(startTime),
		FirstTokenMs:      firstTokenMs,
	}, nil
}

func chatChunkStartsResponsesOutput(chunk *apicompat.ChatCompletionsChunk) bool {
	if chunk == nil {
		return false
	}
	for _, choice := range chunk.Choices {
		if choice.Delta.Content != nil || choice.Delta.ReasoningContent != nil || choice.Delta.Reasoning != nil || len(choice.Delta.ToolCalls) > 0 {
			return true
		}
	}
	return false
}
