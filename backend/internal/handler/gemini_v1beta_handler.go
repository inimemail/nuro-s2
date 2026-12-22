package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/gemini"
	"github.com/Wei-Shaw/sub2api/internal/pkg/googleapi"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/google/uuid"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// geminiCLITmpDirRegex 用于从 Gemini CLI 请求体中提取 tmp 目录的哈希值
// 匹配格式: /Users/xxx/.gemini/tmp/[64位十六进制哈希]
var geminiCLITmpDirRegex = regexp.MustCompile(`/\.gemini/tmp/([A-Fa-f0-9]{64})`)

// GeminiV1BetaListModels proxies:
// GET /v1beta/models
func (h *GatewayHandler) GeminiV1BetaListModels(c *gin.Context) {
	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil {
		googleError(c, http.StatusUnauthorized, "Invalid API key")
		return
	}
	// 检查平台：优先使用强制平台（/antigravity 路由），否则要求 gemini 分组
	forcePlatform, hasForcePlatform := middleware.GetForcePlatformFromContext(c)
	if !hasForcePlatform && (apiKey.Group == nil || apiKey.Group.Platform != service.PlatformGemini) {
		googleError(c, http.StatusBadRequest, "API key group platform is not gemini")
		return
	}

	// Explicit group lists retain precedence over account discovery.
	if models, ok := customGeminiModelsList(apiKey.Group); ok {
		models.Models = allowedGeminiDiscoveryModels(models.Models, apiKey.Group)
		c.JSON(http.StatusOK, models)
		return
	}
	pageToken := c.Query("pageToken")
	agModels := make([]gemini.Model, 0)
	if h.geminiCompatService != nil && (pageToken == "" || forcePlatform == service.PlatformAntigravity) {
		ids, discoveryErr := h.geminiCompatService.AntigravityGeminiModelIDs(c.Request.Context(), apiKey.GroupID, forcePlatform != service.PlatformAntigravity)
		if discoveryErr != nil && forcePlatform == service.PlatformAntigravity {
			googleError(c, http.StatusServiceUnavailable, "Unable to list Antigravity models")
			return
		}
		for _, id := range ids {
			agModels = append(agModels, gemini.FallbackModel(id))
		}
	}
	// Optional mixed discovery must not turn a healthy native list into a 503.
	if forcePlatform == service.PlatformAntigravity {
		c.JSON(http.StatusOK, gemini.ModelsListResponse{Models: allowedGeminiDiscoveryModels(agModels, apiKey.Group)})
		return
	}

	if declared, err := h.geminiCompatService.DeclaredModelIDs(c.Request.Context(), apiKey.GroupID); err == nil && len(declared) > 0 {
		models := make([]gemini.Model, 0, len(declared)+len(agModels))
		for _, id := range declared {
			if service.IsSafeGeminiModelPathSegment(id) && !strings.ContainsAny(id, "*?") {
				models = append(models, gemini.FallbackModel(id))
			}
		}
		// A wildcard declaration needs the provider list to enumerate concrete IDs.
		if len(models) == len(declared) {
			encoded, _ := json.Marshal(gemini.ModelsListResponse{Models: models})
			if merged, ok := appendUpstreamGeminiModels(encoded, agModels, apiKey.Group); ok {
				c.Data(http.StatusOK, "application/json", merged)
			} else {
				c.JSON(http.StatusOK, gemini.ModelsListResponse{Models: allowedGeminiDiscoveryModels(models, apiKey.Group)})
			}
			return
		}
	}
	account, err := h.geminiCompatService.SelectAccountForAIStudioEndpoints(c.Request.Context(), apiKey.GroupID)
	if err != nil {
		if len(agModels) > 0 {
			c.JSON(http.StatusOK, gemini.ModelsListResponse{Models: allowedGeminiDiscoveryModels(agModels, apiKey.Group)})
			return
		}
		markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
		googleError(c, http.StatusServiceUnavailable, "Service temporarily unavailable")
		return
	}

	query := make(url.Values, 2)
	if size := c.Query("pageSize"); size != "" {
		if _, err := strconv.ParseUint(size, 10, 31); err != nil {
			googleError(c, http.StatusBadRequest, "Invalid pageSize")
			return
		}
		query.Set("pageSize", size)
	}
	if pageToken != "" {
		query.Set("pageToken", pageToken)
	}
	upstreamPath := "/v1beta/models"
	if encoded := query.Encode(); encoded != "" {
		upstreamPath += "?" + encoded
	}
	res, err := h.geminiCompatService.ForwardAIStudioGET(c.Request.Context(), account, upstreamPath)
	if err != nil {
		googleError(c, http.StatusBadGateway, "Upstream request failed")
		return
	}
	if query.Get("pageToken") == "" && shouldFallbackGeminiModels(res) {
		body, _ := json.Marshal(gemini.FallbackModelsList())
		if merged, ok := appendUpstreamGeminiModels(body, agModels, apiKey.Group); ok {
			c.Data(http.StatusOK, "application/json", merged)
		} else {
			c.JSON(http.StatusOK, gemini.ModelsListResponse{Models: allowedGeminiDiscoveryModels(gemini.DefaultModels(), apiKey.Group)})
		}
		return
	}
	if res.StatusCode == http.StatusOK {
		if merged, ok := appendUpstreamGeminiModels(res.Body, agModels, apiKey.Group); ok {
			res.Body = merged
		}
	}
	writeUpstreamResponse(c, res)
}

func customGeminiModelsList(group *service.Group) (gemini.ModelsListResponse, bool) {
	if group == nil || !group.CustomModelsListEnabled() {
		return gemini.ModelsListResponse{}, false
	}
	models := make([]gemini.Model, 0, len(group.ModelsListConfig.Models))
	for _, modelID := range group.ModelsListConfig.Models {
		models = append(models, gemini.FallbackModel(modelID))
	}
	return gemini.ModelsListResponse{Models: models}, true
}

