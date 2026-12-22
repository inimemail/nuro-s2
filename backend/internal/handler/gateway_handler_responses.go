package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// Responses handles OpenAI Responses API endpoint for Anthropic platform groups.
// POST /v1/responses
// This converts Responses API requests to Anthropic format, forwards to Anthropic
// upstream, and converts responses back to Responses format.
func (h *GatewayHandler) Responses(c *gin.Context) {
	defer finishRefusalAudit(c)
	streamStarted := false

	requestStart := time.Now()

	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok {
		h.responsesErrorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	if rejectSystemOneOnlyPlatform(c, apiKey, h.responsesErrorResponse) {
		return
	}

	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		h.responsesErrorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	reqLog := requestLogger(
		c,
		"handler.gateway.responses",
		zap.Int64("user_id", subject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
	)

	// Read request body
	body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if maxErr, ok := extractMaxBytesError(err); ok {
			h.responsesErrorResponse(c, http.StatusRequestEntityTooLarge, "invalid_request_error", buildBodyTooLargeMessage(maxErr.Limit))
			return
		}
		status, message := requestBodyReadFailure(c.Request, err)
		h.responsesErrorResponse(c, status, "invalid_request_error", message)
		return
	}

	if len(body) == 0 {
		h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Request body is empty")
		return
	}

	setOpsRequestContext(c, "", false)

	// Validate JSON
	if !gjson.ValidBytes(body) {
		h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
		return
	}

	// Extract model and stream using gjson (like OpenAI handler)
	modelResult := gjson.GetBytes(body, "model")
	if !modelResult.Exists() || modelResult.Type != gjson.String || modelResult.String() == "" {
		h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}
	reqModel := modelResult.String()
	reqStream, ok := parseOpenAICompatibleStream(body)
	if !ok {
		h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", invalidStreamFieldTypeMessage)
		return
	}
	reqLog = reqLog.With(zap.String("model", reqModel), zap.Bool("stream", reqStream))
	if apiKey.Group != nil && apiKey.Group.Platform == service.PlatformAnthropic {
		originalEffort := service.ExtractOpenAIReasoningEffort(body)
		c.Request = c.Request.WithContext(service.WithRequestedReasoningEffort(c.Request.Context(), originalEffort))
		adjusted, _, policyErr := service.ApplyOpenAIReasoningEffortPolicyWithAction(body, apiKey.Group.MaxReasoningEffort, apiKey.Group.ReasoningEffortMappings, apiKey.Group.MaxReasoningEffortOverLimit)
		if policyErr != nil {
			h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", policyErr.Error())
			return
		}
		body = adjusted
	}

	setOpsRequestContext(c, reqModel, reqStream)
	setOpsEndpointContext(c, "", int16(service.RequestTypeFromLegacy(reqStream, false)))
	requestCtx := c.Request.Context()
	// The validated JSON is only rewritten by the reasoning-effort policy.
	if service.IsExplicitImageGenerationIntentForValidJSON("/v1/responses", reqModel, body) {
		requestCtx = service.WithOpenAIImageGenerationIntent(requestCtx)
	}

	// 解析渠道级模型映射
	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(requestCtx, apiKey.GroupID, reqModel)
	if geminiImageGenerationRejected(c, apiKey, nil, reqModel, channelMapping.MappedModel) {
		h.responsesErrorResponse(c, http.StatusBadRequest, "invalid_request_error", service.ImageGenerationPermissionMessage())
		return
	}

	// Claude Code only restriction:
	// /v1/responses is never a Claude Code endpoint.
	// When claude_code_only is enabled, this endpoint is rejected.
	// The existing service-layer checkClaudeCodeRestriction handles degradation
	// to fallback groups when the Forward path calls SelectAccountForModelWithExclusions.
	// Here we just reject at handler level since /v1/responses clients can't be Claude Code.
	if apiKey.Group != nil && apiKey.Group.ClaudeCodeOnly {
		h.responsesErrorResponse(c, http.StatusForbidden, "permission_error",
			"This group is restricted to Claude Code clients (/v1/messages only)")
		return
	}

	if decision := h.checkContentModeration(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, reqModel, body); decision != nil && decision.Blocked {
		h.responsesErrorResponse(c, contentModerationStatus(decision), contentModerationErrorCode(decision), decision.Message)
		return
	}

	// Error passthrough binding
	if h.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.errorPassthroughService)
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)

	service.SetOpsLatencyMs(c, service.OpsAuthLatencyMsKey, time.Since(requestStart).Milliseconds())

	// 1. Acquire user concurrency slot
	maxWait := service.CalculateMaxWaitWithExtra(subject.Concurrency, h.concurrencyHelper.userWaitingExtra())
	canWait, err := h.concurrencyHelper.IncrementWaitCount(c.Request.Context(), subject.UserID, maxWait)
	waitCounted := false
	if err != nil {
		reqLog.Warn("gateway.responses.user_wait_counter_increment_failed", zap.Error(err))
	} else if !canWait {
		h.concurrencyHelper.setRetryAfter(c)
		h.responsesErrorResponse(c, http.StatusTooManyRequests, "rate_limit_error", "Too many pending requests, please retry later")
		return
	}
	if err == nil && canWait {
		waitCounted = true
	}
	defer func() {
		if waitCounted {
			h.concurrencyHelper.DecrementWaitCount(c.Request.Context(), subject.UserID)
		}
	}()

	userReleaseFunc, err := h.concurrencyHelper.AcquireUserSlotWithWait(c, subject.UserID, subject.Concurrency, reqStream, &streamStarted)
	if err != nil {
		reqLog.Warn("gateway.responses.user_slot_acquire_failed", zap.Error(err))
		h.handleConcurrencyError(c, err, "user", streamStarted)
		return
	}
	if waitCounted {
		h.concurrencyHelper.DecrementWaitCount(c.Request.Context(), subject.UserID)
		waitCounted = false
	}
	slotGuard, slotCtx, finishSlots := h.nonStreamSlotContext(c.Request.Context(), reqStream)
	defer finishSlots()
	userReleaseFunc = wrapReleaseOnDone(slotCtx, userReleaseFunc)
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	// 2. Re-check billing
	if err := h.billingCacheService.CheckBillingEligibility(requestCtx, apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(requestCtx, apiKey)); err != nil {
		reqLog.Info("gateway.responses.billing_check_failed", zap.Error(err))
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.responsesErrorResponse(c, status, code, message)
		return
	}

	// Parse request for session hash
	parsedReq, _ := service.ParseGatewayRequestForValidJSON(body, "responses")
	if parsedReq == nil {
		parsedReq = &service.ParsedRequest{Model: reqModel, Stream: reqStream, Body: body}
	}
	parsedReq.SessionContext = &service.SessionContext{
		ClientIP:  ip.GetClientIP(c),
		UserAgent: c.GetHeader("User-Agent"),
		APIKeyID:  apiKey.ID,
	}
	sessionHash := h.gatewayService.GenerateSessionHash(parsedReq)
	if apiKey.Group != nil && apiKey.Group.Platform == service.PlatformAnthropic &&
		h.gatewayService.AnthropicCacheBoostUpstreamPriorityAvailableForGroup(requestCtx, apiKey.GroupID, reqModel) {
		if affinityHash := service.DeriveAnthropicCacheBoostUpstreamAffinityHash(reqModel, body); affinityHash != "" {
			requestCtx = service.WithAnthropicCacheAffinitySession(
				requestCtx,
				affinityHash,
				service.DeriveAnthropicCacheAffinityStickyTTL(body),
			)
			c.Request = c.Request.WithContext(requestCtx)
		}
	}

	var geminiParentAccountID int64
	platform, resolvedPlatform := service.ResolvedTargetPlatformFromContext(requestCtx)
	if !resolvedPlatform && apiKey.Group != nil {
		platform = apiKey.Group.Platform
	}
	if previous := gjson.GetBytes(body, "previous_response_id").String(); previous != "" &&
		platform == service.PlatformGemini && h.geminiCompatService != nil {
		requestCtx, geminiParentAccountID, err = h.geminiCompatService.LoadResponsesHistory(requestCtx, apiKey, previous)
		if err != nil {
			service.WriteGeminiPreviousResponseNotFound(c)
			return
		}
	}
	// 3. Account selection + failover loop
	fs := NewFailoverState(h.maxAccountSwitches, false)

	var stickyExpected int64
	stickyObserved := false

	for {
		retryAccountID := fs.pendingSameAccountRetryID()
		var selection *service.AccountSelectionResult
		if geminiParentAccountID > 0 {
			selection, err = h.gatewayService.SelectRequiredAccountWithLoadAwareness(
				requestCtx, apiKey.GroupID, geminiParentAccountID, sessionHash, reqModel, fs.FailedAccountIDs,
			)
		} else if retryAccountID > 0 {
			selection, err = h.gatewayService.SelectRequiredAccountWithLoadAwareness(
				requestCtx, apiKey.GroupID, retryAccountID, sessionHash, reqModel, fs.FailedAccountIDs,
			)
		} else {
			selection, err = h.gatewayService.SelectAccountWithLoadAwareness(requestCtx, apiKey.GroupID, sessionHash, reqModel, fs.FailedAccountIDs, "", int64(0))
		}
		if (err != nil || selection == nil || selection.Account == nil) && retryAccountID > 0 {
			switch fs.settleUnavailableSameAccountRetry(requestCtx, h.gatewayService) {
			case FailoverContinue:
				continue
			case FailoverCanceled:
				failoverClientGone(c)
				return
			default:
				h.handleResponsesFailoverExhausted(c, fs.LastFailoverErr, streamStarted)
				return
			}
		}
		if err != nil {
			if len(fs.FailedAccountIDs) == 0 {
				markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
				cls := selectionUnavailable(c, apiKey, err)
				h.responsesErrorResponse(c, cls.Status, cls.ErrType, cls.Message)
				return
			}
			action := fs.HandleSelectionExhausted(requestCtx)
			switch action {
			case FailoverContinue:
				continue
			case FailoverCanceled:
				failoverClientGone(c)
				return
			default:
				if fs.LastFailoverErr != nil {
					h.handleResponsesFailoverExhausted(c, fs.LastFailoverErr, streamStarted)
				} else {
					h.responsesErrorResponse(c, http.StatusBadGateway, "server_error", "All available accounts exhausted")
				}
				return
			}
		}
		if !stickyObserved && selection.StickyObserved {
			stickyExpected = selection.StickyAccountID
			stickyObserved = true
		}

		account := selection.Account
		setOpsSelectedAccount(c, account.ID, account.Platform)

		// 4. Acquire account concurrency slot
		accountReleaseFunc := selection.ReleaseFunc
		if !selection.Acquired {
			if selection.WaitPlan == nil {
				if retryAccountID > 0 {
					_ = fs.settleUnavailableSameAccountRetry(requestCtx, h.gatewayService)
				}
				markOpsRoutingCapacityLimited(c)
				h.responsesErrorResponse(c, http.StatusServiceUnavailable, "api_error", "No available accounts")
				return
			}
			accountReleaseFunc, err = h.concurrencyHelper.AcquireAccountSlotWithWaitTimeout(
				c,
				account.ID,
				selection.WaitPlan.MaxConcurrency,
				selection.WaitPlan.Timeout,
				reqStream,
				&streamStarted,
				account.Platform,
			)
			if err != nil {
				if retryAccountID > 0 {
					_ = fs.settleUnavailableSameAccountRetry(requestCtx, h.gatewayService)
				}
				reqLog.Warn("gateway.responses.account_slot_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
				h.handleConcurrencyError(c, err, "account", streamStarted)
				return
			}
		}
		accountReleaseFunc = wrapReleaseOnDone(slotCtx, accountReleaseFunc)
		fs.clearPendingSameAccountRetry()

		// 5. Forward request
		writerSizeBeforeForward := c.Writer.Size()
		forwardBody := body
		if channelMapping.Mapped {
			forwardBody = h.gatewayService.ReplaceModelInBody(body, channelMapping.MappedModel)
		}
		markSameAccountAttemptStart(fs.SameAccountRetryStart, account, time.Now())
		var result *service.ForwardResult
		setActualUpstreamEndpoint(c, "")
		if account.Platform == service.PlatformGemini {
			if h.geminiCompatService == nil {
				h.responsesErrorResponse(c, http.StatusBadGateway, "upstream_error", "Service temporarily unavailable")
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
				return
			}
			result, err = h.geminiCompatService.ForwardAsResponses(requestCtx, c, account, forwardBody)
		} else if shouldUseAntigravityCompat(account) {
			if h.antigravityGatewayService == nil {
				h.responsesErrorResponse(c, http.StatusBadGateway, "upstream_error", "Service temporarily unavailable")
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
				return
			}
			setActualUpstreamEndpoint(c, EndpointAntigravityGenerateContent)
			result, err = h.antigravityGatewayService.ForwardAsResponses(requestCtx, c, account, forwardBody, parsedReq)
		} else {
			func() {
				forwardCtx, finishDrain := slotGuard.ForwardContext(requestCtx, account)
				defer finishDrain()
				result, err = h.gatewayService.ForwardAsResponses(forwardCtx, c, account, forwardBody, parsedReq)
			}()
		}

		if service.IsAntigravityCommittedNoContent(err) {
			_ = h.gatewayService.ReleaseFailedStickySession(c.Request.Context(), apiKey.GroupID, sessionHash, account.ID)
		}

		if accountReleaseFunc != nil {
			accountReleaseFunc()
		}

		settleForwardError := err != nil && shouldSettleGatewayForwardResultAfterError(c, writerSizeBeforeForward, result)
		if err != nil && !settleForwardError {
			var failoverErr *service.UpstreamFailoverError
			if errors.As(err, &failoverErr) {
				// Can't failover if streaming content already sent
				if c.Writer.Size() != writerSizeBeforeForward {
					h.reportAccountScheduleResult(account, false, nil)
					h.handleResponsesFailoverExhausted(c, failoverErr, true)
					return
				}
				action := fs.HandleFailoverErrorForAccount(requestCtx, h.gatewayService, account, failoverErr)
				if _, failed := fs.FailedAccountIDs[account.ID]; failed {
					h.reportAccountScheduleResult(account, false, nil)
				}
				switch action {
				case FailoverContinue:
					continue
				case FailoverExhausted:
					h.handleResponsesFailoverExhausted(c, fs.LastFailoverErr, streamStarted)
					return
				case FailoverCanceled:
					failoverClientGone(c)
					return
				}
			}
			upstreamErrorAlreadyCommunicated := gatewayForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err)
			wroteFallback := false
			if !upstreamErrorAlreadyCommunicated {
				wroteFallback = h.ensureForwardErrorResponse(c, streamStarted)
			}
			reqLog.Error("gateway.responses.forward_failed",
				zap.Int64("account_id", account.ID),
				zap.Bool("fallback_error_response_written", wroteFallback),
				zap.Bool("upstream_error_response_already_written", upstreamErrorAlreadyCommunicated),
				zap.Error(err),
			)
			h.reportAccountScheduleResult(account, false, nil)
			return
		}
		if settleForwardError && !result.ClientDisconnect && !gatewayForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err) {
			h.ensureForwardErrorResponse(c, streamStarted)
		}
		if result == nil {
			return
		}
		successfulOutcome, neutralOutcome := classifyGatewayForwardResult(result, err)
		if !successfulOutcome {
			result.FirstTokenMs = nil
		}
		switch {
		case successfulOutcome:
			h.reportAccountScheduleResult(account, true, result.FirstTokenMs)
			if stickyObserved && sessionHash != "" && apiKey.Group != nil && service.IsAdaptiveHealthSchedulingStrategy(apiKey.Group.AccountSchedulingStrategy) {
				if bindErr := h.gatewayService.BindSuccessfulStickySession(requestCtx, apiKey.GroupID, sessionHash, stickyExpected, account.ID); bindErr != nil {
					reqLog.Warn("gateway.responses.bind_health_first_sticky_session_failed", zap.Int64("account_id", account.ID), zap.Error(bindErr))
				}
			}
		case neutralOutcome:
		default:
			h.reportAccountScheduleResult(account, false, nil)
		}
		if !successfulOutcome && !gatewayForwardResultHasBillableUsage(result) {
			return
		}

		// 6. Record usage
		userAgent := c.GetHeader("User-Agent")
		sessionID := service.ExtractClientSessionID(c)
		clientIP := ip.GetClientIP(c)
		requestPayloadHash := service.HashUsageRequestPayload(body)
		inboundEndpoint := GetInboundEndpoint(c)
		upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)

		quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
		h.submitUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
			if err := h.gatewayService.RecordUsage(ctx, &service.RecordUsageInput{
				Result:              result,
				QuotaPlatform:       quotaPlatform,
				APIKey:              apiKey,
				User:                apiKey.User,
				Account:             account,
				Subscription:        subscription,
				InboundEndpoint:     inboundEndpoint,
				UpstreamEndpoint:    upstreamEndpoint,
				UserAgent:           userAgent,
				IPAddress:           clientIP,
				SessionID:           sessionID,
				RequestPayloadHash:  requestPayloadHash,
				SkipAccountLastUsed: !successfulOutcome,
				APIKeyService:       h.apiKeyService,
				ChannelUsageFields:  channelMapping.ToUsageFields(reqModel, result.UpstreamModel),
			}); err != nil {
				reqLog.Error("gateway.responses.record_usage_failed",
					zap.Int64("account_id", account.ID),
					zap.Error(err),
				)
			}
		})
		return
	}
}

