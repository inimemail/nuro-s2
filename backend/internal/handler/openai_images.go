package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// Images handles OpenAI Images API requests.
// POST /v1/images/generations
// POST /v1/images/edits
func (h *OpenAIGatewayHandler) Images(c *gin.Context) {
	streamStarted := false
	defer h.recoverResponsesPanic(c, &streamStarted)

	requestStart := time.Now()

	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}

	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	reqLog := requestLogger(
		c,
		"handler.openai_gateway.images",
		zap.Int64("user_id", subject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
	)
	if !h.ensureResponsesDependencies(c, reqLog) {
		return
	}

	body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if maxErr, ok := extractMaxBytesError(err); ok {
			h.errorResponse(c, http.StatusRequestEntityTooLarge, "invalid_request_error", buildBodyTooLargeMessage(maxErr.Limit))
			return
		}
		status, message := requestBodyReadFailure(c.Request, err)
		h.errorResponse(c, status, "invalid_request_error", message)
		return
	}
	if len(body) == 0 {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Request body is empty")
		return
	}

	if isMultipartImagesContentType(c.GetHeader("Content-Type")) {
		setOpsRequestContext(c, "", false)
	} else {
		setOpsRequestContext(c, "", false)
	}

	parsed, err := h.gatewayService.ParseOpenAIImagesRequest(c, body)
	if err != nil {
		if errors.Is(err, pkghttputil.ErrBodyBudgetExceeded) {
			h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "Request body capacity is temporarily exhausted")
			return
		}
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	reqLog = reqLog.With(
		zap.String("model", parsed.Model),
		zap.Bool("stream", parsed.Stream),
		zap.Bool("multipart", parsed.Multipart),
		zap.String("capability", string(parsed.RequiredCapability)),
		zap.String("img_quality", parsed.Quality),
		zap.String("img_size", parsed.Size),
	)

	if h.maybeHandleImagesAsTask(c, parsed.Endpoint, body, parsed, apiKey, subject) {
		return
	}

	if !service.GroupAllowsImageGenerationForRequest(c.Request.Context(), apiKey.Group, parsed.Endpoint, parsed.Model, body) {
		h.errorResponse(c, http.StatusForbidden, "permission_error", service.ImageGenerationPermissionMessage())
		return
	}
	imageSafetyQueueLimit := 0
	if decision := h.checkContentModeration(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIImages, parsed.Model, parsed.ModerationBody()); decision != nil {
		if decision.Blocked {
			h.errorResponse(c, contentModerationStatus(decision), contentModerationErrorCode(decision), decision.Message)
			return
		}
		imageSafetyQueueLimit = decision.ImageSafetyQueueLimit
	}
	imageReleaseFunc, acquired := h.acquireImageGenerationSlot(c, streamStarted)
	if !acquired {
		return
	}
	if imageReleaseFunc != nil {
		defer imageReleaseFunc()
	}

	if parsed.Multipart {
		setOpsRequestContext(c, parsed.Model, parsed.Stream)
	} else {
		setOpsRequestContext(c, parsed.Model, parsed.Stream)
	}
	setOpsEndpointContext(c, "", int16(service.RequestTypeFromLegacy(parsed.Stream, false)))

	requestCtx := service.WithOpenAIImagesEndpoint(service.WithOpenAIImageGenerationIntent(c.Request.Context()))
	requestCtx = service.WithOpenAIImageAccountSize(requestCtx, parsed.Size)
	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(requestCtx, apiKey.GroupID, parsed.Model)
	parsed.RequiredCapability = parsed.RequiredCapabilityForModel(channelMapping.MappedModel)

	if h.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.errorPassthroughService)
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)

	service.SetOpsLatencyMs(c, service.OpsAuthLatencyMsKey, time.Since(requestStart).Milliseconds())
	routingStart := time.Now()

	userReleaseFunc, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, parsed.Stream, &streamStarted, reqLog)
	if !acquired {
		return
	}
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	if err := h.billingCacheService.CheckBillingEligibility(requestCtx, apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(requestCtx, apiKey)); err != nil {
		reqLog.Info("openai.images.billing_eligibility_check_failed", zap.Error(err))
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.handleStreamingAwareError(c, status, code, message, streamStarted)
		return
	}

	sessionHash := h.gatewayService.GenerateExplicitSessionHash(c, body)

	maxAccountSwitches := h.maxAccountSwitches
	switchCount := 0
	failedAccountIDs := make(map[int64]struct{})
	capacitySkippedIDs := make(map[int64]struct{})
	sameAccountRetryCount := make(map[int64]int)
	sameAccountRetryRuleCount := make(sameAccountRetryRuleCounts)
	sameAccountRetryStartedAt := make(map[int64]time.Time)
	sameAccountRetryAccountID := int64(0)
	var sameAccountRetryAccount *service.Account
	var sameAccountRetryErr *service.UpstreamFailoverError
	var lastFailoverErr *service.UpstreamFailoverError
	var recordedImageSafety bool
	modelRoutingLockedPriority := -1
	settleFailover := func(account *service.Account, failoverErr *service.UpstreamFailoverError) bool {
		sameAccountRetryAccountID = 0
		sameAccountRetryAccount = nil
		sameAccountRetryErr = nil
		if failoverClientGone(c) {
			return false
		}
		h.gatewayService.ReportOpenAIImageAccountScheduleResult(account.ID, false, nil, parsed.RequiredCapability)
		if strings.TrimSpace(failoverErr.ProbeModel) == "" {
			failoverErr.ProbeModel = strings.TrimSpace(parsed.Model)
		}
		failoverErr.ProbeKind = "images"
		failoverErr.ProbeCapability = parsed.RequiredCapability
		if failoverErr.StatusCode == http.StatusGatewayTimeout {
			failoverErr.SkipPoolSoftCooldown = true
		}
		h.gatewayService.HandleOpenAIAccountFailoverSwitch(requestCtx, apiKey.GroupID, sessionHash, account, failoverErr, parsed.Model)
		if !openAIExecutionAllowsAccountSwitch(account, failoverErr) {
			h.handleFailoverExhausted(c, failoverErr, streamStarted)
			return false
		}
		h.gatewayService.RecordOpenAIAccountSwitch()
		modelRoutingLockedPriority = lockOpenAIModelRoutingFailoverPriority(
			modelRoutingLockedPriority,
			account,
			failoverErr,
			h.gatewayService == nil || h.gatewayService.IsOpenAIPoolDownstreamModelLimitProtectionEnabled(c.Request.Context()),
			apiKey.Group,
		)
		failedAccountIDs[account.ID] = struct{}{}
		lastFailoverErr = failoverErr
		if switchCount >= maxAccountSwitches {
			h.handleFailoverExhausted(c, failoverErr, streamStarted)
			return false
		}
		switchCount++
		if h.gatewayService.ShouldStopOpenAIOAuth429Failover(account, failoverErr.StatusCode, switchCount) {
			h.handleFailoverExhausted(c, failoverErr, streamStarted)
			return false
		}
		reqLog.Warn("openai.images.upstream_failover_switching",
			zap.Int64("account_id", account.ID),
			zap.Int("upstream_status", failoverErr.StatusCode),
			zap.Int("switch_count", switchCount),
			zap.Int("max_switches", maxAccountSwitches),
		)
		return true
	}

	for {
		excludedAccountIDs := mergeOpenAIAccountExclusions(failedAccountIDs, capacitySkippedIDs)
		reqLog.Debug("openai.images.account_selecting", zap.Int("excluded_account_count", len(excludedAccountIDs)))
		var (
			selection        *service.AccountSelectionResult
			scheduleDecision service.OpenAIAccountScheduleDecision
			err              error
		)
		if sameAccountRetryAccountID > 0 {
			selection, scheduleDecision, err = h.gatewayService.SelectRequiredAccountForImagesLockedPriority(
				requestCtx, apiKey.GroupID, sameAccountRetryAccountID, parsed.Model,
				excludedAccountIDs, parsed.RequiredCapability, modelRoutingLockedPriority,
			)
		} else {
			selection, scheduleDecision, err = h.gatewayService.SelectAccountWithSchedulerForImagesLockedPriority(
				requestCtx,
				apiKey.GroupID,
				sessionHash,
				parsed.Model,
				excludedAccountIDs,
				parsed.RequiredCapability,
				modelRoutingLockedPriority,
			)
		}
		if (err != nil || selection == nil || selection.Account == nil) && sameAccountRetryAccountID > 0 {
			if failoverClientGone(c) {
				return
			}
			if sameAccountRetryAccount != nil && sameAccountRetryErr != nil {
				if !settleFailover(sameAccountRetryAccount, sameAccountRetryErr) {
					return
				}
				continue
			}
			capacitySkippedIDs[sameAccountRetryAccountID] = struct{}{}
			sameAccountRetryAccountID = 0
			continue
		}
		if err != nil {
			reqLog.Warn("openai.images.account_select_failed",
				zap.Error(err),
				zap.Int("excluded_account_count", len(failedAccountIDs)),
			)
			if len(failedAccountIDs) == 0 {
				if channelDenied(apiKey, err) {
					cls := channelDeniedResponse()
					h.handleStreamingAwareError(c, cls.Status, cls.ErrType, cls.Message, streamStarted)
					return
				}
				markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
				h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "api_error", "No available compatible accounts", streamStarted)
				return
			}
			if lastFailoverErr != nil {
				h.handleFailoverExhausted(c, lastFailoverErr, streamStarted)
			} else {
				h.handleFailoverExhaustedSimple(c, 502, streamStarted)
			}
			return
		}
		if selection == nil || selection.Account == nil {
			markOpsRoutingCapacityLimited(c)
			h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "api_error", "No available compatible accounts", streamStarted)
			return
		}

		reqLog.Debug("openai.images.account_schedule_decision",
			zap.String("layer", scheduleDecision.Layer),
			zap.Bool("sticky_session_hit", scheduleDecision.StickySessionHit),
			zap.Int("candidate_count", scheduleDecision.CandidateCount),
			zap.Int("top_k", scheduleDecision.TopK),
			zap.Int64("latency_ms", scheduleDecision.LatencyMs),
			zap.Float64("load_skew", scheduleDecision.LoadSkew),
		)

		account := selection.Account
		sessionHash = ensureOpenAIPoolModeSessionHash(sessionHash, account)
		reqLog.Debug("openai.images.account_selected", zap.Int64("account_id", account.ID), zap.String("account_name", account.Name))
		setOpsSelectedAccount(c, account.ID, account.Platform)

		slotResult := h.acquireResponsesAccountSlot(c, apiKey.GroupID, sessionHash, selection, parsed.Stream, &streamStarted, reqLog)
		if !slotResult.Acquired {
			if slotResult.CapacityMiss {
				if sameAccountRetryAccountID > 0 && sameAccountRetryAccount != nil && sameAccountRetryErr != nil {
					if !settleFailover(sameAccountRetryAccount, sameAccountRetryErr) {
						return
					}
					continue
				}
				sameAccountRetryAccountID = 0
				capacitySkippedIDs[account.ID] = struct{}{}
				reqLog.Info("openai.images.account_capacity_skip",
					zap.Int64("account_id", account.ID),
					zap.String("reason", slotResult.Reason),
					zap.Int("capacity_skipped_count", len(capacitySkippedIDs)),
				)
				continue
			}
			return
		}
		accountReleaseFunc := slotResult.ReleaseFunc
		sameAccountRetryAccountID = 0
		sameAccountRetryAccount = nil
		sameAccountRetryErr = nil

		service.SetOpsLatencyMs(c, service.OpsRoutingLatencyMsKey, time.Since(routingStart).Milliseconds())
		forwardStart := time.Now()
		markSameAccountAttemptStart(sameAccountRetryStartedAt, account, forwardStart)
		writerSizeBeforeForward := c.Writer.Size()
		result, err := func() (*service.OpenAIForwardResult, error) {
			defer func() {
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
			}()
			return h.gatewayService.ForwardImages(requestCtx, c, account, body, parsed, channelMapping.MappedModel)
		}()
		forwardDurationMs := time.Since(forwardStart).Milliseconds()
		upstreamLatencyMs, _ := getContextInt64(c, service.OpsUpstreamLatencyMsKey)
		responseLatencyMs := forwardDurationMs
		if upstreamLatencyMs > 0 && forwardDurationMs > upstreamLatencyMs {
			responseLatencyMs = forwardDurationMs - upstreamLatencyMs
		}
		service.SetOpsLatencyMs(c, service.OpsResponseLatencyMsKey, responseLatencyMs)
		if err != nil {
			if result != nil && (result.ImageCount > 0 || openAIEdgeUsageIsBillable(result.Usage)) {
				reqLog.Warn("openai.images.forward_partial_error_with_image_result",
					zap.Int64("account_id", account.ID),
					zap.Int("image_count", result.ImageCount),
					zap.Error(err),
				)
				if !result.ClientDisconnect && !openAIForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err) {
					h.ensureForwardErrorResponse(c, streamStarted)
				}
			} else {
				var imageUpstreamErr *service.OpenAIImagesUpstreamError
				if errors.As(err, &imageUpstreamErr) {
					protectionEnabled := h.gatewayService == nil || h.gatewayService.IsOpenAIPoolDownstreamModelLimitProtectionEnabled(c.Request.Context())
					if imageUpstreamErr.ShouldFailoverWithModelLimitProtection(account, protectionEnabled) {
						if c.Writer.Size() != writerSizeBeforeForward {
							failoverErr := imageUpstreamErr.ToFailoverErrorWithModelLimitProtection(account, protectionEnabled)
							h.handleFailoverExhausted(c, failoverErr, true)
							return
						}
						err = imageUpstreamErr.ToFailoverErrorWithModelLimitProtection(account, protectionEnabled)
					} else {
						if !recordedImageSafety && imageSafetyQueueLimit > 0 {
							recordedImageSafety = true
							input := buildContentModerationInput(c, apiKey, subject, service.ContentModerationProtocolOpenAIImages, parsed.Model, nil)
							h.contentModerationService.RecordImageSafety(input, imageUpstreamErr, imageSafetyQueueLimit)
						}
						reqLog.Warn("openai.images.upstream_user_error",
							zap.Int64("account_id", account.ID),
							zap.Int("status_code", imageUpstreamErr.StatusCode),
							zap.String("error_type", imageUpstreamErr.ErrorType),
							zap.String("error_code", imageUpstreamErr.Code),
							zap.Error(err),
						)
						return
					}
				}
				var failoverErr *service.UpstreamFailoverError
				if errors.As(err, &failoverErr) {
					if failoverErr.RetryableOnSameAccount && openAIExecutionAllowsAccountSwitch(account, failoverErr) {
						retryDelay := sameAccountRetryDelayForAccount(account)
						if retryPlan, ok := planSameAccountRetryWithRuleCounts(account, sameAccountRetryCount, sameAccountRetryRuleCount, sameAccountRetryStartedAt, retryDelay, 0, failoverErr); ok {
							sameAccountRetryAccountID = account.ID
							sameAccountRetryAccount = account
							sameAccountRetryErr = failoverErr
							reqLog.Warn("openai.images.pool_mode_same_account_retry",
								zap.Int64("account_id", account.ID),
								zap.Int("upstream_status", failoverErr.StatusCode),
								zap.Int("retry_limit", retryPlan.RetryLimit),
								zap.Int("retry_count", retryPlan.RetryCount),
								zap.Duration("retry_delay", retryPlan.Delay),
								zap.Duration("retry_elapsed", retryPlan.Elapsed),
								zap.Duration("retry_max_elapsed", retryPlan.MaxElapsed),
								zap.String("retry_rule", retryPlan.RuleKey),
								zap.Int("retry_rule_limit", retryPlan.RuleLimit),
								zap.Int("retry_rule_count", retryPlan.RuleCount),
							)
							select {
							case <-requestCtx.Done():
								return
							case <-time.After(retryPlan.Delay):
							}
							continue
						}
					}
					if !settleFailover(account, failoverErr) {
						return
					}
					continue
				}
				if errors.Is(err, pkghttputil.ErrBodyBudgetExceeded) {
					h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "Request body capacity is temporarily exhausted")
					return
				}
				h.gatewayService.ReportOpenAIImageAccountScheduleResult(account.ID, false, nil, parsed.RequiredCapability)
				upstreamErrorAlreadyCommunicated := openAIForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err)
				wroteFallback := false
				if !upstreamErrorAlreadyCommunicated {
					wroteFallback = h.ensureForwardErrorResponse(c, streamStarted)
				}
				fields := []zap.Field{
					zap.Int64("account_id", account.ID),
					zap.Bool("fallback_error_response_written", wroteFallback),
					zap.Bool("upstream_error_already_communicated", upstreamErrorAlreadyCommunicated),
					zap.Error(err),
				}
				if shouldLogOpenAIForwardFailureAsWarn(c, wroteFallback) {
					reqLog.Warn("openai.images.forward_failed", fields...)
					return
				}
				reqLog.Error("openai.images.forward_failed", fields...)
				return
			}
		}
		if result == nil {
			return
		}
		if account.Type == service.AccountTypeOAuth {
			h.gatewayService.UpdateCodexUsageSnapshotFromHeaders(c.Request.Context(), account.ID, result.ResponseHeaders)
		}
		successfulOutcome, neutralOutcome := classifyOpenAIImageForwardResult(result, err)
		if !successfulOutcome {
			result.FirstTokenMs = nil
		}
		switch {
		case successfulOutcome:
			if result.FirstTokenMs != nil {
				service.SetOpsLatencyMs(c, service.OpsTimeToFirstTokenMsKey, int64(*result.FirstTokenMs))
			}
			h.gatewayService.ReportOpenAIImageAccountScheduleResult(account.ID, true, result.FirstTokenMs, parsed.RequiredCapability)
			// Keep health-first cache affinity only after a successful image turn.
			// Strict-priority sticky behavior remains inside the scheduler.
			if sessionHash != "" && apiKey.Group != nil && service.IsAdaptiveHealthSchedulingStrategy(apiKey.Group.AccountSchedulingStrategy) {
				if bindErr := h.gatewayService.BindStickySession(c.Request.Context(), apiKey.GroupID, sessionHash, account.ID); bindErr != nil {
					reqLog.Warn("openai.images.bind_health_first_sticky_session_failed", zap.Int64("account_id", account.ID), zap.Error(bindErr))
				}
			}
		case neutralOutcome:
			// Client disconnect, cyber policy, and incomplete/cancelled image
			// turns remain billable but are not account-health samples.
		default:
			h.gatewayService.ReportOpenAIImageAccountScheduleResult(account.ID, false, nil, parsed.RequiredCapability)
		}
		if !successfulOutcome && result.ImageCount == 0 && !openAIEdgeUsageIsBillable(result.Usage) {
			return
		}

		userAgent := c.GetHeader("User-Agent")
		sessionID := service.ExtractClientSessionID(c)
		clientIP := ip.GetClientIP(c)
		requestPayloadHash := service.HashUsageRequestPayload(body)
		if parsed.Multipart {
			requestPayloadHash = service.HashUsageRequestPayload([]byte(parsed.StickySessionSeed()))
		}
		inboundEndpoint := GetInboundEndpoint(c)
		upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)
		quotaPlatform := service.QuotaPlatform(requestCtx, apiKey)

		upstreamModel := ""
		if result != nil {
			upstreamModel = result.UpstreamModel
		}
		h.submitMandatoryUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
			if err := h.gatewayService.RecordUsage(ctx, &service.OpenAIRecordUsageInput{
				Result:                 result,
				APIKey:                 apiKey,
				User:                   apiKey.User,
				Account:                account,
				Subscription:           subscription,
				QuotaPlatform:          quotaPlatform,
				InboundEndpoint:        inboundEndpoint,
				UpstreamEndpoint:       upstreamEndpoint,
				UserAgent:              userAgent,
				IPAddress:              clientIP,
				SessionID:              sessionID,
				RequestPayloadHash:     requestPayloadHash,
				SkipSuccessSideEffects: !successfulOutcome,
				APIKeyService:          h.apiKeyService,
				ChannelUsageFields:     channelMapping.ToUsageFields(parsed.Model, upstreamModel),
				CyberBlocked:           result.CyberBlocked,
			}); err != nil {
				logger.L().With(
					zap.String("component", "handler.openai_gateway.images"),
					zap.Int64("user_id", subject.UserID),
					zap.Int64("api_key_id", apiKey.ID),
					zap.Any("group_id", apiKey.GroupID),
					zap.String("model", parsed.Model),
					zap.Int64("account_id", account.ID),
				).Error("openai.images.record_usage_failed", zap.Error(err))
			}
		})

		reqLog.Debug("openai.images.request_completed",
			zap.Int64("account_id", account.ID),
			zap.Int("switch_count", switchCount),
		)
		return
	}
}

func classifyOpenAIImageForwardResult(result *service.OpenAIForwardResult, forwardErr error) (successful, neutral bool) {
	return classifyOpenAIResponsesForwardResultWithError(result, forwardErr)
}

func isMultipartImagesContentType(contentType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "multipart/form-data")
}