// GeminiV1BetaGetModel proxies:
// GET /v1beta/models/{model}
func (h *GatewayHandler) GeminiV1BetaGetModel(c *gin.Context) {
	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil {
		googleError(c, http.StatusUnauthorized, "Invalid API key")
		return
	}
	// 检查平台：优先使用强制平台（/antigravity 路由），否则要求 gemini 分组
	forcePlatform, hasForcePlatform := middleware.GetForcePlatformFromContext(c)
	if !hasForcePlatform && (apiKey.Group == nil || apiKey.Group.Platform != service.PlatformGemini) {
		googleError(c, http.StatusBadRequest, "API key group platform is not gemini")
		return
	}

	modelName := strings.TrimSpace(c.Param("model"))
	if modelName == "" {
		googleError(c, http.StatusBadRequest, "Missing model in URL")
		return
	}
	if !service.IsSafeGeminiModelPathSegment(modelName) {
		googleError(c, http.StatusBadRequest, "Invalid model in URL")
		return
	}

	if !geminiDiscoveryModelAllowed(modelName, apiKey.Group) {
		googleError(c, http.StatusNotFound, "Model not found")
		return
	}
	if _, custom := customGeminiModelsList(apiKey.Group); custom {
		c.JSON(http.StatusOK, gemini.FallbackModel(modelName))
		return
	}
	agIDs, discoveryErr := h.geminiCompatService.AntigravityGeminiModelIDs(c.Request.Context(), apiKey.GroupID, forcePlatform != service.PlatformAntigravity)
	agModel := false
	for _, id := range agIDs {
		if id == modelName {
			agModel = true
			break
		}
	}
	// Forced discovery and single-model lookup use the same eligible mappings.
	if forcePlatform == service.PlatformAntigravity {
		if discoveryErr != nil {
			googleError(c, http.StatusServiceUnavailable, "Unable to list Antigravity models")
			return
		}
		if !agModel {
			googleError(c, http.StatusNotFound, "Model not found")
			return
		}
		c.JSON(http.StatusOK, antigravity.FallbackGeminiModel(modelName))
		return
	}

	if declared, err := h.geminiCompatService.DeclaredModelIDs(c.Request.Context(), apiKey.GroupID); err == nil && len(declared) > 0 {
		if !service.DeclaredModelsCover(declared, modelName) && !agModel {
			googleError(c, http.StatusNotFound, "Model not found")
			return
		}
		c.JSON(http.StatusOK, gemini.FallbackModel(modelName))
		return
	}
	account, err := h.geminiCompatService.SelectAccountForAIStudioEndpoints(c.Request.Context(), apiKey.GroupID)
	if err != nil {
		// 没有 gemini 账户，检查是否有 antigravity 账户可用
		if agModel {
			// antigravity 账户使用静态模型信息
			c.JSON(http.StatusOK, gemini.FallbackModel(modelName))
			return
		}
		markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
		googleError(c, http.StatusServiceUnavailable, "Service temporarily unavailable")
		return
	}

	res, err := h.geminiCompatService.ForwardAIStudioGET(c.Request.Context(), account, "/v1beta/models/"+modelName)
	if err != nil {
		googleError(c, http.StatusBadGateway, "Upstream request failed")
		return
	}
	if shouldFallbackGeminiModel(modelName, res) || (agModel && res != nil && res.StatusCode == http.StatusNotFound) {
		c.JSON(http.StatusOK, gemini.FallbackModel(modelName))
		return
	}
	writeUpstreamResponse(c, res)
}

