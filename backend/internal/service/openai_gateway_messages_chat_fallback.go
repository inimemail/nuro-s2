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
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// forwardAnthropicViaRawChatCompletions serves /v1/messages clients through an
// OpenAI-compatible upstream that only supports /v1/chat/completions.
func (s *OpenAIGatewayService) forwardAnthropicViaRawChatCompletions(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	defaultMappedModel string,
) (*OpenAIForwardResult, error) {
	beginUpstreamResponseModelObservation(c)
	startTime := time.Now()

	var anthropicReq apicompat.AnthropicRequest
	if err := json.Unmarshal(body, &anthropicReq); err != nil {
		writeAnthropicError(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
		return nil, fmt.Errorf("parse anthropic request: %w", err)
	}
	originalModel := strings.TrimSpace(anthropicReq.Model)
	if originalModel == "" {
		writeAnthropicError(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return nil, fmt.Errorf("missing model in request")
	}
	applyOpenAICompatModelNormalization(&anthropicReq)
	clientStream := anthropicReq.Stream

	billingModel := resolveOpenAIForwardModel(account, anthropicReq.Model, defaultMappedModel)
	upstreamModel := normalizeOpenAIModelForUpstream(account, billingModel)
	if err := validateGPT61SolRequestBody(body, originalModel, billingModel, upstreamModel); err != nil {
		writeAnthropicError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, err
	}
	anthropicReq.Model = upstreamModel
	responsesReq, err := apicompat.AnthropicToResponsesForChatCompletionsWithMinOutputTokens(&anthropicReq, configuredMinOutputTokens(s.cfg))
	if err != nil {
		writeAnthropicError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, fmt.Errorf("convert anthropic to responses: %w", err)
	}

	responsesReq.Model = upstreamModel
	if responsesReq.Reasoning != nil {
		responsesReq.Reasoning.Effort = openAICompatAnthropicReasoningEffort(&anthropicReq, upstreamModel, responsesReq.Reasoning.Effort)
	}
	customTools := apicompat.CustomToolNames(responsesReq.Tools)
	toolSearchDeclared := apicompat.HasToolSearchTool(responsesReq.Tools)
	namespaceTools := apicompat.NamespaceToolNames(responsesReq.Tools)

	chatReq, err := apicompat.ResponsesToChatCompletionsRequest(responsesReq)
	if err != nil {
		writeAnthropicError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, fmt.Errorf("convert responses to chat completions: %w", err)
	}
	if err := validateNewModelChatReasoningTools(upstreamModel, chatReq.ReasoningEffort, len(chatReq.Tools) > 0); err != nil {
		writeAnthropicError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, err
	}
	chatReq.Stream = clientStream
	if clientStream {
		chatReq.StreamOptions = &apicompat.ChatStreamOptions{IncludeUsage: true}
	}

	convertedEffort := chatReq.ReasoningEffort
	reasoningEffort := &convertedEffort
	serviceTier := extractOpenAIServiceTierFromBody(body)

	chatBody, err := json.Marshal(chatReq)
	if err != nil {
		return nil, fmt.Errorf("marshal chat completions request: %w", err)
	}
	if account.IsOpenAI() && openai.GPT63ModelID(upstreamModel) != "" {
		chatBody, err = prepareGPT63UpstreamRequest(ctx, account, upstreamModel, chatBody)
		if err != nil {
			writeGPT63RequestError(c, err)
			return nil, err
		}
		reasoningEffort = extractOpenAIReasoningEffortFromBody(chatBody, upstreamModel)
	}
	if normalizedBody, normalized := NormalizeGLMOpenAIReasoningEffort(chatBody, upstreamModel); normalized {
		chatBody = normalizedBody
	}
	optimizedBody, cacheCreationOptimization, optimizeErr := s.ApplyOpenAIPromptCacheCreationOptimizationBody(account, upstreamModel, chatBody)
	if optimizeErr != nil {
		return nil, optimizeErr
	}
	chatBody = optimizedBody
	if account.IsOpenAIUpstreamStrongIsolationEnabled() {
		isolatedBody, isolated, isolationErr := applyOpenAIUpstreamStrongIsolationBody(chatBody, false)
		if isolationErr != nil {
			return nil, fmt.Errorf("apply upstream strong isolation: %w", isolationErr)
		}
		if isolated {
			chatBody = isolatedBody
		}
	}

	logger.L().Debug("openai messages: forwarding via raw chat completions",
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

	trackAttempt := account != nil && account.Platform == PlatformOpenAI
	var attempt *OpenAIUpstreamAttempt
	attemptCtx := ctx
	if trackAttempt {
		attempt = newOpenAIUpstreamAttempt()
		attemptCtx = withOpenAIUpstreamAttempt(ctx, attempt)
	}
	upstreamCtx, releaseUpstreamCtx := detachUpstreamContext(attemptCtx)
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
	if c != nil && c.Request != nil {
		for key, values := range c.Request.Header {
			lowerKey := strings.ToLower(key)
			if openaiCCRawAllowedHeaders[lowerKey] {
				for _, v := range values {
					upstreamReq.Header.Add(key, v)
				}
			}
		}
	}
	if customUA := account.GetOpenAIUserAgent(); customUA != "" {
		upstreamReq.Header.Set("user-agent", customUA)
	}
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
		transportErr := annotateOpenAIUpstreamError(upstreamReq, s.handleOpenAIUpstreamTransportError(attemptCtx, c, account, err, false))
		return nil, transportErr
	}
	if trackAttempt {
		attempt.markResponse(resp.StatusCode, strings.TrimSpace(firstNonEmptyString(resp.Header.Get("x-request-id"), resp.Header.Get("request-id"))))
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
			logger.L().Info("openai messages chat fallback: cache creation optimization unsupported, retrying with the account default request policy",
				zap.Int64("account_id", account.ID),
				zap.Int("upstream_status", resp.StatusCode),
			)
			return s.forwardAnthropicViaRawChatCompletions(ctx, c, openAIPromptCacheCreationOptimizationFallbackAccount(account), body, defaultMappedModel)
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
		return s.handleAnthropicErrorResponse(resp, c, account, billingModel)
	}

	attemptCtx = withOpenAICacheCreationServiceTier(attemptCtx, account, openAICacheCreationServiceTier(serviceTier))
	if clientStream {
		result, forwardErr := s.streamChatCompletionsAsAnthropic(attemptCtx, c, resp, account, originalModel, billingModel, upstreamModel, reasoningEffort, serviceTier, customTools, toolSearchDeclared, namespaceTools, startTime)
		if result != nil && trackAttempt {
			result.AttemptID = attempt.ID
			result.UpstreamRequestBodyStarted = OpenAIUpstreamAttemptBodyStarted(attemptCtx)
		}
		return result, forwardErr
	}
	result, forwardErr := s.bufferChatCompletionsAsAnthropic(attemptCtx, c, resp, account, originalModel, billingModel, upstreamModel, reasoningEffort, serviceTier, customTools, toolSearchDeclared, namespaceTools, startTime)
	if result != nil && trackAttempt {
		result.AttemptID = attempt.ID
		result.UpstreamRequestBodyStarted = OpenAIUpstreamAttemptBodyStarted(attemptCtx)
	}
	return result, forwardErr
}

func (s *OpenAIGatewayService) bufferChatCompletionsAsAnthropic(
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
) (*OpenAIForwardResult, error) {
	requestID := resp.Header.Get("x-request-id")
	respBody, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		if !errors.Is(err, ErrUpstreamResponseBodyTooLarge) {
			writeAnthropicError(c, http.StatusBadGateway, "api_error", "Failed to read upstream response")
		}
		return nil, fmt.Errorf("read upstream body: %w", err)
	}

	var ccResp apicompat.ChatCompletionsResponse
	if !isOpenAIChatCompletionsSuccessPayload(respBody) {
		writeAnthropicError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
		return nil, errors.New("invalid upstream chat completions response")
	}
	if err := json.Unmarshal(respBody, &ccResp); err != nil {
		writeAnthropicError(c, http.StatusBadGateway, "api_error", "Failed to parse upstream response")
		return nil, fmt.Errorf("parse chat completions response: %w", err)
	}
	if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
		observer.ObserveOpenAI(respBody, strings.TrimSpace(gjson.GetBytes(respBody, "type").String()))
	}
	if err := apicompat.ValidateChatToolCalls(&ccResp, customTools, toolSearchDeclared, namespaceTools); err != nil {
		writeAnthropicError(c, http.StatusBadGateway, "upstream_error", "Invalid tool arguments from upstream")
		return nil, err
	}
	responsesResp := apicompat.ChatCompletionsResponseToResponses(&ccResp, originalModel, customTools, toolSearchDeclared, namespaceTools)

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
	anthropicResp := apicompat.ResponsesToAnthropic(responsesResp, originalModel)
	if s.responseHeaderFilter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	}
	c.JSON(http.StatusOK, anthropicResp)

	return &OpenAIForwardResult{
		RequestID:                     requestID,
		Usage:                         usage,
		Model:                         originalModel,
		BillingModel:                  billingModel,
		UpstreamModel:                 upstreamModel,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		ReasoningEffort:               reasoningEffort,
		ServiceTier:                   serviceTier,
		Stream:                        false,
		TerminalEventType:             openAIResponseStatusTerminalEventType(responsesResp.Status),
		Duration:                      time.Since(startTime),
	}, nil
}