// responsesErrorResponse writes an error in OpenAI Responses API format.
func (h *GatewayHandler) responsesErrorResponse(c *gin.Context, status int, code, message string) {
	if service.WriteGatewayCommittedError(c, "responses", code, message) {
		return
	}
	c.JSON(status, gin.H{
		"error": gin.H{
			"code":    code,
			"message": message,
		},
	})
}

// handleResponsesFailoverExhausted writes a failover-exhausted error in Responses format.
func (h *GatewayHandler) handleResponsesFailoverExhausted(c *gin.Context, lastErr *service.UpstreamFailoverError, streamStarted bool) {
	if streamStarted {
		service.WriteGatewayCommittedError(c, "responses", "server_error", "All available accounts exhausted")
		return
	}
	statusCode := http.StatusBadGateway
	if lastErr != nil && lastErr.StatusCode > 0 {
		statusCode = lastErr.StatusCode
	}
	if lastErr != nil && service.IsOpenAISilentRefusalErrorBody(lastErr.ResponseBody) {
		service.SetOpsUpstreamError(c, statusCode, service.OpenAISilentRefusalClientMessage(), "")
		h.responsesErrorResponse(c, http.StatusBadGateway, "upstream_error", service.OpenAISilentRefusalClientMessage())
		return
	}
	h.responsesErrorResponse(c, statusCode, "server_error", "All available accounts exhausted")
}
