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
	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// ForwardAsChatCompletions serves OpenAI Chat Completions clients through
// Gemini accounts. It keeps the client-facing response in Chat Completions
// format while routing the upstream call through Gemini native endpoints.
func (s *GeminiMessagesCompatService) ForwardAsChatCompletions(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
) (*ForwardResult, error) {
	resetGeminiResponseSignal(c)
	startTime := time.Now()

	var ccReq apicompat.ChatCompletionsRequest
	if err := json.Unmarshal(body, &ccReq); err != nil {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
	}
	if strings.TrimSpace(ccReq.Model) == "" {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "model is required")
	}

	originalModel := ccReq.Model
	if isImageGenerationModel(originalModel) || (account != nil && isImageGenerationModel(account.GetMappedModel(originalModel))) {
		ctx = WithNonOpenAIPoolRequestKind(ctx, NonOpenAIPoolRequestKindImage)
	}
	clientStream := ccReq.Stream
	includeUsage := ccReq.StreamOptions != nil && ccReq.StreamOptions.IncludeUsage

	for i := range ccReq.Messages {
		ccReq.Messages[i].ReasoningContent = ""
		ccReq.Messages[i].Reasoning = ""
		if ccReq.Messages[i].Role == "assistant" {
			ccReq.Messages[i].Content = dropChatReasoningContentParts(ccReq.Messages[i].Content)
		}
	}
	responsesReq, err := apicompat.ChatCompletionsToResponsesForGeminiWithMinOutputTokens(
		&ccReq,
		configuredMinOutputTokens(s.cfg),
	)
	if err != nil {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
	}

	anthropicReq, err := apicompat.GeminiResponsesToAnthropicRequest(responsesReq)
	if err != nil {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
	}
	anthropicReq.Stream = clientStream

	claudeBody, err := json.Marshal(anthropicReq)
	if err != nil {
		return nil, fmt.Errorf("marshal chat completions compat request: %w", err)
	}

	return s.forwardClaudeBodyAsChatCompletions(ctx, c, account, claudeBody, originalModel, clientStream, includeUsage, startTime, body, nil)
}