func (s *OpenAIGatewayService) streamChatCompletionsAsAnthropic(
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

	ccState := apicompat.NewChatCompletionsToResponsesStreamState(originalModel)
	ccState.CustomTools = customTools
	ccState.ToolSearchDeclared = toolSearchDeclared
	ccState.NamespaceTools = namespaceTools
	anthropicState := apicompat.NewResponsesEventToAnthropicState()
	anthropicState.Model = originalModel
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
			writeAnthropicError(c, http.StatusBadGateway, "upstream_error", "Upstream chat stream failed or ended before completion")
			return
		}
		payload, _ := json.Marshal(gin.H{"type": "error", "error": gin.H{"type": "upstream_error", "message": "Upstream chat stream failed or ended before completion"}})
		_, _ = fmt.Fprintf(c.Writer, "event: error\ndata: %s\n\n", payload)
		c.Writer.Flush()
	}()
	sawDone := false
	streamInvalid := false

	emitChunk := func(chunk *apicompat.ChatCompletionsChunk) {
		responsesEvents := apicompat.ChatCompletionsChunkToResponsesEvents(chunk, ccState)
		for _, rEvent := range responsesEvents {
			anthropicEvents := apicompat.ResponsesEventToAnthropicEvents(&rEvent, anthropicState)
			if clientDisconnected {
				continue
			}
			for _, aEvt := range anthropicEvents {
				sse, err := apicompat.ResponsesAnthropicEventToSSE(aEvt)
				if err != nil {
					continue
				}
				writeStreamHeaders()
				if _, err := fmt.Fprint(c.Writer, sse); err != nil {
					clientDisconnected = true
					logger.L().Debug("openai messages chat fallback: client disconnected, continuing to drain upstream for billing",
						zap.Error(err),
						zap.String("request_id", requestID),
					)
					break
				}
			}
		}
		if !clientDisconnected && len(responsesEvents) > 0 {
			c.Writer.Flush()
		}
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
		if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
			observer.ObserveOpenAI([]byte(payload), strings.TrimSpace(gjson.Get(payload, "type").String()))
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
			logger.L().Warn("openai messages chat fallback: failed to parse chat stream chunk",
				zap.Error(err),
				zap.String("request_id", requestID),
			)
			continue
		}
		if firstTokenMs == nil && !isOpenAIChatUsageOnlyStreamChunk(payload) && chatChunkStartsResponsesOutput(&chunk) {
			ms := int(time.Since(startTime).Milliseconds())
			firstTokenMs = &ms
		}
		emitChunk(&chunk)
	}

	if err := scanErr; err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			logger.L().Warn("openai messages chat fallback: stream read error",
				zap.Error(err),
				zap.String("request_id", requestID),
			)
		}
		return &OpenAIForwardResult{
			RequestID:                     requestID,
			Usage:                         usage,
			Model:                         originalModel,
			BillingModel:                  billingModel,
			UpstreamModel:                 upstreamModel,
			UpstreamResponseModel:         observedUpstreamResponseModel(c),
			UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
			ReasoningEffort:               reasoningEffort,
			ServiceTier:                   serviceTier,
			Stream:                        true,
			Duration:                      time.Since(startTime),
			FirstTokenMs:                  firstTokenMs,
			ClientDisconnect:              clientDisconnected,
		}, fmt.Errorf("stream usage incomplete: %w", err)
	}

	if streamInvalid || (!sawDone && strings.TrimSpace(ccState.FinishReason) == "") {
		return &OpenAIForwardResult{
			RequestID: requestID, Usage: usage, Model: originalModel, BillingModel: billingModel,
			UpstreamModel: upstreamModel, ReasoningEffort: reasoningEffort, ServiceTier: serviceTier,
			UpstreamResponseModel: observedUpstreamResponseModel(c), UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
			Stream: true, Duration: time.Since(startTime), FirstTokenMs: firstTokenMs,
			ClientDisconnect: clientDisconnected,
		}, errors.New("upstream chat stream ended before a terminal event")
	}
	if err := ccState.ValidateToolCallArguments(); err != nil {
		return &OpenAIForwardResult{RequestID: requestID, Usage: usage, Model: originalModel, BillingModel: billingModel, UpstreamModel: upstreamModel, Stream: true, Duration: time.Since(startTime), FirstTokenMs: firstTokenMs}, fmt.Errorf("invalid tool call arguments from upstream: %w", err)
	}

	finalEvents := apicompat.FinalizeChatCompletionsResponsesStream(ccState)
	terminalEventType := ""
	for i := range finalEvents {
		rEvent := &finalEvents[i]
		if isOpenAICompatResponsesTerminalEvent(rEvent.Type) {
			terminalEventType = rEvent.Type
		}
		if rEvent.Response != nil && rEvent.Response.Usage != nil {
			usage = copyOpenAIUsageFromResponsesUsage(rEvent.Response.Usage)
		}
		normalizeOpenAIResponsesStreamEventForDownstreamWithMarkup(rEvent, downstreamCacheUsageMode, downstreamCacheMarkup, openAICacheCreationServiceTier(serviceTier))
		if clientDisconnected {
			continue
		}
		for _, aEvt := range apicompat.ResponsesEventToAnthropicEvents(rEvent, anthropicState) {
			sse, err := apicompat.ResponsesAnthropicEventToSSE(aEvt)
			if err != nil {
				continue
			}
			writeStreamHeaders()
			if _, err := fmt.Fprint(c.Writer, sse); err != nil {
				clientDisconnected = true
				break
			}
		}
	}
	if !clientDisconnected {
		c.Writer.Flush()
	}
	return &OpenAIForwardResult{
		RequestID:                     requestID,
		Usage:                         usage,
		Model:                         originalModel,
		BillingModel:                  billingModel,
		UpstreamModel:                 upstreamModel,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		ReasoningEffort:               reasoningEffort,
		ServiceTier:                   serviceTier,
		Stream:                        true,
		TerminalEventType:             terminalEventType,
		Duration:                      time.Since(startTime),
		FirstTokenMs:                  firstTokenMs,
		ClientDisconnect:              clientDisconnected,
	}, nil
}
