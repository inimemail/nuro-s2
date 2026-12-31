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
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

// cursorResponsesUnsupportedFields are top-level Responses API parameters that
// Codex upstreams reject with "Unsupported parameter: ...". They must be
// stripped when forwarding a raw client body through the Responses-shape
// short-circuit in ForwardAsChatCompletions (see isResponsesShape branch).
// The normal Chat Completions → Responses conversion path is unaffected
// because ChatCompletionsRequest has no fields for these parameters — unknown
// fields are dropped naturally by json.Unmarshal. Kept semantically in sync
// with the list in openai_gateway_service.go:2034 used by the /v1/responses
// passthrough path.
var cursorResponsesUnsupportedFields = []string{
	"prompt_cache_retention",
	"safety_identifier",
	"metadata",
	"stream_options",
}

func openAICompatEventStartsRealChatOutput(event *apicompat.ResponsesStreamEvent) bool {
	if event == nil {
		return false
	}
	switch strings.TrimSpace(event.Type) {
	case "response.output_text.delta",
		"response.function_call_arguments.delta",
		"response.custom_tool_call_input.delta",
		"response.reasoning_summary_text.delta",
		"response.reasoning_text.delta":
		return strings.TrimSpace(event.Delta) != ""
	case "response.output_item.added":
		return event.Item != nil && (event.Item.Type == "function_call" || event.Item.Type == "custom_tool_call")
	default:
		return false
	}
}

// Only the Kimi compatibility path carries new function declarations
// inside system messages.
func parseChatRequestForBridge(body []byte, platform string, req *apicompat.ChatCompletionsRequest) error {
	if platform != PlatformKimi {
		return json.Unmarshal(body, req)
	}
	var request struct {
		*apicompat.ChatCompletionsRequest
		Messages []struct {
			apicompat.ChatMessage
			Tools json.RawMessage `json:"tools"`
		} `json:"messages"`
	}
	request.ChatCompletionsRequest = req
	if err := json.Unmarshal(body, &request); err != nil {
		return err
	}
	req.Messages = make([]apicompat.ChatMessage, 0, len(request.Messages))
	names := make(map[string]struct{})
	for _, tool := range req.Tools {
		if tool.Function != nil {
			names[tool.Function.Name] = struct{}{}
		}
	}
	for _, message := range request.Messages {
		if message.Role != "system" || len(message.Tools) == 0 {
			req.Messages = append(req.Messages, message.ChatMessage)
			continue
		}
		if len(message.Content) != 0 {
			return fmt.Errorf("Kimi system tool declarations cannot include message content")
		}
		var tools []apicompat.ChatTool
		if err := json.Unmarshal(message.Tools, &tools); err != nil {
			return fmt.Errorf("invalid Kimi system tool declarations")
		}
		for _, tool := range tools {
			if tool.Type != "function" || tool.Function == nil || strings.TrimSpace(tool.Function.Name) == "" {
				return fmt.Errorf("Kimi system tools must be named functions")
			}
			if _, exists := names[tool.Function.Name]; exists {
				return fmt.Errorf("duplicate Kimi function declaration")
			}
			names[tool.Function.Name] = struct{}{}
			req.Tools = append(req.Tools, tool)
		}
	}
	return nil
}