// GeminiV1BetaModels proxies Gemini native REST endpoints like:
// POST /v1beta/models/{model}:generateContent
// POST /v1beta/models/{model}:streamGenerateContent?alt=sse
func (h *GatewayHandler) GeminiV1BetaModels(c *gin.Context) { h.geminiV1BetaRequest(c, false) }
func (h *GatewayHandler) geminiV1BetaRequest(c *gin.Context, interactions bool) {
	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil {
		googleError(c, http.StatusUnauthorized, "Invalid API key")
		return
	}
	authSubject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		googleError(c, http.StatusInternalServerError, "User context not found")
		return
	}
	reqLog := requestLogger(
		c,
		"handler.gemini_v1beta.models",
		zap.Int64("user_id", authSubject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
	)

	// 检查平台：优先使用强制平台（/antigravity 路由，中间件已设置 request.Context），否则要求 gemini 分组
	if !middleware.HasForcePlatform(c) {
		if apiKey.Group == nil || (apiKey.Group.Platform != service.PlatformGemini && !(interactions && apiKey.Group.Platform == service.PlatformComposite)) {
			googleError(c, http.StatusBadRequest, "API key group platform is not gemini")
			return
		}
	}

	var modelName, action string
	var err error
	var stream bool
	if !interactions {
		modelName, action, err = parseGeminiModelAction(strings.TrimPrefix(c.Param("modelAction"), "/"))
		if err != nil {
			googleError(c, http.StatusNotFound, err.Error())
			return
		}
		if !service.IsSafeGeminiModelPathSegment(modelName) {
			googleError(c, http.StatusBadRequest, "Invalid model in URL")
			return
		}

		if action == "interactions" {
			googleError(c, 404, "Unsupported action")
			return
		}
		stream = action == "streamGenerateContent"
		reqLog = reqLog.With(zap.String("model", modelName), zap.String("action", action), zap.Bool("stream", stream))

	}
	body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if maxErr, ok := extractMaxBytesError(err); ok {
			googleError(c, http.StatusRequestEntityTooLarge, buildBodyTooLargeMessage(maxErr.Limit))
			return
		}
		status, message := requestBodyReadFailure(c.Request, err)
		googleError(c, status, message)
		return
	}
	if len(body) == 0 {
		googleError(c, http.StatusBadRequest, "Request body is empty")
		return
	}
	var previous string
	if interactions {
		if apiKey.Group == nil || apiKey.GroupID == nil {
			googleError(c, 403, "Missing interaction group")
			return
		}
		action = "interactions"
		modelName, stream, previous, err = decodeInteractionRequest(body)
		if err != nil {
			googleError(c, 400, "Invalid interaction request")
			return
		}
		if apiKey.Group.Platform == service.PlatformComposite {
			resolver := service.DefaultCompositeRouteResolver()
			if resolver == nil || apiKey.GroupID == nil {
				googleError(c, 400, "Missing Gemini route")
				return
			}
			route, e := resolver.Resolve(c.Request.Context(), *apiKey.GroupID, modelName, service.CompositeRouteEndpointGemini)
			if e != nil || route.Source != service.CompositeRouteSourceExplicit || route.TargetPlatform != service.PlatformGemini {
				googleError(c, 400, "Missing Gemini route")
				return
			}
			ctx := service.WithGeminiInteractionRoute(c.Request.Context())
			if route.UpstreamModel != "" {
				ctx = service.WithResolvedUpstreamModel(ctx, route.UpstreamModel)
			}
			c.Request = c.Request.WithContext(ctx)
		}
	}
	c.Request = c.Request.WithContext(service.WithGeminiThinkingVariantRequest(c.Request.Context(), body))

	setOpsRequestContext(c, modelName, stream)
	setOpsEndpointContext(c, "", int16(service.RequestTypeFromLegacy(stream, false)))

	if decision := h.checkContentModeration(c, reqLog, apiKey, authSubject, service.ContentModerationProtocolGemini, modelName, body); decision != nil && decision.Blocked {
		googleError(c, contentModerationStatus(decision), decision.Message)
		return
	}

	// 解析渠道级模型映射
	publicModel := modelName
	if interactions {
		if mapped, ok := service.ResolvedUpstreamModelFromContext(c.Request.Context()); ok && mapped != "" {
			modelName = mapped
		}
	}
	channelMapping, restricted := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, modelName)
	if interactions && restricted {
		googleError(c, 403, "Model is not available")
		return
	}
	if action != "countTokens" && geminiImageGenerationRejected(c, apiKey, body, publicModel, modelName, channelMapping.MappedModel) {
		googleError(c, http.StatusBadRequest, service.ImageGenerationPermissionMessage())
		return
	}
	reqModel := publicModel // 保存映射前的原始模型名
	if channelMapping.Mapped {
		modelName = channelMapping.MappedModel
	}

	var cacheBinding *service.GeminiCacheBinding
	cacheID, cachePath, localCache, cacheErr := service.FindGeminiCacheReference(body, action)
	if cacheErr != nil {
		writeCacheManagementError(c, cacheErr)
		return
	}
	if localCache {
		if middleware.HasForcePlatform(c) || h.geminiCachedContentService == nil {
			writeCacheManagementError(c, service.ErrGeminiCacheUnavailable)
			return
		}
		owner, err := service.GeminiCacheOwnerForKey(apiKey)
		if err != nil {
			writeCacheManagementError(c, err)
			return
		}
		binding, err := h.geminiCachedContentService.ResolveBinding(owner, cacheID, reqModel)
		if err != nil {
			writeCacheManagementError(c, err)
			return
		}
		cacheBinding = &binding
		body, err = service.RewriteGeminiCacheReference(body, cachePath, binding.UpstreamName)
		if err != nil {
			writeCacheManagementError(c, service.ErrGeminiCacheNotFound)
			return
		}
		c.Request = c.Request.WithContext(service.WithGeminiCacheBoundRequest(c.Request.Context()))
	}

	// Get subscription (may be nil)
	subscription, _ := middleware.GetSubscriptionFromContext(c)

	// For Gemini native API, do not send Claude-style ping frames.
	geminiConcurrency := NewConcurrencyHelper(h.concurrencyHelper.concurrencyService, SSEPingFormatNone, 0, h.concurrencyHelper.runtimeConfig)

	// 0) wait queue check
	maxWait := service.CalculateMaxWaitWithExtra(authSubject.Concurrency, geminiConcurrency.userWaitingExtra())
	canWait, err := geminiConcurrency.IncrementWaitCount(c.Request.Context(), authSubject.UserID, maxWait)
	waitCounted := false
	if err != nil {
		reqLog.Warn("gemini.user_wait_counter_increment_failed", zap.Error(err))
	} else if !canWait {
		reqLog.Info("gemini.user_wait_queue_full", zap.Int("max_wait", maxWait))
		geminiConcurrency.setRetryAfter(c)
		googleError(c, http.StatusTooManyRequests, "Too many pending requests, please retry later")
		return
	}
	if err == nil && canWait {
		waitCounted = true
	}
	defer func() {
		if waitCounted {
			geminiConcurrency.DecrementWaitCount(c.Request.Context(), authSubject.UserID)
		}
	}()

	// 1) user concurrency slot
	streamStarted := false
	if h.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.errorPassthroughService)
	}
	userReleaseFunc, err := geminiConcurrency.AcquireUserSlotWithWait(c, authSubject.UserID, authSubject.Concurrency, stream, &streamStarted)
	if err != nil {
		reqLog.Warn("gemini.user_slot_acquire_failed", zap.Error(err))
		status, _, message := concurrencyErrorResponse(err, "user")
		if status == http.StatusTooManyRequests {
			retryAfter := 1
			if geminiConcurrency.runtimeConfig != nil {
				retryAfter = geminiConcurrency.runtimeConfig.GatewayScheduling().RetryAfterHeaderSeconds()
			}
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		googleError(c, status, message)
		return
	}
	if waitCounted {
		geminiConcurrency.DecrementWaitCount(c.Request.Context(), authSubject.UserID)
		waitCounted = false
	}
	// 确保请求取消时也会释放槽位，避免长连接被动中断造成泄漏
	userReleaseFunc = wrapReleaseOnDone(c.Request.Context(), userReleaseFunc)
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	// 2) billing eligibility check (after wait)
	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(c.Request.Context(), apiKey)); err != nil {
		reqLog.Info("gemini.billing_eligibility_check_failed", zap.Error(err))
		status, _, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		googleError(c, status, message)
		return
	}

	// 3) select account (sticky session based on request body)
	// 优先使用 Gemini CLI 的会话标识（privileged-user-id + tmp 目录哈希）
	sessionHash := ""
	if !interactions {
		sessionHash = extractGeminiCLISessionHash(c, body)
		if sessionHash == "" {
			// Fallback: 使用通用的会话哈希生成逻辑（适用于其他客户端）
			parsedReq, _ := service.ParseGatewayRequest(body, domain.PlatformGemini)
			if parsedReq != nil {
				parsedReq.SessionContext = &service.SessionContext{
					ClientIP:  ip.GetClientIP(c),
					UserAgent: c.GetHeader("User-Agent"),
					APIKeyID:  apiKey.ID,
				}
			}
			sessionHash = h.gatewayService.GenerateSessionHash(parsedReq)
		}
	}
	sessionKey := sessionHash
	if previous != "" {
		sessionKey = interactionSessionKey(apiKey, reqModel, modelName, previous)
	}
	if cacheBinding != nil && previous == "" {
		sessionHash = ""
		sessionKey = ""
	}
	if sessionHash != "" {
		sessionKey = "gemini:" + sessionHash
	}

	// 查询粘性会话绑定的账号 ID（用于检测账号切换）
	var sessionBoundAccountID int64
	if sessionKey != "" {
		sessionBoundAccountID, _ = h.gatewayService.GetCachedSessionAccountID(c.Request.Context(), apiKey.GroupID, sessionKey)
		if sessionBoundAccountID > 0 {
			prefetchedGroupID := int64(0)
			if apiKey.GroupID != nil {
				prefetchedGroupID = *apiKey.GroupID
			}
			ctx := service.WithPrefetchedStickySession(c.Request.Context(), sessionBoundAccountID, prefetchedGroupID, h.metadataBridgeEnabled())
			c.Request = c.Request.WithContext(ctx)
		}
	}

	// === Gemini 内容摘要会话 Fallback 逻辑 ===
	// 当原有会话标识无效时（sessionBoundAccountID == 0），尝试基于内容摘要链匹配
	var geminiDigestChain string
	var geminiPrefixHash string
	var geminiSessionUUID string
	var matchedDigestChain string
	if previous != "" && sessionBoundAccountID == 0 {
		googleError(c, 400, "Unknown or expired interaction")
		return
	}
	if previous != "" && cacheBinding != nil && cacheBinding.AccountID != sessionBoundAccountID {
		writeCacheManagementError(c, service.ErrGeminiCacheConflict)
		return
	}
	useDigestFallback := !interactions && cacheBinding == nil && sessionBoundAccountID == 0

	if useDigestFallback {
		// 解析 Gemini 请求体
		var geminiReq antigravity.GeminiRequest
		if err := json.Unmarshal(body, &geminiReq); err == nil && len(geminiReq.Contents) > 0 {
			// 生成摘要链
			geminiDigestChain = service.BuildGeminiDigestChain(&geminiReq)
			if geminiDigestChain != "" {
				// 生成前缀 hash
				userAgent := c.GetHeader("User-Agent")
				clientIP := ip.GetClientIP(c)
				platform := ""
				if apiKey.Group != nil {
					platform = apiKey.Group.Platform
				}
				geminiPrefixHash = service.GenerateGeminiPrefixHash(
					authSubject.UserID,
					apiKey.ID,
					clientIP,
					userAgent,
					platform,
					modelName,
				)

				// 查找会话
				foundUUID, foundAccountID, foundMatchedChain, found := h.gatewayService.FindGeminiSession(
					c.Request.Context(),
					derefGroupID(apiKey.GroupID),
					geminiPrefixHash,
					geminiDigestChain,
				)
				if found {
					matchedDigestChain = foundMatchedChain
					sessionBoundAccountID = foundAccountID
					geminiSessionUUID = foundUUID
					reqLog.Info("gemini.digest_fallback_matched",
						zap.String("session_uuid_prefix", safeShortPrefix(foundUUID, 8)),
						zap.Int64("account_id", foundAccountID),
						zap.String("digest_chain", truncateDigestChain(geminiDigestChain)),
					)

					// 关键：如果原 sessionKey 为空，使用 prefixHash + uuid 作为 sessionKey
					// 这样 SelectAccountWithLoadAwareness 的粘性会话逻辑会优先使用匹配到的账号
					if sessionKey == "" {
						sessionKey = service.GenerateGeminiDigestSessionKey(geminiPrefixHash, foundUUID)
					}
					_ = h.gatewayService.BindStickySession(c.Request.Context(), apiKey.GroupID, sessionKey, foundAccountID)
				} else {
					// 生成新的会话 UUID
					geminiSessionUUID = uuid.New().String()
					// 为新会话也生成 sessionKey（用于后续请求的粘性会话）
					if sessionKey == "" {
						sessionKey = service.GenerateGeminiDigestSessionKey(geminiPrefixHash, geminiSessionUUID)
					}
				}
			}
		}
	}

	// 判断是否真的绑定了粘性会话：有 sessionKey 且已经绑定到某个账号
	hasBoundSession := sessionKey != "" && sessionBoundAccountID > 0
	cleanedForUnknownBinding := false

	fs := NewFailoverState(h.maxAccountSwitchesGemini, hasBoundSession)
	fs.SetBoundAccountID(sessionBoundAccountID)

	// 单账号检查按请求惰性执行，仅在重试分类需要时查询一次。
	// 避免单账号分组收到 503 (MODEL_CAPACITY_EXHAUSTED) 时设 29s 限流，导致后续请求连续快速失败。
	c.Request = c.Request.WithContext(h.gatewayService.WithSingleAntigravityAccountGroupProbe(c.Request.Context(), apiKey.GroupID))

	for {
		retryAccountID := fs.pendingSameAccountRetryID()
		var selection *service.AccountSelectionResult
		if previous != "" {
			selection, err = h.gatewayService.SelectRequiredAccountWithLoadAwareness(c.Request.Context(), apiKey.GroupID, sessionBoundAccountID, sessionKey, modelName, fs.FailedAccountIDs)
		} else if cacheBinding != nil {
			selection, err = h.gatewayService.SelectRequiredAccountWithLoadAwareness(c.Request.Context(), apiKey.GroupID, cacheBinding.AccountID, "", modelName, nil)
		} else if retryAccountID > 0 {
			selection, err = h.gatewayService.SelectRequiredAccountWithLoadAwareness(
				c.Request.Context(), apiKey.GroupID, retryAccountID, sessionKey, modelName, fs.FailedAccountIDs,
			)
		} else {
			selection, err = h.gatewayService.SelectAccountWithLoadAwareness(c.Request.Context(), apiKey.GroupID, sessionKey, modelName, fs.FailedAccountIDs, "", int64(0)) // Gemini 不使用会话限制
		}
		if (err != nil || selection == nil || selection.Account == nil) && retryAccountID > 0 {
			switch fs.settleUnavailableSameAccountRetry(c.Request.Context(), h.gatewayService) {
			case FailoverContinue:
				continue
			case FailoverCanceled:
				failoverClientGone(c)
				return
			default:
				h.handleGeminiFailoverExhausted(c, fs.LastFailoverErr)
				return
			}
		}
		if err != nil {
			if len(fs.FailedAccountIDs) == 0 {
				markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
				cls := selectionUnavailable(c, apiKey, err)
				googleError(c, cls.Status, cls.Message)
				return
			}
			action := fs.HandleSelectionExhausted(c.Request.Context())
			switch action {
			case FailoverContinue:
				ctx := service.WithSingleAccountRetry(c.Request.Context(), true, h.metadataBridgeEnabled())
				c.Request = c.Request.WithContext(ctx)
				continue
			case FailoverCanceled:
				failoverClientGone(c)
				return
			default: // FailoverExhausted
				h.handleGeminiFailoverExhausted(c, fs.LastFailoverErr)
				return
			}
		}
		account := selection.Account
		if interactions && !service.IsGeminiInteractionsSupportedAccount(account) {
			if selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			if _, seen := fs.FailedAccountIDs[account.ID]; seen || previous != "" {
				googleError(c, 503, "No compatible interaction account")
				return
			}
			fs.FailedAccountIDs[account.ID] = struct{}{}
			continue
		}
		if cacheBinding != nil && (!service.IsExplicitCacheAccount(account) || account.GetMappedModel(modelName) != cacheBinding.UpstreamModel) {
			if selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			writeCacheManagementError(c, service.ErrGeminiCacheConflict)
			return
		}
		if cacheBinding != nil {
			account, err = service.GeminiCacheBoundAccount(account, cacheBinding.UpstreamName)
			if err != nil {
				if selection.ReleaseFunc != nil {
					selection.ReleaseFunc()
				}
				writeCacheManagementError(c, err)
				return
			}
		}
		setOpsSelectedAccount(c, account.ID, account.Platform)

		// 检测账号切换：如果粘性会话绑定的账号与当前选择的账号不同，清除 thoughtSignature
		// 注意：Gemini 原生 API 的 thoughtSignature 与具体上游账号强相关；跨账号透传会导致 400。
		if cacheBinding == nil && sessionBoundAccountID > 0 && sessionBoundAccountID != account.ID {
			reqLog.Info("gemini.sticky_session_account_switched",
				zap.Int64("from_account_id", sessionBoundAccountID),
				zap.Int64("to_account_id", account.ID),
				zap.Bool("clean_thought_signature", true),
			)
			body = service.CleanGeminiNativeThoughtSignatures(body)
			sessionBoundAccountID = account.ID
		} else if cacheBinding == nil && sessionKey != "" && sessionBoundAccountID == 0 && !cleanedForUnknownBinding && bytes.Contains(body, []byte(`"thoughtSignature"`)) {
			// 无缓存绑定但请求里已有 thoughtSignature：常见于缓存丢失/TTL 过期后，客户端继续携带旧签名。
			// 为避免第一次转发就 400，这里做一次确定性清理，让新账号重新生成签名链路。
			reqLog.Info("gemini.sticky_session_binding_missing",
				zap.Bool("clean_thought_signature", true),
			)
			body = service.CleanGeminiNativeThoughtSignatures(body)
			cleanedForUnknownBinding = true
			sessionBoundAccountID = account.ID
		} else if sessionBoundAccountID == 0 {
			// 记录本次请求中首次选择到的账号，便于同一请求内 failover 时检测切换。
			sessionBoundAccountID = account.ID
		}

		// 4) account concurrency slot
		accountReleaseFunc := selection.ReleaseFunc
		if !selection.Acquired {
			if selection.WaitPlan == nil {
				if retryAccountID > 0 {
					_ = fs.settleUnavailableSameAccountRetry(c.Request.Context(), h.gatewayService)
				}
				markOpsRoutingCapacityLimited(c)
				googleError(c, http.StatusServiceUnavailable, "Service temporarily unavailable")
				return
			}
			accountWaitCounted := false
			canWait, err := geminiConcurrency.IncrementAccountWaitCount(c.Request.Context(), account.ID, selection.WaitPlan.MaxWaiting)
			if err != nil {
				reqLog.Warn("gemini.account_wait_counter_increment_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			} else if !canWait {
				if retryAccountID > 0 {
					_ = fs.settleUnavailableSameAccountRetry(c.Request.Context(), h.gatewayService)
				}
				reqLog.Info("gemini.account_wait_queue_full",
					zap.Int64("account_id", account.ID),
					zap.Int("max_waiting", selection.WaitPlan.MaxWaiting),
				)
				geminiConcurrency.setRetryAfter(c)
				googleError(c, http.StatusTooManyRequests, "Too many pending requests, please retry later")
				return
			}
			if err == nil && canWait {
				accountWaitCounted = true
			}
			defer func() {
				if accountWaitCounted {
					geminiConcurrency.DecrementAccountWaitCount(c.Request.Context(), account.ID)
				}
			}()

			accountReleaseFunc, err = geminiConcurrency.AcquireAccountSlotWithWaitTimeout(
				c,
				account.ID,
				selection.WaitPlan.MaxConcurrency,
				selection.WaitPlan.Timeout,
				stream,
				&streamStarted,
				account.Platform,
			)
			if err != nil {
				if retryAccountID > 0 {
					_ = fs.settleUnavailableSameAccountRetry(c.Request.Context(), h.gatewayService)
				}
				reqLog.Warn("gemini.account_slot_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
				status, _, message := concurrencyErrorResponse(err, "account")
				if status == http.StatusTooManyRequests {
					retryAfter := 1
					if geminiConcurrency.runtimeConfig != nil {
						retryAfter = geminiConcurrency.runtimeConfig.GatewayScheduling().RetryAfterHeaderSeconds()
					}
					c.Header("Retry-After", strconv.Itoa(retryAfter))
				}
				googleError(c, status, message)
				return
			}
			if accountWaitCounted {
				geminiConcurrency.DecrementAccountWaitCount(c.Request.Context(), account.ID)
				accountWaitCounted = false
			}
			if cacheBinding == nil && (apiKey.Group == nil || !service.IsAdaptiveHealthSchedulingStrategy(apiKey.Group.AccountSchedulingStrategy)) {
				if err := h.gatewayService.BindStickySession(c.Request.Context(), apiKey.GroupID, sessionKey, account.ID); err != nil {
					reqLog.Warn("gemini.bind_sticky_session_failed", zap.Int64("account_id", account.ID), zap.Error(err))
				}
			}
		}
		// 账号槽位/等待计数需要在超时或断开时安全回收
		accountReleaseFunc = wrapReleaseOnDone(c.Request.Context(), accountReleaseFunc)
		fs.clearPendingSameAccountRetry()

		// 5) forward (根据平台分流)
		var result *service.ForwardResult
		requestCtx := c.Request.Context()
		if fs.SwitchCount > 0 {
			requestCtx = service.WithAccountSwitchCount(requestCtx, fs.SwitchCount, h.metadataBridgeEnabled())
		}
		writerSizeBeforeForward := c.Writer.Size()
		markSameAccountAttemptStart(fs.SameAccountRetryStart, account, time.Now())
		if interactions {
			result, err = h.geminiCompatService.ForwardInteractions(requestCtx, c, account, modelName, stream, body)
		} else if account.Platform == service.PlatformAntigravity && account.Type != service.AccountTypeAPIKey {
			result, err = h.antigravityGatewayService.ForwardGemini(requestCtx, c, account, modelName, action, stream, body, hasBoundSession)
		} else {
			result, err = h.geminiCompatService.ForwardNative(requestCtx, c, account, modelName, action, stream, body)
		}
		if accountReleaseFunc != nil {
			accountReleaseFunc()
		}
		settleForwardError := err != nil && shouldSettleGatewayForwardResultAfterError(c, writerSizeBeforeForward, result)
		if err != nil && !settleForwardError {
			var failoverErr *service.UpstreamFailoverError
			if errors.As(err, &failoverErr) {
				if cacheBinding != nil || previous != "" {
					h.handleGeminiFailoverExhausted(c, failoverErr)
					return
				}
				failoverAction := fs.HandleFailoverErrorForAccount(c.Request.Context(), h.gatewayService, account, failoverErr)
				if _, failed := fs.FailedAccountIDs[account.ID]; failed {
					h.reportAccountScheduleResult(account, false, nil)
				}
				switch failoverAction {
				case FailoverContinue:
					continue
				case FailoverExhausted:
					h.handleGeminiFailoverExhausted(c, fs.LastFailoverErr)
					return
				case FailoverCanceled:
					failoverClientGone(c)
					return
				}
			}
			// ForwardNative already wrote the response
			h.reportAccountScheduleResult(account, false, nil)
			reqLog.Error("gemini.forward_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			return
		}
		if settleForwardError && !result.ClientDisconnect && !service.IsResponseCommitted(c) && c.Writer.Size() == writerSizeBeforeForward {
			googleError(c, http.StatusBadGateway, "Upstream request failed")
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
			if interactions {
				if id := c.GetString(service.GeminiInteractionIDKey); id != "" {
					_ = h.gatewayService.BindStickySession(c.Request.Context(), apiKey.GroupID, interactionSessionKey(apiKey, reqModel, modelName, id), account.ID)
				}
			}
			h.reportAccountScheduleResult(account, true, result.FirstTokenMs)
			healthFirst := apiKey.Group != nil && service.IsAdaptiveHealthSchedulingStrategy(apiKey.Group.AccountSchedulingStrategy)
			if sessionKey != "" && (healthFirst || sessionBoundAccountID == 0 || sessionBoundAccountID == account.ID) {
				if err := h.gatewayService.BindStickySession(c.Request.Context(), apiKey.GroupID, sessionKey, account.ID); err != nil {
					reqLog.Warn("gemini.bind_sticky_session_after_success_failed", zap.Int64("account_id", account.ID), zap.Error(err))
				}
			}
		case neutralOutcome:
		default:
			h.reportAccountScheduleResult(account, false, nil)
		}
		if !successfulOutcome && !gatewayForwardResultHasBillableUsage(result) {
			return
		}

		// 捕获请求信息（用于异步记录，避免在 goroutine 中访问 gin.Context）
		userAgent := c.GetHeader("User-Agent")
		clientIP := ip.GetClientIP(c)

		// 保存 Gemini 内容摘要会话（用于 Fallback 匹配）
		if successfulOutcome && useDigestFallback && geminiDigestChain != "" && geminiPrefixHash != "" {
			if err := h.gatewayService.SaveGeminiSession(
				c.Request.Context(),
				derefGroupID(apiKey.GroupID),
				geminiPrefixHash,
				geminiDigestChain,
				geminiSessionUUID,
				account.ID,
				matchedDigestChain,
			); err != nil {
				reqLog.Warn("gemini.digest_session_save_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			}
		}

		// 使用量记录通过有界 worker 池提交，避免请求热路径创建无界 goroutine。
		requestPayloadHash := service.HashUsageRequestPayload(body)
		sessionID := service.ExtractClientSessionID(c)
		inboundEndpoint := GetInboundEndpoint(c)
		upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)
		quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
		compositeInteraction := interactions && apiKey.Group.Platform == service.PlatformComposite
		if compositeInteraction && channelMapping.MappedModel != reqModel {
			// A public route alias can be rewritten even without a channel rule.
			channelMapping.Mapped = true
		}
		h.submitUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
			if compositeInteraction {
				ctx = service.WithGeminiInteractionRoute(ctx)
			}
			if err := h.gatewayService.RecordUsageWithLongContext(ctx, &service.RecordUsageLongContextInput{
				Result:                result,
				QuotaPlatform:         quotaPlatform,
				APIKey:                apiKey,
				User:                  apiKey.User,
				Account:               account,
				Subscription:          subscription,
				InboundEndpoint:       inboundEndpoint,
				UpstreamEndpoint:      upstreamEndpoint,
				UserAgent:             userAgent,
				IPAddress:             clientIP,
				SessionID:             sessionID,
				RequestPayloadHash:    requestPayloadHash,
				LongContextThreshold:  200000, // Gemini 200K 阈值
				LongContextMultiplier: 2.0,    // 超出部分双倍计费
				ForceCacheBilling:     fs.ForceCacheBillingFor(account.ID),
				SkipAccountLastUsed:   !successfulOutcome,
				APIKeyService:         h.apiKeyService,
				ChannelUsageFields:    channelMapping.ToUsageFields(reqModel, result.UpstreamModel),
			}); err != nil {
				logger.L().With(
					zap.String("component", "handler.gemini_v1beta.models"),
					zap.Int64("user_id", authSubject.UserID),
					zap.Int64("api_key_id", apiKey.ID),
					zap.Any("group_id", apiKey.GroupID),
					zap.String("model", modelName),
					zap.Int64("account_id", account.ID),
				).Error("gemini.record_usage_failed", zap.Error(err))
			}
		})
		reqLog.Debug("gemini.request_completed",
			zap.Int64("account_id", account.ID),
			zap.Int("switch_count", fs.SwitchCount),
		)
		return
	}
}

func parseGeminiModelAction(rest string) (model string, action string, err error) {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "", "", &pathParseError{"missing path"}
	}

	// Standard: {model}:{action}
	if i := strings.Index(rest, ":"); i > 0 && i < len(rest)-1 {
		return rest[:i], rest[i+1:], nil
	}

	// Fallback: {model}/{action}
	if i := strings.Index(rest, "/"); i > 0 && i < len(rest)-1 {
		return rest[:i], rest[i+1:], nil
	}

	return "", "", &pathParseError{"invalid model action path"}
}