func (s *GeminiMessagesCompatService) forwardClaudeBodyAsChatCompletions(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	claudeBody []byte,
	originalModel string,
	clientStream bool,
	includeUsage bool,
	startTime time.Time,
	originalChatBody []byte,
	responses *geminiResponsesRequest,
) (*ForwardResult, error) {
	var req struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.Unmarshal(claudeBody, &req); err != nil {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
	}
	if strings.TrimSpace(req.Model) == "" {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "model is required")
	}

	mappedModel := req.Model
	if responses != nil || account.Type == AccountTypeAPIKey || account.Type == AccountTypeServiceAccount {
		mappedModel = account.GetMappedModel(req.Model)
	}
	if isImageGenerationModel(mappedModel) {
		ctx = WithNonOpenAIPoolRequestKind(ctx, NonOpenAIPoolRequestKindImage)
	}

	var vertex []bool
	if responses != nil && account.Type == AccountTypeServiceAccount {
		vertex = []bool{true}
	}
	geminiReq, err := convertClaudeMessagesToGeminiGenerateContent(claudeBody, vertex...)
	if err != nil {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
	}
	if geminiImageGenerationDenied(c, geminiReq, originalModel, req.Model, mappedModel) {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", ImageGenerationPermissionMessage())
	}
	geminiReq = ensureGeminiFunctionCallThoughtSignatures(geminiReq)
	geminiReq = applyGeminiCompatThinkingConfig(geminiReq, claudeBody, mappedModel, clientStream)
	responseFormat := json.RawMessage(gjson.GetBytes(originalChatBody, "response_format").Raw)
	if responses != nil {
		responseFormat = responses.format
	}
	if err := validateGeminiChatResponseFormat(responseFormat, mappedModel); err != nil {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
	}
	if len(responseFormat) > 0 && gjson.GetBytes(responseFormat, "type").String() != "text" && !geminiStructuredOutputToolsSupported(mappedModel) && len(gjson.GetBytes(geminiReq, "tools").Array()) > 0 {
		return nil, s.writeChatCompletionsError(c, http.StatusBadRequest, "invalid_request_error", "This model cannot combine tools with structured output")
	}
	geminiReq = applyGeminiChatResponseFormat(geminiReq, responseFormat, mappedModel)

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}

	useUpstreamStream := clientStream
	if account.Type == AccountTypeOAuth && !clientStream && strings.TrimSpace(account.GetCredential("project_id")) != "" {
		useUpstreamStream = true
	}

	buildReq, requestIDHeader := s.buildGeminiChatCompletionsUpstreamRequestFunc(
		account,
		mappedModel,
		geminiReq,
		clientStream,
		useUpstreamStream,
	)

	var resp *http.Response
	var checkedPolicy *ErrorPolicyResult
	maxAttempts := geminiSameAccountMaxAttempts(s.cfg)
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		checkedPolicy = nil
		upstreamReq, idHeader, err := buildReq(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			if failoverErr := s.handleVertexServiceAccountNotFound(ctx, c, account, err); failoverErr != nil {
				return nil, failoverErr
			}
			return nil, s.writeChatCompletionsError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
		}
		requestIDHeader = idHeader

		resp, err = s.httpUpstream.DoWithTLS(upstreamReq, proxyURL, account.ID, account.Concurrency, s.resolveTLSProfile(account))
		if err != nil {
			safeErr := sanitizeUpstreamErrorMessage(err.Error())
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
			if attempt < maxAttempts {
				logger.LegacyPrintf("service.gemini_chat_completions", "Gemini account %d: upstream request failed, retry %d/%d: %v", account.ID, attempt, maxAttempts, err)
				if err := sleepGeminiBackoff(ctx, attempt); err != nil {
					return nil, err
				}
				continue
			}
			setOpsUpstreamError(c, 0, safeErr, "")
			return nil, s.writeChatCompletionsError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
		}

		checkedPolicy, resp = s.checkErrorPolicyInLoop(ctx, account, resp, mappedModel)
		if checkedPolicy != nil && *checkedPolicy != ErrorPolicyNone {
			break
		}

		if resp.StatusCode >= 400 && s.shouldRetryGeminiUpstreamErrorForRequest(ctx, account, resp.StatusCode) {
			respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusForbidden && isGeminiInsufficientScope(resp.Header, respBody) {
				resp = &http.Response{
					StatusCode: resp.StatusCode,
					Header:     resp.Header.Clone(),
					Body:       io.NopCloser(bytes.NewReader(respBody)),
				}
				break
			}
			if resp.StatusCode == http.StatusTooManyRequests {
				s.handleGeminiUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody)
			}
			if attempt < maxAttempts {
				upstreamReqID := resp.Header.Get(requestIDHeader)
				if upstreamReqID == "" {
					upstreamReqID = resp.Header.Get("x-goog-request-id")
				}
				upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(respBody))
				upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
				appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
					ProxyID:            opsUpstreamProxyID(account),
					ProxyName:          opsUpstreamProxyName(account),
					Platform:           account.Platform,
					AccountID:          account.ID,
					AccountName:        account.Name,
					UpstreamStatusCode: resp.StatusCode,
					UpstreamRequestID:  upstreamReqID,
					Kind:               "retry",
					Message:            upstreamMsg,
				})
				logger.LegacyPrintf("service.gemini_chat_completions", "Gemini account %d: upstream status %d, retry %d/%d", account.ID, resp.StatusCode, attempt, maxAttempts)
				if err := sleepGeminiBackoff(ctx, attempt); err != nil {
					return nil, err
				}
				continue
			}
			resp = &http.Response{
				StatusCode: resp.StatusCode,
				Header:     resp.Header.Clone(),
				Body:       io.NopCloser(bytes.NewReader(respBody)),
			}
			break
		}

		break
	}
	defer func() { _ = resp.Body.Close() }()

	requestID := resp.Header.Get(requestIDHeader)
	if requestID == "" {
		requestID = resp.Header.Get("x-goog-request-id")
	}
	if publicID := responseheaders.PublicRequestID(requestID); publicID != "" {
		c.Header("x-request-id", publicID)
	}

	reasoningEffort := geminiForwardedReasoningEffort(geminiReq)

	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if isGeminiCachedContentNotFound(resp.StatusCode, respBody) {
			return nil, s.writeChatCompletionsError(c, http.StatusForbidden, "permission_error", "CachedContent not found (or permission denied)")
		}
		policy := ErrorPolicyNone
		if s.rateLimitService != nil {
			policy = s.finalErrorPolicy(ctx, account, resp.StatusCode, respBody, mappedModel, checkedPolicy)
		}
		if policy == ErrorPolicyNone || policy == ErrorPolicyMatched {
			s.handleGeminiUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, mappedModel)
		}
		evBody := unwrapIfNeeded(account.Type == AccountTypeOAuth, respBody)

		if s.shouldFailoverGeminiUpstreamError(resp.StatusCode) {
			upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(evBody)))
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:            opsUpstreamProxyID(account),
				ProxyName:          opsUpstreamProxyName(account),
				Platform:           account.Platform,
				AccountID:          account.ID,
				AccountName:        account.Name,
				UpstreamStatusCode: resp.StatusCode,
				UpstreamRequestID:  requestID,
				Kind:               "failover",
				Message:            upstreamMsg,
			})
			return nil, &UpstreamFailoverError{
				StatusCode:             resp.StatusCode,
				ResponseBody:           evBody,
				RetryableOnSameAccount: account.IsPoolMode() && account.IsPoolModeRetryableStatus(resp.StatusCode),
			}
		}

		return nil, s.writeGeminiChatCompletionsMappedError(c, account, resp.StatusCode, requestID, evBody)
	}

	var usage *ClaudeUsage
	var firstTokenMs *int
	clientDisconnect := false
	failedOutcome := false
	neutralOutcome := false
	if clientStream {
		streamRes, err := s.handleChatCompletionsStreamingResponseFromGemini(c, resp, startTime, originalModel, account.Type == AccountTypeOAuth, includeUsage, responses)
		if err != nil {
			return nil, err
		}
		usage = streamRes.usage
		firstTokenMs = streamRes.firstTokenMs
		clientDisconnect = streamRes.clientDisconnect
		failedOutcome = streamRes.failedOutcome
		neutralOutcome = streamRes.neutralOutcome
	} else if useUpstreamStream {
		collected, usageObj, collectedNeutral, collectErr := s.collectGeminiSSEWithResourceLimits(c, resp, account.Type == AccountTypeOAuth, false, func(payload []byte) {
			s.observeGeminiCollectedPayload(c, payload)
			if responses != nil {
				responses.grounding.observe(payload)
			}
		})
		usage = usageObj
		if collected != nil {
			if collectedBytes, marshalErr := json.Marshal(collected); marshalErr == nil {
				if sig, ok := detectGeminiResponseSignalInBody(collectedBytes); ok {
					s.markGeminiResponseSignal(c, account, sig, false, requestID)
				} else if isGeminiEmptyResponseBody(collectedBytes) {
					s.markGeminiEmptyResponse(c, account, false, requestID)
				}
			}
		}
		if collectErr != nil || collectedNeutral {
			_ = s.writeChatCompletionsError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
			neutralOutcome = collectedNeutral
			failedOutcome = !collectedNeutral
		} else {
			collectedBytes, _ := json.Marshal(collected)
			usageObj2, conversionErr := s.writeGeminiCompatResponse(c, collected, originalModel, collectedBytes, usageObj, responses)
			if conversionErr != nil {
				return nil, s.writeChatCompletionsError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
			}
			usage = usageObj2
		}
	} else {
		usageResp, responseNeutral, err := s.handleChatCompletionsNonStreamingResponseFromGemini(c, resp, originalModel, account.Type == AccountTypeOAuth, responses)
		if err != nil {
			return nil, err
		}
		usage = usageResp
		neutralOutcome = responseNeutral
	}

	if usage == nil {
		usage = &ClaudeUsage{}
	}

	imageCount := 0
	imageInputSize := s.extractImageInputSize(claudeBody)
	imageSize := normalizeOpenAIImageSizeTier(imageInputSize)
	if (isImageGenerationModel(originalModel) || isGeminiNanoBanana3Model(originalModel) || isGeminiNanoBanana3Model(mappedModel)) && !failedOutcome && !neutralOutcome && !clientDisconnect {
		imageCount = c.GetInt(geminiObservedImageCountKey)
		if imageCount == 0 && !isGeminiNanoBanana3Model(originalModel) && !isGeminiNanoBanana3Model(mappedModel) {
			imageCount = 1
		}
	}

	return &ForwardResult{
		RequestID:        requestID,
		Usage:            *usage,
		Model:            originalModel,
		UpstreamModel:    mappedModel,
		Stream:           clientStream,
		Duration:         time.Since(startTime),
		FirstTokenMs:     firstTokenMs,
		ReasoningEffort:  reasoningEffort,
		ImageCount:       imageCount,
		SearchCount:      geminiNanoSearchCount(c, mappedModel),
		ImageSize:        imageSize,
		ImageInputSize:   imageInputSize,
		ClientDisconnect: clientDisconnect,
		FailedOutcome:    failedOutcome,
		NeutralOutcome:   neutralOutcome,
	}, nil
}