// ForwardAsChatCompletions accepts a Chat Completions request body, converts it
// to OpenAI Responses API format, forwards to the OpenAI upstream, and converts
// the response back to Chat Completions format.
//
// 历史背景：该函数原本对所有 OpenAI 账号无差别走 CC→Responses 转换 + /v1/responses
// 端点——这在 OAuth（ChatGPT 内部 API 仅支持 Responses）和官方 APIKey 账号上是
// 正确的，但 sub2api 接入 DeepSeek/Kimi/GLM 等第三方 OpenAI 兼容上游后假设破裂：
// 这些上游普遍只支持 /v1/chat/completions，无 /v1/responses 端点。
//
// 当前路由策略：
//   - OAuth 账号：继续走 CC→Responses 转换路径。
//   - APIKey 账号：只有探测/强制确认支持 Responses 时才走 CC→Responses。
//   - APIKey 自动模式 Unknown/不支持：直转 /v1/chat/completions，避免真实请求先撞
//     /responses 再 fallback 的双 RTT。
func (s *OpenAIGatewayService) ForwardAsChatCompletions(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	promptCacheKey string,
	defaultMappedModel string,
) (forwardResult *OpenAIForwardResult, forwardErr error) {
	beginUpstreamResponseModelObservation(c)
	if IsAdditionalAPIKeyProvider(account.Platform) {
		s.refreshCommandCodeModelCatalog(account)
		ctx = WithHTTPUpstreamRedirectsDisabled(ctx)
		requested := gjson.GetBytes(body, "model").String()
		account = account.forAdditionalProviderForward(ctx, requested)
		model := resolveOpenAIForwardModel(account, requested, defaultMappedModel)
		price, err := s.preflightOllamaCloud(ctx, c, account, requested, model)
		if err != nil {
			return nil, err
		}
		if price != nil {
			defer price.attach(&forwardResult)
		}
		switch account.additionalProviderProtocol(model, APIProtocolChatCompletions) {
		case APIProtocolAnthropic:
			SetActualOpenAIUpstreamEndpoint(c, "/v1/messages")
			return s.forwardChatCompletionsViaNativeAnthropic(ctx, c, account, body, defaultMappedModel)
		case APIProtocolChatCompletions:
			SetActualOpenAIUpstreamEndpoint(c, "/v1/chat/completions")
			return s.forwardAsCompatibleRawChatCompletions(ctx, c, account, body, defaultMappedModel)
		case APIProtocolResponses:
			SetActualOpenAIUpstreamEndpoint(c, "/v1/responses")
		}
	}
	if account.IsOpenCodeGo() {
		model := resolveOpenAIForwardModel(account, gjson.GetBytes(body, "model").String(), defaultMappedModel)
		if err := validateStandardOpenCodeZenModel(account, model); err != nil {
			writeResponsesError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			return nil, err
		}
		switch account.ResolveOpenCodeGoUpstreamProtocol(model, APIProtocolChatCompletions) {
		case APIProtocolAnthropic:
			return s.forwardChatCompletionsViaNativeAnthropic(ctx, c, account, body, defaultMappedModel)
		case APIProtocolChatCompletions:
			return s.forwardAsCompatibleRawChatCompletions(ctx, c, account, body, defaultMappedModel)
		}
	} else if account.IsCNProvider() {
		if account.IsAdaptiveAPIProtocol() {
			return s.forwardAsCompatibleRawChatCompletions(ctx, c, account, body, defaultMappedModel)
		}
		if account.IsAnthropicProtocol() {
			return s.forwardChatCompletionsViaNativeAnthropic(ctx, c, account, body, defaultMappedModel)
		}
		if account.GetAPIProtocol() == APIProtocolChatCompletions {
			return s.forwardAsCompatibleRawChatCompletions(ctx, c, account, body, defaultMappedModel)
		}
	}
	if account.Platform == PlatformGrok {
		if account.IsGrokOAuth() {
			if eligible, reason := grokChatResponsesBridgeEligibility(body); eligible {
				return s.forwardGrokChatCompletionsViaResponses(ctx, c, account, body, promptCacheKey, defaultMappedModel)
			} else {
				logger.L().Debug("grok chat_completions: using raw fallback", zap.Int64("account_id", account.ID), zap.String("reason", reason))
			}
		}
		return s.forwardAsCompatibleRawChatCompletions(ctx, c, account, body, defaultMappedModel)
	}
	// APIKey auto/unknown goes raw chat completions so a real user request does
	// not pay an extra /responses 404/405 RTT before fallback.
	if account.Type == AccountTypeAPIKey && !account.IsOpenCodeGo() && !IsAdditionalAPIKeyProvider(account.Platform) && !shouldForwardAPIKeyChatViaResponses(account) {
		return s.forwardAsCompatibleRawChatCompletions(ctx, c, account, body, defaultMappedModel)
	}
	attempt := newOpenAIUpstreamAttempt()

	startTime := time.Now()

	// 1. Parse Chat Completions request
	var chatReq apicompat.ChatCompletionsRequest
	liteRequested := account.IsOpenAI() && c != nil && c.Request != nil && isOpenAIResponsesLiteHeader(c.GetHeader(responsesLiteHeader))
	if err := parseChatRequestForBridge(body, account.Platform, &chatReq); err != nil {
		if liteRequested && !account.IsOpenAIPassthroughEnabled() {
			return nil, writeLiteChatValidationError(c)
		}
		return nil, fmt.Errorf("parse chat completions request: %w", err)
	}
	originalModel := chatReq.Model
	clientStream := chatReq.Stream

	// 2. Resolve model mapping early so compat prompt_cache_key injection can
	// derive a stable seed from the final upstream model family.
	billingModel := resolveOpenAIForwardModel(account, originalModel, defaultMappedModel)
	upstreamModel := normalizeOpenAIModelForUpstream(account, billingModel)
	if err := validateGPT61SolRequestBody(body, originalModel, billingModel, upstreamModel); err != nil {
		writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return nil, err
	}

	promptCacheKey = strings.TrimSpace(promptCacheKey)
	bodyPromptCacheKey := strings.TrimSpace(gjson.GetBytes(body, "prompt_cache_key").String())
	if promptCacheKey == "" {
		promptCacheKey = bodyPromptCacheKey
	}
	strongIsolationEnabled := account.IsOpenAIUpstreamStrongIsolationEnabled()
	incomingPromptCacheKey := promptCacheKey
	explicitPromptCacheKey := promptCacheKey != ""
	compatPromptCacheInjected := false
	if promptCacheKey == "" && account.IsOpenAIOAuthLike() && shouldAutoInjectPromptCacheKeyForCompat(upstreamModel) {
		promptCacheKey = deriveCompatPromptCacheKey(&chatReq, upstreamModel)
		compatPromptCacheInjected = promptCacheKey != ""
	}

	// 3. Build the upstream (Responses API) body.
	//
	// Cursor compatibility: some clients (notably Cursor cloud) send Responses
	// API shaped bodies — `input: [...]` with no `messages` field — to the
	// /v1/chat/completions URL. Running those through ChatCompletionsToResponses
	// would silently drop Cursor's `input` array (the struct has no Input field)
	// and produce `input: null`, which Codex upstreams reject with
	// "Invalid type for 'input': expected a string, but got an object".
	//
	// Detect that shape and forward the raw body as-is, only rewriting `model`
	// to the resolved upstream model. The downstream codex OAuth transform will
	// still normalize store/stream/instructions/etc.
	isResponsesShape := !gjson.GetBytes(body, "messages").Exists() && gjson.GetBytes(body, "input").Exists()

	var (
		responsesReq  *apicompat.ResponsesRequest
		responsesBody []byte
		err           error
	)
	lite := liteRequested && chatBridgeSupportsLite(account, originalModel, upstreamModel)
	if isResponsesShape {
		responsesBody, err = sjson.SetBytes(body, "model", upstreamModel)
		if err != nil {
			return nil, fmt.Errorf("rewrite model in responses-shape body: %w", err)
		}
		// Strip Responses API parameters that no Codex upstream accepts.
		// Because this branch forwards the raw body (the normal path rebuilds
		// it from ChatCompletionsRequest and drops unknown fields naturally),
		// we must filter these fields explicitly here — otherwise the upstream
		// rejects the request with "Unsupported parameter: ...".
		for _, field := range cursorResponsesUnsupportedFields {
			if field == "prompt_cache_retention" && s.isOpenAIPromptCacheBoostRetentionRuntimeEnabled(account) {
				continue
			}
			if stripped, derr := sjson.DeleteBytes(responsesBody, field); derr == nil {
				responsesBody = stripped
			}
		}
		var normalizedServiceTier string
		responsesBody, normalizedServiceTier, err = normalizeResponsesBodyServiceTier(responsesBody)
		if err != nil {
			return nil, fmt.Errorf("normalize service_tier in responses-shape body: %w", err)
		}
		// Minimal stub populated from the raw body so downstream billing
		// propagation (ServiceTier, ReasoningEffort) keeps working.
		responsesReq = &apicompat.ResponsesRequest{
			Model:       upstreamModel,
			ServiceTier: normalizedServiceTier,
		}
		if effort := gjson.GetBytes(responsesBody, "reasoning.effort").String(); effort != "" {
			responsesReq.Reasoning = &apicompat.ResponsesReasoning{Effort: effort}
		}
	} else {
		// Normal path: convert Chat Completions → Responses.
		// ChatCompletionsToResponses always sets Stream=true (upstream always streams).
		if lite {
			// Carry the effective effort through the normal model validation,
			// after deriving the original Chat cache seed.
			if nested := gjson.GetBytes(body, "reasoning"); nested.Type != gjson.Null {
				if !nested.IsObject() {
					return nil, writeLiteChatValidationError(c)
				}
				if effort := nested.Get("effort"); effort.Exists() {
					if effort.Type != gjson.String || (chatReq.ReasoningEffort != "" && chatReq.ReasoningEffort != effort.String()) {
						return nil, writeLiteChatValidationError(c)
					}
					chatReq.ReasoningEffort = effort.String()
				}
			}
		}
		chatReq.Model = upstreamModel
		responsesReq, err = chatCompletionsToResponses(s.cfg, &chatReq)
		if err != nil {
			return nil, fmt.Errorf("convert chat completions to responses: %w", err)
		}
		responsesReq.Model = upstreamModel
		normalizeResponsesRequestServiceTier(responsesReq)
		responsesBody, err = json.Marshal(responsesReq)
		if err != nil {
			return nil, fmt.Errorf("marshal responses request: %w", err)
		}
	}

	logFields := []zap.Field{
		zap.Int64("account_id", account.ID),
		zap.String("original_model", originalModel),
		zap.String("billing_model", billingModel),
		zap.String("upstream_model", upstreamModel),
		zap.Bool("stream", clientStream),
		zap.Bool("responses_shape", isResponsesShape),
	}
	if compatPromptCacheInjected {
		logFields = append(logFields,
			zap.Bool("compat_prompt_cache_key_injected", true),
			zap.String("compat_prompt_cache_key_sha256", hashSensitiveValueForLog(promptCacheKey)),
		)
	}
	logger.L().Debug("openai chat_completions: model mapping applied", logFields...)

	if lite && !isResponsesShape {
		// Ordinary Chat conversion only knows function tools. Restore Lite-specific
		// declarations from the original field without changing the cache seed.
		responsesBody, err = restoreLiteChatFields(body, responsesBody)
		if err != nil {
			return nil, writeLiteChatValidationError(c)
		}
	}
	if account.IsOpenAIOAuthLike() {
		var reqBody map[string]any
		if err := decodeChatBridgeBody(responsesBody, &reqBody, lite); err != nil {
			if lite {
				return nil, writeLiteChatValidationError(c)
			}
			return nil, fmt.Errorf("unmarshal for codex transform: %w", err)
		}
		if lite {
			if _, err := normalizeLiteChatRequest(reqBody); err != nil {
				return nil, writeLiteChatValidationError(c)
			}
		}
		isJSONObjectFormat := strings.EqualFold(strings.TrimSpace(gjson.GetBytes(responsesBody, "text.format.type").String()), "json_object")
		preserveCallIDs := lite || (!account.IsOpenAIPassthroughEnabled() && chatBridgeCallIDsCollide(reqBody))
		codexResult := applyCodexOAuthTransformWithOptions(reqBody, codexOAuthTransformOptions{
			PreserveToolCallIDs:                 preserveCallIDs,
			SkipDefaultInstructions:             !isResponsesShape,
			OmitPromotedSystemMessagesFromInput: !isResponsesShape && !isJSONObjectFormat,
		})
		// Chat Completions clients do not send a top-level Responses
		// instructions field. ChatGPT's Codex endpoint nevertheless requires the
		// field to exist (an empty string is valid), even when default Codex
		// instructions are intentionally disabled for this compatibility bridge.
		if !isResponsesShape {
			ensureCodexOAuthInstructionsField(reqBody)
		}
		if codexResult.NormalizedModel != "" {
			upstreamModel = codexResult.NormalizedModel
		}
		if codexResult.PromptCacheKey != "" {
			promptCacheKey = codexResult.PromptCacheKey
		} else if promptCacheKey != "" {
			reqBody["prompt_cache_key"] = promptCacheKey
		}
		responsesBody, err = json.Marshal(reqBody)
		if err != nil {
			return nil, fmt.Errorf("remarshal after codex transform: %w", err)
		}
	}

	if lite && account.Type == AccountTypeAPIKey {
		responsesBody, err = normalizeLiteBridgeFields(responsesBody)
		if err != nil {
			return nil, writeLiteChatValidationError(c)
		}
	}
	promptCacheBoostGeneratedKey := false
	promptCacheBoostKeyInjected := false
	promptCacheBoostRetentionInjected := false
	if account.Type == AccountTypeAPIKey {
		if promptCacheKey == "" && s.isOpenAIPromptCacheBoostKeyRuntimeEnabled(account) {
			promptCacheKey = deriveOpenAIVirtualPromptCacheKey(account, upstreamModel, body)
			promptCacheBoostGeneratedKey = promptCacheKey != ""
		}
		if trimmedKey := strings.TrimSpace(promptCacheKey); trimmedKey != "" {
			var reqBody map[string]any
			if err := decodeChatBridgeBody(responsesBody, &reqBody, lite); err != nil {
				return nil, fmt.Errorf("unmarshal for prompt cache key injection: %w", err)
			}
			if existing, ok := reqBody["prompt_cache_key"].(string); !ok || strings.TrimSpace(existing) == "" {
				reqBody["prompt_cache_key"] = trimmedKey
				promptCacheBoostKeyInjected = promptCacheBoostGeneratedKey
				responsesBody, err = json.Marshal(reqBody)
				if err != nil {
					return nil, fmt.Errorf("remarshal after prompt cache key injection: %w", err)
				}
			}
		}
		if s.isOpenAIPromptCacheBoostRetentionRuntimeEnabled(account) {
			var reqBody map[string]any
			if err := decodeChatBridgeBody(responsesBody, &reqBody, lite); err != nil {
				return nil, fmt.Errorf("unmarshal for prompt cache retention injection: %w", err)
			}
			if existing, ok := reqBody["prompt_cache_retention"].(string); !ok || strings.TrimSpace(existing) == "" {
				reqBody["prompt_cache_retention"] = "24h"
				promptCacheBoostRetentionInjected = true
				responsesBody, err = json.Marshal(reqBody)
				if err != nil {
					return nil, fmt.Errorf("remarshal after prompt cache retention injection: %w", err)
				}
			}
		}
	}
	if strongIsolationEnabled {
		isolatedBody, isolated, err := applyOpenAIUpstreamStrongIsolationBody(responsesBody, true)
		if err != nil {
			return nil, fmt.Errorf("apply upstream strong isolation: %w", err)
		}
		if isolated {
			responsesBody = isolatedBody
		}
	}

	// 4b. Apply OpenAI fast policy (may filter service_tier or block the request).
	responsesBody = normalizeKimiK31ResponsesReasoning(account, responsesBody, upstreamModel)
	updatedBody, policyErr := s.applyOpenAIFastPolicyToBody(ctx, account, upstreamModel, responsesBody)
	if policyErr != nil {
		writeGPT63RequestError(c, policyErr)
		var blocked *OpenAIFastBlockedError
		if errors.As(policyErr, &blocked) {
			MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
			writeChatCompletionsError(c, http.StatusForbidden, "permission_error", blocked.Message)
		}
		return nil, policyErr
	}
	responsesBody = updatedBody
	optimizedBody, cacheCreationOptimization, optimizeErr := s.ApplyOpenAIPromptCacheCreationOptimizationBody(account, upstreamModel, responsesBody)
	if optimizeErr != nil {
		return nil, optimizeErr
	}
	responsesBody = optimizedBody
	if cacheCreationOptimization.RemovedPromptCacheRetention {
		promptCacheBoostRetentionInjected = false
	}

	// 5. Get access token
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, fmt.Errorf("get access token: %w", err)
	}

	// 6. Build upstream request
	attemptCtx := ctx
	if account != nil && account.Platform == PlatformOpenAI {
		attemptCtx = withOpenAIUpstreamAttempt(ctx, attempt)
	}
	upstreamCtx, releaseUpstreamCtx := detachUpstreamContext(attemptCtx)
	upstreamReq, err := s.buildUpstreamRequest(upstreamCtx, c, account, responsesBody, token, true, promptCacheKey, false)
	if liteRequested && !lite && !account.IsOpenAIPassthroughEnabled() && upstreamReq != nil {
		upstreamReq.Header.Del(responsesLiteHeader)
	}
	releaseUpstreamCtx()
	if err != nil {
		return nil, fmt.Errorf("build upstream request: %w", err)
	}
	if promptCacheKey != "" && !strongIsolationEnabled && (explicitPromptCacheKey || !promptCacheBoostGeneratedKey) {
		sessionSeed := promptCacheKey
		if account.Type == AccountTypeAPIKey {
			sessionSeed = isolateOpenAISessionID(getAPIKeyIDFromContext(c), promptCacheKey)
		}
		upstreamReq.Header.Set("session_id", generateSessionUUID(sessionSeed))
	}

	// 7. Send request
	proxyURL := ""
	if account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	var requestFirstTokenPlaceholder openAIRequestFirstTokenPlaceholderState
	var resp *http.Response
	compressCodexHTTPRequest(upstreamReq, account)
	doUpstream := func() (*http.Response, error) {
		return s.httpUpstream.DoWithTLS(upstreamReq, proxyURL, account.ID, account.Concurrency, s.resolveTLSProfile(account))
	}
	if clientStream {
		resp, requestFirstTokenPlaceholder, _, err = s.doOpenAIUpstreamWithFirstTokenTimeoutPlaceholder(
			c,
			account,
			originalModel,
			startTime,
			openAIRequestFirstTokenPlaceholderDialectChatCompletions,
			doUpstream,
		)
	} else {
		resp, err = doUpstream()
	}
	if err != nil {
		if requestFirstTokenPlaceholder.UpstreamCommitted {
			_ = s.handleOpenAIUpstreamTransportError(attemptCtx, c, account, err, false)
			s.RecordOpenAIPoolFailureAfterCommittedResponse(ctx, account, http.StatusBadGateway, openAITransportFailoverBody, upstreamModel, err.Error())
			writeOpenAIRequestPlaceholderErrorSSE(c, openAIRequestFirstTokenPlaceholderDialectChatCompletions, originalModel, "upstream_error", "Upstream request failed")
			return &OpenAIForwardResult{
				AttemptID:                     attempt.ID,
				UpstreamRequestBodyStarted:    OpenAIUpstreamAttemptBodyStarted(attemptCtx),
				Usage:                         OpenAIUsage{},
				Model:                         originalModel,
				BillingModel:                  billingModel,
				UpstreamModel:                 upstreamModel,
				UpstreamResponseModel:         observedUpstreamResponseModel(c),
				UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
				Stream:                        true,
				Duration:                      time.Since(startTime),
			}, fmt.Errorf("chat_completions upstream request failed after first token placeholder: %w", err)
		}
		if failoverErr := s.newOpenAIPoolRequestFailoverError(c, account, upstreamReq, err, false); failoverErr != nil {
			if attempt := OpenAIUpstreamAttemptFromContext(upstreamReq.Context()); attempt != nil {
				failoverErr.UpstreamRequestBodyStarted = OpenAIUpstreamAttemptBodyStarted(upstreamReq.Context())
			}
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
		writeChatCompletionsError(c, http.StatusBadGateway, "upstream_error", "Upstream request failed")
		return nil, fmt.Errorf("upstream request failed: %s", safeErr)
	}
	attempt.markResponse(resp.StatusCode, strings.TrimSpace(resp.Header.Get("x-request-id")))
	defer func() { _ = resp.Body.Close() }()

	// 8. Handle error response with failover
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		respBody, compatibilityBodyComplete := readOpenAICompatibilityErrorBody(resp.Body)
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(respBody))

		if compatibilityBodyComplete && !requestFirstTokenPlaceholder.UpstreamCommitted && !agentIdentityTaskRecoveryWasTried(ctx) && s.isAgentIdentityAccount(ctx, account) && isAgentIdentityTaskInvalidHTTPResponse(resp.StatusCode, respBody) {
			expectedTaskID := account.GetCredential("task_id")
			if recoveryErr := s.recoverAgentIdentityTask(ctx, account, expectedTaskID); recoveryErr != nil {
				return nil, fmt.Errorf("agent identity task recovery failed: %w", recoveryErr)
			}
			return s.ForwardAsChatCompletions(markAgentIdentityTaskRecoveryTried(ctx), c, account, body, incomingPromptCacheKey, defaultMappedModel)
		}
		respBody = s.redactAgentIdentitySensitiveBody(ctx, account, respBody)
		resp.Body = io.NopCloser(bytes.NewReader(respBody))
		upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
		upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
		if requestFirstTokenPlaceholder.UpstreamCommitted {
			cachePolicyCompatibilityFailure := compatibilityBodyComplete && cacheCreationOptimization.Applied &&
				isOpenAIPromptCacheCreationOptimizationUnsupportedError(resp.StatusCode, upstreamMsg, respBody)
			if cachePolicyCompatibilityFailure {
				s.RecordOpenAIPromptCacheCreationOptimizationUnsupported(account, cacheCreationOptimization.CompatibilityScope)
			}
			if compatibilityBodyComplete {
				s.RecordOpenAIPromptCacheBoostUnsupportedAfterCommittedResponse(account, resp.StatusCode, upstreamMsg, respBody, promptCacheBoostKeyInjected, promptCacheBoostRetentionInjected)
			}
			if resp.StatusCode == http.StatusTooManyRequests {
				_ = s.tryAutoConsumeOpenAICodexResetCredit(ctx, account, resp.Header, respBody)
			}
			setOpsUpstreamError(c, resp.StatusCode, upstreamMsg, "")
			if !cachePolicyCompatibilityFailure {
				s.handleOpenAIAccountUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, upstreamModel)
				s.RecordOpenAIPoolFailureAfterCommittedResponse(ctx, account, resp.StatusCode, respBody, upstreamModel, upstreamMsg)
			}
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:            opsUpstreamProxyID(account),
				ProxyName:          opsUpstreamProxyName(account),
				Platform:           account.Platform,
				AccountID:          account.ID,
				AccountName:        account.Name,
				UpstreamStatusCode: resp.StatusCode,
				UpstreamRequestID:  resp.Header.Get("x-request-id"),
				Kind:               "http_error",
				Message:            upstreamMsg,
			})
			writeOpenAIRequestPlaceholderErrorSSE(c, openAIRequestFirstTokenPlaceholderDialectChatCompletions, originalModel, "upstream_error", safeUpstreamErrorMessage)
			return &OpenAIForwardResult{
				RequestID:            resp.Header.Get("x-request-id"),
				AttemptID:            attempt.ID,
				UpstreamStatusCode:   resp.StatusCode,
				Usage:                OpenAIUsage{},
				Model:                originalModel,
				BillingModel:         billingModel,
				UpstreamModel:        upstreamModel,
				Stream:               true,
				Duration:             time.Since(startTime),
				AccountHealthNeutral: cachePolicyCompatibilityFailure,
			}, fmt.Errorf("chat_completions upstream error after first token placeholder: %d message=%s", resp.StatusCode, upstreamMsg)
		}
		if refreshedAccount, _, ok := s.tryRecoverOpenAIOAuth401(ctx, c, account, resp.StatusCode, respBody); ok {
			return s.ForwardAsChatCompletions(ctx, c, refreshedAccount, body, incomingPromptCacheKey, defaultMappedModel)
		}
		if compatibilityBodyComplete && cacheCreationOptimization.Applied && isOpenAIPromptCacheCreationOptimizationUnsupportedError(resp.StatusCode, upstreamMsg, respBody) {
			s.RecordOpenAIPromptCacheCreationOptimizationUnsupported(account, cacheCreationOptimization.CompatibilityScope)
			logger.L().Info("openai chat_completions: cache creation optimization unsupported, retrying with the account default request policy",
				zap.Int64("account_id", account.ID),
				zap.Int("upstream_status", resp.StatusCode),
			)
			return s.ForwardAsChatCompletions(ctx, c, openAIPromptCacheCreationOptimizationFallbackAccount(account), body, incomingPromptCacheKey, defaultMappedModel)
		}
		if compatibilityBodyComplete && (promptCacheBoostKeyInjected || promptCacheBoostRetentionInjected) && isOpenAIPromptCacheBoostUnsupportedError(resp.StatusCode, upstreamMsg, respBody) {
			keyUnsupported, retentionUnsupported := openAIPromptCacheBoostUnsupportedFields(resp.StatusCode, upstreamMsg, respBody)
			stripKey := promptCacheBoostKeyInjected && keyUnsupported
			stripRetention := promptCacheBoostRetentionInjected && retentionUnsupported
			if stripKey || stripRetention {
				s.temporarilyDisableOpenAIPromptCacheBoost(account, stripKey, stripRetention)
				logger.L().Info("openai chat_completions: prompt cache boost unsupported, retrying without unsupported fields",
					zap.Int64("account_id", account.ID),
					zap.Bool("strip_prompt_cache_key", stripKey),
					zap.Bool("strip_prompt_cache_retention", stripRetention),
					zap.Int("upstream_status", resp.StatusCode),
					zap.String("upstream_message", upstreamMsg),
				)
				return s.ForwardAsChatCompletions(ctx, c, account, body, incomingPromptCacheKey, defaultMappedModel)
			}
		}
		if account.Type == AccountTypeAPIKey &&
			openai_compat.ResolveResponsesSupport(account.Extra) == openai_compat.ResponsesSupportUnknown &&
			!isResponsesEndpointSupportedByStatus(resp.StatusCode) {
			logger.L().Info("openai chat_completions: /responses unsupported, falling back to raw chat completions",
				zap.Int64("account_id", account.ID),
				zap.Int("upstream_status", resp.StatusCode),
				zap.String("upstream_message", upstreamMsg),
			)
			return s.forwardAsCompatibleRawChatCompletions(ctx, c, account, body, defaultMappedModel)
		}
		if s.shouldFailoverOpenAIAccountResponse(ctx, account, resp.StatusCode, upstreamMsg, respBody) {
			decision := s.classifyOpenAIPoolFailover(ctx, account, resp.StatusCode, upstreamMsg, respBody)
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
			return nil, &UpstreamFailoverError{
				StatusCode:             resp.StatusCode,
				ResponseBody:           respBody,
				Message:                upstreamMsg,
				ProbeModel:             strings.TrimSpace(upstreamModel),
				ProbeKind:              openAIPoolProbeKindForModel(upstreamModel),
				RetryableOnSameAccount: decision.RetryableOnSameAccount,
				RetryRuleKey:           decision.RetryRuleKey,
				RetryRuleLimit:         decision.RetryRuleLimit,
				SkipPoolSoftCooldown:   decision.SkipSoftCooldown,
			}
		}
		return s.handleChatCompletionsErrorResponse(resp, c, account, billingModel)
	}

	// 9. Handle normal response
	attemptCtx = withOpenAICacheCreationServiceTier(attemptCtx, account, responsesReq.ServiceTier)
	var result *OpenAIForwardResult
	var handleErr error
	if clientStream {
		result, handleErr = s.handleChatStreamingResponse(attemptCtx, resp, c, account, originalModel, billingModel, upstreamModel, startTime, len(body), requestFirstTokenPlaceholder)
	} else {
		result, handleErr = s.handleChatBufferedStreamingResponse(attemptCtx, resp, c, account, originalModel, billingModel, upstreamModel, startTime)
	}

	// Propagate ServiceTier and ReasoningEffort to result for billing
	if result != nil {
		result.AttemptID = attempt.ID
		result.UpstreamRequestBodyStarted = OpenAIUpstreamAttemptBodyStarted(attemptCtx)
	}
	if handleErr == nil && result != nil {
		if responsesReq.ServiceTier != "" {
			st := responsesReq.ServiceTier
			result.ServiceTier = &st
		}
		if responsesReq.Reasoning != nil && responsesReq.Reasoning.Effort != "" {
			re := responsesReq.Reasoning.Effort
			result.ReasoningEffort = &re
		}
		if account.IsOpenAI() && openai.GPT63ModelID(upstreamModel) != "" {
			result.ReasoningEffort = extractOpenAIReasoningEffortFromBody(responsesBody, upstreamModel, billingModel, originalModel)
		}
	}

	// Extract and save Codex usage snapshot from response headers (for OAuth accounts)
	if handleErr == nil && account.IsOpenAIOAuthLike() {
		if snapshot := ParseCodexRateLimitHeaders(resp.Header); snapshot != nil {
			s.updateCodexUsageSnapshot(ctx, account.ID, snapshot)
		}
	}

	return result, handleErr
}