func (h *GatewayHandler) handleGeminiFailoverExhausted(c *gin.Context, failoverErr *service.UpstreamFailoverError) {
	if failoverErr == nil {
		googleError(c, http.StatusBadGateway, "Upstream request failed")
		return
	}

	statusCode := failoverErr.StatusCode
	responseBody := failoverErr.ResponseBody

	// 先检查透传规则
	if h.errorPassthroughService != nil && len(responseBody) > 0 {
		if rule := h.errorPassthroughService.MatchRule(service.PlatformGemini, statusCode, responseBody); rule != nil {
			// 确定响应状态码
			respCode := statusCode
			if !rule.PassthroughCode && rule.ResponseCode != nil {
				respCode = *rule.ResponseCode
			}

			// 确定响应消息
			msg := "Upstream request failed"
			if !rule.PassthroughBody && rule.CustomMessage != nil {
				msg = service.SanitizeUpstreamErrorMessageForClient(*rule.CustomMessage)
				if msg == "" {
					msg = "Upstream request failed"
				}
			}

			if rule.SkipMonitoring {
				c.Set(service.OpsSkipPassthroughKey, true)
			}

			googleError(c, respCode, msg)
			return
		}
	}

	// 记录原始上游状态码，以便 ops 错误日志捕获真实的上游错误
	upstreamMsg := service.ExtractUpstreamErrorMessage(responseBody)
	service.SetOpsUpstreamError(c, statusCode, upstreamMsg, "")

	// 使用默认的错误映射
	status, message := mapGeminiUpstreamError(statusCode)
	googleError(c, status, message)
}