func (s *GeminiMessagesCompatService) buildGeminiChatCompletionsUpstreamRequestFunc(
	account *Account,
	mappedModel string,
	geminiReq []byte,
	clientStream bool,
	useUpstreamStream bool,
) (func(context.Context) (*http.Request, string, error), string) {
	switch account.Type {
	case AccountTypeAPIKey:
		return func(ctx context.Context) (*http.Request, string, error) {
			apiKey := account.GetCredential("api_key")
			if strings.TrimSpace(apiKey) == "" {
				return nil, "", errors.New("gemini api_key not configured")
			}

			baseURL := account.GetGeminiBaseURL(geminicli.AIStudioBaseURL)
			normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
			if err != nil {
				return nil, "", err
			}

			action := "generateContent"
			if clientStream {
				action = "streamGenerateContent"
			}
			fullURL, err := buildGeminiAIStudioModelActionURL(normalizedBaseURL, mappedModel, action, clientStream)
			if err != nil {
				return nil, "", err
			}

			restGeminiReq := normalizeGeminiRequestForAIStudio(geminiReq)
			upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(restGeminiReq))
			if err != nil {
				return nil, "", err
			}
			upstreamReq.Header.Set("Content-Type", "application/json")
			upstreamReq.Header.Set("x-goog-api-key", apiKey)
			return upstreamReq, "x-request-id", nil
		}, "x-request-id"

	case AccountTypeOAuth:
		return func(ctx context.Context) (*http.Request, string, error) {
			if s.tokenProvider == nil {
				return nil, "", errors.New("gemini token provider not configured")
			}
			accessToken, err := s.tokenProvider.GetAccessToken(ctx, account)
			if err != nil {
				return nil, "", err
			}

			projectID := strings.TrimSpace(account.GetCredential("project_id"))
			action := "generateContent"
			if useUpstreamStream {
				action = "streamGenerateContent"
			}

			if projectID != "" {
				baseURL, err := s.validateUpstreamBaseURL(geminicli.GeminiCliBaseURL)
				if err != nil {
					return nil, "", err
				}
				fullURL := fmt.Sprintf("%s/v1internal:%s", strings.TrimRight(baseURL, "/"), action)
				if useUpstreamStream {
					fullURL += "?alt=sse"
				}

				var inner any
				if err := json.Unmarshal(geminiReq, &inner); err != nil {
					return nil, "", fmt.Errorf("failed to parse gemini request: %w", err)
				}
				wrappedBytes, _ := json.Marshal(map[string]any{
					"model":   mappedModel,
					"project": projectID,
					"request": inner,
				})

				upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(wrappedBytes))
				if err != nil {
					return nil, "", err
				}
				upstreamReq.Header.Set("Content-Type", "application/json")
				upstreamReq.Header.Set("Authorization", "Bearer "+accessToken)
				upstreamReq.Header.Set("User-Agent", geminicli.GeminiCLIUserAgent)
				return upstreamReq, "x-request-id", nil
			}

			baseURL := account.GetGeminiBaseURL(geminicli.AIStudioBaseURL)
			normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
			if err != nil {
				return nil, "", err
			}

			fullURL, err := buildGeminiAIStudioModelActionURL(normalizedBaseURL, mappedModel, action, useUpstreamStream)
			if err != nil {
				return nil, "", err
			}

			restGeminiReq := normalizeGeminiRequestForAIStudio(geminiReq)
			upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(restGeminiReq))
			if err != nil {
				return nil, "", err
			}
			upstreamReq.Header.Set("Content-Type", "application/json")
			upstreamReq.Header.Set("Authorization", "Bearer "+accessToken)
			return upstreamReq, "x-request-id", nil
		}, "x-request-id"

	case AccountTypeServiceAccount:
		return func(ctx context.Context) (*http.Request, string, error) {
			action := "generateContent"
			if clientStream {
				action = "streamGenerateContent"
			}
			fullURL, err := buildVertexGeminiAccountURL(account, mappedModel, action, clientStream)
			if err != nil {
				return nil, "", err
			}

			restGeminiReq := normalizeGeminiRequestForAIStudio(geminiReq)
			upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(restGeminiReq))
			if err != nil {
				return nil, "", err
			}
			upstreamReq.Header.Set("Content-Type", "application/json")
			if err := setVertexGeminiAuth(ctx, upstreamReq, account, s.tokenProvider); err != nil {
				return nil, "", err
			}
			return upstreamReq, "x-request-id", nil
		}, "x-request-id"

	default:
		return func(context.Context) (*http.Request, string, error) {
			return nil, "", fmt.Errorf("unsupported account type: %s", account.Type)
		}, "x-request-id"
	}
}