// Legacy normalization can turn distinct calls (call_X and fc_X) into
// the same ID. Check declarations on the already decoded Chat bridge input.
// Outputs may use legacy spellings for the same call, so don't count them
// as separate declarations.
func chatBridgeCallIDsCollide(body map[string]any) bool {
	input, _ := body["input"].([]any)
	if len(input) < 2 {
		return false
	}
	seen := make(map[string]string)
	for _, raw := range input {
		item, _ := raw.(map[string]any)
		typ, _ := item["type"].(string)
		if !isCodexToolCallInputType(typ) {
			continue
		}
		id := firstNonEmptyString(item["call_id"], item["id"])
		if id == "" {
			continue
		}
		key := normalizeCodexCallID(id)
		if previous, ok := seen[key]; ok && previous != id {
			return true
		}
		seen[key] = id
	}
	return false
}

func normalizeResponsesRequestServiceTier(req *apicompat.ResponsesRequest) {
	if req == nil {
		return
	}
	req.ServiceTier = normalizedOpenAIServiceTierValue(req.ServiceTier)
}

func normalizeResponsesBodyServiceTier(body []byte) ([]byte, string, error) {
	if len(body) == 0 {
		return body, "", nil
	}
	rawServiceTier := gjson.GetBytes(body, "service_tier").String()
	if rawServiceTier == "" {
		return body, "", nil
	}
	normalizedServiceTier := normalizedOpenAIServiceTierValue(rawServiceTier)
	if normalizedServiceTier == "" {
		trimmed, err := sjson.DeleteBytes(body, "service_tier")
		return trimmed, "", err
	}
	if normalizedServiceTier == rawServiceTier {
		return body, normalizedServiceTier, nil
	}
	trimmed, err := sjson.SetBytes(body, "service_tier", normalizedServiceTier)
	return trimmed, normalizedServiceTier, err
}