func mapGeminiUpstreamError(statusCode int) (int, string) {
	switch statusCode {
	case 401:
		return http.StatusBadGateway, "Upstream authentication failed, please contact administrator"
	case 403:
		return http.StatusBadGateway, "Upstream access forbidden, please contact administrator"
	case 429:
		return http.StatusTooManyRequests, "Upstream rate limit exceeded, please retry later"
	case 529:
		return http.StatusServiceUnavailable, "Upstream service overloaded, please retry later"
	case 500, 502, 503, 504:
		return http.StatusBadGateway, "Upstream service temporarily unavailable"
	default:
		return http.StatusBadGateway, "Upstream request failed"
	}
}

type pathParseError struct{ msg string }

func (e *pathParseError) Error() string { return e.msg }

func googleError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{
		"error": gin.H{
			"code":    status,
			"message": message,
			"status":  googleapi.HTTPStatusToGoogleStatus(status),
		},
	})
}

func writeUpstreamResponse(c *gin.Context, res *service.UpstreamHTTPResult) {
	if res == nil {
		googleError(c, http.StatusBadGateway, "Empty upstream response")
		return
	}
	if res.StatusCode < http.StatusOK || res.StatusCode >= http.StatusMultipleChoices {
		status := res.StatusCode
		if status < http.StatusBadRequest || status > 599 {
			status = http.StatusBadGateway
		}
		googleError(c, status, "Upstream request failed")
		return
	}
	trimmedBody := bytes.TrimSpace(res.Body)
	if len(trimmedBody) == 0 || !json.Valid(trimmedBody) || trimmedBody[0] != '{' {
		googleError(c, http.StatusBadGateway, "Upstream request failed")
		return
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(trimmedBody, &envelope); err != nil {
		googleError(c, http.StatusBadGateway, "Upstream request failed")
		return
	}
	if rawError, ok := envelope["error"]; ok && string(bytes.TrimSpace(rawError)) != "null" {
		googleError(c, http.StatusBadGateway, "Upstream request failed")
		return
	}
	models, hasModels := envelope["models"]
	name, hasName := envelope["name"]
	validModels := hasModels && len(bytes.TrimSpace(models)) > 0 && bytes.TrimSpace(models)[0] == '['
	validModel := hasName && len(bytes.TrimSpace(name)) > 0 && bytes.TrimSpace(name)[0] == '"'
	if !validModels && !validModel {
		googleError(c, http.StatusBadGateway, "Upstream request failed")
		return
	}
	responseheaders.WriteFilteredHeaders(c.Writer.Header(), res.Headers, nil)
	contentType := responseheaders.SafeContentType(res.Headers.Get("Content-Type"), "application/json")
	c.Data(res.StatusCode, contentType, res.Body)
}

func shouldFallbackGeminiModels(res *service.UpstreamHTTPResult) bool {
	if res == nil {
		return true
	}
	if res.StatusCode != http.StatusUnauthorized && res.StatusCode != http.StatusForbidden {
		return false
	}
	if strings.Contains(strings.ToLower(res.Headers.Get("Www-Authenticate")), "insufficient_scope") {
		return true
	}
	if strings.Contains(strings.ToLower(string(res.Body)), "insufficient authentication scopes") {
		return true
	}
	if strings.Contains(strings.ToLower(string(res.Body)), "access_token_scope_insufficient") {
		return true
	}
	return false
}

func shouldFallbackGeminiModel(modelName string, res *service.UpstreamHTTPResult) bool {
	if shouldFallbackGeminiModels(res) {
		return true
	}
	if res == nil || res.StatusCode != http.StatusNotFound {
		return false
	}
	return gemini.HasFallbackModel(modelName)
}

// extractGeminiCLISessionHash 从 Gemini CLI 请求中提取会话标识。
// 组合 x-gemini-api-privileged-user-id header 和请求体中的 tmp 目录哈希。
//
// 会话标识生成策略：
//  1. 从请求体中提取 tmp 目录哈希（64位十六进制）
//  2. 从 header 中提取 privileged-user-id（UUID）
//  3. 组合两者生成 SHA256 哈希作为最终的会话标识
//
// 如果找不到 tmp 目录哈希，返回空字符串（不使用粘性会话）。
//
// extractGeminiCLISessionHash extracts session identifier from Gemini CLI requests.
// Combines x-gemini-api-privileged-user-id header with tmp directory hash from request body.
func extractGeminiCLISessionHash(c *gin.Context, body []byte) string {
	// 1. 从请求体中提取 tmp 目录哈希
	match := geminiCLITmpDirRegex.FindSubmatch(body)
	if len(match) < 2 {
		return "" // 没有找到 tmp 目录，不使用粘性会话
	}
	tmpDirHash := string(match[1])

	// 2. 提取 privileged-user-id
	privilegedUserID := strings.TrimSpace(c.GetHeader("x-gemini-api-privileged-user-id"))

	// 3. 组合生成最终的 session hash
	if privilegedUserID != "" {
		// 组合两个标识符：privileged-user-id + tmp 目录哈希
		combined := privilegedUserID + ":" + tmpDirHash
		hash := sha256.Sum256([]byte(combined))
		return hex.EncodeToString(hash[:])
	}

	// 如果没有 privileged-user-id，直接使用 tmp 目录哈希
	return tmpDirHash
}

// truncateDigestChain 截断摘要链用于日志显示
func truncateDigestChain(chain string) string {
	if len(chain) <= 50 {
		return chain
	}
	return chain[:50] + "..."
}

// safeShortPrefix 返回字符串前 n 个字符；长度不足时返回原字符串。
// 用于日志展示，避免切片越界。
func safeShortPrefix(value string, n int) string {
	if n <= 0 || len(value) <= n {
		return value
	}
	return value[:n]
}

// derefGroupID 安全解引用 *int64，nil 返回 0
func derefGroupID(groupID *int64) int64 {
	if groupID == nil {
		return 0
	}
	return *groupID
}