func (s *GeminiMessagesCompatService) handleChatCompletionsNonStreamingResponseFromGemini(
	c *gin.Context,
	resp *http.Response,
	originalModel string,
	isOAuth bool,
	responseOptions ...*geminiResponsesRequest,
) (*ClaudeUsage, bool, error) {
	respBody, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		return nil, false, err
	}
	if isOAuth {
		unwrappedBody, uwErr := unwrapGeminiResponse(respBody)
		if uwErr != nil {
			return nil, false, s.writeChatCompletionsError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
		}
		respBody = unwrappedBody
	}
	s.observeGeminiPayload(c, respBody, false)
	if !geminiNativeResponseIsValid(respBody) {
		return nil, false, s.writeChatCompletionsError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
	}
	if sig, ok := detectGeminiResponseSignalInBody(respBody); ok {
		s.markGeminiResponseSignal(c, nil, sig, false, "")
	} else if isGeminiEmptyResponseBody(respBody) {
		s.markGeminiEmptyResponse(c, nil, false, "")
	}

	var geminiResp map[string]any
	if err := json.Unmarshal(respBody, &geminiResp); err != nil {
		return nil, false, s.writeChatCompletionsError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
	}

	if !geminiResponseAllowsSuccessSideEffects(geminiResp) {
		_ = s.writeChatCompletionsError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
		return extractGeminiUsage(respBody), true, nil
	}
	responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	var responses *geminiResponsesRequest
	if len(responseOptions) != 0 {
		responses = responseOptions[0]
	}
	usage, err := s.writeGeminiCompatResponse(c, geminiResp, originalModel, respBody, nil, responses)
	if err != nil {
		return nil, false, s.writeChatCompletionsError(c, http.StatusBadGateway, "upstream_error", safeUpstreamErrorMessage)
	}

	return usage, false, nil
}