func normalizedOpenAIServiceTierValue(raw string) string {
	normalized := normalizeOpenAIServiceTier(raw)
	if normalized == nil {
		return ""
	}
	return *normalized
}

func openAICompatFailedResponseMessage(resp *apicompat.ResponsesResponse) string {
	if resp == nil || resp.Error == nil {
		return ""
	}
	return strings.TrimSpace(resp.Error.Message)
}

// handleChatCompletionsErrorResponse reads an upstream error and returns it in
// OpenAI Chat Completions error format.
func (s *OpenAIGatewayService) handleChatCompletionsErrorResponse(
	resp *http.Response,
	c *gin.Context,
	account *Account,
	requestedModel ...string,
) (*OpenAIForwardResult, error) {
	return s.handleCompatErrorResponse(resp, c, account, writeChatCompletionsError, requestedModel...)
}

func (s *OpenAIGatewayService) handleChatCompletionsErrorResponseWithoutAccountState(
	resp *http.Response,
	c *gin.Context,
	account *Account,
	requestedModel ...string,
) (*OpenAIForwardResult, error) {
	return s.handleCompatErrorResponseInternal(resp, c, account, writeChatCompletionsError, false, false, requestedModel...)
}

// handleChatBufferedStreamingResponse reads all Responses SSE events from the
// upstream, finds the terminal event, converts to a Chat Completions JSON
// response, and writes it to the client.
func (s *OpenAIGatewayService) handleChatBufferedStreamingResponse(
	ctx context.Context,
	resp *http.Response,
	c *gin.Context,
	account *Account,
	originalModel string,
	billingModel string,
	upstreamModel string,
	startTime time.Time,
) (*OpenAIForwardResult, error) {
	requestID := resp.Header.Get("x-request-id")

	finalResponse, usage, acc, searchCount, err := s.readOpenAICompatBufferedTerminal(resp, "openai chat_completions buffered", requestID, account != nil && account.Platform == PlatformGrok)
	if err != nil {
		return nil, err
	}

	if finalResponse == nil {
		writeChatCompletionsError(c, http.StatusBadGateway, "api_error", "Upstream stream ended without a terminal response event")
		return nil, fmt.Errorf("upstream stream ended without terminal event")
	}
	if strings.TrimSpace(finalResponse.Status) == "failed" {
		payload, _ := json.Marshal(gin.H{"type": "response.failed", "response": finalResponse})
		if decision := s.handleOpenAICyberPolicyEvent(c, account, false, requestID, payload, nil); decision.Matched {
			clientMsg := safeOpenAICyberPolicyClientMessage
			writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", clientMsg)
			return nil, fmt.Errorf("openai cyber_policy: %s", clientMsg)
		}
		message := openAICompatFailedResponseMessage(finalResponse)
		if openAIStreamFailedEventShouldFailover(payload, message) {
			return nil, s.newOpenAIStreamFailoverError(c, account, false, requestID, payload, message)
		}
		message = s.recordOpenAIStreamUpstreamError(c, account, false, requestID, "http_error", payload, message)
		if status, errType, errMsg, matched := applyOpenAIStreamFailedErrorPassthroughRule(
			c, account.Platform, payload, message,
		); matched {
			if errMsg == "" {
				errMsg = message
			}
			MarkResponseCommitted(c)
			writeChatCompletionsError(c, status, errType, errMsg)
			return nil, fmt.Errorf("upstream response failed (passthrough): %s", errMsg)
		}
		writeChatCompletionsError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
		return nil, fmt.Errorf("upstream response failed: %s", message)
	}

	// When the terminal event has an empty output array, reconstruct from
	// accumulated delta events so the client receives the full content.
	acc.SupplementResponseOutput(finalResponse)
	if finalResponse.Usage != nil {
		usageForDownstream := cloneOpenAIResponsesUsage(finalResponse.Usage)
		if normalizeOpenAIResponsesUsageForDownstreamWithMarkup(
			usageForDownstream,
			openAIDownstreamCacheUsageModeForContext(ctx, account, upstreamModel),
			s.openAIDownstreamCacheMarkupPolicyForContext(ctx, account, upstreamModel, originalModel),
			finalResponse.UpstreamServiceTier,
		) {
			finalResponse.Usage = usageForDownstream
		}
	}

	chatResp := apicompat.ResponsesToChatCompletions(finalResponse, originalModel, account != nil && account.Platform == PlatformGrok)

	if s.responseHeaderFilter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	}
	c.JSON(http.StatusOK, chatResp)

	return &OpenAIForwardResult{
		RequestID:                     requestID,
		SearchCount:                   searchCount,
		Usage:                         usage,
		Model:                         originalModel,
		BillingModel:                  billingModel,
		UpstreamModel:                 upstreamModel,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		Stream:                        false,
		TerminalEventType:             openAIResponseStatusTerminalEventType(finalResponse.Status),
		Duration:                      time.Since(startTime),
	}, nil
}