func geminiResponseToChatCompletions(
	geminiResp map[string]any,
	originalModel string,
	rawData []byte,
	usageOverride *ClaudeUsage,
) (*apicompat.ChatCompletionsResponse, *ClaudeUsage, error) {
	response, usage, err := geminiResponseAsResponses(geminiResp, originalModel, rawData, usageOverride)
	if err != nil {
		return nil, usage, err
	}
	return apicompat.ResponsesToChatCompletions(response, originalModel), usage, nil
}

func geminiResponseAsResponses(
	geminiResp map[string]any,
	originalModel string,
	rawData []byte,
	usageOverride *ClaudeUsage,
	observeTool ...func(string, string),
) (*apicompat.ResponsesResponse, *ClaudeUsage, error) {
	claudeRespMap, usage := convertGeminiToClaudeMessage(geminiResp, originalModel, rawData, true, observeTool...)
	if usageOverride != nil && (usageOverride.InputTokens > 0 || usageOverride.OutputTokens > 0 || usageOverride.CacheReadInputTokens > 0) {
		usage = usageOverride
		if usageMap, ok := claudeRespMap["usage"].(map[string]any); ok {
			usageMap["input_tokens"] = usage.InputTokens
			usageMap["output_tokens"] = usage.OutputTokens
			usageMap["cache_read_input_tokens"] = usage.CacheReadInputTokens
		}
	}

	claudeBytes, err := json.Marshal(claudeRespMap)
	if err != nil {
		return nil, nil, err
	}
	var anthropicResp apicompat.AnthropicResponse
	if err := json.Unmarshal(claudeBytes, &anthropicResp); err != nil {
		return nil, nil, err
	}
	return apicompat.AnthropicToResponsesResponse(&anthropicResp), usage, nil
}

func (s *GeminiMessagesCompatService) handleChatCompletionsStreamingResponseFromGemini(
	c *gin.Context,
	resp *http.Response,
	startTime time.Time,
	originalModel string,
	isOAuth bool,
	includeUsage bool,
	responseOptions ...*geminiResponsesRequest,
) (retResult *geminiStreamResult, retErr error) {
	guard := newStreamResourceGuard(resp, c, s.cfg, true, false)
	defer func() {
		if guard.Err() != nil {
			retErr = guard.Err()
			if retResult != nil {
				retResult.failedOutcome = true
				retErr = nil
			}
		}
		guard.Finish()
	}()

	if s.responseHeaderFilter != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	}
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		return nil, errors.New("streaming not supported")
	}

	anthState := apicompat.NewAnthropicEventToResponsesState()
	anthState.Model = originalModel
	ccState := apicompat.NewResponsesEventToChatState()
	ccState.Model = originalModel
	ccState.IncludeUsage = includeUsage
	var responses *geminiResponsesRequest
	if len(responseOptions) != 0 {
		responses = responseOptions[0]
	}
	var toolRestorer *apicompat.ResponsesClientToolStreamRestorer
	if responses != nil {
		toolRestorer = apicompat.NewResponsesClientToolStreamRestorer(responses.tools)
	}

	var usage ClaudeUsage
	var geminiUsage geminiUsageSnapshot
	var firstTokenMs *int
	firstChunk := true
	sawPayload := false
	sawTerminal := false
	neutralOutcome := false
	var bestSignal geminiResponseSignal
	streamResult := func() *geminiStreamResult {
		return &geminiStreamResult{
			usage:          &usage,
			firstTokenMs:   firstTokenMs,
			neutralOutcome: neutralOutcome,
		}
	}
	disconnectedResult := func() *geminiStreamResult {
		result := streamResult()
		result.clientDisconnect = true
		result.neutralOutcome = true
		return result
	}
	failedResult := func() *geminiStreamResult {
		result := streamResult()
		result.failedOutcome = true
		return result
	}
	writeSafeStreamError := func() bool {
		if responses != nil {
			writeSafeGatewayStreamFailure(c, true, anthState)
			return c.Request.Context().Err() == nil
		}
		if _, err := io.WriteString(c.Writer, `data: {"error":{"type":"upstream_error","message":"Upstream request failed"}}`+"\n\n"); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	writeChatChunk := func(chunk apicompat.ChatCompletionsChunk) bool {
		sse, err := apicompat.ChatChunkToSSE(chunk)
		if err != nil {
			return false
		}
		if _, err := io.WriteString(c.Writer, sse); err != nil {
			return true
		}
		return false
	}

	emitResponsesEvent := func(event apicompat.ResponsesStreamEvent) bool {
		if responses != nil {
			for _, restored := range toolRestorer.Restore(event) {
				if restored.Response != nil && (restored.Type == "response.completed" || restored.Type == "response.incomplete") {
					if item := responses.grounding.apply(restored.Response); item != nil {
						index := len(restored.Response.Output) - 1
						started := *item
						started.Status = "in_progress"
						for _, groundingEvent := range []apicompat.ResponsesStreamEvent{
							{Type: "response.output_item.added", Item: &started, OutputIndex: index, SequenceNumber: restored.SequenceNumber},
							{Type: "response.output_item.done", Item: item, OutputIndex: index, SequenceNumber: restored.SequenceNumber + 1},
						} {
							line, err := apicompat.ResponsesEventToSSE(groundingEvent)
							if err != nil {
								return true
							}
							if _, err := io.WriteString(c.Writer, line); err != nil {
								return true
							}
						}
						restored.SequenceNumber += 2
					}
					responses.save(c.Request.Context(), restored.Response)
				}
				line, err := apicompat.ResponsesEventToSSE(restored)
				if err != nil {
					return true
				}
				if _, err := io.WriteString(c.Writer, line); err != nil {
					return true
				}
			}
			return false
		}
		for _, chunk := range apicompat.ResponsesEventToChatChunks(&event, ccState) {
			if writeChatChunk(chunk) {
				return true
			}
		}
		return false
	}
	emitAnthropicEvent := func(evt *apicompat.AnthropicStreamEvent) bool {
		for _, event := range apicompat.AnthropicEventToResponsesEvents(evt, anthState) {
			if emitResponsesEvent(event) {
				return true
			}
		}
		flusher.Flush()
		return false
	}

	messageID := generateAnthropicMsgID()
	if emitAnthropicEvent(&apicompat.AnthropicStreamEvent{
		Type: "message_start",
		Message: &apicompat.AnthropicResponse{
			ID:      messageID,
			Type:    "message",
			Role:    "assistant",
			Model:   originalModel,
			Content: []apicompat.AnthropicContentBlock{},
			Usage:   apicompat.AnthropicUsage{},
		},
	}) {
		return disconnectedResult(), nil
	}

	finishReason := ""
	sawToolUse := false
	nextBlockIndex := 0
	openBlockIndex := -1
	openBlockType := ""
	seenText := ""
	seenThought := ""
	openToolIndex := -1
	openToolName := ""
	openToolID := ""
	seenToolJSON := ""
	var toolBoundary geminiToolCallBoundary

	closeOpenBlock := func() bool {
		if openBlockIndex < 0 {
			return false
		}
		disconnected := emitAnthropicEvent(&apicompat.AnthropicStreamEvent{Type: "content_block_stop"})
		openBlockIndex = -1
		openBlockType = ""
		return disconnected
	}
	closeOpenTool := func() bool {
		if openToolIndex < 0 {
			return false
		}
		disconnected := emitAnthropicEvent(&apicompat.AnthropicStreamEvent{Type: "content_block_stop"})
		openToolIndex = -1
		openToolName = ""
		openToolID = ""
		seenToolJSON = ""
		toolBoundary = geminiToolCallBoundary{}
		return disconnected
	}

	reader := bufio.NewReader(resp.Body)
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			if strings.HasPrefix(trimmed, "data:") {
				payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
				if payload == "[DONE]" {
					sawTerminal = true
				} else if payload != "" {
					rawBytes := []byte(payload)
					if isOAuth {
						innerBytes, uwErr := unwrapGeminiResponse(rawBytes)
						if uwErr != nil {
							if !writeSafeStreamError() {
								return disconnectedResult(), nil
							}
							return failedResult(), nil
						}
						rawBytes = innerBytes
					}
					s.observeGeminiPayload(c, rawBytes, true)
					if responses != nil {
						responses.grounding.observe(rawBytes)
					}
					if !geminiNativeResponseIsValid(rawBytes) {
						if !writeSafeStreamError() {
							return disconnectedResult(), nil
						}
						return failedResult(), nil
					}
					if sig, ok := detectGeminiResponseSignal(rawBytes); ok && sig.Kind > bestSignal.Kind {
						bestSignal = sig
					}

					var geminiResp map[string]any
					if err := json.Unmarshal(rawBytes, &geminiResp); err == nil {
						sawPayload = true
						if firstChunk {
							firstChunk = false
							ms := int(time.Since(startTime).Milliseconds())
							firstTokenMs = &ms
						}
						if fr := extractGeminiFinishReason(geminiResp); fr != "" {
							finishReason = fr
							sawTerminal = true
							if !geminiFinishReasonAllowsSuccessSideEffects(fr) {
								neutralOutcome = true
							}
						}
						if u := geminiUsage.observe(rawBytes); u != nil {
							usage = *u
						}

						for _, part := range extractGeminiParts(geminiResp) {
							if text, ok := part["text"].(string); ok && isGeminiThoughtPart(part) {
								delta, newSeen := computeGeminiTextDelta(seenThought, text)
								seenThought = newSeen
								if delta == "" {
									continue
								}
								if openToolIndex >= 0 {
									if closeOpenTool() {
										return disconnectedResult(), nil
									}
								}
								if openBlockType != "thinking" {
									if closeOpenBlock() {
										return disconnectedResult(), nil
									}
									idx := nextBlockIndex
									nextBlockIndex++
									openBlockIndex = idx
									openBlockType = "thinking"
									if emitAnthropicEvent(&apicompat.AnthropicStreamEvent{
										Type:         "content_block_start",
										Index:        &idx,
										ContentBlock: &apicompat.AnthropicContentBlock{Type: "thinking"},
									}) {
										return disconnectedResult(), nil
									}
								}
								if emitAnthropicEvent(&apicompat.AnthropicStreamEvent{
									Type:  "content_block_delta",
									Delta: &apicompat.AnthropicDelta{Type: "thinking_delta", Thinking: delta},
								}) {
									return disconnectedResult(), nil
								}
								continue
							}
							if text, ok := part["text"].(string); ok && text != "" {
								if openToolIndex >= 0 {
									if closeOpenTool() {
										return disconnectedResult(), nil
									}
								}
								delta, newSeen := computeGeminiTextDelta(seenText, text)
								seenText = newSeen
								if delta == "" {
									continue
								}
								if openBlockType != "text" {
									if closeOpenBlock() {
										return disconnectedResult(), nil
									}
									idx := nextBlockIndex
									nextBlockIndex++
									openBlockIndex = idx
									openBlockType = "text"
									if emitAnthropicEvent(&apicompat.AnthropicStreamEvent{
										Type:  "content_block_start",
										Index: &idx,
										ContentBlock: &apicompat.AnthropicContentBlock{
											Type: "text",
											Text: "",
										},
									}) {
										return disconnectedResult(), nil
									}
								}
								if emitAnthropicEvent(&apicompat.AnthropicStreamEvent{
									Type: "content_block_delta",
									Delta: &apicompat.AnthropicDelta{
										Type: "text_delta",
										Text: delta,
									},
								}) {
									return disconnectedResult(), nil
								}
								continue
							}

							if fc, ok := part["functionCall"].(map[string]any); ok && fc != nil {
								name, _ := fc["name"].(string)
								if strings.TrimSpace(name) == "" {
									name = "tool"
								}
								if closeOpenBlock() {
									return disconnectedResult(), nil
								}
								argsJSONText := geminiToolCallArgsJSON(fc["args"])
								if openToolIndex >= 0 && toolBoundary.startsNewBlock(openToolName, seenToolJSON, argsJSONText, fc) {
									if closeOpenTool() {
										return disconnectedResult(), nil
									}
								}
								if openToolIndex < 0 {
									idx := nextBlockIndex
									nextBlockIndex++
									openToolIndex = idx
									openToolName = name
									sawToolUse = true
									openToolID = "toolu_" + randomHex(8)
									if emitAnthropicEvent(&apicompat.AnthropicStreamEvent{
										Type:  "content_block_start",
										Index: &idx,
										ContentBlock: &apicompat.AnthropicContentBlock{
											Type:  "tool_use",
											ID:    openToolID,
											Name:  name,
											Input: json.RawMessage(`{}`),
										},
									}) {
										return disconnectedResult(), nil
									}
								}

								if responses != nil {
									signature, _ := part["thoughtSignature"].(string)
									responses.recordToolSignature(openToolID, signature)
								}
								delta, newSeen := computeGeminiTextDelta(seenToolJSON, argsJSONText)
								seenToolJSON = newSeen
								toolBoundary.observe(fc)
								if delta != "" {
									if emitAnthropicEvent(&apicompat.AnthropicStreamEvent{
										Type: "content_block_delta",
										Delta: &apicompat.AnthropicDelta{
											Type:        "input_json_delta",
											PartialJSON: delta,
										},
									}) {
										return disconnectedResult(), nil
									}
								}
							}
						}
					} else {
						if !writeSafeStreamError() {
							return disconnectedResult(), nil
						}
						return failedResult(), nil
					}
				}
			}
		}

		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if c != nil && c.Request != nil && c.Request.Context().Err() != nil {
				return disconnectedResult(), nil
			}
			if !writeSafeStreamError() {
				return disconnectedResult(), nil
			}
			return failedResult(), nil
		}
	}

	if c != nil && c.Request != nil && c.Request.Context().Err() != nil {
		return disconnectedResult(), nil
	}
	if bestSignal.Kind != geminiSignalNone {
		s.markGeminiResponseSignal(c, nil, bestSignal, true, "")
	} else if !sawPayload {
		s.markGeminiEmptyResponse(c, nil, true, "")
	}
	if !sawPayload || !sawTerminal {
		if !writeSafeStreamError() {
			return disconnectedResult(), nil
		}
		neutralOutcome = true
		return streamResult(), nil
	}
	if neutralOutcome {
		if !writeSafeStreamError() {
			return disconnectedResult(), nil
		}
		return streamResult(), nil
	}

	if closeOpenBlock() {
		return disconnectedResult(), nil
	}
	if closeOpenTool() {
		return disconnectedResult(), nil
	}

	stopReason := mapGeminiFinishReasonToClaudeStopReason(finishReason)
	if sawToolUse {
		stopReason = "tool_use"
	}
	anthState.InputTokens = usage.InputTokens
	anthState.CacheReadInputTokens = usage.CacheReadInputTokens
	if emitAnthropicEvent(&apicompat.AnthropicStreamEvent{
		Type: "message_delta",
		Delta: &apicompat.AnthropicDelta{
			Type:       "message_delta",
			StopReason: stopReason,
		},
		Usage: &apicompat.AnthropicUsage{
			InputTokens:          usage.InputTokens,
			OutputTokens:         usage.OutputTokens,
			CacheReadInputTokens: usage.CacheReadInputTokens,
		},
	}) {
		return disconnectedResult(), nil
	}
	if emitAnthropicEvent(&apicompat.AnthropicStreamEvent{Type: "message_stop"}) {
		return disconnectedResult(), nil
	}

	for _, event := range apicompat.FinalizeAnthropicResponsesStream(anthState) {
		if emitResponsesEvent(event) {
			return disconnectedResult(), nil
		}
	}
	if responses != nil {
		flusher.Flush()
		return streamResult(), nil
	}
	for _, chunk := range apicompat.FinalizeResponsesChatStream(ccState) {
		if disconnected := writeChatChunk(chunk); disconnected {
			return disconnectedResult(), nil
		}
	}

	if _, err := io.WriteString(c.Writer, "data: [DONE]\n\n"); err != nil {
		return disconnectedResult(), nil
	}
	flusher.Flush()

	return streamResult(), nil
}