func shouldForwardAPIKeyChatViaResponses(account *Account) bool {
	if account == nil || account.Type != AccountTypeAPIKey {
		return true
	}
	// DeepSeek's explicit domestic Responses mode is a protocol selection, not
	// merely a capability probe result. Keep /v1/chat/completions clients on
	// the existing CC->Responses bridge for that account mode.
	if (account.IsDeepSeek() || account.IsKimi() || account.IsMiniMax()) && account.GetAPIProtocol() == APIProtocolResponses {
		return true
	}
	return openai_compat.ResolveResponsesSupport(account.Extra) == openai_compat.ResponsesSupportYes
}

// handleChatStreamingResponse reads Responses SSE events from upstream,
// converts each to Chat Completions SSE chunks, and writes them to the client.
func (s *OpenAIGatewayService) handleChatStreamingResponse(
	ctx context.Context,
	resp *http.Response,
	c *gin.Context,
	account *Account,
	originalModel string,
	billingModel string,
	upstreamModel string,
	startTime time.Time,
	requestBodyLen int,
	requestFirstTokenPlaceholderOpt ...openAIRequestFirstTokenPlaceholderState,
) (*OpenAIForwardResult, error) {
	requestID := resp.Header.Get("x-request-id")
	downstreamCacheUsageMode := openAIDownstreamCacheUsageModeForContext(ctx, account, upstreamModel)
	downstreamCacheMarkup := s.openAIDownstreamCacheMarkupPolicyForContext(ctx, account, upstreamModel, originalModel)
	requestFirstTokenPlaceholder := openAIRequestFirstTokenPlaceholderState{}
	if len(requestFirstTokenPlaceholderOpt) > 0 {
		requestFirstTokenPlaceholder = requestFirstTokenPlaceholderOpt[0]
	}
	ensureOpenAIPlaceholderCoordinator(c, startTime)

	headersWritten := requestFirstTokenPlaceholder.Sent || requestFirstTokenPlaceholder.SafeSent
	writeStreamHeaders := func() {
		if headersWritten {
			return
		}
		headersWritten = true
		withOpenAIPlaceholderWriterLock(c, func(writer gin.ResponseWriter) {
			if s.responseHeaderFilter != nil {
				responseheaders.WriteFilteredHeaders(writer.Header(), resp.Header, s.responseHeaderFilter)
			}
			writer.Header().Set("Content-Type", "text/event-stream")
			writer.Header().Set("Cache-Control", "no-cache")
			writer.Header().Set("Connection", "keep-alive")
			writer.Header().Set("X-Accel-Buffering", "no")
			writer.WriteHeader(http.StatusOK)
		})
	}

	state := apicompat.NewResponsesEventToChatState()
	state.GrokServerSideSearch = account != nil && account.Platform == PlatformGrok
	state.Model = originalModel
	if requestFirstTokenPlaceholder.ChatID != "" {
		state.ID = requestFirstTokenPlaceholder.ChatID
	}
	if requestFirstTokenPlaceholder.ChatCreated > 0 {
		state.Created = requestFirstTokenPlaceholder.ChatCreated
	}
	if requestFirstTokenPlaceholder.Sent || requestFirstTokenPlaceholder.SafeSent {
		state.SentRole = true
	}
	// 网关作为计费链路的一环，不能把下游 usage 输出绑定到客户端是否显式请求。
	// raw Chat Completions 直转路径已经强制透出 usage，这里保持同样行为，避免级联代理计费为 0。
	state.IncludeUsage = true

	var usage OpenAIUsage
	var search grokSearchStreamCount
	countGrokSearch := account != nil && account.Platform == PlatformGrok
	var firstTokenMs *int
	downstreamTTFTObserved := false
	clientDisconnected := false
	clientOutputStarted := requestFirstTokenPlaceholder.UpstreamCommitted
	safeTokenPlaceholder := s.openAIStreamSafeTokenPlaceholderEnabled(account, originalModel)
	firstTokenTimeoutPlaceholder := s.openAIStreamFirstTokenTimeoutPlaceholder(account, originalModel)
	safeTokenPlaceholderSent := requestFirstTokenPlaceholder.Sent || requestFirstTokenPlaceholder.SafeSent
	firstTokenTimeoutPlaceholderSent := requestFirstTokenPlaceholder.Sent
	firstTokenTimeoutPlaceholderID := requestFirstTokenPlaceholder.ChatID
	var firstTokenTimeoutGuardSampleMS *int
	terminalEventType := ""
	pendingSSE := make([]string, 0, 4)
	refusalDetector := newOpenAIChatSilentRefusalDetector(requestBodyLen)
	if account != nil && account.Platform == PlatformGrok {
		refusalDetector.enabled = true
	}
	var streamFailoverErr *UpstreamFailoverError
	var streamNonFailoverErr error

	scanner := bufio.NewScanner(resp.Body)
	maxLineSize := defaultMaxLineSize
	if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
		maxLineSize = s.cfg.Gateway.MaxLineSize
	}
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineSize)

	streamInterval := time.Duration(0)
	if s.cfg != nil && s.cfg.Gateway.StreamDataIntervalTimeout > 0 {
		streamInterval = time.Duration(s.cfg.Gateway.StreamDataIntervalTimeout) * time.Second
	}
	var intervalTicker *time.Ticker
	if streamInterval > 0 {
		intervalTicker = time.NewTicker(streamInterval)
		defer intervalTicker.Stop()
	}
	var intervalCh <-chan time.Time
	if intervalTicker != nil {
		intervalCh = intervalTicker.C
	}

	markFirstToken := func() {
		if firstTokenMs != nil {
			return
		}
		ms := int(time.Since(startTime).Milliseconds())
		firstTokenMs = &ms
	}
	recordFirstTokenTimeoutGuardSample := func() {
		if firstTokenTimeoutGuardSampleMS != nil {
			return
		}
		ms := int(time.Since(startTime).Milliseconds())
		firstTokenTimeoutGuardSampleMS = &ms
	}

	writeSafeChatPlaceholder := func(createdChunks []apicompat.ChatCompletionsChunk) bool {
		if !safeTokenPlaceholder || safeTokenPlaceholderSent || clientDisconnected || clientOutputStarted {
			return false
		}
		_ = createdChunks
		chatState := apicompat.NewResponsesEventToChatState()
		chatState.GrokServerSideSearch = account != nil && account.Platform == PlatformGrok
		chatState.Model = state.Model
		if coordinator := openAIPlaceholderCoordinatorFromContext(c); coordinator != nil {
			snapshot := coordinator.snapshot()
			if snapshot.ChatID != "" {
				chatState.ID = snapshot.ChatID
			}
			if snapshot.ChatCreated > 0 {
				chatState.Created = snapshot.ChatCreated
			}
		}
		empty := ""
		roleChunk := apicompat.ChatCompletionsChunk{
			ID:      chatState.ID,
			Object:  "chat.completion.chunk",
			Created: chatState.Created,
			Model:   chatState.Model,
			Choices: []apicompat.ChatChunkChoice{{
				Index:        0,
				Delta:        apicompat.ChatDelta{Role: "assistant"},
				FinishReason: nil,
			}},
		}
		contentChunk := apicompat.ChatCompletionsChunk{
			ID:      chatState.ID,
			Object:  "chat.completion.chunk",
			Created: chatState.Created,
			Model:   chatState.Model,
			Choices: []apicompat.ChatChunkChoice{{
				Index:        0,
				Delta:        apicompat.ChatDelta{Content: &empty},
				FinishReason: nil,
			}},
		}
		roleSSE, roleErr := apicompat.ChatChunkToSSE(roleChunk)
		contentSSE, contentErr := apicompat.ChatChunkToSSE(contentChunk)
		if roleErr != nil || contentErr != nil {
			return false
		}
		if written := writeOpenAISafePlaceholder(c, roleSSE+contentSSE, chatState.ID, chatState.Created); openAIGatewayFrameWriteFailed(c, written) {
			clientDisconnected = true
			return true
		}
		headersWritten = true
		state.ID = chatState.ID
		state.Created = chatState.Created
		state.SentRole = true
		pendingSSE = pendingSSE[:0]
		// Safe and timeout placeholders are independent controls. A safe chunk
		// must not consume the configured timeout placeholder.
		safeTokenPlaceholderSent = true
		return true
	}
	writeFirstTokenTimeoutChatPlaceholder := func() bool {
		if firstTokenTimeoutPlaceholder <= 0 || firstTokenTimeoutPlaceholderSent || clientDisconnected || downstreamTTFTObserved {
			return false
		}
		placeholderState := writeOpenAIRequestFirstTokenTimeoutPlaceholder(
			c,
			startTime,
			state.Model,
			openAIRequestFirstTokenPlaceholderDialectChatCompletions,
		)
		if !placeholderState.Sent && !OpenAIRequestUpstreamCommitted(c) {
			clientDisconnected = true
			return true
		}
		headersWritten = true
		if placeholderState.ChatID != "" {
			state.ID = placeholderState.ChatID
		}
		if placeholderState.ChatCreated > 0 {
			state.Created = placeholderState.ChatCreated
		}
		state.SentRole = true
		pendingSSE = pendingSSE[:0]
		firstTokenTimeoutPlaceholderSent = true
		firstTokenTimeoutPlaceholderID = placeholderState.ChatID
		// The timeout chunk already fulfills the compatibility placeholder role.
		safeTokenPlaceholderSent = true
		return true
	}

	resultWithUsage := func() *OpenAIForwardResult {
		return &OpenAIForwardResult{
			RequestID:                     requestID,
			SearchCount:                   search.count,
			Usage:                         usage,
			Model:                         originalModel,
			BillingModel:                  billingModel,
			UpstreamModel:                 upstreamModel,
			UpstreamResponseModel:         observedUpstreamResponseModel(c),
			UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
			Stream:                        true,
			TerminalEventType:             terminalEventType,
			ClientDisconnect:              clientDisconnected,
			Duration:                      time.Since(startTime),
			FirstTokenMs:                  firstTokenMs,
		}
	}

	processDataLine := func(payload string) bool {
		if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
			observer.ObserveOpenAI([]byte(payload), strings.TrimSpace(gjson.Get(payload, "type").String()))
		}
		if countGrokSearch {
			search.observe([]byte(payload))
		}
		var event apicompat.ResponsesStreamEvent
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			logger.L().Warn("openai chat_completions stream: failed to parse event",
				zap.Error(err),
				zap.String("request_id", requestID),
			)
			return false
		}
		refusalDetector.ObservePayload([]byte(payload))

		isTerminalEvent := isOpenAICompatResponsesTerminalEvent(event.Type)
		if isTerminalEvent {
			terminalEventType = strings.ToLower(strings.TrimSpace(event.Type))
			if event.Usage != nil {
				usage = copyOpenAIUsageFromResponsesUsage(event.Usage)
			}
			if event.Response != nil && event.Response.Usage != nil {
				usage = copyOpenAIUsageFromResponsesUsage(event.Response.Usage)
			}
			normalizeOpenAIResponsesStreamEventForDownstreamWithMarkup(&event, downstreamCacheUsageMode, downstreamCacheMarkup)
		}
		if strings.TrimSpace(event.Type) == "response.failed" {
			payloadBytes := []byte(payload)
			message := extractOpenAISSEErrorMessage(payloadBytes)
			if decision := s.handleOpenAICyberPolicyEvent(c, account, false, requestID, payloadBytes, nil); decision.Matched {
				if !clientDisconnected {
					writeStreamHeaders()
					clientMsg := safeOpenAICyberPolicyClientMessage
					if _, err := fmt.Fprint(c.Writer, buildChatStreamErrorSSE("invalid_request_error", clientMsg)); err == nil {
						_, _ = fmt.Fprint(c.Writer, "data: [DONE]\n\n")
						if fl, ok := c.Writer.(http.Flusher); ok {
							fl.Flush()
						}
					}
					clientDisconnected = true
				}
				return true
			}
			if openAIStreamFailedEventShouldFailover(payloadBytes, message) {
				streamFailoverErr = s.newOpenAIStreamFailoverError(c, account, false, requestID, payloadBytes, message)
				return true
			}
			message = s.recordOpenAIStreamUpstreamError(c, account, false, requestID, "http_error", payloadBytes, message)
			defaultStatus, defaultErrType, defaultMsg := http.StatusBadGateway, "upstream_error", message
			if status, errType, errMsg, matched := applyOpenAIStreamFailedErrorPassthroughRule(
				c, account.Platform, payloadBytes, message,
			); matched {
				if errMsg == "" {
					errMsg = defaultMsg
				}
				defaultStatus, defaultErrType, defaultMsg = status, errType, errMsg
				MarkResponseCommitted(c)
			}
			errorPayload, _ := json.Marshal(gin.H{
				"error": gin.H{
					"type":    defaultErrType,
					"message": defaultMsg,
				},
			})
			if c != nil && c.Writer != nil && !c.Writer.Written() {
				writeChatCompletionsError(c, defaultStatus, defaultErrType, defaultMsg)
				clientOutputStarted = true
			} else if c != nil && c.Writer != nil && !clientDisconnected {
				if _, err := fmt.Fprintf(c.Writer, "data: %s\n\n", errorPayload); err != nil {
					clientDisconnected = true
					logger.L().Info("openai chat_completions stream: client disconnected while writing upstream error",
						zap.String("request_id", requestID),
					)
				}
			}
			if !clientDisconnected {
				c.Writer.Flush()
			}
			streamNonFailoverErr = fmt.Errorf("upstream response failed: %s", message)
			return true
		}
		chunks := apicompat.ResponsesEventToChatChunks(&event, state)
		if firstTokenTimeoutPlaceholderID != "" {
			state.ID = firstTokenTimeoutPlaceholderID
		}
		if strings.TrimSpace(event.Type) == "response.created" && writeSafeChatPlaceholder(chunks) {
			return false
		}
		chunksStartRealOutput := openAICompatEventStartsRealChatOutput(&event)
		if !clientDisconnected {
			for _, chunk := range chunks {
				refusalDetector.ObserveChatChunk(chunk)
				sse, err := apicompat.ChatChunkToSSE(chunk)
				if err != nil {
					logger.L().Warn("openai chat_completions stream: failed to marshal chunk",
						zap.Error(err),
						zap.String("request_id", requestID),
					)
					continue
				}
				// Role and lifecycle chunks belong to the current upstream
				// attempt. Keep them private until real output commits that
				// attempt, so a timeout placeholder can still switch accounts.
				if !clientOutputStarted && !chunksStartRealOutput {
					pendingSSE = append(pendingSSE, sse)
					continue
				}
				if !clientOutputStarted && !refusalDetector.ShouldReleaseClientOutput() {
					refusalDetector.MarkClientOutputPending()
					if !refusalDetector.ShouldReleaseClientOutput() {
						pendingSSE = append(pendingSSE, sse)
						continue
					}
				}
				if !clientOutputStarted {
					writeStreamHeaders()
					for _, pending := range pendingSSE {
						if _, err := fmt.Fprint(c.Writer, pending); err != nil {
							clientDisconnected = true
							logger.L().Info("openai chat_completions stream: client disconnected while flushing pending chunks",
								zap.String("request_id", requestID),
							)
							break
						}
						if chunksStartRealOutput {
							recordFirstTokenTimeoutGuardSample()
						}
						markFirstToken()
					}
					pendingSSE = pendingSSE[:0]
					clientOutputStarted = !clientDisconnected
					if clientDisconnected {
						break
					}
				}
				if _, err := fmt.Fprint(c.Writer, sse); err != nil {
					clientDisconnected = true
					logger.L().Info("openai chat_completions stream: client disconnected, continuing to drain upstream for billing",
						zap.String("request_id", requestID),
					)
					break
				}
				if chunksStartRealOutput {
					downstreamTTFTObserved = true
					recordFirstTokenTimeoutGuardSample()
				}
				markFirstToken()
			}
		}
		if len(chunks) > 0 && !clientDisconnected && clientOutputStarted {
			c.Writer.Flush()
		}
		return isTerminalEvent
	}

	finalizeStream := func() (*OpenAIForwardResult, error) {
		if streamFailoverErr != nil {
			if !openAIStreamClientOutputStarted(c, clientOutputStarted) {
				return nil, streamFailoverErr
			}
			return resultWithUsage(), streamFailoverErr
		}
		if streamNonFailoverErr != nil {
			return resultWithUsage(), streamNonFailoverErr
		}
		if finalChunks := apicompat.FinalizeResponsesChatStream(state); len(finalChunks) > 0 && !clientDisconnected {
			for _, chunk := range finalChunks {
				refusalDetector.ObserveChatChunk(chunk)
				sse, err := apicompat.ChatChunkToSSE(chunk)
				if err != nil {
					continue
				}
				if !clientOutputStarted && !refusalDetector.ShouldReleaseClientOutput() {
					refusalDetector.MarkClientOutputPending()
					if !refusalDetector.ShouldReleaseClientOutput() {
						pendingSSE = append(pendingSSE, sse)
						continue
					}
				}
				if !clientOutputStarted {
					writeStreamHeaders()
					for _, pending := range pendingSSE {
						if _, err := fmt.Fprint(c.Writer, pending); err != nil {
							clientDisconnected = true
							logger.L().Info("openai chat_completions stream: client disconnected during pending final flush",
								zap.String("request_id", requestID),
							)
							break
						}
					}
					pendingSSE = pendingSSE[:0]
					clientOutputStarted = !clientDisconnected
					if clientDisconnected {
						break
					}
				}
				if _, err := fmt.Fprint(c.Writer, sse); err != nil {
					clientDisconnected = true
					logger.L().Info("openai chat_completions stream: client disconnected during final flush",
						zap.String("request_id", requestID),
					)
					break
				}
				markFirstToken()
			}
		}
		if !clientDisconnected && !clientOutputStarted {
			if refusalDetector.IsSilentRefusal() {
				return nil, newOpenAISilentRefusalFailoverError(c, account, requestID)
			}
			if len(pendingSSE) > 0 {
				writeStreamHeaders()
				for _, pending := range pendingSSE {
					if _, err := fmt.Fprint(c.Writer, pending); err != nil {
						clientDisconnected = true
						logger.L().Info("openai chat_completions stream: client disconnected during final pending flush",
							zap.String("request_id", requestID),
						)
						break
					}
					markFirstToken()
				}
				pendingSSE = pendingSSE[:0]
				clientOutputStarted = !clientDisconnected
			}
		}
		// Send [DONE] sentinel
		if !clientDisconnected {
			writeStreamHeaders()
			if _, err := fmt.Fprint(c.Writer, "data: [DONE]\n\n"); err != nil {
				clientDisconnected = true
				logger.L().Info("openai chat_completions stream: client disconnected during done flush",
					zap.String("request_id", requestID),
				)
			}
			clientOutputStarted = !clientDisconnected
		}
		if !clientDisconnected {
			c.Writer.Flush()
		}
		if !clientDisconnected && (terminalEventType == "response.completed" || terminalEventType == "response.done") && firstTokenTimeoutGuardSampleMS != nil {
			s.recordOpenAIFirstTokenTimeoutPlaceholderGuardSample(account, originalModel, *firstTokenTimeoutGuardSampleMS)
		}
		return resultWithUsage(), nil
	}

	handleScanErr := func(err error) {
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			logger.L().Warn("openai chat_completions stream: read error",
				zap.Error(err),
				zap.String("request_id", requestID),
			)
		}
	}
	missingTerminalErr := func() (*OpenAIForwardResult, error) {
		return resultWithUsage(), fmt.Errorf("stream usage incomplete: missing terminal event")
	}
	processFrame := func(frame openAICompatSSEFrame) bool {
		payload := openAICompatPayloadWithEventType(frame.Data, frame.EventType)
		if strings.TrimSpace(payload) == "[DONE]" {
			return false
		}
		return processDataLine(payload)
	}

	// Determine keepalive interval
	keepaliveInterval := time.Duration(0)
	if s.cfg != nil && s.cfg.Gateway.StreamKeepaliveInterval > 0 {
		keepaliveInterval = time.Duration(s.cfg.Gateway.StreamKeepaliveInterval) * time.Second
	}

	// No keepalive: fast synchronous path
	if streamInterval <= 0 && keepaliveInterval <= 0 && firstTokenTimeoutPlaceholder <= 0 {
		var parser openAICompatSSEFrameParser
		for scanner.Scan() {
			line := scanner.Text()
			frame, ok := parser.AddLine(line)
			if !ok {
				continue
			}
			if strings.TrimSpace(frame.Data) == "[DONE]" {
				return missingTerminalErr()
			}
			if processFrame(frame) {
				return finalizeStream()
			}
		}
		if err := scanner.Err(); err != nil {
			handleScanErr(err)
			return resultWithUsage(), fmt.Errorf("stream usage incomplete: %w", err)
		}
		if frame, ok := parser.Finish(); ok {
			if strings.TrimSpace(frame.Data) == "[DONE]" {
				return missingTerminalErr()
			}
			if processFrame(frame) {
				return finalizeStream()
			}
		}
		return missingTerminalErr()
	}

	// With keepalive: goroutine + channel + select
	type scanEvent struct {
		line string
		err  error
	}
	events := make(chan scanEvent, 16)
	done := make(chan struct{})
	var lastReadAt int64
	atomic.StoreInt64(&lastReadAt, time.Now().UnixNano())
	sendEvent := func(ev scanEvent) bool {
		select {
		case events <- ev:
			return true
		case <-done:
			return false
		}
	}
	go func() {
		defer close(events)
		for scanner.Scan() {
			atomic.StoreInt64(&lastReadAt, time.Now().UnixNano())
			if !sendEvent(scanEvent{line: scanner.Text()}) {
				return
			}
		}
		if err := scanner.Err(); err != nil {
			_ = sendEvent(scanEvent{err: err})
		}
	}()
	defer close(done)

	var keepaliveTicker *time.Ticker
	if keepaliveInterval > 0 {
		keepaliveTicker = time.NewTicker(keepaliveInterval)
		defer keepaliveTicker.Stop()
	}
	var keepaliveCh <-chan time.Time
	if keepaliveTicker != nil {
		keepaliveCh = keepaliveTicker.C
	}
	placeholderStartTime := openAIRequestPlaceholderEffectiveStartTime(c, startTime, firstTokenTimeoutPlaceholder)
	firstTokenTimeoutTimer, firstTokenTimeoutCh, firstTokenTimeoutBudgetExpired := openAIHTTPFirstTokenPlaceholderTimer(placeholderStartTime, firstTokenTimeoutPlaceholder)
	if firstTokenTimeoutTimer != nil {
		defer firstTokenTimeoutTimer.Stop()
	}
	if firstTokenTimeoutBudgetExpired {
		writeFirstTokenTimeoutChatPlaceholder()
	}
	lastDataAt := time.Now()
	var parser openAICompatSSEFrameParser

	for {
		select {
		case ev, ok := <-events:
			if !ok {
				if frame, ok := parser.Finish(); ok {
					if strings.TrimSpace(frame.Data) == "[DONE]" {
						return missingTerminalErr()
					}
					if processFrame(frame) {
						return finalizeStream()
					}
				}
				return missingTerminalErr()
			}
			if ev.err != nil {
				handleScanErr(ev.err)
				return resultWithUsage(), fmt.Errorf("stream usage incomplete: %w", ev.err)
			}
			lastDataAt = time.Now()
			line := ev.line
			frame, ok := parser.AddLine(line)
			if !ok {
				continue
			}
			if strings.TrimSpace(frame.Data) == "[DONE]" {
				return missingTerminalErr()
			}
			if processFrame(frame) {
				return finalizeStream()
			}

		case <-intervalCh:
			lastRead := time.Unix(0, atomic.LoadInt64(&lastReadAt))
			if time.Since(lastRead) < streamInterval {
				continue
			}
			if clientDisconnected {
				return resultWithUsage(), fmt.Errorf("stream usage incomplete after timeout")
			}
			logger.L().Warn("openai chat_completions stream: data interval timeout",
				zap.String("request_id", requestID),
				zap.String("model", originalModel),
				zap.Duration("interval", streamInterval),
			)
			return resultWithUsage(), fmt.Errorf("stream data interval timeout")

		case <-firstTokenTimeoutCh:
			firstTokenTimeoutCh = nil
			writeFirstTokenTimeoutChatPlaceholder()

		case <-keepaliveCh:
			if clientDisconnected {
				continue
			}
			if refusalDetector.Enabled() && !clientOutputStarted {
				continue
			}
			if time.Since(lastDataAt) < keepaliveInterval {
				continue
			}
			// Send SSE comment as keepalive
			writeStreamHeaders()
			if _, err := fmt.Fprint(c.Writer, ":\n\n"); err != nil {
				logger.L().Info("openai chat_completions stream: client disconnected during keepalive",
					zap.String("request_id", requestID),
				)
				clientDisconnected = true
				continue
			}
			c.Writer.Flush()
		}
	}
}

// writeChatCompletionsError writes an error response in OpenAI Chat Completions format.
func writeChatCompletionsError(c *gin.Context, statusCode int, errType, message string) {
	MarkResponseCommitted(c)
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	})
}

func buildChatStreamErrorSSE(errType, message string) string {
	payload, err := json.Marshal(gin.H{
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	})
	if err != nil {
		return "event: error\ndata: {\"error\":{\"type\":\"api_error\",\"message\":\"Upstream request failed\"}}\n\n"
	}
	return "event: error\ndata: " + string(payload) + "\n\n"
}