func (s *GeminiMessagesCompatService) writeGeminiChatCompletionsMappedError(
	c *gin.Context,
	account *Account,
	upstreamStatus int,
	upstreamRequestID string,
	body []byte,
) error {
	upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(body)))
	setOpsUpstreamError(c, upstreamStatus, upstreamMsg, "")
	if account != nil {
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
			ProxyID:            opsUpstreamProxyID(account),
			ProxyName:          opsUpstreamProxyName(account),
			Platform:           account.Platform,
			AccountID:          account.ID,
			AccountName:        account.Name,
			UpstreamStatusCode: upstreamStatus,
			UpstreamRequestID:  upstreamRequestID,
			Kind:               "http_error",
			Message:            upstreamMsg,
		})
	}

	if status, errType, errMsg, matched := applyErrorPassthroughRule(
		c,
		PlatformGemini,
		upstreamStatus,
		body,
		http.StatusBadGateway,
		"upstream_error",
		"Upstream request failed",
	); matched {
		return s.writeChatCompletionsError(c, status, errType, errMsg)
	}

	statusCode := http.StatusBadGateway
	errType := "upstream_error"
	errMsg := "Upstream request failed"
	if mapped := mapGeminiErrorBodyToClaudeError(body); mapped != nil {
		if mapped.Type != "" {
			errType = mapped.Type
		}
		if mapped.StatusCode > 0 {
			statusCode = mapped.StatusCode
		}
	}

	switch upstreamStatus {
	case http.StatusBadRequest:
		if statusCode == http.StatusBadGateway {
			statusCode = http.StatusBadRequest
		}
		if errType == "upstream_error" {
			errType = "invalid_request_error"
		}
		if errMsg == "Upstream request failed" {
			errMsg = "Invalid request"
		}
	case http.StatusNotFound:
		statusCode = http.StatusNotFound
		if errType == "upstream_error" {
			errType = "not_found_error"
		}
		if errMsg == "Upstream request failed" {
			errMsg = "Resource not found"
		}
	case http.StatusTooManyRequests:
		statusCode = http.StatusTooManyRequests
		if errType == "upstream_error" {
			errType = "rate_limit_error"
		}
		if errMsg == "Upstream request failed" {
			errMsg = "Upstream rate limit exceeded, please retry later"
		}
	case 529:
		statusCode = http.StatusServiceUnavailable
		if errType == "upstream_error" {
			errType = "overloaded_error"
		}
		if errMsg == "Upstream request failed" {
			errMsg = "Upstream service overloaded, please retry later"
		}
	}

	return s.writeChatCompletionsError(c, statusCode, errType, errMsg)
}

func (s *GeminiMessagesCompatService) writeChatCompletionsError(c *gin.Context, status int, errType, message string) error {
	MarkResponseCommitted(c)
	writeOpenAIErrorJSON(c, status, gin.H{
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	})
	return fmt.Errorf("%s", message)
}
