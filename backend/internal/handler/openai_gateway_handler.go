package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// openAIExecutionAllowsAccountSwitch prevents a logical request from being
// replayed after an upstream POST may already have been accepted. Explicit
// rejections and pre-send failures still allow the established failover path.
func openAIExecutionAllowsAccountSwitch(account *service.Account, failoverErr *service.UpstreamFailoverError) bool {
	if account == nil || account.Platform != service.PlatformOpenAI || failoverErr == nil || !failoverErr.ExecutionUnknown {
		return true
	}
	// Once the request body was sent, switching accounts would create another
	// real upstream execution for the same downstream request.
	return false
}

func openAIHealthProbeRetryDeadlineExpired(healthProbe bool, ctx context.Context) bool {
	return healthProbe && ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)
}

// OpenAIGatewayHandler handles OpenAI API gateway requests
type OpenAIGatewayHandler struct {
	opsService               *service.OpsService
	edgeOpsMu                sync.Mutex
	edgeOpsSeen              map[string]time.Time
	seedance                 *service.SeedanceService
	gatewayService           *service.OpenAIGatewayService
	billingCacheService      *service.BillingCacheService
	apiKeyService            *service.APIKeyService
	usageRecordWorkerPool    *service.UsageRecordWorkerPool
	errorPassthroughService  *service.ErrorPassthroughService
	contentModerationService *service.ContentModerationService
	promptAuditService       *securityaudit.Service
	concurrencyHelper        *ConcurrencyHelper
	imageLimiter             *imageConcurrencyLimiter
	alphaSearchLimiter       *alphaSearchLimiter
	imageTaskRepo            service.OpenAIImageTaskRepository
	requestBodyBudget        *pkghttputil.BodyBudget
	imageStorageSettings     *service.ImageStorageSettingService
	imageTaskStore           *openAIImageTaskStore
	imageTaskStoreOnce       sync.Once
	imageTaskWorkerStop      chan struct{}
	imageTaskWorkerDone      chan struct{}
	imageTaskWorkerWG        sync.WaitGroup
	imageTaskWorkerStopOnce  sync.Once
	openAIEdgeLeaseMu        sync.Mutex
	openAIEdgeLeases         map[string]*openAIEdgeLease
	openAIEdgeLeaseByRequest map[string]string
	openAIEdgeCancelled      map[string]time.Time
	openAIEdgeCancelledNext  time.Time
	openAIEdgePrepareCache   *openAIEdgePrepareCache
	redisClient              *redis.Client
	openAIEdgeContinuationMu sync.Mutex
	openAIEdgeContinuations  map[string]openAIEdgeContinuationMemory
	maxAccountSwitches       int
	cfg                      *config.Config
}

type openAIWSTurnChannelMappingSnapshot struct {
	turn           int
	requestedModel string
	mapping        service.ChannelMappingResult
}

func openAIWSFollowupTurnMapping(account *service.Account, requestedModel string) (service.ChannelMappingResult, bool) {
	requestedModel = strings.TrimSpace(requestedModel)
	mappedModel := requestedModel
	if account != nil {
		mappedModel = strings.TrimSpace(account.GetMappedModel(requestedModel))
	}
	if mappedModel == "" {
		mappedModel = requestedModel
	}
	supported := account != nil && (account.IsModelSupported(requestedModel) || account.IsModelSupported(mappedModel))
	// Account-local mapping is applied once by the WS forwarding service after
	// this hook returns. Keep this bookkeeping result at the client-facing model
	// so chained mappings (A->B and B->C) cannot be applied twice.
	return service.ChannelMappingResult{MappedModel: requestedModel}, supported
}

func openAIWSReusesInitialChannelMapping(requestedModel, initialRequestedModel string, initialMapping service.ChannelMappingResult) bool {
	requestedModel = strings.TrimSpace(requestedModel)
	initialRequestedModel = strings.TrimSpace(initialRequestedModel)
	if requestedModel == "" || requestedModel == initialRequestedModel {
		return true
	}
	initialMappedModel := strings.TrimSpace(initialMapping.MappedModel)
	return initialMappedModel != "" && requestedModel == initialMappedModel
}

var errOpenAIWSUnsupportedModelSwitch = errors.New("selected account does not support websocket model switch")

func openAIWSTurnBillingModel(result *service.OpenAIForwardResult, mapping service.ChannelMappingResult, requestedModel, upstreamModel string) string {
	billingModel := strings.TrimSpace(upstreamModel)
	if result != nil && strings.TrimSpace(result.BillingModel) != "" {
		billingModel = strings.TrimSpace(result.BillingModel)
	}
	if billingModel == "" {
		billingModel = strings.TrimSpace(requestedModel)
	}
	switch mapping.BillingModelSource {
	case service.BillingModelSourceRequested:
		if requestedModel = strings.TrimSpace(requestedModel); requestedModel != "" {
			billingModel = requestedModel
		}
	case service.BillingModelSourceChannelMapped:
		if mapped := strings.TrimSpace(mapping.MappedModel); mapped != "" {
			billingModel = mapped
		}
	}
	return billingModel
}

func resolveOpenAIMessagesDispatchMappedModel(ctx context.Context, apiKey *service.APIKey, requestedModel string) string {
	if apiKey == nil || apiKey.Group == nil || service.IsAdditionalAPIKeyProvider(openAICompatibleRequestPlatform(ctx, apiKey)) {
		return ""
	}
	return strings.TrimSpace(apiKey.Group.ResolveMessagesDispatchModel(requestedModel))
}

func openAICompatibleRequestPlatform(ctx context.Context, apiKey *service.APIKey) string {
	if platform, ok := service.ResolvedTargetPlatformFromContext(ctx); ok {
		return platform
	}
	if apiKey != nil && apiKey.Group != nil && apiKey.Group.Platform == service.PlatformGrok {
		return service.PlatformGrok
	}
	if apiKey != nil && apiKey.Group != nil {
		switch apiKey.Group.Platform {
		case service.PlatformKimi, service.PlatformZhipu, service.PlatformDeepSeek, service.PlatformMiniMax, service.PlatformCommandCode, service.PlatformCline, service.PlatformOllamaCloud:
			return apiKey.Group.Platform
		}
	}
	if apiKey != nil && apiKey.Group != nil && apiKey.Group.Platform == service.PlatformComposite {
		return service.PlatformComposite
	}
	return service.PlatformOpenAI
}

func allowOpenAICompatibleMessagesDispatch(c *gin.Context, apiKey *service.APIKey) bool {
	if apiKey == nil || apiKey.Group == nil {
		return true
	}
	platform := apiKey.Group.Platform
	// Provider-native Messages routes are enabled by the platform contract;
	// unlike OpenAI/Grok's configurable dispatch, CN groups do not expose this
	// mapping switch in the admin UI and are sanitized to false on persistence.
	if platform == service.PlatformGrok || service.IsCNProvider(platform) || service.IsAdditionalAPIKeyProvider(platform) {
		return true
	}
	if platform == service.PlatformComposite && c != nil && c.Request != nil {
		if resolved, ok := service.ResolvedTargetPlatformFromContext(c.Request.Context()); ok &&
			(resolved == service.PlatformGrok || service.IsCNProvider(resolved) || service.IsAdditionalAPIKeyProvider(resolved)) {
			return true
		}
	}
	return apiKey.Group.AllowMessagesDispatch
}

type openAIModelBodyReplaceFunc func([]byte, string) []byte

type openAIAccountSlotAcquireResult struct {
	ReleaseFunc  func()
	Acquired     bool
	CapacityMiss bool
	Reason       string
	Err          error
}

func mergeOpenAIAccountExclusions(sets ...map[int64]struct{}) map[int64]struct{} {
	var merged map[int64]struct{}
	for _, set := range sets {
		for id := range set {
			if id <= 0 {
				continue
			}
			if merged == nil {
				merged = make(map[int64]struct{})
			}
			merged[id] = struct{}{}
		}
	}
	return merged
}

func openAIModelMappedBody(body []byte, mapped bool, mappedModel string, replace openAIModelBodyReplaceFunc) []byte {
	if !mapped || replace == nil {
		return body
	}
	return replace(body, mappedModel)
}

func newOpenAIModelMappedBodyCache(body []byte, replace openAIModelBodyReplaceFunc) func(bool, string) []byte {
	replacedBodies := make(map[string][]byte)
	return func(mapped bool, mappedModel string) []byte {
		if !mapped {
			return body
		}
		if cachedBody, ok := replacedBodies[mappedModel]; ok {
			return cachedBody
		}
		replacedBody := openAIModelMappedBody(body, true, mappedModel, replace)
		replacedBodies[mappedModel] = replacedBody
		return replacedBody
	}
}

func usageRecordContext(parent context.Context, base context.Context) context.Context {
	if base == nil {
		base = context.Background()
	}
	if parent == nil {
		return base
	}
	if clientRequestID, _ := parent.Value(ctxkey.ClientRequestID).(string); strings.TrimSpace(clientRequestID) != "" {
		base = context.WithValue(base, ctxkey.ClientRequestID, strings.TrimSpace(clientRequestID))
	}
	if requestID, _ := parent.Value(ctxkey.RequestID).(string); strings.TrimSpace(requestID) != "" {
		base = context.WithValue(base, ctxkey.RequestID, strings.TrimSpace(requestID))
	}
	for _, key := range []ctxkey.Key{
		ctxkey.EdgePrepareMs,
		ctxkey.EdgeQueueWaitMs,
		ctxkey.EdgeRelayStartMs,
		ctxkey.EdgeRetryCount,
	} {
		if value, ok := parent.Value(key).(int64); ok && value >= 0 {
			base = context.WithValue(base, key, value)
		}
	}
	if reason, _ := parent.Value(ctxkey.EdgeFallbackReason).(string); strings.TrimSpace(reason) != "" {
		base = context.WithValue(base, ctxkey.EdgeFallbackReason, strings.TrimSpace(reason))
	}
	for _, item := range []struct {
		serviceKey string
		contextKey ctxkey.Key
	}{
		{service.OpsSlotWaitMsKey, ctxkey.SlotWaitMs},
		{service.OpsUpstreamHeaderMsKey, ctxkey.UpstreamHeaderMs},
		{service.OpsUpstreamFirstByteMsKey, ctxkey.UpstreamFirstByteMs},
		{service.OpsFirstClientFlushMsKey, ctxkey.FirstClientFlushMs},
	} {
		if value, ok := parent.Value(item.serviceKey).(int64); ok && value >= 0 {
			base = context.WithValue(base, item.contextKey, value)
		}
	}
	return base
}

func (h *OpenAIGatewayHandler) nonImageStreamBootstrapSwitchLimit(reqStream bool) int {
	if h == nil {
		return 0
	}
	if !reqStream || h.gatewayService == nil {
		return h.maxAccountSwitches
	}
	if retries := h.gatewayService.StreamingBootstrapRetries(); retries > 0 {
		return retries
	}
	return h.maxAccountSwitches
}

func wrapUsageRecordTaskContext(parent context.Context, task service.UsageRecordTask) service.UsageRecordTask {
	if task == nil {
		return nil
	}
	return func(ctx context.Context) {
		task(usageRecordContext(parent, ctx))
	}
}

// NewOpenAIGatewayHandler creates a new OpenAIGatewayHandler
func ProvideOpenAIGatewayHandler(
	gatewayService *service.OpenAIGatewayService,
	concurrencyService *service.ConcurrencyService,
	billingCacheService *service.BillingCacheService,
	apiKeyService *service.APIKeyService,
	usageRecordWorkerPool *service.UsageRecordWorkerPool,
	errorPassthroughService *service.ErrorPassthroughService,
	contentModerationService *service.ContentModerationService,
	promptAuditService *securityaudit.Service,
	imageTaskRepo service.OpenAIImageTaskRepository,
	imageStorage *service.ImageStorageSettingService,
	redisClient *redis.Client,
	cfg *config.Config,
	seedance *service.SeedanceService,
	opsService *service.OpsService,
	bodyBudget *pkghttputil.BodyBudget,
) *OpenAIGatewayHandler {
	return NewOpenAIGatewayHandler(gatewayService, concurrencyService, billingCacheService, apiKeyService, usageRecordWorkerPool, errorPassthroughService, contentModerationService, promptAuditService, imageTaskRepo, imageStorage, redisClient, cfg, seedance, opsService, bodyBudget)
}

func NewOpenAIGatewayHandler(
	gatewayService *service.OpenAIGatewayService,
	concurrencyService *service.ConcurrencyService,
	billingCacheService *service.BillingCacheService,
	apiKeyService *service.APIKeyService,
	usageRecordWorkerPool *service.UsageRecordWorkerPool,
	errorPassthroughService *service.ErrorPassthroughService,
	contentModerationService *service.ContentModerationService,
	promptAuditService *securityaudit.Service,
	imageTaskRepo service.OpenAIImageTaskRepository,
	imageStorage *service.ImageStorageSettingService,
	redisClient *redis.Client,
	cfg *config.Config,
	seedance *service.SeedanceService,
	opsService *service.OpsService,
	bodyBudgets ...*pkghttputil.BodyBudget,
) *OpenAIGatewayHandler {
	pingInterval := time.Duration(0)
	maxAccountSwitches := 3
	if cfg != nil {
		pingInterval = time.Duration(cfg.Concurrency.PingInterval) * time.Second
		if cfg.Gateway.MaxAccountSwitches > 0 {
			maxAccountSwitches = cfg.Gateway.MaxAccountSwitches
		}
	}
	var bodyBudget *pkghttputil.BodyBudget
	if len(bodyBudgets) > 0 {
		bodyBudget = bodyBudgets[0]
	} else if cfg != nil && cfg.Server.RequestBodyMemoryBudget > 0 {
		bodyBudget = pkghttputil.NewBodyBudget(cfg.Server.RequestBodyMemoryBudget)
	}
	var alphaLimiter *alphaSearchLimiter
	if cfg != nil {
		alphaLimiter = newAlphaSearchLimiter(cfg.Gateway.AlphaSearch)
	}
	h := &OpenAIGatewayHandler{
		opsService:               opsService,
		seedance:                 seedance,
		gatewayService:           gatewayService,
		billingCacheService:      billingCacheService,
		apiKeyService:            apiKeyService,
		usageRecordWorkerPool:    usageRecordWorkerPool,
		errorPassthroughService:  errorPassthroughService,
		contentModerationService: contentModerationService,
		promptAuditService:       promptAuditService,
		concurrencyHelper:        NewConcurrencyHelper(concurrencyService, SSEPingFormatComment, pingInterval, cfg),
		imageLimiter:             &imageConcurrencyLimiter{},
		alphaSearchLimiter:       alphaLimiter,
		imageTaskRepo:            imageTaskRepo,
		requestBodyBudget:        bodyBudget,
		imageTaskWorkerStop:      make(chan struct{}),
		imageTaskWorkerDone:      make(chan struct{}),
		openAIEdgeLeases:         make(map[string]*openAIEdgeLease),
		openAIEdgeLeaseByRequest: make(map[string]string),
		openAIEdgeCancelled:      make(map[string]time.Time),
		openAIEdgePrepareCache:   newOpenAIEdgePrepareCache(2*time.Second, openAIEdgePrepareCacheMaxEntries),
		redisClient:              redisClient,
		openAIEdgeContinuations:  make(map[string]openAIEdgeContinuationMemory),
		maxAccountSwitches:       maxAccountSwitches,
		cfg:                      cfg,
		imageStorageSettings:     imageStorage,
	}
	h.startPersistentImageTaskWorkers()
	if seedance != nil {
		seedance.Start()
	}
	return h
}

func (h *OpenAIGatewayHandler) currentImageResultUploader() (*service.ImageResultUploader, bool) {
	if h == nil || h.imageStorageSettings == nil {
		return nil, false
	}
	return h.imageStorageSettings.Resolver()()
}

// Responses handles OpenAI Responses API endpoint
// POST /openai/v1/responses
func (h *OpenAIGatewayHandler) Responses(c *gin.Context) {
	defer finishRefusalAudit(c)
	// 局部兜底：确保该 handler 内部任何 panic 都不会击穿到进程级。
	streamStarted := false
	defer h.recoverResponsesPanic(c, &streamStarted)
	// Reuse the bounded body already inspected by gateway middleware. Keep the
	// original Edge path for all other requests and its authenticated fallback.
	staged := pkghttputil.PreReadBytes(c.Request)
	videoFileID, matchedVideo, _ := openaivideo.Reference(staged)
	videoIntent := matchedVideo && openaivideo.IsStagedFileID(videoFileID)
	if !videoIntent && h.tryOpenAIEdgeIngressProxy(c) {
		return
	}
	compactStartedAt := time.Now()
	defer h.logOpenAIRemoteCompactOutcome(c, compactStartedAt)
	setOpenAIClientTransportHTTP(c)

	requestStart := time.Now()

	// Get apiKey and user from context (set by ApiKeyAuth middleware)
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
		"handler.openai_gateway.responses",
		zap.Int64("user_id", subject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
	)
	if !h.ensureResponsesDependencies(c, reqLog) {
		return
	}

	// Read request body
	body, err := readLenientJSONRequestBodyWithPrealloc(c.Request, h.cfg)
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

	if !utf8.Valid(body) {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Request body must be valid UTF-8")
		return
	}
	setOpsRequestContext(c, "", false)
	sessionHashBody := body
	body, ok = h.normalizeOpenAIResponsesCompactRequest(c, reqLog, body)
	if !ok {
		return
	}
	nativeCompactionV2 := isBareOpenAIResponsesPath(c) && isOpenAIRemoteCompactionV2Request(body)
	if nativeCompactionV2 {
		service.MarkOpenAINativeCompactionV2(c)
		c.Request = c.Request.WithContext(service.WithOpenAINativeCompactionV2(c.Request.Context()))
	}
	stopCompactKeepalive := service.StartOpenAICompactSSEKeepalive(c, h.openAICompactKeepaliveInterval())
	defer stopCompactKeepalive()

	// 校验请求体 JSON 合法性
	if !gjson.ValidBytes(body) {
		logRequestBodyParseFailure(reqLog, body, nil)
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
		return
	}
	if effort := service.ExtractOpenAIReasoningEffort(body); effort != "" {
		c.Request = c.Request.WithContext(service.WithRequestedReasoningEffort(c.Request.Context(), effort))
	}

	// 使用 gjson 只读提取字段做校验，避免完整 Unmarshal
	modelResult := gjson.GetBytes(body, "model")
	if !modelResult.Exists() || modelResult.Type != gjson.String || modelResult.String() == "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}
	reqModel := modelResult.String()
	normalizeContext := normalizeCodexPageContext
	if openai.IsCodexOfficialClientByHeaders(c.GetHeader("User-Agent"), c.GetHeader("originator")) {
		normalizeContext = openai.NormalizeCodexAgentContext
	}
	if normalizedBody, changed := normalizeContext(body); changed {
		body = normalizedBody
	}
	if normalizedBody, changed := normalizeCodexAutomationBootstrap(body); changed {
		body = normalizedBody
	}
	if normalizedBody, changed := normalizeCodexDelegationBootstrap(body); changed {
		body = normalizedBody
	}

	reqStream, ok := parseOpenAICompatibleStream(body)
	if !ok {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", invalidStreamFieldTypeMessage)
		return
	}
	healthProbe, healthProbeErr := service.ConfigureOpenAIResponsesHealthProbe(c, body, reqModel, reqStream)
	if healthProbeErr != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", healthProbeErr.Error())
		return
	}
	reqLog = reqLog.With(zap.String("model", reqModel), zap.Bool("stream", reqStream), zap.Bool("health_probe", healthProbe))
	previousResponseID := strings.TrimSpace(gjson.GetBytes(body, "previous_response_id").String())
	if previousResponseID != "" {
		previousResponseIDKind := service.ClassifyOpenAIPreviousResponseIDKind(previousResponseID)
		reqLog = reqLog.With(
			zap.Bool("has_previous_response_id", true),
			zap.String("previous_response_id_kind", previousResponseIDKind),
			zap.Int("previous_response_id_len", len(previousResponseID)),
		)
		if previousResponseIDKind == service.OpenAIPreviousResponseIDKindMessageID {
			reqLog.Warn("openai.request_validation_failed",
				zap.String("reason", "previous_response_id_looks_like_message_id"),
			)
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "previous_response_id must be a response.id (resp_*), not a message id")
			return
		}
		reqLog.Warn("openai.request_validation_failed",
			zap.String("reason", "previous_response_id_requires_wsv2"),
		)
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "previous_response_id is only supported on Responses WebSocket v2")
		return
	}

	setOpsRequestContext(c, reqModel, reqStream)
	setOpsEndpointContext(c, "", int16(service.RequestTypeFromLegacy(reqStream, false)))

	videoDecision := h.checkContentModeration(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, reqModel, body)
	if decision := videoDecision; decision != nil && decision.Blocked {
		h.errorResponse(c, contentModerationStatus(decision), contentModerationErrorCode(decision), decision.Message)
		return
	}

	requestPlatform := openAICompatibleRequestPlatform(c.Request.Context(), apiKey)
	video, videoHandled := h.prepareResponsesVideoRead(c, reqLog, apiKey, subject, body, reqModel, isOpenAIRemoteCompactPath(c), nativeCompactionV2, requestPlatform)
	videoRead := video != nil
	if videoRead {
		defer func() { video.release() }()
	}
	if videoHandled {
		return
	}
	if videoRead && healthProbe {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "video_read is not supported on health probes")
		return
	}
	// The body passed JSON validation. The Codex normalizers preserve validity.
	routingModel := service.AdditionalProviderRoutingModel(c.Request.Context(), requestPlatform, reqModel)
	imageIntent := service.IsExplicitImageGenerationIntentForValidJSON("/v1/responses", reqModel, body)
	if imageIntent && !service.GroupAllowsImageGenerationForRequest(c.Request.Context(), apiKey.Group, "/v1/responses", reqModel, body) {
		h.errorResponse(c, http.StatusForbidden, "permission_error", service.ImageGenerationPermissionMessage())
		return
	}
	requestCtx := service.WithResolvedTargetPlatform(c.Request.Context(), requestPlatform)
	requestCtx = service.WithOpenAIExplicitImageGenerationIntent(requestCtx, imageIntent)
	var probeRuntime config.OpenAIHealthProbeRuntime
	if healthProbe {
		probeRuntime = openAIHealthProbeRuntime(h.cfg)
		var cancelHealthProbe context.CancelFunc
		requestCtx = service.WithOpenAIHealthProbeRequestContext(requestCtx)
		requestCtx, cancelHealthProbe = context.WithTimeout(
			requestCtx,
			time.Duration(probeRuntime.TotalTimeoutSeconds)*time.Second,
		)
		c.Request = c.Request.WithContext(requestCtx)
		defer cancelHealthProbe()
	}
	if imageIntent {
		requestCtx = service.WithOpenAIImageGenerationIntent(requestCtx)
	}
	c.Request = c.Request.WithContext(requestCtx)
	var imageReleaseFunc func()
	if imageIntent {
		var imageAcquired bool
		imageReleaseFunc, imageAcquired = h.acquireImageGenerationSlot(c, streamStarted)
		if !imageAcquired {
			return
		}
		if imageReleaseFunc != nil {
			defer imageReleaseFunc()
		}
	}

	// 解析渠道级模型映射
	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(requestCtx, apiKey.GroupID, reqModel)
	forwardBodyForResponses := newOpenAIModelMappedBodyCache(body, h.gatewayService.ReplaceModelInBody)

	// 提前校验 function_call_output 是否具备可关联上下文，避免上游 400。
	if !h.validateFunctionCallOutputRequest(c, body, reqLog) {
		return
	}

	// 绑定错误透传服务，允许 service 层在非 failover 错误场景复用规则。
	if h.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.errorPassthroughService)
	}

	// Get subscription info (may be nil)
	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	service.SetOpsLatencyMs(c, service.OpsAuthLatencyMsKey, time.Since(requestStart).Milliseconds())
	routingStart := time.Now()

	// 2. Re-check billing eligibility after wait
	if err := h.billingCacheService.CheckBillingEligibility(requestCtx, apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(requestCtx, apiKey)); err != nil {
		reqLog.Info("openai.billing_eligibility_check_failed", zap.Error(err))
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.handleStreamingAwareError(c, status, code, message, streamStarted)
		return
	}
	if healthProbe && h.tryServeOpenAIHealthProbeRecentSuccess(c, apiKey, requestPlatform, reqModel, requestStart) {
		return
	}
	if reqStream {
		service.StartOpenAIPlaceholderCoordination(c, time.Now())
	}

	var sessionHash string
	if healthProbe {
		sessionHash = service.NewOpenAIHealthProbeSessionHash()
		defer h.gatewayService.ReleaseOpenAIHealthProbeSession(c.Request.Context(), apiKey.GroupID, sessionHash)
	} else {
		// Generate session hash. Header session signals win; prompt-cache affinity can
		// use either static prefixes or an explicit prompt_cache_key when enabled.
		affinityBody := forwardBodyForResponses(channelMapping.Mapped, channelMapping.MappedModel)
		affinityModel := reqModel
		if channelMapping.Mapped {
			affinityModel = channelMapping.MappedModel
		}
		sessionHash = h.gatewayService.GeneratePromptCacheBoostAffinitySessionHashForGroupWithMapped(requestCtx, c, apiKey.GroupID, body, reqModel, affinityBody, affinityModel)
		if sessionHash == "" {
			sessionHash = h.gatewayService.GenerateSessionHash(c, sessionHashBody)
		}
	}
	if apiKey.Group != nil {
		if policyBody, changed, policyErr := service.ApplyOpenAIReasoningEffortPolicyWithAction(body, apiKey.Group.MaxReasoningEffort, apiKey.Group.ReasoningEffortMappings, apiKey.Group.MaxReasoningEffortOverLimit); policyErr != nil {
			var overLimit *service.ReasoningEffortOverLimitError
			if errors.As(policyErr, &overLimit) {
				h.errorResponse(c, http.StatusForbidden, "permission_error", overLimit.Error())
				return
			}
		} else if changed {
			body = policyBody
			forwardBodyForResponses = newOpenAIModelMappedBodyCache(body, h.gatewayService.ReplaceModelInBody)
		}
	}
	if !videoRead && !isOpenAIRemoteCompactPath(c) && !imageIntent {
		// Forward keeps HTTP ingress on SSE even when the account enables WS.
		requestCtx = service.WithOpenAIStreamExperienceRequest(requestCtx, forwardBodyForResponses(channelMapping.Mapped, channelMapping.MappedModel), service.OpenAIUpstreamTransportHTTPSSE)
		c.Request = c.Request.WithContext(requestCtx)
	}
	requireCompact := isOpenAIRemoteCompactPath(c)

	maxAccountSwitches := h.nonImageStreamBootstrapSwitchLimit(reqStream)
	switchCount := 0
	failedAccountIDs := make(map[int64]struct{})
	capacitySkippedIDs := make(map[int64]struct{})
	sameAccountRetryCount := make(map[int64]int)
	sameAccountRetryRuleCount := make(sameAccountRetryRuleCounts)
	sameAccountRetryStartedAt := make(map[int64]time.Time)
	if restoredSwitchCount, _ := seedRetryStateFromEdgeContinuation(c.Request.Context(), sameAccountRetryCount, sameAccountRetryStartedAt, failedAccountIDs, sameAccountRetryRuleCount); restoredSwitchCount > 0 {
		switchCount = restoredSwitchCount
	}
	sameAccountRetryAccountID := int64(0)
	var sameAccountRetryAccount *service.Account
	var sameAccountRetryErr *service.UpstreamFailoverError
	var lastFailoverErr *service.UpstreamFailoverError
	modelRoutingLockedPriority := -1
	userSlotHeld := false
	settleFailover := func(account *service.Account, failoverErr *service.UpstreamFailoverError) bool {
		sameAccountRetryAccountID = 0
		sameAccountRetryAccount = nil
		sameAccountRetryErr = nil
		if failoverClientGone(c) {
			return false
		}
		// The dedicated probe's deadline is a request-wide budget, not evidence
		// that the current account is unhealthy. Finish with the existing error
		// response instead of cooling or switching after the budget expires.
		if openAIHealthProbeRetryDeadlineExpired(healthProbe, requestCtx) {
			h.handleFailoverExhausted(c, failoverErr, streamStarted)
			return false
		}
		if !failoverErr.SkipSchedulePenalty && !service.IsAdditionalProviderQuotaFailure(account, failoverErr) {
			h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, routingModel, false, nil)
		}
		h.gatewayService.HandleOpenAIAccountFailoverSwitch(requestCtx, apiKey.GroupID, sessionHash, account, failoverErr)
		if !openAIExecutionAllowsAccountSwitch(account, failoverErr) {
			h.handleFailoverExhausted(c, failoverErr, streamStarted)
			return false
		}
		if !healthProbe {
			h.gatewayService.RecordOpenAIAccountSwitch()
		}
		// A dedicated probe exhausts only the priority layer selected for its
		// first real attempt. Lower-priority standby accounts remain untouched.
		if healthProbe && modelRoutingLockedPriority < 0 {
			modelRoutingLockedPriority = account.Priority
		} else {
			modelRoutingLockedPriority = lockOpenAIModelRoutingFailoverPriority(
				modelRoutingLockedPriority,
				account,
				failoverErr,
				h.gatewayService == nil || h.gatewayService.IsOpenAIPoolDownstreamModelLimitProtectionEnabled(c.Request.Context()),
				apiKey.Group,
			)
		}
		failedAccountIDs[account.ID] = struct{}{}
		lastFailoverErr = failoverErr
		if !healthProbe && switchCount >= maxAccountSwitches {
			h.handleFailoverExhausted(c, failoverErr, streamStarted)
			return false
		}
		switchCount++
		if !healthProbe && h.gatewayService.ShouldStopOpenAIOAuth429Failover(account, failoverErr.StatusCode, switchCount) {
			h.handleFailoverExhausted(c, failoverErr, streamStarted)
			return false
		}
		loggedMaxSwitches := maxAccountSwitches
		if healthProbe {
			loggedMaxSwitches = -1
		}
		reqLog.Warn("openai.upstream_failover_switching",
			zap.Int64("account_id", account.ID),
			zap.Int("upstream_status", failoverErr.StatusCode),
			zap.Int("switch_count", switchCount),
			zap.Int("max_switches", loggedMaxSwitches),
			zap.Bool("exhaust_eligible_accounts", healthProbe),
		)
		return true
	}

	requiredCapability := service.OpenAIEndpointCapabilityChatCompletions
	requiredTransport := service.OpenAIUpstreamTransportAny
	if videoRead {
		requiredCapability = service.OpenAIEndpointCapabilityCodexVideoRead
		requiredTransport = service.OpenAIUpstreamTransportHTTPSSE
	}
	if !videoRead && (imageIntent || nativeCompactionV2 || requireCompact) && requestPlatform == service.PlatformOpenAI {
		requiredCapability = service.OpenAIEndpointCapabilityResponses
	}
	videoSkippedIncompatible := false
	videoSkippedBridgeDisabled := false
	videoSparkModel := ""
	for {
		excludedAccountIDs := mergeOpenAIAccountExclusions(failedAccountIDs, capacitySkippedIDs)
		// Select account supporting the requested model
		reqLog.Debug("openai.account_selecting", zap.Int("excluded_account_count", len(excludedAccountIDs)))
		var (
			selection        *service.AccountSelectionResult
			scheduleDecision service.OpenAIAccountScheduleDecision
			err              error
		)
		if !userSlotHeld {
			selection, scheduleDecision, err = h.gatewayService.SelectAccountWithSchedulerForCapabilityAndUserSlotOnPlatform(
				requestCtx,
				apiKey.GroupID,
				subject.UserID,
				subject.Concurrency,
				previousResponseID,
				sessionHash,
				routingModel,
				excludedAccountIDs,
				requiredTransport,
				requiredCapability,
				requireCompact,
				requestPlatform,
			)
			if err == nil && selection != nil && selection.UserReleaseFunc != nil {
				userSlotHeld = true
				trackedReleaseFunc := h.concurrencyHelper.withAPIKeySlot(requestCtx, apiKey.ID, selection.UserReleaseFunc)
				userReleaseFunc := wrapReleaseOnDone(requestCtx, trackedReleaseFunc)
				defer userReleaseFunc()
			}
			if err != nil || selection == nil || selection.Account == nil {
				userReleaseFunc, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, reqStream, &streamStarted, reqLog)
				if !acquired {
					return
				}
				if userReleaseFunc != nil {
					defer userReleaseFunc()
				}
				userSlotHeld = true
				selection = nil
				err = nil
			}
		}
		if selection == nil || selection.Account == nil {
			if sameAccountRetryAccountID > 0 {
				selection, scheduleDecision, err = h.gatewayService.SelectRequiredAccountForCapabilityOnPlatformLockedPriority(
					requestCtx,
					apiKey.GroupID,
					sameAccountRetryAccountID,
					routingModel,
					excludedAccountIDs,
					requiredTransport,
					requiredCapability,
					requireCompact,
					requestPlatform,
					modelRoutingLockedPriority,
				)
			} else {
				selection, scheduleDecision, err = h.gatewayService.SelectAccountWithSchedulerForCapabilityOnPlatformLockedPriority(
					requestCtx,
					apiKey.GroupID,
					previousResponseID,
					sessionHash,
					routingModel,
					excludedAccountIDs,
					requiredTransport,
					requiredCapability,
					requireCompact,
					requestPlatform,
					modelRoutingLockedPriority,
				)
			}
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
			reqLog.Warn("openai.account_select_failed",
				zap.Error(openAICompatibleSelectionErrorForLog(err, requestPlatform)),
				zap.Int("excluded_account_count", len(failedAccountIDs)),
			)
			if videoRead && videoSkippedIncompatible && lastFailoverErr == nil {
				if videoSparkModel != "" && !videoSkippedBridgeDisabled {
					service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalPolicyDenied)
					h.handleStreamingAwareError(c, http.StatusBadRequest, "invalid_request_error", fmt.Sprintf("model %s does not support video_read", videoSparkModel), streamStarted)
				} else {
					h.handleStreamingAwareError(c, http.StatusUnprocessableEntity, "invalid_request_error", openaivideo.ErrUnsupported.Error(), streamStarted)
				}
				return
			}
			if len(failedAccountIDs) == 0 {
				if errors.Is(err, service.ErrNoAvailableCompactAccounts) {
					markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
					message := "No available accounts support /responses/compact"
					if nativeCompactionV2 {
						message = "No available accounts support native remote compaction v2"
					}
					h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "compact_not_supported", message, streamStarted)
					return
				}
				cls := classifyOpenAICompatibleNoAccountErrorFromGin(c, h.gatewayService, apiKey, routingModel, reqModel, err)
				if !cls.ModelNotFound {
					markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
				}
				h.handleStreamingAwareError(c, cls.Status, cls.ErrType, cls.Message, streamStarted)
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
			if videoRead && videoSkippedIncompatible && lastFailoverErr == nil {
				if videoSparkModel != "" && !videoSkippedBridgeDisabled {
					service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalPolicyDenied)
					h.handleStreamingAwareError(c, http.StatusBadRequest, "invalid_request_error", fmt.Sprintf("model %s does not support video_read", videoSparkModel), streamStarted)
				} else {
					h.handleStreamingAwareError(c, http.StatusUnprocessableEntity, "invalid_request_error", openaivideo.ErrUnsupported.Error(), streamStarted)
				}
				return
			}
			cls := classifyOpenAICompatibleNoAccountErrorFromGin(c, h.gatewayService, apiKey, routingModel, reqModel, nil)
			if !cls.ModelNotFound {
				markOpsRoutingCapacityLimited(c)
			}
			h.handleStreamingAwareError(c, cls.Status, cls.ErrType, cls.Message, streamStarted)
			return
		}
		if previousResponseID != "" && selection != nil && selection.Account != nil {
			reqLog.Debug("openai.account_selected_with_previous_response_id", zap.Int64("account_id", selection.Account.ID))
		}
		reqLog.Debug("openai.account_schedule_decision",
			zap.String("layer", scheduleDecision.Layer),
			zap.Bool("sticky_previous_hit", scheduleDecision.StickyPreviousHit),
			zap.Bool("sticky_session_hit", scheduleDecision.StickySessionHit),
			zap.Int("candidate_count", scheduleDecision.CandidateCount),
			zap.Int("top_k", scheduleDecision.TopK),
			zap.Int64("latency_ms", scheduleDecision.LatencyMs),
			zap.Float64("load_skew", scheduleDecision.LoadSkew),
		)
		account := selection.Account
		if videoRead {
			enabled := h.gatewayService.IsCodexVideoReadBridgeEnabled(requestCtx, account, apiKey)
			if account.Type == service.AccountTypeAPIKey && !service.VideoRelayReviewAllowed(videoDecision) {
				enabled = false
			}
			var unsupported bool
			if enabled {
				videoSparkModel, unsupported = h.gatewayService.CodexVideoReadModelUnsupported(requestCtx, apiKey.GroupID, account, routingModel)
			}
			if !enabled || unsupported {
				videoSkippedIncompatible = true
				videoSkippedBridgeDisabled = videoSkippedBridgeDisabled || !enabled
				if selection.ReleaseFunc != nil {
					selection.ReleaseFunc()
				}
				if sameAccountRetryAccountID > 0 && sameAccountRetryAccount != nil && sameAccountRetryErr != nil {
					if !settleFailover(sameAccountRetryAccount, sameAccountRetryErr) {
						return
					}
				}
				failedAccountIDs[account.ID] = struct{}{}
				continue
			}
		}
		sessionHash = h.gatewayService.NormalizeOpenAIPromptCacheBoostAffinitySessionHash(sessionHash, account)
		sessionHash = ensureOpenAIPoolModeSessionHash(sessionHash, account)
		reqLog.Debug("openai.account_selected", zap.Int64("account_id", account.ID), zap.String("account_name", account.Name))
		setOpsSelectedAccount(c, account.ID, account.Platform)
		if reqStream {
			h.gatewayService.ArmOpenAIResponsesFirstTokenPlaceholder(c, account, reqModel)
		}

		slotResult := h.acquireResponsesAccountSlot(c, apiKey.GroupID, sessionHash, selection, reqStream, &streamStarted, reqLog)
		if !slotResult.Acquired {
			if slotResult.CapacityMiss && previousResponseID == "" {
				if sameAccountRetryAccountID > 0 && sameAccountRetryAccount != nil && sameAccountRetryErr != nil {
					if !settleFailover(sameAccountRetryAccount, sameAccountRetryErr) {
						return
					}
					continue
				}
				sameAccountRetryAccountID = 0
				capacitySkippedIDs[account.ID] = struct{}{}
				reqLog.Info("openai.account_capacity_skip",
					zap.Int64("account_id", account.ID),
					zap.String("reason", slotResult.Reason),
					zap.Int("capacity_skipped_count", len(capacitySkippedIDs)),
				)
				continue
			}
			return
		}
		accountReleaseFunc := slotResult.ReleaseFunc
		if videoRead && video.data == nil {
			data, release, readErr := video.store.ReadShared(requestCtx, video.owner, video.id)
			if readErr != nil || data == nil {
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
				if errors.Is(readErr, openaivideo.ErrQuota) {
					h.errorResponse(c, http.StatusTooManyRequests, "rate_limit_error", "Concurrent video read limit reached")
				} else if readErr != nil {
					h.errorResponse(c, 503, "server_error", "Temporary video storage unavailable")
				} else {
					h.errorResponse(c, 404, "invalid_request_error", "Video file not found")
				}
				return
			}
			video.data, video.release = data, release
		}
		sameAccountRetryAccountID = 0
		sameAccountRetryAccount = nil
		sameAccountRetryErr = nil
		// Forward request
		service.SetOpsLatencyMs(c, service.OpsRoutingLatencyMsKey, time.Since(routingStart).Milliseconds())
		forwardStart := time.Now()
		markSameAccountAttemptStart(sameAccountRetryStartedAt, account, forwardStart)
		// 应用渠道模型映射到请求体
		forwardBody := forwardBodyForResponses(channelMapping.Mapped, channelMapping.MappedModel)
		writerSizeBeforeForward := service.OpenAICompactKeepaliveAdjustedWrittenSize(c)
		result, err := func() (*service.OpenAIForwardResult, error) {
			defer func() {
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
			}()
			forwardCtx := sharedRaceResponseHeaderContext(requestCtx, sameAccountRetryStartedAt)
			if videoRead {
				forwardCtx = video.forwardContext(forwardCtx)
				if account.Type == service.AccountTypeAPIKey {
					forwardCtx = service.WithVideoRelayAdmission(forwardCtx, videoDecision)
				}
			}
			return h.gatewayService.Forward(forwardCtx, c, account, forwardBody)
		}()
		forwardDurationMs := time.Since(forwardStart).Milliseconds()
		upstreamLatencyMs, _ := getContextInt64(c, service.OpsUpstreamLatencyMsKey)
		responseLatencyMs := forwardDurationMs
		if upstreamLatencyMs > 0 && forwardDurationMs > upstreamLatencyMs {
			responseLatencyMs = forwardDurationMs - upstreamLatencyMs
		}
		service.SetOpsLatencyMs(c, service.OpsResponseLatencyMsKey, responseLatencyMs)
		recordSuccessfulOpenAIOpsTTFT(c, result, err)
		videoNeutral := videoRead && err != nil && videoReadAccountNeutral(requestCtx, err)
		if err != nil {
			if shouldSettleOpenAIForwardResultAfterError(c, writerSizeBeforeForward, result) {
				reqLog.Warn("openai.forward_partial_result",
					zap.Int64("account_id", account.ID),
					zap.Int("image_count", result.ImageCount),
					zap.String("terminal_event_type", result.TerminalEventType),
					zap.Bool("client_disconnected", result.ClientDisconnect),
					zap.Error(err),
				)
				if !result.ClientDisconnect && !openAIForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err) {
					h.ensureForwardErrorResponse(c, streamStarted)
				}
			} else {
				var failoverErr *service.UpstreamFailoverError
				if errors.As(err, &failoverErr) {
					if healthProbe && failoverErr.HealthProbeUsageAvailable {
						probeResult := &service.OpenAIForwardResult{
							RequestID:         failoverErr.HealthProbeRequestID,
							AttemptID:         failoverErr.AttemptID,
							ResponseID:        failoverErr.HealthProbeResponseID,
							Usage:             failoverErr.HealthProbeUsage,
							Model:             failoverErr.HealthProbeModel,
							UpstreamModel:     failoverErr.HealthProbeUpstreamModel,
							Stream:            failoverErr.HealthProbeStream,
							Duration:          time.Since(forwardStart),
							TerminalEventType: "response.failed",
						}
						if strings.TrimSpace(probeResult.Model) == "" {
							probeResult.Model = reqModel
						}
						if strings.TrimSpace(probeResult.UpstreamModel) == "" {
							probeResult.UpstreamModel = probeResult.Model
						}
						h.submitOpenAIHealthProbeAttemptUsage(
							requestCtx,
							c,
							apiKey,
							account,
							subscription,
							probeResult,
							service.HashUsageRequestPayload(body),
							sessionHash,
							apiKey.GroupID,
							channelMapping.ToUsageFields(reqModel, probeResult.UpstreamModel),
						)
					}
					service.ApplyOpenAIHealthProbeRetryPolicy(c, account, failoverErr)
					service.IsolateOpenAIHealthProbeFailover(c, failoverErr)
					if !service.OpenAIRequestAllowsFailover(c, writerSizeBeforeForward) {
						h.handleFailoverExhausted(c, failoverErr, true)
						return
					}
					// 池模式：同账号重试
					if failoverErr.RetryableOnSameAccount && openAIExecutionAllowsAccountSwitch(account, failoverErr) {
						retryDelay := sameAccountRetryDelayForAccount(account)
						var retryPlan sameAccountRetryPlan
						var retry bool
						if healthProbe {
							// Capacity changes quickly under load. Recheck on every
							// explicit failure instead of caching a stale answer for
							// the rest of the probe's shared timeout.
							hasAlternative := h.gatewayService.HasOpenAIHealthProbeAlternativeAccount(requestCtx, account, service.OpenAIAccountScheduleRequest{
								GroupID:            apiKey.GroupID,
								RequestedModel:     reqModel,
								RequiredTransport:  service.OpenAIUpstreamTransportAny,
								RequiredCapability: service.OpenAIEndpointCapabilityChatCompletions,
								RequireCompact:     requireCompact,
								RequestPlatform:    requestPlatform,
								ExcludedIDs:        excludedAccountIDs,
							})
							if !hasAlternative {
								retryPlan, retry = planSameAccountRetryWithRuleCounts(account, sameAccountRetryCount, sameAccountRetryRuleCount, sameAccountRetryStartedAt, retryDelay, 0, failoverErr)
							}
						} else {
							retryPlan, retry = planSameAccountRetryWithRuleCounts(account, sameAccountRetryCount, sameAccountRetryRuleCount, sameAccountRetryStartedAt, retryDelay, 0, failoverErr)
						}
						if retry {
							sameAccountRetryAccountID = account.ID
							sameAccountRetryAccount = account
							sameAccountRetryErr = failoverErr
							reqLog.Warn("openai.pool_mode_same_account_retry",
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
								if openAIHealthProbeRetryDeadlineExpired(healthProbe, requestCtx) {
									h.handleFailoverExhausted(c, failoverErr, streamStarted)
								}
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
				if !videoNeutral && !healthProbe && !service.OpenAIParameterFailure(c) && service.GetOpsCyberPolicy(c) == nil && !service.IsGPT63RequestError(err) {
					h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, routingModel, false, nil)
				}
				upstreamErrorAlreadyCommunicated := openAIForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err)
				wroteFallback := false
				if !upstreamErrorAlreadyCommunicated {
					wroteFallback = h.ensureForwardErrorResponse(c, streamStarted)
				}
				h.recordCyberPolicyUsageIfMarked(
					c.Request.Context(),
					c,
					apiKey,
					account,
					subscription,
					reqModel,
					reqStream,
					GetInboundEndpoint(c),
					GetUpstreamEndpoint(c, account.Platform),
					service.HashUsageRequestPayload(body),
					channelMapping.ToUsageFields(reqModel, ""),
				)
				fields := []zap.Field{
					zap.Int64("account_id", account.ID),
					zap.Bool("fallback_error_response_written", wroteFallback),
					zap.Bool("upstream_error_already_communicated", upstreamErrorAlreadyCommunicated),
					zap.Error(err),
				}
				if shouldLogOpenAIForwardFailureAsWarn(c, wroteFallback) {
					reqLog.Warn("openai.forward_failed", fields...)
					return
				}
				reqLog.Error("openai.forward_failed", fields...)
				return
			}
		}
		successfulOutcome := true
		if result != nil {
			if !healthProbe && account.Type == service.AccountTypeOAuth {
				h.gatewayService.UpdateCodexUsageSnapshotFromHeaders(c.Request.Context(), account.ID, result.ResponseHeaders)
			}
			var neutralOutcome bool
			successfulOutcome, neutralOutcome = classifyOpenAIResponsesForwardResultWithError(result, err)
			if !successfulOutcome && (videoNeutral || service.OpenAIParameterFailure(c) || service.GetOpsCyberPolicy(c) != nil) {
				neutralOutcome = true
			}
			if !successfulOutcome {
				result.FirstTokenMs = nil
			}
			if !healthProbe {
				switch {
				case successfulOutcome:
					h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, routingModel, true, result.FirstTokenMs)
				case neutralOutcome:
					// Client disconnect and incomplete/cancelled terminal states are
					// billable when usage exists, but are not account-health samples.
				default:
					h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, routingModel, false, nil)
				}
			}
			if !successfulOutcome && !openAIResponsesHasUsage(result) && service.GetOpsCyberPolicy(c) == nil {
				reqLog.Debug("openai.request_completed_without_billable_usage",
					zap.Int64("account_id", account.ID),
					zap.String("terminal_event_type", result.TerminalEventType),
				)
				return
			}
		} else {
			if !healthProbe {
				h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, routingModel, true, nil)
				if sessionHash != "" && apiKey.Group != nil && service.IsAdaptiveHealthSchedulingStrategy(apiKey.Group.AccountSchedulingStrategy) {
					_ = h.gatewayService.BindStickySession(c.Request.Context(), apiKey.GroupID, sessionHash, account.ID)
				}
			}
			return
		}
		if videoRead && result != nil && len(result.TurnUsages) > 0 {
			// The final billed turn can omit its tier. Never inherit an earlier turn's observation.
			tier := result.TurnUsages[len(result.TurnUsages)-1].BillingServiceTier
			result.ServiceTier = nil
			if tier != "" {
				result.ServiceTier = &tier
			}
		} else {
			service.ApplyObservedOpenAIServiceTierForAccount(account, c, result)
		}
		if !videoRead && !healthProbe && successfulOutcome {
			h.recordOpenAIHealthProbeRecentSuccess(apiKey.ID, requestPlatform, reqModel)
		}
		if successfulOutcome && !healthProbe && sessionHash != "" && apiKey.Group != nil &&
			service.IsAdaptiveHealthSchedulingStrategy(apiKey.Group.AccountSchedulingStrategy) {
			if bindErr := h.gatewayService.BindStickySession(c.Request.Context(), apiKey.GroupID, sessionHash, account.ID); bindErr != nil {
				reqLog.Warn("openai.bind_health_first_sticky_session_failed", zap.Int64("account_id", account.ID), zap.Error(bindErr))
			}
		}

		// 捕获请求信息（用于异步记录，避免在 goroutine 中访问 gin.Context）
		userAgent := c.GetHeader("User-Agent")
		sessionID := service.ExtractClientSessionID(c)
		clientIP := ip.GetClientIP(c)
		requestPayloadHash := service.HashUsageRequestPayload(body)
		inboundEndpoint := GetInboundEndpoint(c)
		upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)
		quotaPlatform := service.QuotaPlatform(requestCtx, apiKey)

		// 使用量记录通过有界 worker 池提交，避免请求热路径创建无界 goroutine。
		cyberBlocked := result.CyberBlocked || service.GetOpsCyberPolicy(c) != nil
		h.submitOpenAIUsageRecordTask(c.Request.Context(), result, func(ctx context.Context) {
			if err := h.gatewayService.RecordUsage(ctx, &service.OpenAIRecordUsageInput{
				Result:                  result,
				APIKey:                  apiKey,
				User:                    apiKey.User,
				Account:                 account,
				Subscription:            subscription,
				QuotaPlatform:           quotaPlatform,
				InboundEndpoint:         inboundEndpoint,
				UpstreamEndpoint:        upstreamEndpoint,
				UserAgent:               userAgent,
				IPAddress:               clientIP,
				SessionID:               sessionID,
				RequestPayloadHash:      requestPayloadHash,
				PromptCacheAffinityHash: sessionHash,
				PromptCacheGroupID:      apiKey.GroupID,
				HealthProbe:             healthProbe,
				SkipSuccessSideEffects:  !successfulOutcome,
				APIKeyService:           h.apiKeyService,
				ChannelUsageFields:      channelMapping.ToUsageFields(reqModel, result.UpstreamModel),
				CyberBlocked:            cyberBlocked,
				NativeCompactionV2:      nativeCompactionV2,
			}); err != nil {
				logger.L().With(
					zap.String("component", "handler.openai_gateway.responses"),
					zap.Int64("user_id", subject.UserID),
					zap.Int64("api_key_id", apiKey.ID),
					zap.Any("group_id", apiKey.GroupID),
					zap.String("model", reqModel),
					zap.Int64("account_id", account.ID),
				).Error("openai.record_usage_failed", zap.Error(err))
			}
		})
		reqLog.Debug("openai.request_completed",
			zap.Int64("account_id", account.ID),
			zap.Int("switch_count", switchCount),
		)
		return
	}
}

func isOpenAIRemoteCompactPath(c *gin.Context) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}
	normalizedPath := strings.TrimRight(strings.TrimSpace(c.Request.URL.Path), "/")
	return strings.HasSuffix(normalizedPath, "/responses/compact")
}

func classifyOpenAIResponsesForwardResult(result *service.OpenAIForwardResult) (successful, neutral bool) {
	if result == nil {
		return true, false
	}
	terminalType := strings.ToLower(strings.TrimSpace(result.TerminalEventType))
	if result.ClientDisconnect {
		return false, true
	}
	if result.CyberBlocked {
		return false, true
	}
	if result.AccountHealthNeutral {
		return false, true
	}
	switch terminalType {
	case "response.completed", "response.done", "[done]", "chat.finish_reason":
		return true, false
	case "response.failed", "error":
		return false, false
	case "response.incomplete", "response.cancelled", "response.canceled":
		return false, true
	default:
		return !result.Stream, false
	}
}

func classifyOpenAIResponsesForwardResultWithError(result *service.OpenAIForwardResult, forwardErr error) (successful, neutral bool) {
	successful, neutral = classifyOpenAIResponsesForwardResult(result)
	if forwardErr != nil {
		return false, neutral
	}
	return successful, neutral
}

func recordSuccessfulOpenAIOpsTTFT(c *gin.Context, result *service.OpenAIForwardResult, forwardErr error) {
	if forwardErr != nil || result == nil || result.FirstTokenMs == nil {
		return
	}
	successful, _ := classifyOpenAIResponsesForwardResult(result)
	if successful {
		service.SetOpsLatencyMs(c, service.OpsTimeToFirstTokenMsKey, int64(*result.FirstTokenMs))
	}
}

// Video turns are recorded only after the provider reports billable usage.
// A partial turn can report image input details without an input token total.
func openAIResponsesHasUsage(result *service.OpenAIForwardResult) bool {
	return result != nil && (openAIEdgeUsageIsBillable(result.Usage) || len(result.TurnUsages) > 0)
}

func shouldSettleOpenAIForwardResultAfterError(c *gin.Context, writerSizeBeforeForward int, result *service.OpenAIForwardResult) bool {
	if result == nil {
		return false
	}
	if result.ClientDisconnect || result.ImageCount > 0 || openAIResponsesHasUsage(result) {
		return true
	}
	if service.OpenAIRequestHasPlaceholderCoordinator(c) && service.OpenAIRequestAllowsFailover(c, writerSizeBeforeForward) {
		return false
	}
	if strings.TrimSpace(result.TerminalEventType) != "" {
		return true
	}
	if service.IsResponseCommitted(c) || service.OpenAIRequestUpstreamCommitted(c) {
		return true
	}
	return service.OpenAICompactKeepaliveAdjustedWrittenSize(c) != writerSizeBeforeForward
}

func isBareOpenAIResponsesPath(c *gin.Context) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}
	normalizedPath := strings.TrimRight(strings.TrimSpace(c.Request.URL.Path), "/")
	switch normalizedPath {
	case EndpointResponses, "/openai/v1/responses", "/responses", "/backend-api/codex/responses":
		return true
	default:
		return false
	}
}

func isOpenAIRemoteCompactionV2Request(body []byte) bool {
	stream, valid := parseOpenAICompatibleStream(body)
	return valid && stream && service.HasCompactionTriggerInInput(body)
}

func (h *OpenAIGatewayHandler) normalizeOpenAIResponsesCompactRequest(c *gin.Context, reqLog *zap.Logger, body []byte) ([]byte, bool) {
	isCompactRequest := service.IsOpenAIResponsesCompactPathForTest(c)
	if !isCompactRequest && isBareOpenAIResponsesPath(c) && service.HasCompactionTriggerInInput(body) {
		if isOpenAIRemoteCompactionV2Request(body) {
			return body, true
		}
		c.Request.URL.Path = strings.TrimRight(c.Request.URL.Path, "/") + "/compact"
		isCompactRequest = true
		clientStream := gjson.GetBytes(body, "stream").Bool()
		if clientStream {
			service.MarkOpenAICompactClientStream(c)
		}
		if reqLog != nil {
			reqLog.Info("codex.remote_compact.detected_body_signal", zap.Bool("client_stream", clientStream))
		}
	}
	if !isCompactRequest {
		return body, true
	}
	if compactSeed := strings.TrimSpace(gjson.GetBytes(body, "prompt_cache_key").String()); compactSeed != "" {
		c.Set(service.OpenAICompactSessionSeedKeyForTest(), compactSeed)
	}
	normalizedCompactBody, normalizedCompact, compactErr := service.NormalizeOpenAICompactRequestBodyForTest(body)
	if compactErr != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to normalize compact request body")
		return nil, false
	}
	if normalizedCompact {
		body = normalizedCompactBody
	}
	return body, true
}

func (h *OpenAIGatewayHandler) logOpenAIRemoteCompactOutcome(c *gin.Context, startedAt time.Time) {
	if !isOpenAIRemoteCompactPath(c) {
		return
	}

	var (
		ctx    = context.Background()
		path   string
		status int
	)
	if c != nil {
		if c.Request != nil {
			ctx = c.Request.Context()
			if c.Request.URL != nil {
				path = strings.TrimSpace(c.Request.URL.Path)
			}
		}
		if c.Writer != nil {
			status = c.Writer.Status()
		}
	}

	outcome := "failed"
	if status >= 200 && status < 300 {
		outcome = "succeeded"
	}
	latencyMs := time.Since(startedAt).Milliseconds()
	if latencyMs < 0 {
		latencyMs = 0
	}

	fields := []zap.Field{
		zap.String("component", "handler.openai_gateway.responses"),
		zap.Bool("remote_compact", true),
		zap.String("compact_outcome", outcome),
		zap.Int("status_code", status),
		zap.Int64("latency_ms", latencyMs),
		zap.String("path", path),
		zap.Bool("force_codex_cli", h != nil && h.cfg != nil && h.cfg.Gateway.ForceCodexCLI),
	}

	if c != nil {
		if userAgent := strings.TrimSpace(c.GetHeader("User-Agent")); userAgent != "" {
			fields = append(fields, zap.String("request_user_agent", userAgent))
		}
		if v, ok := c.Get(opsModelKey); ok {
			if model, ok := v.(string); ok && strings.TrimSpace(model) != "" {
				fields = append(fields, zap.String("request_model", strings.TrimSpace(model)))
			}
		}
		if v, ok := c.Get(opsAccountIDKey); ok {
			if accountID, ok := v.(int64); ok && accountID > 0 {
				fields = append(fields, zap.Int64("account_id", accountID))
			}
		}
		if c.Writer != nil {
			if upstreamRequestID := strings.TrimSpace(c.Writer.Header().Get("x-request-id")); upstreamRequestID != "" {
				fields = append(fields, zap.String("upstream_request_id", upstreamRequestID))
			} else if upstreamRequestID := strings.TrimSpace(c.Writer.Header().Get("X-Request-Id")); upstreamRequestID != "" {
				fields = append(fields, zap.String("upstream_request_id", upstreamRequestID))
			}
		}
	}

	log := logger.FromContext(ctx).With(fields...)
	if outcome == "succeeded" {
		log.Info("codex.remote_compact.succeeded")
		return
	}
	log.Warn("codex.remote_compact.failed")
}

// Messages handles Anthropic Messages API requests routed to OpenAI platform.
// POST /v1/messages (when group platform is OpenAI)
func (h *OpenAIGatewayHandler) Messages(c *gin.Context) {
	defer finishRefusalAudit(c)
	streamStarted := false
	defer h.recoverAnthropicMessagesPanic(c, &streamStarted)

	requestStart := time.Now()

	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok {
		h.anthropicErrorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}

	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		h.anthropicErrorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	reqLog := requestLogger(
		c,
		"handler.openai_gateway.messages",
		zap.Int64("user_id", subject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
	)

	// 检查分组是否允许 /v1/messages 调度
	if !allowOpenAICompatibleMessagesDispatch(c, apiKey) {
		h.anthropicErrorResponse(c, http.StatusForbidden, "permission_error",
			"This group does not allow /v1/messages dispatch")
		return
	}

	if !h.ensureResponsesDependencies(c, reqLog) {
		return
	}

	body, err := readLenientJSONRequestBodyWithPrealloc(c.Request, h.cfg)
	if err != nil {
		if maxErr, ok := extractMaxBytesError(err); ok {
			h.anthropicErrorResponse(c, http.StatusRequestEntityTooLarge, "invalid_request_error", buildBodyTooLargeMessage(maxErr.Limit))
			return
		}
		status, message := requestBodyReadFailure(c.Request, err)
		h.anthropicErrorResponse(c, status, "invalid_request_error", message)
		return
	}
	if len(body) == 0 {
		h.anthropicErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Request body is empty")
		return
	}

	if !gjson.ValidBytes(body) {
		logRequestBodyParseFailure(reqLog, body, nil)
		h.anthropicErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
		return
	}
	if effort := service.ExtractOpenAIReasoningEffort(body); effort != "" {
		c.Request = c.Request.WithContext(service.WithRequestedReasoningEffort(c.Request.Context(), effort))
	}

	modelResult := gjson.GetBytes(body, "model")
	if !modelResult.Exists() || modelResult.Type != gjson.String || modelResult.String() == "" {
		h.anthropicErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}
	originalMessagesModel := modelResult.String()
	originalMessagesBody := body
	reqModel := h.gatewayService.MessagesSelectorModel(apiKey.Group, originalMessagesModel)
	if reqModel != originalMessagesModel {
		body = h.gatewayService.ReplaceModelInBody(body, reqModel)
	}
	routingModel := service.NormalizeOpenAICompatRequestedModel(reqModel)
	preferredMappedModel := resolveOpenAIMessagesDispatchMappedModel(c.Request.Context(), apiKey, reqModel)
	reqStream := gjson.GetBytes(body, "stream").Bool()

	reqLog = reqLog.With(zap.String("model", reqModel), zap.Bool("stream", reqStream))

	setOpsRequestContext(c, originalMessagesModel, reqStream)
	setOpsEndpointContext(c, "", int16(service.RequestTypeFromLegacy(reqStream, false)))

	if decision := h.checkContentModeration(c, reqLog, apiKey, subject, service.ContentModerationProtocolAnthropicMessages, reqModel, body); decision != nil && decision.Blocked {
		h.anthropicErrorResponse(c, contentModerationStatus(decision), contentModerationErrorCode(decision), decision.Message)
		return
	}

	// 解析渠道级模型映射
	channelMappingMsg, _ := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, reqModel)
	mappedBodyForMessages := newOpenAIModelMappedBodyCache(body, h.gatewayService.ReplaceModelInBody)

	// 绑定错误透传服务，允许 service 层在非 failover 错误场景复用规则。
	if h.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.errorPassthroughService)
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	requestPlatform := openAICompatibleRequestPlatform(c.Request.Context(), apiKey)
	routingModel = service.AdditionalProviderRoutingModel(c.Request.Context(), requestPlatform, routingModel)
	c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), requestPlatform))

	service.SetOpsLatencyMs(c, service.OpsAuthLatencyMsKey, time.Since(requestStart).Milliseconds())
	routingStart := time.Now()

	userReleaseFunc, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, reqStream, &streamStarted, reqLog)
	if !acquired {
		return
	}
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(c.Request.Context(), apiKey)); err != nil {
		reqLog.Info("openai_messages.billing_eligibility_check_failed", zap.Error(err))
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.anthropicStreamingAwareError(c, status, code, message, streamStarted)
		return
	}

	affinityBody := mappedBodyForMessages(channelMappingMsg.Mapped, channelMappingMsg.MappedModel)
	affinityModel := reqModel
	if channelMappingMsg.Mapped {
		affinityModel = channelMappingMsg.MappedModel
	}
	if reqModel != originalMessagesModel && !channelMappingMsg.Mapped {
		affinityBody = originalMessagesBody
		affinityModel = originalMessagesModel
	}
	sessionHash := h.gatewayService.GeneratePromptCacheBoostAffinitySessionHashForGroupWithMapped(c.Request.Context(), c, apiKey.GroupID, originalMessagesBody, originalMessagesModel, affinityBody, affinityModel)
	if sessionHash == "" {
		sessionHash = h.gatewayService.GenerateSessionHash(c, originalMessagesBody)
	}
	if apiKey.Group != nil && requestPlatform == service.PlatformOpenAI {
		c.Request = c.Request.WithContext(service.WithOpenAIReasoningEffortPolicyForMessages(c.Request.Context(), body, apiKey.Group.MaxReasoningEffort, apiKey.Group.ReasoningEffortMappings, apiKey.Group.MaxReasoningEffortOverLimit))
	}
	if apiKey.Group != nil && requestPlatform != service.PlatformOpenAI {
		policyBody, changed, policyErr := service.ApplyOpenAIReasoningEffortPolicyWithAction(body, apiKey.Group.MaxReasoningEffort, apiKey.Group.ReasoningEffortMappings, apiKey.Group.MaxReasoningEffortOverLimit)
		if policyErr != nil {
			var overLimit *service.ReasoningEffortOverLimitError
			if errors.As(policyErr, &overLimit) {
				h.anthropicErrorResponse(c, http.StatusForbidden, "permission_error", overLimit.Error())
				return
			}
		} else if changed {
			body = policyBody
			mappedBodyForMessages = newOpenAIModelMappedBodyCache(body, h.gatewayService.ReplaceModelInBody)
		}
	}
	promptCacheKey := h.gatewayService.ExtractSessionID(c, body)
	sessionHash, promptCacheKey = resolveOpenAIMessagesMetadataSession(sessionHash, promptCacheKey, reqModel, body)

	maxAccountSwitches := h.nonImageStreamBootstrapSwitchLimit(reqStream)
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
	modelRoutingLockedPriority := -1
	effectiveMappedModel := preferredMappedModel
	settleMessagesFailover := func(account *service.Account, failoverErr *service.UpstreamFailoverError) bool {
		sameAccountRetryAccountID = 0
		sameAccountRetryAccount = nil
		sameAccountRetryErr = nil
		if failoverClientGone(c) {
			return false
		}
		if !service.IsAdditionalProviderQuotaFailure(account, failoverErr) {
			h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, routingModel, false, nil)
		}
		h.gatewayService.HandleOpenAIAccountFailoverSwitch(c.Request.Context(), apiKey.GroupID, sessionHash, account, failoverErr)
		if !openAIExecutionAllowsAccountSwitch(account, failoverErr) {
			h.handleAnthropicFailoverExhausted(c, failoverErr, streamStarted)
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
			h.handleAnthropicFailoverExhausted(c, failoverErr, streamStarted)
			return false
		}
		switchCount++
		if h.gatewayService.ShouldStopOpenAIOAuth429Failover(account, failoverErr.StatusCode, switchCount) {
			h.handleAnthropicFailoverExhausted(c, failoverErr, streamStarted)
			return false
		}
		reqLog.Warn("openai_messages.upstream_failover_switching",
			zap.Int64("account_id", account.ID),
			zap.Int("upstream_status", failoverErr.StatusCode),
			zap.Int("switch_count", switchCount),
			zap.Int("max_switches", maxAccountSwitches),
		)
		return true
	}

	for {
		excludedAccountIDs := mergeOpenAIAccountExclusions(failedAccountIDs, capacitySkippedIDs)
		currentRoutingModel := routingModel
		if effectiveMappedModel != "" {
			currentRoutingModel = effectiveMappedModel
		}
		reqLog.Debug("openai_messages.account_selecting", zap.Int("excluded_account_count", len(excludedAccountIDs)))
		var (
			selection        *service.AccountSelectionResult
			scheduleDecision service.OpenAIAccountScheduleDecision
			err              error
		)
		if sameAccountRetryAccountID > 0 {
			selection, scheduleDecision, err = h.gatewayService.SelectRequiredAccountForCapabilityOnPlatformLockedPriority(
				c.Request.Context(), apiKey.GroupID, sameAccountRetryAccountID, currentRoutingModel,
				excludedAccountIDs, service.OpenAIUpstreamTransportAny,
				service.OpenAIEndpointCapabilityChatCompletions, false, requestPlatform, modelRoutingLockedPriority,
			)
		} else {
			selection, scheduleDecision, err = h.gatewayService.SelectAccountWithSchedulerForCapabilityOnPlatformLockedPriority(
				c.Request.Context(),
				apiKey.GroupID,
				"", // no previous_response_id
				sessionHash,
				currentRoutingModel,
				excludedAccountIDs,
				service.OpenAIUpstreamTransportAny,
				service.OpenAIEndpointCapabilityChatCompletions,
				false,
				requestPlatform,
				modelRoutingLockedPriority,
			)
		}
		if (err != nil || selection == nil || selection.Account == nil) && sameAccountRetryAccountID > 0 {
			if failoverClientGone(c) {
				return
			}
			if sameAccountRetryAccount != nil && sameAccountRetryErr != nil {
				if !settleMessagesFailover(sameAccountRetryAccount, sameAccountRetryErr) {
					return
				}
				continue
			}
			capacitySkippedIDs[sameAccountRetryAccountID] = struct{}{}
			sameAccountRetryAccountID = 0
			continue
		}
		if err != nil {
			reqLog.Warn("openai_messages.account_select_failed",
				zap.Error(openAICompatibleSelectionErrorForLog(err, requestPlatform)),
				zap.Int("excluded_account_count", len(failedAccountIDs)),
			)
			if len(failedAccountIDs) == 0 {
				if err != nil {
					cls := classifyOpenAICompatibleNoAccountErrorFromGin(c, h.gatewayService, apiKey, currentRoutingModel, reqModel, err)
					if !cls.ModelNotFound {
						markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
					}
					h.anthropicStreamingAwareError(c, cls.Status, cls.ErrType, cls.Message, streamStarted)
					return
				}
			} else {
				if lastFailoverErr != nil {
					h.handleAnthropicFailoverExhausted(c, lastFailoverErr, streamStarted)
				} else {
					h.anthropicStreamingAwareError(c, http.StatusBadGateway, "api_error", "Upstream request failed", streamStarted)
				}
				return
			}
		}
		if selection == nil || selection.Account == nil {
			cls := classifyOpenAICompatibleNoAccountErrorFromGin(c, h.gatewayService, apiKey, currentRoutingModel, reqModel, nil)
			if !cls.ModelNotFound {
				markOpsRoutingCapacityLimited(c)
			}
			h.anthropicStreamingAwareError(c, cls.Status, cls.ErrType, cls.Message, streamStarted)
			return
		}
		account := selection.Account
		sessionHash = h.gatewayService.NormalizeOpenAIPromptCacheBoostAffinitySessionHash(sessionHash, account)
		sessionHash = ensureOpenAIPoolModeSessionHash(sessionHash, account)
		reqLog.Debug("openai_messages.account_selected", zap.Int64("account_id", account.ID), zap.String("account_name", account.Name))
		_ = scheduleDecision
		setOpsSelectedAccount(c, account.ID, account.Platform)

		slotResult := h.acquireResponsesAccountSlot(c, apiKey.GroupID, sessionHash, selection, reqStream, &streamStarted, reqLog)
		if !slotResult.Acquired {
			if slotResult.CapacityMiss {
				if sameAccountRetryAccountID > 0 && sameAccountRetryAccount != nil && sameAccountRetryErr != nil {
					if !settleMessagesFailover(sameAccountRetryAccount, sameAccountRetryErr) {
						return
					}
					continue
				}
				sameAccountRetryAccountID = 0
				capacitySkippedIDs[account.ID] = struct{}{}
				reqLog.Info("openai_messages.account_capacity_skip",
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

		defaultMappedModel := strings.TrimSpace(effectiveMappedModel)
		// 应用渠道模型映射到请求体
		forwardBody := mappedBodyForMessages(channelMappingMsg.Mapped, channelMappingMsg.MappedModel)
		writerSizeBeforeForward := c.Writer.Size()
		result, err := func() (*service.OpenAIForwardResult, error) {
			defer func() {
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
			}()
			return h.gatewayService.ForwardAsAnthropic(c.Request.Context(), c, account, forwardBody, promptCacheKey, defaultMappedModel)
		}()

		forwardDurationMs := time.Since(forwardStart).Milliseconds()
		upstreamLatencyMs, _ := getContextInt64(c, service.OpsUpstreamLatencyMsKey)
		responseLatencyMs := forwardDurationMs
		if upstreamLatencyMs > 0 && forwardDurationMs > upstreamLatencyMs {
			responseLatencyMs = forwardDurationMs - upstreamLatencyMs
		}
		service.SetOpsLatencyMs(c, service.OpsResponseLatencyMsKey, responseLatencyMs)
		recordSuccessfulOpenAIOpsTTFT(c, result, err)
		if err != nil {
			if shouldSettleOpenAIForwardResultAfterError(c, writerSizeBeforeForward, result) {
				reqLog.Warn("openai_messages.forward_partial_result",
					zap.Int64("account_id", account.ID),
					zap.Int("image_count", result.ImageCount),
					zap.String("terminal_event_type", result.TerminalEventType),
					zap.Bool("client_disconnected", result.ClientDisconnect),
					zap.Error(err),
				)
				if !result.ClientDisconnect && !openAIForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err) {
					h.anthropicStreamingAwareError(c, http.StatusBadGateway, "api_error", "Upstream request failed", true)
				}
			} else {
				var failoverErr *service.UpstreamFailoverError
				if errors.As(err, &failoverErr) {
					if c.Writer.Size() != writerSizeBeforeForward {
						h.handleAnthropicFailoverExhausted(c, failoverErr, true)
						return
					}
					// 池模式：同账号重试
					if failoverErr.RetryableOnSameAccount && openAIExecutionAllowsAccountSwitch(account, failoverErr) {
						retryDelay := sameAccountRetryDelayForAccount(account)
						if retryPlan, ok := planSameAccountRetryWithRuleCounts(account, sameAccountRetryCount, sameAccountRetryRuleCount, sameAccountRetryStartedAt, retryDelay, 0, failoverErr); ok {
							sameAccountRetryAccountID = account.ID
							sameAccountRetryAccount = account
							sameAccountRetryErr = failoverErr
							reqLog.Warn("openai_messages.pool_mode_same_account_retry",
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
							case <-c.Request.Context().Done():
								return
							case <-time.After(retryPlan.Delay):
							}
							continue
						}
					}
					if !settleMessagesFailover(account, failoverErr) {
						return
					}
					continue
				}
				if result != nil && result.ClientDisconnect {
					reqLog.Info("openai_messages.client_disconnected",
						zap.Int64("account_id", account.ID),
						zap.Error(err),
					)
					return
				}
				if service.GetOpsCyberPolicy(c) == nil && !service.IsGPT63RequestError(err) {
					h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, reqModel, false, nil)
				}
				wroteFallback := h.ensureAnthropicErrorResponse(c, streamStarted)
				h.recordCyberPolicyUsageIfMarked(
					c.Request.Context(),
					c,
					apiKey,
					account,
					subscription,
					reqModel,
					reqStream,
					GetInboundEndpoint(c),
					GetUpstreamEndpoint(c, account.Platform),
					service.HashUsageRequestPayload(body),
					channelMappingMsg.ToUsageFields(reqModel, ""),
				)
				reqLog.Warn("openai_messages.forward_failed",
					zap.Int64("account_id", account.ID),
					zap.Bool("fallback_error_response_written", wroteFallback),
					zap.Error(err),
				)
				return
			}
		}
		successfulOutcome := true
		if result != nil {
			var neutralOutcome bool
			successfulOutcome, neutralOutcome = classifyOpenAIResponsesForwardResultWithError(result, err)
			if !successfulOutcome && service.GetOpsCyberPolicy(c) != nil {
				neutralOutcome = true
			}
			if !successfulOutcome {
				result.FirstTokenMs = nil
			}
			switch {
			case successfulOutcome:
				h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, reqModel, true, result.FirstTokenMs)
			case neutralOutcome:
			default:
				h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, reqModel, false, nil)
			}
			if !successfulOutcome && !openAIEdgeUsageIsBillable(result.Usage) && service.GetOpsCyberPolicy(c) == nil {
				return
			}
		} else {
			h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, reqModel, true, nil)
			if sessionHash != "" && apiKey.Group != nil && service.IsAdaptiveHealthSchedulingStrategy(apiKey.Group.AccountSchedulingStrategy) {
				_ = h.gatewayService.BindStickySession(c.Request.Context(), apiKey.GroupID, sessionHash, account.ID)
			}
			return
		}

		userAgent := c.GetHeader("User-Agent")
		sessionID := service.ExtractClientSessionID(c)
		clientIP := ip.GetClientIP(c)
		requestPayloadHash := service.HashUsageRequestPayload(body)
		inboundEndpoint := GetInboundEndpoint(c)
		upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)
		quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)

		cyberBlocked := result.CyberBlocked || service.GetOpsCyberPolicy(c) != nil
		h.submitOpenAIUsageRecordTask(c.Request.Context(), result, func(ctx context.Context) {
			if err := h.gatewayService.RecordUsage(ctx, &service.OpenAIRecordUsageInput{
				Result:                  result,
				APIKey:                  apiKey,
				User:                    apiKey.User,
				Account:                 account,
				Subscription:            subscription,
				QuotaPlatform:           quotaPlatform,
				InboundEndpoint:         inboundEndpoint,
				UpstreamEndpoint:        upstreamEndpoint,
				UserAgent:               userAgent,
				IPAddress:               clientIP,
				SessionID:               sessionID,
				RequestPayloadHash:      requestPayloadHash,
				PromptCacheAffinityHash: sessionHash,
				PromptCacheGroupID:      apiKey.GroupID,
				SkipSuccessSideEffects:  !successfulOutcome,
				APIKeyService:           h.apiKeyService,
				ChannelUsageFields:      channelMappingMsg.ToUsageFields(reqModel, result.UpstreamModel),
				CyberBlocked:            cyberBlocked,
			}); err != nil {
				logger.L().With(
					zap.String("component", "handler.openai_gateway.messages"),
					zap.Int64("user_id", subject.UserID),
					zap.Int64("api_key_id", apiKey.ID),
					zap.Any("group_id", apiKey.GroupID),
					zap.String("model", reqModel),
					zap.Int64("account_id", account.ID),
				).Error("openai_messages.record_usage_failed", zap.Error(err))
			}
		})
		reqLog.Debug("openai_messages.request_completed",
			zap.Int64("account_id", account.ID),
			zap.Int("switch_count", switchCount),
		)
		return
	}
}

func resolveOpenAIMessagesMetadataSession(sessionHash, promptCacheKey, reqModel string, body []byte) (string, string) {
	// Anthropic metadata.user_id 只作为账号粘性信号。上游 GPT/Codex 缓存键
	// 交给 ForwardAsAnthropic 从 cache_control 或完整消息 digest 派生，避免
	// 固定 metadata key 压住后续 turn 的缓存滚动。
	if sessionHash != "" {
		return sessionHash, promptCacheKey
	}
	if userID := strings.TrimSpace(gjson.GetBytes(body, "metadata.user_id").String()); userID != "" {
		seed := reqModel + "-" + userID
		sessionHash = service.DeriveSessionHashFromSeed(seed)
	}
	return sessionHash, promptCacheKey
}

// anthropicErrorResponse writes an error in Anthropic Messages API format.
func (h *OpenAIGatewayHandler) anthropicErrorResponse(c *gin.Context, status int, errType, message string) {
	c.JSON(status, gin.H{
		"type": "error",
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	})
}

// anthropicStreamingAwareError handles errors that may occur during streaming,
// using Anthropic SSE error format.
func (h *OpenAIGatewayHandler) anthropicStreamingAwareError(c *gin.Context, status int, errType, message string, streamStarted bool) {
	if streamStarted {
		flusher, ok := c.Writer.(http.Flusher)
		if ok {
			errPayload, _ := json.Marshal(gin.H{
				"type": "error",
				"error": gin.H{
					"type":    errType,
					"message": message,
				},
			})
			fmt.Fprintf(c.Writer, "event: error\ndata: %s\n\n", errPayload) //nolint:errcheck
			flusher.Flush()
		}
		return
	}
	h.anthropicErrorResponse(c, status, errType, message)
}

// normalizeCodexDelegationBootstrap converts the legacy delegation tool output
// carrier into an ordinary user message. Historical response context is safe
// only when every surrounding call/reference item has an explicit identifier.
func normalizeCodexDelegationBootstrap(body []byte) ([]byte, bool) {
	return normalizeCodexCallOutputBootstrap(body, isCodexDelegationCandidate, true)
}

func normalizeCodexAutomationBootstrap(body []byte) ([]byte, bool) {
	if normalized, changed := normalizeCodexCallOutputBootstrap(body, isCodexHeartbeatCandidate, true); changed {
		return normalized, true
	}
	return normalizeCodexCallOutputBootstrap(body, isCodexAutomationCandidate, false)
}

func normalizeCodexCallOutputBootstrap(body []byte, isCandidate func(map[string]any) bool, allowHistoricalContext bool) ([]byte, bool) {
	if !openai.HasUniqueJSONMembers(body) {
		return body, false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var request map[string]any
	if err := decoder.Decode(&request); err != nil {
		return body, false
	}
	if previous, exists := request["previous_response_id"]; exists {
		value, ok := previous.(string)
		if !ok || (!allowHistoricalContext && strings.TrimSpace(value) != "") {
			return body, false
		}
	}
	input, ok := request["input"].([]any)
	if !ok {
		return body, false
	}
	for _, raw := range input {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typ := stringField(item, "type")
		if isCandidate(item) {
			if callID, exists := item["call_id"]; exists {
				id, isString := callID.(string)
				if !isString || strings.TrimSpace(id) != "" {
					return body, false
				}
			}
			continue
		}
		if typ == "item_reference" {
			if allowHistoricalContext && strings.TrimSpace(stringField(item, "id")) != "" {
				continue
			}
			return body, false
		}
		if allowHistoricalContext {
			switch typ {
			case "web_search_call", "file_search_call", "code_interpreter_call", "image_generation_call":
				continue
			}
		}
		if strings.HasSuffix(typ, "_call") || isResponsesCallOutputType(typ) {
			if allowHistoricalContext && strings.TrimSpace(stringField(item, "call_id")) != "" {
				continue
			}
			return body, false
		}
	}
	changed := false
	for i, raw := range input {
		item, ok := raw.(map[string]any)
		if !ok || !isCandidate(item) {
			continue
		}
		output, ok := item["output"].(string)
		if !ok {
			continue
		}
		input[i] = map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": output}}}
		changed = true
	}
	if !changed {
		return body, false
	}
	normalized, err := json.Marshal(request)
	if err != nil {
		return body, false
	}
	return normalized, true
}

func isResponsesCallOutputType(typ string) bool {
	return strings.HasSuffix(typ, "_call_output") || typ == "tool_search_output"
}

func isCodexDelegationCandidate(item map[string]any) bool {
	if stringField(item, "type") != "function_call_output" || !isCodexDelegationTool(stringField(item, "namespace"), stringField(item, "name")) {
		return false
	}
	output, ok := item["output"].(string)
	return ok && validCodexDelegationEnvelope(output)
}

func isCodexAutomationCandidate(item map[string]any) bool {
	if stringField(item, "type") != "function_call_output" || stringField(item, "namespace") != "codex_app" || stringField(item, "name") != "automation_update" {
		return false
	}
	output, ok := item["output"].(string)
	return ok && validCodexAutomationBootstrap(output)
}

func isCodexHeartbeatCandidate(item map[string]any) bool {
	return stringField(item, "type") == "function_call_output" &&
		stringField(item, "namespace") == "codex_app" &&
		stringField(item, "name") == "automation_update" &&
		validCodexAutomationHeartbeat(stringField(item, "output"))
}

func stringField(item map[string]any, key string) string {
	value, _ := item[key].(string)
	return value
}

func isCodexDelegationTool(namespace, name string) bool {
	return (namespace == "codex_app" || namespace == "codex_tui") && (name == "create_thread" || name == "send_message_to_thread")
}

func validCodexAutomationBootstrap(value string) bool {
	normalized := strings.ReplaceAll(value, "\r\n", "\n")
	if strings.ContainsRune(normalized, '\r') {
		return false
	}
	lines := strings.Split(normalized, "\n")
	if len(lines) < 6 {
		return false
	}
	if _, ok := codexAutomationHeaderValue(lines[0], "Automation: "); !ok {
		return false
	}
	id, ok := codexAutomationHeaderValue(lines[1], "Automation ID: ")
	if !ok || !validCodexAutomationID(id) || lines[2] != "Automation memory: $CODEX_HOME/automations/"+id+"/memory.md" {
		return false
	}
	lastRun, ok := codexAutomationHeaderValue(lines[3], "Last run: ")
	if !ok || !validCodexAutomationLastRun(lastRun) || lines[4] != "" {
		return false
	}
	return strings.TrimSpace(strings.Join(lines[5:], "\n")) != ""
}

func codexAutomationHeaderValue(line, prefix string) (string, bool) {
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	value := strings.TrimPrefix(line, prefix)
	return value, value != "" && strings.TrimSpace(value) == value
}

func validCodexAutomationID(value string) bool {
	if len(value) == 0 || len(value) > 128 || value == "." || value == ".." {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func validCodexAutomationLastRun(value string) bool {
	if value == "never" {
		return true
	}
	separator := strings.LastIndex(value, " (")
	if separator <= 0 || !strings.HasSuffix(value, ")") {
		return false
	}
	runAt, err := time.Parse(time.RFC3339Nano, value[:separator])
	if err != nil {
		return false
	}
	epochMillis, err := strconv.ParseInt(value[separator+2:len(value)-1], 10, 64)
	return err == nil && runAt.UnixMilli() == epochMillis
}

func validCodexAutomationHeartbeat(value string) bool {
	if len(value) > 64<<10 {
		return false
	}
	// Desktop emits the last field as literal text even when it contains
	// XML-looking examples. Only the exact terminal field may carry raw text.
	if inner, ok := strings.CutPrefix(strings.TrimSpace(value), "<heartbeat>"); ok {
		if inner, ok = strings.CutSuffix(strings.TrimSpace(inner), "</heartbeat>"); ok {
			before, instructions, hasInstructions := strings.Cut(inner, "<instructions>")
			if hasInstructions {
				if instructions, ok = strings.CutSuffix(strings.TrimSpace(instructions), "</instructions>"); ok &&
					strings.TrimSpace(instructions) != "" && !strings.Contains(instructions, "</heartbeat>") &&
					!strings.Contains(instructions, "<instructions>") && !strings.Contains(instructions, "</instructions>") {
					return validCodexAutomationHeartbeatXML("<heartbeat>" + before + "<instructions>text</instructions></heartbeat>")
				}
			}
		}
	}
	return validCodexAutomationHeartbeatXML(value)
}

func validCodexAutomationHeartbeatXML(value string) bool {
	decoder := xml.NewDecoder(strings.NewReader(value))
	var rootSeen, idSeen bool
	var childName string
	var childText bytes.Buffer
	fields := make(map[string]string, 3)
	depth := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			id := fields["automation_id"]
			timestamp, hasTime := fields["current_time_iso"]
			instructions, hasInstructions := fields["instructions"]
			if hasTime != hasInstructions {
				return false
			}
			if hasTime {
				if _, parseErr := time.Parse(time.RFC3339Nano, timestamp); parseErr != nil || strings.TrimSpace(instructions) == "" {
					return false
				}
			}
			return rootSeen && idSeen && depth == 0 && strings.TrimSpace(id) == id && validCodexAutomationID(id)
		}
		if err != nil {
			return false
		}
		switch current := token.(type) {
		case xml.StartElement:
			depth++
			if current.Name.Space != "" || len(current.Attr) != 0 || depth > 2 {
				return false
			}
			if depth == 1 {
				if rootSeen || current.Name.Local != "heartbeat" {
					return false
				}
				rootSeen = true
			} else {
				childName = current.Name.Local
				switch childName {
				case "automation_id", "current_time_iso", "instructions":
				default:
					return false
				}
				if _, duplicate := fields[childName]; duplicate {
					return false
				}
				childText.Reset()
			}
		case xml.EndElement:
			if current.Name.Space != "" {
				return false
			}
			if depth == 2 {
				fields[childName] = childText.String()
				idSeen = idSeen || childName == "automation_id"
			}
			depth--
			if depth < 0 {
				return false
			}
		case xml.CharData:
			if depth == 2 {
				_, _ = childText.Write(current)
			} else if len(bytes.TrimSpace(current)) != 0 {
				return false
			}
		case xml.Comment, xml.ProcInst, xml.Directive:
			return false
		}
	}
}

func validCodexDelegationEnvelope(value string) bool {
	decoder := xml.NewDecoder(strings.NewReader(value))
	var rootSeen, sourceSeen, inputSeen bool
	var childName string
	var childText bytes.Buffer
	depth := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return rootSeen && depth == 0 && sourceSeen && inputSeen
		}
		if err != nil {
			return false
		}
		switch current := token.(type) {
		case xml.StartElement:
			depth++
			if current.Name.Space != "" || len(current.Attr) != 0 || (depth == 1 && current.Name.Local != "codex_delegation") || depth > 2 {
				return false
			}
			if depth == 1 {
				if rootSeen {
					return false
				}
				rootSeen = true
				continue
			}
			if current.Name.Local != "source_thread_id" && current.Name.Local != "input" {
				return false
			}
			childName = current.Name.Local
			childText.Reset()
		case xml.EndElement:
			if current.Name.Space != "" {
				return false
			}
			if depth == 2 {
				if current.Name.Local != childName || strings.TrimSpace(childText.String()) == "" {
					return false
				}
				if childName == "source_thread_id" {
					if sourceSeen {
						return false
					}
					sourceSeen = true
				} else {
					if inputSeen {
						return false
					}
					inputSeen = true
				}
				childName = ""
			}
			depth--
			if depth < 0 {
				return false
			}
		case xml.CharData:
			if depth == 2 {
				_, _ = childText.Write(current)
			} else if len(bytes.TrimSpace(current)) != 0 {
				return false
			}
		case xml.Comment, xml.ProcInst, xml.Directive:
			return false
		}
	}
}

// handleAnthropicFailoverExhausted maps upstream failover errors to Anthropic format.
func (h *OpenAIGatewayHandler) handleAnthropicFailoverExhausted(c *gin.Context, failoverErr *service.UpstreamFailoverError, streamStarted bool) {
	status, errType, errMsg := h.mapUpstreamError(failoverErr.StatusCode)
	h.anthropicStreamingAwareError(c, status, errType, errMsg, streamStarted)
}

// ensureAnthropicErrorResponse writes a fallback Anthropic error if no response was written.
func (h *OpenAIGatewayHandler) ensureAnthropicErrorResponse(c *gin.Context, streamStarted bool) bool {
	if c == nil || c.Writer == nil || c.Writer.Written() {
		return false
	}
	h.anthropicStreamingAwareError(c, http.StatusBadGateway, "api_error", "Upstream request failed", streamStarted)
	return true
}

func (h *OpenAIGatewayHandler) validateFunctionCallOutputRequest(c *gin.Context, body []byte, reqLog *zap.Logger) bool {
	if !gjson.GetBytes(body, `input.#(type=="function_call_output")`).Exists() {
		return true
	}

	var reqBody map[string]any
	if err := json.Unmarshal(body, &reqBody); err != nil {
		// 保持原有容错语义：解析失败时跳过预校验，沿用后续上游校验结果。
		return true
	}

	c.Set(service.OpenAIParsedRequestBodyKey, reqBody)
	validation := service.ValidateFunctionCallOutputContext(reqBody)
	if !validation.HasFunctionCallOutput {
		return true
	}

	previousResponseID, _ := reqBody["previous_response_id"].(string)
	if strings.TrimSpace(previousResponseID) != "" || validation.HasToolCallContext {
		return true
	}

	if validation.HasFunctionCallOutputMissingCallID {
		reqLog.Warn("openai.request_validation_failed",
			zap.String("reason", "function_call_output_missing_call_id"),
		)
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "function_call_output requires call_id on HTTP requests; continuation via previous_response_id is only supported on Responses WebSocket v2")
		return false
	}
	if validation.HasItemReferenceForAllCallIDs {
		return true
	}

	reqLog.Warn("openai.request_validation_failed",
		zap.String("reason", "function_call_output_missing_item_reference"),
	)
	h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "function_call_output requires item_reference ids matching each call_id on HTTP requests; continuation via previous_response_id is only supported on Responses WebSocket v2")
	return false
}

func (h *OpenAIGatewayHandler) acquireResponsesUserSlot(
	c *gin.Context,
	userID int64,
	userConcurrency int,
	reqStream bool,
	streamStarted *bool,
	reqLog *zap.Logger,
) (func(), bool) {
	ctx := c.Request.Context()
	apiKeyID := int64(0)
	if apiKey, ok := middleware2.GetAPIKeyFromContext(c); ok && apiKey != nil {
		apiKeyID = apiKey.ID
	}
	userReleaseFunc, userAcquired, err := h.concurrencyHelper.TryAcquireUserSlotForAPIKey(ctx, userID, userConcurrency, apiKeyID)
	if err != nil {
		reqLog.Warn("openai.user_slot_acquire_failed", zap.Error(err))
		h.handleConcurrencyError(c, err, "user", *streamStarted)
		return nil, false
	}
	if userAcquired {
		return wrapReleaseOnDone(ctx, userReleaseFunc), true
	}

	maxWait := service.CalculateMaxWaitWithExtra(userConcurrency, h.concurrencyHelper.userWaitingExtra())
	canWait, waitErr := h.concurrencyHelper.IncrementWaitCount(ctx, userID, maxWait)
	if waitErr != nil {
		reqLog.Warn("openai.user_wait_counter_increment_failed", zap.Error(waitErr))
		// 按现有降级语义：等待计数异常时放行后续抢槽流程
	} else if !canWait {
		reqLog.Info("openai.user_wait_queue_full", zap.Int("max_wait", maxWait))
		h.concurrencyHelper.setRetryAfter(c)
		h.errorResponse(c, http.StatusTooManyRequests, "rate_limit_error", "Too many pending requests, please retry later")
		return nil, false
	}

	waitCounted := waitErr == nil && canWait
	defer func() {
		if waitCounted {
			h.concurrencyHelper.DecrementWaitCount(ctx, userID)
		}
	}()

	slotWaitStart := time.Now()
	userReleaseFunc, err = h.concurrencyHelper.AcquireUserSlotWithWait(c, userID, userConcurrency, reqStream, streamStarted)
	service.SetOpsLatencyMsOnce(c, service.OpsSlotWaitMsKey, time.Since(slotWaitStart).Milliseconds())
	if err != nil {
		reqLog.Warn("openai.user_slot_acquire_failed_after_wait", zap.Error(err))
		h.handleConcurrencyError(c, err, "user", *streamStarted)
		return nil, false
	}

	// 槽位获取成功后，立刻退出等待计数。
	if waitCounted {
		h.concurrencyHelper.DecrementWaitCount(ctx, userID)
		waitCounted = false
	}
	return wrapReleaseOnDone(ctx, userReleaseFunc), true
}

func (h *OpenAIGatewayHandler) acquireResponsesAccountSlot(
	c *gin.Context,
	groupID *int64,
	sessionHash string,
	selection *service.AccountSelectionResult,
	reqStream bool,
	streamStarted *bool,
	reqLog *zap.Logger,
) openAIAccountSlotAcquireResult {
	if selection == nil || selection.Account == nil {
		markOpsRoutingCapacityLimited(c)
		h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "api_error", "No available accounts", *streamStarted)
		return openAIAccountSlotAcquireResult{Err: errors.New("no available accounts")}
	}

	ctx := c.Request.Context()
	account := selection.Account
	if selection.Acquired {
		return openAIAccountSlotAcquireResult{
			ReleaseFunc: wrapReleaseOnDone(ctx, selection.ReleaseFunc),
			Acquired:    true,
		}
	}
	if selection.WaitPlan == nil {
		markOpsRoutingCapacityLimited(c)
		h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "api_error", "No available accounts", *streamStarted)
		return openAIAccountSlotAcquireResult{Err: errors.New("no account wait plan")}
	}

	fastReleaseFunc, fastAcquired, err := h.concurrencyHelper.TryAcquireAccountSlotForPlatform(
		ctx,
		account.Platform,
		account.ID,
		selection.WaitPlan.MaxConcurrency,
	)
	if err != nil {
		reqLog.Warn("openai.account_slot_quick_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		h.handleConcurrencyError(c, err, "account", *streamStarted)
		return openAIAccountSlotAcquireResult{Err: err}
	}
	if fastAcquired {
		if err := h.gatewayService.ClaimStickySession(ctx, groupID, sessionHash, account.ID); err != nil {
			reqLog.Warn("openai.bind_sticky_session_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		}
		return openAIAccountSlotAcquireResult{
			ReleaseFunc: wrapReleaseOnDone(ctx, fastReleaseFunc),
			Acquired:    true,
		}
	}

	canWait, waitErr := h.concurrencyHelper.IncrementAccountWaitCount(ctx, account.ID, selection.WaitPlan.MaxWaiting)
	if waitErr != nil {
		reqLog.Warn("openai.account_wait_counter_increment_failed", zap.Int64("account_id", account.ID), zap.Error(waitErr))
	} else if !canWait {
		reqLog.Info("openai.account_wait_queue_full",
			zap.Int64("account_id", account.ID),
			zap.Int("max_waiting", selection.WaitPlan.MaxWaiting),
		)
		if !*streamStarted {
			return openAIAccountSlotAcquireResult{
				CapacityMiss: true,
				Reason:       "account_wait_queue_full",
			}
		}
		h.concurrencyHelper.setRetryAfter(c)
		h.handleStreamingAwareError(c, http.StatusTooManyRequests, "rate_limit_error", "Too many pending requests, please retry later", *streamStarted)
		return openAIAccountSlotAcquireResult{Err: errors.New("account wait queue full")}
	}

	accountWaitCounted := waitErr == nil && canWait
	releaseWait := func() {
		if accountWaitCounted {
			h.concurrencyHelper.DecrementAccountWaitCount(ctx, account.ID)
			accountWaitCounted = false
		}
	}
	defer releaseWait()

	slotWaitStart := time.Now()
	accountReleaseFunc, err := h.concurrencyHelper.AcquireAccountSlotWithWaitTimeout(
		c,
		account.ID,
		selection.WaitPlan.MaxConcurrency,
		selection.WaitPlan.Timeout,
		reqStream,
		streamStarted,
		account.Platform,
	)
	service.SetOpsLatencyMsOnce(c, service.OpsSlotWaitMsKey, time.Since(slotWaitStart).Milliseconds())
	if err != nil {
		reqLog.Warn("openai.account_slot_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		var concurrencyErr *ConcurrencyError
		if !*streamStarted && errors.As(err, &concurrencyErr) && concurrencyErr.SlotType == "account" {
			return openAIAccountSlotAcquireResult{
				CapacityMiss: true,
				Reason:       "account_slot_wait_timeout",
				Err:          err,
			}
		}
		h.handleConcurrencyError(c, err, "account", *streamStarted)
		return openAIAccountSlotAcquireResult{Err: err}
	}

	// Slot acquired: no longer waiting in queue.
	releaseWait()
	if err := h.gatewayService.ClaimStickySession(ctx, groupID, sessionHash, account.ID); err != nil {
		reqLog.Warn("openai.bind_sticky_session_failed", zap.Int64("account_id", account.ID), zap.Error(err))
	}
	return openAIAccountSlotAcquireResult{
		ReleaseFunc: wrapReleaseOnDone(ctx, accountReleaseFunc),
		Acquired:    true,
	}
}

// ResponsesWebSocket handles OpenAI Responses API WebSocket ingress endpoint
// GET /openai/v1/responses (Upgrade: websocket)
func isOpenAIWSClientEarlyDisconnect(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	switch coderws.CloseStatus(err) {
	case coderws.StatusNormalClosure, coderws.StatusGoingAway:
		return true
	case -1:
		return errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
	default:
		return false
	}
}

func (h *OpenAIGatewayHandler) ResponsesWebSocket(c *gin.Context) {
	if !isOpenAIWSUpgradeRequest(c.Request) {
		h.errorResponse(c, http.StatusUpgradeRequired, "invalid_request_error", "WebSocket upgrade required (Upgrade: websocket)")
		return
	}
	setOpenAIClientTransportWS(c)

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
		"handler.openai_gateway.responses_ws",
		zap.Int64("user_id", subject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
		zap.Bool("openai_ws_mode", true),
	)
	if !h.ensureResponsesDependencies(c, reqLog) {
		return
	}
	reqLog.Info("openai.websocket_ingress_started")
	clientIP := ip.GetClientIP(c)
	userAgent := strings.TrimSpace(c.GetHeader("User-Agent"))
	sessionID := service.ExtractClientSessionID(c)

	readLimit := service.ResolveOpenAIWSClientReadLimitBytes(h.cfg)
	c.Header(service.OpenAIWSMaxMessageBytesHeader, strconv.FormatInt(readLimit, 10))
	wsConn, err := coderws.Accept(c.Writer, c.Request, &coderws.AcceptOptions{
		CompressionMode: coderws.CompressionContextTakeover,
	})
	if err != nil {
		reqLog.Warn("openai.websocket_accept_failed",
			zap.Error(err),
			zap.String("client_ip", clientIP),
			zap.String("request_user_agent", userAgent),
			zap.String("upgrade_header", strings.TrimSpace(c.GetHeader("Upgrade"))),
			zap.String("connection_header", strings.TrimSpace(c.GetHeader("Connection"))),
			zap.String("sec_websocket_version", strings.TrimSpace(c.GetHeader("Sec-WebSocket-Version"))),
			zap.Bool("has_sec_websocket_key", strings.TrimSpace(c.GetHeader("Sec-WebSocket-Key")) != ""),
		)
		return
	}
	defer func() {
		_ = wsConn.CloseNow()
	}()
	wsConn.SetReadLimit(readLimit)

	ctx := c.Request.Context()
	msgType, firstMessage, err := service.ReadOpenAIWSClientMessage(
		ctx,
		wsConn,
		30*time.Second,
		coderws.StatusPolicyViolation,
		"missing first response.create message",
	)
	if err != nil {
		if isOpenAIWSClientEarlyDisconnect(err) {
			reqLog.Debug("openai.websocket_client_closed_before_first_message", zap.Int("status", int(coderws.CloseStatus(err))))
			if coderws.CloseStatus(err) == coderws.StatusNormalClosure {
				closeOpenAIClientWS(wsConn, coderws.StatusNormalClosure, "")
			}
			return
		}
		closeStatus, closeReason := summarizeWSCloseErrorForLog(err)
		reqLog.Warn("openai.websocket_read_first_message_failed",
			zap.String("client_ip", clientIP),
			zap.String("close_status", closeStatus),
			zap.String("close_reason", closeReason),
			zap.Duration("read_timeout", 30*time.Second),
		)
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "missing first response.create message")
		return
	}
	if msgType != coderws.MessageText && msgType != coderws.MessageBinary {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "unsupported websocket message type")
		return
	}
	if !gjson.ValidBytes(firstMessage) {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "invalid JSON payload")
		return
	}

	reqModel := strings.TrimSpace(gjson.GetBytes(firstMessage, "model").String())
	if reqModel == "" {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "model is required in first response.create payload")
		return
	}
	requestPlatform := service.PlatformOpenAI
	if apiKey.Group != nil && apiKey.Group.Platform == service.PlatformComposite {
		resolver := service.DefaultCompositeRouteResolver()
		if resolver == nil || apiKey.GroupID == nil {
			closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "Composite model route is not configured")
			return
		}
		decision, resolveErr := resolver.Resolve(ctx, *apiKey.GroupID, reqModel, service.CompositeRouteEndpointResponses)
		if resolveErr != nil {
			closeOpenAIClientWS(wsConn, coderws.StatusInternalError, "Composite model route lookup failed")
			return
		}
		if !decision.Matched || decision.TargetPlatform != service.PlatformOpenAI {
			closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "Responses WebSocket is not supported for the resolved platform")
			return
		}
		requestPlatform = decision.TargetPlatform
		ctx = service.WithResolvedTargetPlatform(ctx, requestPlatform)
		if strings.TrimSpace(decision.UpstreamModel) != "" {
			ctx = service.WithResolvedUpstreamModel(ctx, decision.UpstreamModel)
		}
	} else {
		requestPlatform = openAICompatibleRequestPlatform(ctx, apiKey)
		ctx = service.WithResolvedTargetPlatform(ctx, requestPlatform)
	}
	c.Request = c.Request.WithContext(ctx)
	routingModel := reqModel
	if upstreamModel, ok := service.ResolvedUpstreamModelFromContext(ctx); ok {
		routingModel = upstreamModel
	}
	previousResponseID := strings.TrimSpace(gjson.GetBytes(firstMessage, "previous_response_id").String())
	previousResponseIDKind := service.ClassifyOpenAIPreviousResponseIDKind(previousResponseID)
	if previousResponseID != "" && previousResponseIDKind == service.OpenAIPreviousResponseIDKindMessageID {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "previous_response_id must be a response.id (resp_*), not a message id")
		return
	}
	reqLog = reqLog.With(
		zap.Bool("ws_ingress", true),
		zap.String("model", reqModel),
		zap.Bool("has_previous_response_id", previousResponseID != ""),
		zap.String("previous_response_id_kind", previousResponseIDKind),
	)
	setOpsRequestContext(c, reqModel, true)
	setOpsEndpointContext(c, "", int16(service.RequestTypeWSV2))

	if decision := h.checkContentModeration(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, reqModel, firstMessage); decision != nil && decision.Blocked {
		writeContentModerationWSError(ctx, wsConn, decision)
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, decision.Message)
		return
	}

	imageIntent := service.IsExplicitImageGenerationIntentForValidJSON("/v1/responses", reqModel, firstMessage)
	if imageIntent && !service.GroupAllowsImageGenerationForRequest(ctx, apiKey.Group, "/v1/responses", reqModel, firstMessage) {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, service.ImageGenerationPermissionMessage())
		return
	}
	requestCtx := service.WithOpenAIExplicitImageGenerationIntent(ctx, imageIntent)
	// Resolve channel mapping before capturing the model used for health cohorts.
	channelMappingWS, _ := h.gatewayService.ResolveChannelMappingAndRestrict(requestCtx, apiKey.GroupID, reqModel)
	if !imageIntent {
		experienceBody := firstMessage
		if apiKey.Group != nil {
			if updated, _, err := service.ApplyOpenAIReasoningEffortPolicyWithAction(firstMessage, apiKey.Group.MaxReasoningEffort, apiKey.Group.ReasoningEffortMappings, apiKey.Group.MaxReasoningEffortOverLimit); err == nil {
				experienceBody = updated
			}
		}
		if channelMappingWS.Mapped {
			experienceBody = h.gatewayService.ReplaceModelInBody(experienceBody, channelMappingWS.MappedModel)
		}
		requestCtx = service.WithOpenAIStreamExperienceRequest(requestCtx, experienceBody, service.OpenAIUpstreamTransportResponsesWebsocketV2Ingress)
	}
	if imageIntent {
		requestCtx = service.WithOpenAIImageGenerationIntent(requestCtx)
	}

	var currentUserRelease func()
	var currentAccountRelease func()
	var currentImageRelease func()
	currentTurnImageIntent := imageIntent
	releaseAccountSlot := func() {
		if currentAccountRelease != nil {
			currentAccountRelease()
			currentAccountRelease = nil
		}
	}
	releaseTurnSlots := func() {
		releaseAccountSlot()
		if currentUserRelease != nil {
			currentUserRelease()
			currentUserRelease = nil
		}
		if currentImageRelease != nil {
			currentImageRelease()
			currentImageRelease = nil
		}
	}
	// 必须尽早注册，确保任何 early return 都能释放已获取的并发槽位。
	defer releaseTurnSlots()

	userReleaseFunc, userAcquired, err := h.concurrencyHelper.TryAcquireUserSlotForAPIKey(ctx, subject.UserID, subject.Concurrency, apiKey.ID)
	if err != nil {
		reqLog.Warn("openai.websocket_user_slot_acquire_failed", zap.Error(err))
		closeOpenAIClientWS(wsConn, coderws.StatusInternalError, "failed to acquire user concurrency slot")
		return
	}
	if !userAcquired {
		closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "too many concurrent requests, please retry later")
		return
	}
	currentUserRelease = wrapReleaseOnDone(ctx, userReleaseFunc)
	ensureUserSlotHeld := func() bool {
		if currentUserRelease != nil {
			return true
		}
		userReleaseFunc, userAcquired, err := h.concurrencyHelper.TryAcquireUserSlotForAPIKey(ctx, subject.UserID, subject.Concurrency, apiKey.ID)
		if err != nil {
			reqLog.Warn("openai.websocket_user_slot_reacquire_failed", zap.Error(err))
			closeOpenAIClientWS(wsConn, coderws.StatusInternalError, "failed to acquire user concurrency slot")
			return false
		}
		if !userAcquired {
			closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "too many concurrent requests, please retry later")
			return false
		}
		currentUserRelease = wrapReleaseOnDone(ctx, userReleaseFunc)
		return true
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	if err := h.billingCacheService.CheckBillingEligibility(requestCtx, apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(requestCtx, apiKey)); err != nil {
		reqLog.Info("openai.websocket_billing_eligibility_check_failed", zap.Error(err))
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "billing check failed")
		return
	}

	sessionHash := h.gatewayService.GenerateSessionHashWithFallback(
		c,
		firstMessage,
		openAIWSIngressFallbackSessionSeed(subject.UserID, apiKey.ID, apiKey.GroupID),
	)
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
	modelRoutingLockedPriority := -1
	settleWSFailover := func(account *service.Account, failoverErr *service.UpstreamFailoverError) bool {
		sameAccountRetryAccountID = 0
		sameAccountRetryAccount = nil
		sameAccountRetryErr = nil
		if failoverClientGone(c) {
			return false
		}
		if !openAIExecutionAllowsAccountSwitch(account, failoverErr) {
			h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, reqModel, false, nil)
			h.gatewayService.HandleOpenAIAccountFailoverSwitch(c.Request.Context(), apiKey.GroupID, sessionHash, account, failoverErr)
			closeOpenAIWSFailoverExhausted(wsConn, failoverErr)
			return false
		}
		h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, reqModel, false, nil)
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
			closeOpenAIWSFailoverExhausted(wsConn, failoverErr)
			return false
		}
		switchCount++
		if h.gatewayService.ShouldStopOpenAIOAuth429Failover(account, failoverErr.StatusCode, switchCount) {
			closeOpenAIWSFailoverExhausted(wsConn, failoverErr)
			return false
		}
		h.gatewayService.HandleOpenAIAccountFailoverSwitch(c.Request.Context(), apiKey.GroupID, sessionHash, account, failoverErr)
		h.gatewayService.RecordOpenAIAccountSwitch()
		reqLog.Warn("openai.websocket_upstream_failover_switching",
			zap.Int64("account_id", account.ID),
			zap.Int("upstream_status", failoverErr.StatusCode),
			zap.Int("switch_count", switchCount),
			zap.Int("max_switches", maxAccountSwitches),
		)
		return ensureUserSlotHeld()
	}

	requiredCapability := service.OpenAIEndpointCapabilityChatCompletions
	if imageIntent {
		requiredCapability = service.OpenAIEndpointCapabilityResponses
	}
	for {
		excludedAccountIDs := mergeOpenAIAccountExclusions(failedAccountIDs, capacitySkippedIDs)
		reqLog.Debug("openai.websocket_account_selecting", zap.Int("excluded_account_count", len(excludedAccountIDs)))
		var (
			selection        *service.AccountSelectionResult
			scheduleDecision service.OpenAIAccountScheduleDecision
			err              error
		)
		if sameAccountRetryAccountID > 0 {
			selection, scheduleDecision, err = h.gatewayService.SelectRequiredAccountForCapabilityOnPlatformLockedPriority(
				requestCtx, apiKey.GroupID, sameAccountRetryAccountID, routingModel, excludedAccountIDs,
				service.OpenAIUpstreamTransportResponsesWebsocketV2Ingress,
				requiredCapability, false, requestPlatform, modelRoutingLockedPriority,
			)
		} else {
			selection, scheduleDecision, err = h.gatewayService.SelectAccountWithSchedulerForCapabilityOnPlatformLockedPriority(
				requestCtx,
				apiKey.GroupID,
				previousResponseID,
				sessionHash,
				routingModel,
				excludedAccountIDs,
				service.OpenAIUpstreamTransportResponsesWebsocketV2Ingress,
				requiredCapability,
				false,
				requestPlatform,
				modelRoutingLockedPriority,
			)
		}
		if (err != nil || selection == nil || selection.Account == nil) && sameAccountRetryAccountID > 0 {
			if failoverClientGone(c) {
				return
			}
			if sameAccountRetryAccount != nil && sameAccountRetryErr != nil {
				if !settleWSFailover(sameAccountRetryAccount, sameAccountRetryErr) {
					return
				}
				continue
			}
			capacitySkippedIDs[sameAccountRetryAccountID] = struct{}{}
			sameAccountRetryAccountID = 0
			continue
		}
		if err != nil {
			reqLog.Warn("openai.websocket_account_select_failed",
				zap.Error(err),
				zap.Int("excluded_account_count", len(failedAccountIDs)),
			)
			if lastFailoverErr != nil {
				closeOpenAIWSFailoverExhausted(wsConn, lastFailoverErr)
			} else {
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "no available account")
			}
			return
		}
		if selection == nil || selection.Account == nil {
			if lastFailoverErr != nil {
				closeOpenAIWSFailoverExhausted(wsConn, lastFailoverErr)
			} else {
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "no available account")
			}
			return
		}

		account := selection.Account
		markSameAccountAttemptStart(sameAccountRetryStartedAt, account, time.Now())
		accountMaxConcurrency := account.Concurrency
		if selection.WaitPlan != nil && selection.WaitPlan.MaxConcurrency > 0 {
			accountMaxConcurrency = selection.WaitPlan.MaxConcurrency
		}
		accountReleaseFunc := selection.ReleaseFunc
		if !selection.Acquired {
			if selection.WaitPlan == nil {
				if sameAccountRetryAccountID > 0 && sameAccountRetryAccount != nil && sameAccountRetryErr != nil {
					if !settleWSFailover(sameAccountRetryAccount, sameAccountRetryErr) {
						return
					}
					continue
				}
				if previousResponseID == "" {
					sameAccountRetryAccountID = 0
					capacitySkippedIDs[account.ID] = struct{}{}
					reqLog.Info("openai.websocket_account_capacity_skip",
						zap.Int64("account_id", account.ID),
						zap.String("reason", "account_slot_not_available"),
						zap.Int("capacity_skipped_count", len(capacitySkippedIDs)),
					)
					continue
				}
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "account is busy, please retry later")
				return
			}
			fastReleaseFunc, fastAcquired, err := h.concurrencyHelper.TryAcquireAccountSlotForPlatform(
				ctx,
				account.Platform,
				account.ID,
				selection.WaitPlan.MaxConcurrency,
			)
			if err != nil {
				reqLog.Warn("openai.websocket_account_slot_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
				closeOpenAIClientWS(wsConn, coderws.StatusInternalError, "failed to acquire account concurrency slot")
				return
			}
			if !fastAcquired {
				if sameAccountRetryAccountID > 0 && sameAccountRetryAccount != nil && sameAccountRetryErr != nil {
					if !settleWSFailover(sameAccountRetryAccount, sameAccountRetryErr) {
						return
					}
					continue
				}
				if previousResponseID == "" {
					sameAccountRetryAccountID = 0
					capacitySkippedIDs[account.ID] = struct{}{}
					reqLog.Info("openai.websocket_account_capacity_skip",
						zap.Int64("account_id", account.ID),
						zap.String("reason", "account_slot_busy"),
						zap.Int("capacity_skipped_count", len(capacitySkippedIDs)),
					)
					continue
				}
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "account is busy, please retry later")
				return
			}
			accountReleaseFunc = fastReleaseFunc
		}
		sameAccountRetryAccountID = 0
		sameAccountRetryAccount = nil
		sameAccountRetryErr = nil
		currentAccountRelease = wrapReleaseOnDone(ctx, accountReleaseFunc)
		if err := h.gatewayService.ClaimStickySession(ctx, apiKey.GroupID, sessionHash, account.ID); err != nil {
			reqLog.Warn("openai.websocket_bind_sticky_session_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		}

		token, _, err := h.gatewayService.GetAccessToken(ctx, account)
		if err != nil {
			reqLog.Warn("openai.websocket_get_access_token_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			closeOpenAIClientWS(wsConn, coderws.StatusInternalError, "failed to get access token")
			return
		}

		reqLog.Debug("openai.websocket_account_selected",
			zap.Int64("account_id", account.ID),
			zap.String("account_name", account.Name),
			zap.String("schedule_layer", scheduleDecision.Layer),
			zap.Int("candidate_count", scheduleDecision.CandidateCount),
		)

		var turnChannelMapping atomic.Pointer[openAIWSTurnChannelMappingSnapshot]
		turnChannelMapping.Store(&openAIWSTurnChannelMappingSnapshot{turn: 1, requestedModel: reqModel, mapping: channelMappingWS})
		hooks := &service.OpenAIWSIngressHooks{
			InitialRequestModel: reqModel,
			BeforeRequest: func(turn int, payload []byte, originalModel string) error {
				if !gjson.ValidBytes(payload) {
					return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", errors.New("invalid json"))
				}
				model := strings.TrimSpace(originalModel)
				if model == "" {
					model = strings.TrimSpace(gjson.GetBytes(payload, "model").String())
				}
				if model == "" {
					model = reqModel
				}
				currentTurnImageIntent = service.IsExplicitImageGenerationIntentForValidJSON("/v1/responses", model, payload)
				if currentTurnImageIntent && !service.GroupAllowsImageGenerationForRequest(ctx, apiKey.Group, "/v1/responses", model, payload) {
					return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, service.ImageGenerationPermissionMessage(), nil)
				}
				if turn == 1 {
					return nil
				}
				if decision := h.checkContentModeration(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, model, payload); decision != nil && decision.Blocked {
					writeContentModerationWSError(ctx, wsConn, decision)
					return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, decision.Message, nil)
				}
				return nil
			},
			MapRequestModel: func(turn int, originalModel string) (string, error) {
				model := strings.TrimSpace(originalModel)
				if turn == 1 {
					// wsFirstMessage may already contain channelMappingWS.MappedModel.
					// The request-side model for the first turn is still reqModel;
					// reuse the immutable snapshot and never resolve the channel again
					// before the first upstream byte.
					model = reqModel
				} else if model == "" {
					model = reqModel
				}
				if routingModel != reqModel {
					if model == reqModel {
						return routingModel, nil
					}
					return "", service.NewOpenAIWSClientCloseError(
						coderws.StatusPolicyViolation,
						"model switch requires reconnect",
						fmt.Errorf("%w: model %q", errOpenAIWSUnsupportedModelSwitch, model),
					)
				}
				// The initial turn was already resolved before the websocket relay
				// started. Reuse that immutable snapshot so model bookkeeping does
				// not add another DB/Redis lookup before the first upstream byte.
				mapping := channelMappingWS
				if turn > 1 {
					if openAIWSReusesInitialChannelMapping(model, reqModel, channelMappingWS) {
						// Repeated or omitted session model: reuse the immutable first-turn
						// channel mapping. This preserves aliases without another cache/DB
						// lookup before the next upstream request.
						model = reqModel
					} else {
						// A genuine model switch stays on the request hot path and uses
						// only the account-local mapping already present in the snapshot.
						var supported bool
						mapping, supported = openAIWSFollowupTurnMapping(account, model)
						if !supported {
							return "", service.NewOpenAIWSClientCloseError(
								coderws.StatusPolicyViolation,
								"model switch requires reconnect",
								fmt.Errorf("%w: model %q", errOpenAIWSUnsupportedModelSwitch, model),
							)
						}
					}
				}
				mappedModel := strings.TrimSpace(mapping.MappedModel)
				if mappedModel == "" {
					mappedModel = model
				}
				turnChannelMapping.Store(&openAIWSTurnChannelMappingSnapshot{turn: turn, requestedModel: model, mapping: mapping})
				return mappedModel, nil
			},
			BeforeTurn: func(turn int) error {
				if turn == 1 {
					if currentTurnImageIntent {
						release, acquired := h.acquireImageGenerationSlotForWS(ctx)
						if !acquired {
							return service.NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, "image generation concurrency limit exceeded", nil)
						}
						currentImageRelease = release
					}
					return nil
				}
				// 防御式清理：避免异常路径下旧槽位覆盖导致泄漏。
				releaseTurnSlots()
				if currentTurnImageIntent {
					release, acquired := h.acquireImageGenerationSlotForWS(ctx)
					if !acquired {
						return service.NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, "image generation concurrency limit exceeded", nil)
					}
					currentImageRelease = release
				}
				// 非首轮 turn 需要重新抢占并发槽位，避免长连接空闲占槽。
				userReleaseFunc, userAcquired, err := h.concurrencyHelper.TryAcquireUserSlotForAPIKey(ctx, subject.UserID, subject.Concurrency, apiKey.ID)
				if err != nil {
					if currentImageRelease != nil {
						currentImageRelease()
						currentImageRelease = nil
					}
					return service.NewOpenAIWSClientCloseError(coderws.StatusInternalError, "failed to acquire user concurrency slot", err)
				}
				if !userAcquired {
					if currentImageRelease != nil {
						currentImageRelease()
						currentImageRelease = nil
					}
					return service.NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, "too many concurrent requests, please retry later", nil)
				}
				accountReleaseFunc, accountAcquired, err := h.concurrencyHelper.TryAcquireAccountSlotForPlatform(ctx, account.Platform, account.ID, accountMaxConcurrency)
				if err != nil {
					if userReleaseFunc != nil {
						userReleaseFunc()
					}
					if currentImageRelease != nil {
						currentImageRelease()
						currentImageRelease = nil
					}
					return service.NewOpenAIWSClientCloseError(coderws.StatusInternalError, "failed to acquire account concurrency slot", err)
				}
				if !accountAcquired {
					if userReleaseFunc != nil {
						userReleaseFunc()
					}
					if currentImageRelease != nil {
						currentImageRelease()
						currentImageRelease = nil
					}
					return service.NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, "account is busy, please retry later", nil)
				}
				currentUserRelease = wrapReleaseOnDone(ctx, userReleaseFunc)
				currentAccountRelease = wrapReleaseOnDone(ctx, accountReleaseFunc)
				return nil
			},
			AfterTurn: func(turn int, result *service.OpenAIForwardResult, turnErr error) {
				flushPromptAuditWSTurn(c)
				releaseTurnSlots()
				if turnErr != nil && result != nil && result.ImageCount > 0 {
					reqLog.Warn("openai.websocket_partial_error_with_image_result",
						zap.Int64("account_id", account.ID),
						zap.Int("image_count", result.ImageCount),
						zap.String("error_class", service.OpenAIWSErrorClassForLog(turnErr)),
					)
				}
				if result == nil {
					if turnErr != nil && !service.IsOpenAIWSAccountHealthNeutralError(turnErr) &&
						service.OpenAIWSIngressRequestWasWritten(turnErr) && service.IsOpenAIWSUpstreamDisconnectError(turnErr) {
						h.gatewayService.RecordOpenAIAccountWSFailure(account, reqModel, turnErr)
					}
					return
				}
				turnRequestedModel := strings.TrimSpace(result.Model)
				turnUpstreamModel := strings.TrimSpace(result.UpstreamModel)
				var turnMapping service.ChannelMappingResult
				if snapshot := turnChannelMapping.Load(); snapshot != nil && snapshot.turn == turn {
					turnMapping = snapshot.mapping
					if turnRequestedModel == "" {
						turnRequestedModel = snapshot.requestedModel
					}
				} else {
					if turnRequestedModel == "" {
						turnRequestedModel = reqModel
					}
					mapped := strings.TrimSpace(account.GetMappedModel(turnRequestedModel))
					if mapped == "" {
						mapped = turnRequestedModel
					}
					turnMapping = service.ChannelMappingResult{
						MappedModel: mapped,
						Mapped:      mapped != turnRequestedModel,
					}
				}
				if turnUpstreamModel == "" {
					turnUpstreamModel = strings.TrimSpace(turnMapping.MappedModel)
				}
				if turnUpstreamModel == "" {
					turnUpstreamModel = turnRequestedModel
				}
				result.Model = turnRequestedModel
				result.UpstreamModel = turnUpstreamModel
				result.BillingModel = openAIWSTurnBillingModel(result, turnMapping, turnRequestedModel, turnUpstreamModel)
				turnUsageFields := turnMapping.ToUsageFields(turnRequestedModel, turnUpstreamModel)
				if account.Type == service.AccountTypeOAuth {
					h.gatewayService.UpdateCodexUsageSnapshotFromHeaders(ctx, account.ID, result.ResponseHeaders)
				}
				routingModel := turnUpstreamModel
				if routingModel == "" {
					routingModel = reqModel
				}
				terminalType := strings.ToLower(strings.TrimSpace(result.TerminalEventType))
				successfulTerminal, neutralOutcome := classifyOpenAIResponsesForwardResultWithError(result, turnErr)
				if turnErr != nil && !service.IsOpenAIWSAccountHealthNeutralError(turnErr) &&
					service.OpenAIWSIngressRequestWasWritten(turnErr) && service.IsOpenAIWSUpstreamDisconnectError(turnErr) {
					h.gatewayService.RecordOpenAIAccountWSFailure(account, routingModel, turnErr)
				}
				cyberBlocked := result.CyberBlocked
				switch {
				case successfulTerminal:
					h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, routingModel, true, result.FirstTokenMs)
					if sessionHash != "" && apiKey.Group != nil && service.IsAdaptiveHealthSchedulingStrategy(apiKey.Group.AccountSchedulingStrategy) {
						_ = h.gatewayService.BindStickySession(ctx, apiKey.GroupID, sessionHash, account.ID)
					}
				case neutralOutcome:
					// Client disconnect, cyber policy, and incomplete/cancelled turns are
					// billable when usage exists but are not account-health samples.
				case terminalType == "response.failed":
					// HTTP bridge returns result+error after forwarding the safe failure
					// frame; its outer error path records the failure exactly once.
					if turnErr == nil && !cyberBlocked {
						h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, routingModel, false, nil)
					}
				default:
					if turnErr == nil {
						h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, routingModel, false, nil)
					}
				}
				if !successfulTerminal {
					// Failed, incomplete and protocol-truncated turns must not enter
					// successful TTFT statistics. Usage remains billable when present.
					result.FirstTokenMs = nil
				}
				if !successfulTerminal && !openAIEdgeUsageIsBillable(result.Usage) {
					return
				}
				if successfulTerminal &&
					!strings.EqualFold(strings.TrimSpace(c.GetHeader(service.OpenAIHealthProbeHeader)), service.OpenAIHealthProbeProfileResponsesV1) {
					h.recordOpenAIHealthProbeRecentSuccess(apiKey.ID, requestPlatform, turnRequestedModel)
				}
				inboundEndpoint := GetInboundEndpoint(c)
				upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)
				quotaPlatform := service.QuotaPlatform(ctx, apiKey)
				h.submitOpenAIUsageRecordTask(ctx, result, func(taskCtx context.Context) {
					if err := h.gatewayService.RecordUsage(taskCtx, &service.OpenAIRecordUsageInput{
						Result:                  result,
						APIKey:                  apiKey,
						User:                    apiKey.User,
						Account:                 account,
						Subscription:            subscription,
						QuotaPlatform:           quotaPlatform,
						InboundEndpoint:         inboundEndpoint,
						UpstreamEndpoint:        upstreamEndpoint,
						UserAgent:               userAgent,
						IPAddress:               clientIP,
						SessionID:               sessionID,
						RequestPayloadHash:      service.HashUsageRequestPayload(firstMessage),
						PromptCacheAffinityHash: sessionHash,
						PromptCacheGroupID:      apiKey.GroupID,
						SkipSuccessSideEffects:  !successfulTerminal,
						APIKeyService:           h.apiKeyService,
						ChannelUsageFields:      turnUsageFields,
						CyberBlocked:            cyberBlocked,
					}); err != nil {
						reqLog.Error("openai.websocket_record_usage_failed",
							zap.Int64("account_id", account.ID),
							zap.String("request_id", result.RequestID),
							zap.Error(err),
						)
					}
				})
			},
		}

		// 应用渠道模型映射到 WebSocket 首条消息
		wsFirstMessage := firstMessage
		if routingModel != reqModel {
			wsFirstMessage = h.gatewayService.ReplaceModelInBody(firstMessage, routingModel)
		} else if channelMappingWS.Mapped {
			wsFirstMessage = h.gatewayService.ReplaceModelInBody(firstMessage, channelMappingWS.MappedModel)
		}

		if err := h.gatewayService.ProxyResponsesWebSocketFromClient(requestCtx, c, wsConn, account, token, wsFirstMessage, hooks); err != nil {
			var laterTurn *service.OpenAIWSLaterTurnError
			var failoverErr *service.UpstreamFailoverError
			// Only a first-turn failure may retry the ingress frame. Later turns
			// retain the existing close-code, disconnect and health handling below.
			if !errors.As(err, &laterTurn) && errors.As(err, &failoverErr) {
				releaseAccountSlot()
				if failoverErr.RetryableOnSameAccount && openAIExecutionAllowsAccountSwitch(account, failoverErr) {
					retryDelay := sameAccountRetryDelayForAccount(account)
					if retryPlan, ok := planSameAccountRetryWithRuleCounts(account, sameAccountRetryCount, sameAccountRetryRuleCount, sameAccountRetryStartedAt, retryDelay, 0, failoverErr); ok {
						sameAccountRetryAccountID = account.ID
						sameAccountRetryAccount = account
						sameAccountRetryErr = failoverErr
						reqLog.Warn("openai.websocket_pool_mode_same_account_retry",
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
						if !ensureUserSlotHeld() {
							return
						}
						select {
						case <-requestCtx.Done():
							return
						case <-time.After(retryPlan.Delay):
						}
						continue
					}
				}
				if !settleWSFailover(account, failoverErr) {
					return
				}
				continue
			}

			closeStatus, closeReason := summarizeWSCloseErrorForLog(err)
			reqLog.Warn("openai.websocket_proxy_failed",
				zap.Int64("account_id", account.ID),
				zap.String("close_status", closeStatus),
				zap.String("close_reason", closeReason),
			)
			var closeErr *service.OpenAIWSClientCloseError
			if errors.As(err, &closeErr) {
				closeOpenAIClientWS(wsConn, closeErr.StatusCode(), closeErr.Reason())
				return
			}
			if service.IsOpenAIWSClientDisconnectError(err) {
				return
			}
			if shouldReportOpenAIWSProxyFailure(c, err) {
				h.gatewayService.ReportOpenAIAccountScheduleResultForRequest(account, reqModel, false, nil)
			}
			closeOpenAIClientWS(wsConn, coderws.StatusInternalError, "upstream websocket proxy failed")
			return
		}
		reqLog.Info("openai.websocket_ingress_closed", zap.Int64("account_id", account.ID))
		return
	}

}

func shouldReportOpenAIWSProxyFailure(c *gin.Context, err error) bool {
	return err != nil &&
		!service.IsOpenAIWSClientDisconnectError(err) &&
		!service.IsOpenAIWSAccountHealthNeutralError(err) &&
		!service.IsOpenAIWSUpstreamDisconnectError(err) &&
		service.GetOpsCyberPolicy(c) == nil
}

func (h *OpenAIGatewayHandler) recoverResponsesPanic(c *gin.Context, streamStarted *bool) {
	recovered := recover()
	if recovered == nil {
		return
	}

	started := false
	if streamStarted != nil {
		started = *streamStarted
	}
	wroteFallback := h.ensureForwardErrorResponse(c, started)
	requestLogger(c, "handler.openai_gateway.responses").Error(
		"openai.responses_panic_recovered",
		zap.Bool("fallback_error_response_written", wroteFallback),
		zap.Any("panic", recovered),
		zap.ByteString("stack", debug.Stack()),
	)
}

// recoverAnthropicMessagesPanic recovers from panics in the Anthropic Messages
// handler and returns an Anthropic-formatted error response.
func (h *OpenAIGatewayHandler) recoverAnthropicMessagesPanic(c *gin.Context, streamStarted *bool) {
	recovered := recover()
	if recovered == nil {
		return
	}

	started := streamStarted != nil && *streamStarted
	requestLogger(c, "handler.openai_gateway.messages").Error(
		"openai.messages_panic_recovered",
		zap.Bool("stream_started", started),
		zap.Any("panic", recovered),
		zap.ByteString("stack", debug.Stack()),
	)
	if !started {
		h.anthropicErrorResponse(c, http.StatusInternalServerError, "api_error", "Internal server error")
	}
}

func (h *OpenAIGatewayHandler) ensureResponsesDependencies(c *gin.Context, reqLog *zap.Logger) bool {
	missing := h.missingResponsesDependencies()
	if len(missing) == 0 {
		return true
	}

	if reqLog == nil {
		reqLog = requestLogger(c, "handler.openai_gateway.responses")
	}
	reqLog.Error("openai.handler_dependencies_missing", zap.Strings("missing_dependencies", missing))

	if c != nil && c.Writer != nil && !c.Writer.Written() {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": gin.H{
				"type":    "api_error",
				"message": "Service temporarily unavailable",
			},
		})
	}
	return false
}

func (h *OpenAIGatewayHandler) missingResponsesDependencies() []string {
	missing := make([]string, 0, 5)
	if h == nil {
		return append(missing, "handler")
	}
	if h.gatewayService == nil {
		missing = append(missing, "gatewayService")
	}
	if h.billingCacheService == nil {
		missing = append(missing, "billingCacheService")
	}
	if h.apiKeyService == nil {
		missing = append(missing, "apiKeyService")
	}
	if h.concurrencyHelper == nil || h.concurrencyHelper.concurrencyService == nil {
		missing = append(missing, "concurrencyHelper")
	}
	return missing
}

func getContextInt64(c *gin.Context, key string) (int64, bool) {
	if c == nil || key == "" {
		return 0, false
	}
	v, ok := c.Get(key)
	if !ok {
		return 0, false
	}
	switch t := v.(type) {
	case int64:
		return t, true
	case int:
		return int64(t), true
	case int32:
		return int64(t), true
	case float64:
		return int64(t), true
	default:
		return 0, false
	}
}

func (h *OpenAIGatewayHandler) submitUsageRecordTask(parent context.Context, task service.UsageRecordTask) {
	if task == nil {
		return
	}
	task = wrapUsageRecordTaskContext(parent, task)
	if h.usageRecordWorkerPool != nil {
		if mode := h.usageRecordWorkerPool.Submit(task); mode != service.UsageRecordSubmitModeDroppedStopped {
			return
		}
		logger.L().With(
			zap.String("component", "handler.openai_gateway.responses"),
		).Warn("openai.usage_record_task_stopped_sync_fallback")
	}
	// The nil/stopped fallback remains bounded and avoids losing shutdown-window billing.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.L().With(
				zap.String("component", "handler.openai_gateway.responses"),
				zap.Any("panic", recovered),
			).Error("openai.usage_record_task_panic_recovered")
		}
	}()
	task(ctx)
}

func (h *OpenAIGatewayHandler) submitOpenAIUsageRecordTask(parent context.Context, result *service.OpenAIForwardResult, task service.UsageRecordTask) {
	// OpenAI results carry an attempt id even when the response is streamed or
	// relayed through Edge. Keep these records on the mandatory path so queue
	// pressure cannot silently drop a billable success. The repository-level
	// request idempotency key still prevents duplicate deductions.
	if result != nil && (result.ImageCount > 0 || result.OpenAIWSMode || strings.TrimSpace(result.AttemptID) != "") {
		h.submitMandatoryUsageRecordTask(parent, task)
		return
	}
	h.submitUsageRecordTask(parent, task)
}

// submitOpenAIHealthProbeAttemptUsage records provider usage from a probe
// response that is being retried after an empty/invalid assistant result. The
// attempt is billed before failover continues, and its AttemptID makes the
// billing key independent from the logical probe request ID.
func (h *OpenAIGatewayHandler) submitOpenAIHealthProbeAttemptUsage(
	parent context.Context,
	c *gin.Context,
	apiKey *service.APIKey,
	account *service.Account,
	subscription *service.UserSubscription,
	result *service.OpenAIForwardResult,
	requestPayloadHash string,
	sessionHash string,
	groupID *int64,
	channelFields service.ChannelUsageFields,
) {
	if h == nil || h.gatewayService == nil || apiKey == nil || apiKey.User == nil || account == nil || result == nil {
		return
	}
	userAgent := ""
	clientIP := ""
	if c != nil {
		userAgent = c.GetHeader("User-Agent")
		clientIP = ip.GetClientIP(c)
	}
	inboundEndpoint := GetInboundEndpoint(c)
	upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)
	quotaPlatform := service.QuotaPlatform(parent, apiKey)
	sessionID := service.ExtractClientSessionID(c)
	h.submitOpenAIUsageRecordTask(parent, result, func(ctx context.Context) {
		if err := h.gatewayService.RecordUsage(ctx, &service.OpenAIRecordUsageInput{
			Result:                  result,
			APIKey:                  apiKey,
			User:                    apiKey.User,
			Account:                 account,
			Subscription:            subscription,
			QuotaPlatform:           quotaPlatform,
			InboundEndpoint:         inboundEndpoint,
			UpstreamEndpoint:        upstreamEndpoint,
			UserAgent:               userAgent,
			IPAddress:               clientIP,
			SessionID:               sessionID,
			RequestPayloadHash:      requestPayloadHash,
			PromptCacheAffinityHash: sessionHash,
			PromptCacheGroupID:      groupID,
			HealthProbe:             true,
			SkipSuccessSideEffects:  true,
			APIKeyService:           h.apiKeyService,
			ChannelUsageFields:      channelFields,
		}); err != nil {
			logger.L().With(
				zap.String("component", "handler.openai_gateway.health_probe"),
				zap.Int64("api_key_id", apiKey.ID),
				zap.Int64("account_id", account.ID),
				zap.String("attempt_id", result.AttemptID),
			).Error("openai.health_probe_attempt_record_usage_failed", zap.Error(err))
		}
	})
}

func (h *OpenAIGatewayHandler) recordCyberPolicyUsageIfMarked(
	parent context.Context,
	c *gin.Context,
	apiKey *service.APIKey,
	account *service.Account,
	subscription *service.UserSubscription,
	model string,
	stream bool,
	inboundEndpoint string,
	upstreamEndpoint string,
	requestPayloadHash string,
	channelFields service.ChannelUsageFields,
) {
	if h == nil || h.gatewayService == nil {
		return
	}
	mark := service.GetOpsCyberPolicy(c)
	if mark == nil {
		return
	}
	requestID := ""
	if c != nil && c.Writer != nil {
		requestID = c.Writer.Header().Get("X-Request-Id")
	}
	userAgent := ""
	clientIP := ""
	sessionID := service.ExtractClientSessionID(c)
	nativeCompactionV2 := service.IsOpenAINativeCompactionV2(c)
	if c != nil {
		userAgent = c.GetHeader("User-Agent")
		clientIP = ip.GetClientIP(c)
	}
	h.submitOpenAIUsageRecordTask(parent, nil, func(ctx context.Context) {
		h.gatewayService.RecordCyberPolicyUsageLog(ctx, service.CyberPolicyUsageInput{
			APIKey:             apiKey,
			Account:            account,
			Subscription:       subscription,
			RequestID:          requestID,
			Model:              model,
			Stream:             stream,
			InputTokens:        mark.UpstreamInTok,
			OutputTokens:       mark.UpstreamOutTok,
			InboundEndpoint:    inboundEndpoint,
			UpstreamEndpoint:   upstreamEndpoint,
			UserAgent:          userAgent,
			IPAddress:          clientIP,
			SessionID:          sessionID,
			RequestPayloadHash: requestPayloadHash,
			APIKeyService:      h.apiKeyService,
			NativeCompactionV2: nativeCompactionV2,
			ChannelUsageFields: channelFields,
		})
	})
}

func (h *OpenAIGatewayHandler) submitMandatoryUsageRecordTask(parent context.Context, task service.UsageRecordTask) {
	if task == nil {
		return
	}
	task = wrapUsageRecordTaskContext(parent, task)
	if h.usageRecordWorkerPool != nil {
		if mode := h.usageRecordWorkerPool.Submit(task); !mode.Dropped() {
			return
		}
		logger.L().With(
			zap.String("component", "handler.openai_gateway.usage"),
		).Warn("openai.usage_record_task_mandatory_sync_fallback")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.L().With(
				zap.String("component", "handler.openai_gateway.usage"),
				zap.Any("panic", recovered),
			).Error("openai.usage_record_task_panic_recovered")
		}
	}()
	task(ctx)
}

func (h *OpenAIGatewayHandler) acquireImageGenerationSlot(c *gin.Context, streamStarted bool) (func(), bool) {
	if h == nil || h.cfg == nil || h.imageLimiter == nil {
		return nil, true
	}
	imageConcurrency := h.cfg.Gateway.ImageConcurrency
	wait := strings.TrimSpace(imageConcurrency.OverflowMode) == config.ImageConcurrencyOverflowModeWait
	release, acquired := h.imageLimiter.Acquire(
		c.Request.Context(),
		imageConcurrency.Enabled,
		imageConcurrency.MaxConcurrentRequests,
		wait,
		time.Duration(imageConcurrency.WaitTimeoutSeconds)*time.Second,
		imageConcurrency.MaxWaitingRequests,
	)
	if acquired {
		return release, true
	}
	h.handleStreamingAwareError(c, http.StatusTooManyRequests, "rate_limit_error", "Image generation concurrency limit exceeded, please retry later", streamStarted)
	return nil, false
}

func (h *OpenAIGatewayHandler) acquireImageGenerationSlotForWS(ctx context.Context) (func(), bool) {
	if h == nil || h.cfg == nil || h.imageLimiter == nil {
		return nil, true
	}
	imageConcurrency := h.cfg.Gateway.ImageConcurrency
	wait := strings.TrimSpace(imageConcurrency.OverflowMode) == config.ImageConcurrencyOverflowModeWait
	return h.imageLimiter.Acquire(
		ctx,
		imageConcurrency.Enabled,
		imageConcurrency.MaxConcurrentRequests,
		wait,
		time.Duration(imageConcurrency.WaitTimeoutSeconds)*time.Second,
		imageConcurrency.MaxWaitingRequests,
	)
}

// handleConcurrencyError handles concurrency-related acquire errors.
func (h *OpenAIGatewayHandler) handleConcurrencyError(c *gin.Context, err error, slotType string, streamStarted bool) {
	status, errType, message := concurrencyErrorResponse(err, slotType)
	if status == http.StatusTooManyRequests {
		retryAfter := 1
		if h != nil && h.cfg != nil {
			retryAfter = h.cfg.GatewayScheduling().RetryAfterHeaderSeconds()
		}
		c.Header("Retry-After", strconv.Itoa(retryAfter))
	}
	h.handleStreamingAwareError(c, status, errType, message, streamStarted)
}

func (h *OpenAIGatewayHandler) handleFailoverExhausted(c *gin.Context, failoverErr *service.UpstreamFailoverError, streamStarted bool) {
	if failoverClientGone(c) {
		if h.gatewayService != nil {
			h.gatewayService.CompleteOpenAIStreamStallAction(c, true)
		}
		return
	}
	if h.gatewayService != nil {
		h.gatewayService.CompleteOpenAIStreamStallAction(c, false)
	}
	if failoverErr.Reason == service.OpenAIImagesInsufficientBalanceReason {
		h.handleStreamingAwareError(c, http.StatusPaymentRequired, "insufficient_balance", "Upstream image account has insufficient balance", streamStarted)
		return
	}
	if failoverErr.Reason == service.OpenAIResponsesToolsUnsupportedReason {
		h.handleStreamingAwareError(c, http.StatusBadRequest, "invalid_request_error", service.OpenAIResponsesToolsUnsupportedMessage, streamStarted)
		return
	}
	if failoverErr.IsOpenAIRequestBodyTooLarge() {
		service.SetOpsUpstreamError(c, http.StatusRequestEntityTooLarge, service.OpenAIRequestBodyTooLargeClientMessage, "")
		h.handleStreamingAwareError(c, http.StatusRequestEntityTooLarge, "invalid_request_error", service.OpenAIRequestBodyTooLargeClientMessage, streamStarted)
		return
	}
	statusCode := failoverErr.StatusCode
	responseBody := failoverErr.ResponseBody
	openAIResponses := false
	if c.Request != nil && inboundIsResponses(c) {
		apiKey, _ := middleware2.GetAPIKeyFromContext(c)
		openAIResponses = openAICompatibleRequestPlatform(c.Request.Context(), apiKey) == service.PlatformOpenAI
	}
	if service.IsOpenAIResponsesHealthProbe(c) && service.IsOpenAIHealthProbeEmptyErrorBody(responseBody) {
		message := service.OpenAIHealthProbeClientMessage()
		service.SetOpsUpstreamError(c, statusCode, message, "")
		h.handleStreamingAwareError(c, http.StatusBadGateway, "upstream_error", message, streamStarted)
		return
	}
	if service.IsOpenAISilentRefusalErrorBody(responseBody) {
		service.SetOpsUpstreamError(c, statusCode, service.OpenAISilentRefusalClientMessage(), "")
		h.handleStreamingAwareError(c, http.StatusBadGateway, "upstream_error", service.OpenAISilentRefusalClientMessage(), streamStarted)
		return
	}
	upstreamMsg := service.ExtractUpstreamErrorMessage(responseBody)
	if failoverErr.SkipPoolSoftCooldown &&
		(h.gatewayService == nil || h.gatewayService.IsOpenAIPoolDownstreamModelLimitProtectionEnabled(c.Request.Context())) &&
		service.IsOpenAIPoolModelRoutingError(statusCode, upstreamMsg, responseBody) {
		service.SetOpsUpstreamError(c, statusCode, upstreamMsg, "")
		h.handleStreamingAwareError(c, http.StatusBadRequest, "invalid_request_error", service.OpenAIPoolModelRoutingClientMessage(), streamStarted)
		return
	}

	// 先检查透传规则
	if h.errorPassthroughService != nil && len(responseBody) > 0 {
		if rule := h.errorPassthroughService.MatchRule("openai", statusCode, responseBody); rule != nil {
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

			if openAIResponses && service.WriteOpenAICompactCapacityFailure(c, respCode, statusCode, responseBody, "upstream_error", requestModel(c)) {
				return
			}
			if !streamStarted && respCode == http.StatusTooManyRequests {
				service.SetClientRetryAfter(c, statusCode, failoverErr.ResponseHeaders, responseBody, h.cfg)
			}
			h.handleStreamingAwareError(c, respCode, "upstream_error", msg, streamStarted)
			return
		}
	}

	// 记录原始上游状态码，以便 ops 错误日志捕获真实的上游错误
	service.SetOpsUpstreamError(c, statusCode, upstreamMsg, "")

	// 使用默认的错误映射
	status, errType, errMsg := h.mapUpstreamError(statusCode)
	if !streamStarted && status == http.StatusTooManyRequests {
		service.SetClientRetryAfter(c, statusCode, failoverErr.ResponseHeaders, responseBody, h.cfg)
	}
	if openAIResponses && service.WriteOpenAICompactCapacityFailure(c, status, statusCode, responseBody, errType, requestModel(c)) {
		return
	}
	h.handleStreamingAwareError(c, status, errType, errMsg, streamStarted)
}

// handleFailoverExhaustedSimple 简化版本，用于没有响应体的情况
func (h *OpenAIGatewayHandler) handleFailoverExhaustedSimple(c *gin.Context, statusCode int, streamStarted bool) {
	if failoverClientGone(c) {
		return
	}
	status, errType, errMsg := h.mapUpstreamError(statusCode)
	service.SetOpsUpstreamError(c, statusCode, errMsg, "")
	h.handleStreamingAwareError(c, status, errType, errMsg, streamStarted)
}

func (h *OpenAIGatewayHandler) mapUpstreamError(statusCode int) (int, string, string) {
	switch statusCode {
	case 401:
		return http.StatusBadGateway, "upstream_error", "Upstream authentication failed, please contact administrator"
	case 403:
		return http.StatusBadGateway, "upstream_error", "Upstream access forbidden, please contact administrator"
	case 429:
		return http.StatusTooManyRequests, "rate_limit_error", "Upstream rate limit exceeded, please retry later"
	case 529:
		return http.StatusServiceUnavailable, "upstream_error", "Upstream service overloaded, please retry later"
	case 500, 502, 503, 504:
		return http.StatusBadGateway, "upstream_error", "Upstream service temporarily unavailable"
	default:
		return http.StatusBadGateway, "upstream_error", "Upstream request failed"
	}
}

// handleStreamingAwareError handles errors that may occur after streaming has started
func (h *OpenAIGatewayHandler) handleStreamingAwareError(c *gin.Context, status int, errType, message string, streamStarted bool) {
	if failoverClientGone(c) {
		return
	}
	if service.StopOpenAICompactSSEKeepaliveCommitted(c) {
		streamStarted = true
	}
	if service.OpenAIRequestPlaceholderWritten(c) {
		streamStarted = true
	}
	if streamStarted {
		service.MarkOpsStreamError(c, status, errType, message)
		// /v1/responses 的严格 SDK（Codex CLI）要求终止事件必须属于
		// response.completed/failed/incomplete/cancelled 集合。
		// 通用 `event: error` 帧不被识别为终止事件，会导致
		// "stream closed before response.completed"。
		if inboundIsResponses(c) {
			if writeResponsesFailedSSE(c, errType, message) {
				return
			}
		}
		// Stream already started, send error as SSE event then close
		flusher, ok := c.Writer.(http.Flusher)
		if ok {
			// SSE 错误事件固定 schema，使用 Quote 直拼可避免额外 Marshal 分配。
			errorEvent := "event: error\ndata: " + `{"error":{"type":` + strconv.Quote(errType) + `,"message":` + strconv.Quote(message) + `}}` + "\n\n"
			if _, err := fmt.Fprint(c.Writer, errorEvent); err != nil {
				_ = c.Error(err)
			}
			flusher.Flush()
		}
		return
	}

	// Normal case: return JSON response with proper status code
	h.errorResponse(c, status, errType, message)
}

// ensureForwardErrorResponse 在 Forward 返回错误但尚未写响应时补写统一错误响应。
func (h *OpenAIGatewayHandler) ensureForwardErrorResponse(c *gin.Context, streamStarted bool) bool {
	if c == nil || c.Writer == nil {
		return false
	}
	if inboundIsResponses(c) && service.GatewayErrorTerminalSent(c) {
		return false
	}
	if service.StopOpenAICompactSSEKeepaliveCommitted(c) {
		streamStarted = true
	}
	// A local first-token placeholder commits HTTP 200 but still leaves the
	// request failover-capable. Allow a Responses terminal failure event to
	// follow that gateway-owned frame instead of returning a bare EOF.
	placeholderPending := service.OpenAIRequestPlaceholderWritten(c) && !service.OpenAIRequestUpstreamCommitted(c)
	if service.IsResponseCommitted(c) && !placeholderPending {
		return false
	}
	// 旧实现在 Writer.Written 时直接 return false，导致 ping 已 flush 之后的
	// 上游错误（http2 timeout、连接中断等）完全无法把错误传给客户端——
	// HTTP 200 已锁死，TCP 直接 EOF，Codex CLI 报 "stream closed before response.completed"。
	// 这里改成：Writer 已写过时强制走 streamStarted 分支，让
	// handleStreamingAwareError 通过 SSE 发协议合规的 response.failed。
	if c.Writer.Written() {
		streamStarted = true
	}
	h.handleStreamingAwareError(c, http.StatusBadGateway, "upstream_error", "Upstream request failed", streamStarted)
	return true
}

func shouldLogOpenAIForwardFailureAsWarn(c *gin.Context, wroteFallback bool) bool {
	if wroteFallback {
		return false
	}
	if c == nil || c.Writer == nil {
		return false
	}
	return c.Writer.Written()
}

func openAIForwardErrorAlreadyCommunicated(c *gin.Context, writerSizeBeforeForward int, err error) bool {
	if c == nil || c.Writer == nil || err == nil {
		return false
	}
	if inboundIsResponses(c) && service.GatewayErrorTerminalSent(c) {
		return true
	}
	if service.OpenAIRequestPlaceholderWritten(c) && !service.OpenAIRequestUpstreamCommitted(c) {
		return false
	}
	if service.IsResponseCommitted(c) || service.OpenAIRequestUpstreamCommitted(c) {
		return true
	}
	if service.OpenAICompactKeepaliveAdjustedWrittenSize(c) == writerSizeBeforeForward {
		return false
	}
	contentType := strings.ToLower(strings.TrimSpace(c.Writer.Header().Get("Content-Type")))
	if contentType != "" && !strings.Contains(contentType, "text/event-stream") {
		return true
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "upstream response failed") || strings.Contains(message, "response.failed")
}

// errorResponse returns OpenAI API format error response
func (h *OpenAIGatewayHandler) errorResponse(c *gin.Context, status int, errType, message string) {
	if service.StopOpenAICompactSSEKeepaliveCommitted(c) {
		service.MarkOpsStreamError(c, status, errType, message)
		if writeResponsesFailedSSE(c, errType, message) {
			return
		}
	}
	c.JSON(status, gin.H{
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	})
}

func (h *OpenAIGatewayHandler) openAICompactKeepaliveInterval() time.Duration {
	if h.cfg == nil || h.cfg.Gateway.StreamKeepaliveInterval <= 0 {
		return 0
	}
	return time.Duration(h.cfg.Gateway.StreamKeepaliveInterval) * time.Second
}

func setOpenAIClientTransportHTTP(c *gin.Context) {
	service.SetOpenAIClientTransport(c, service.OpenAIClientTransportHTTP)
}

func setOpenAIClientTransportWS(c *gin.Context) {
	service.SetOpenAIClientTransport(c, service.OpenAIClientTransportWS)
}

func ensureOpenAIPoolModeSessionHash(sessionHash string, account *service.Account) string {
	if sessionHash != "" || account == nil || !account.IsPoolMode() {
		return sessionHash
	}
	// 为当前请求生成一次性粘性会话键，确保同账号重试不会重新负载均衡到其他账号。
	return "openai-pool-retry-" + uuid.NewString()
}

func openAIWSIngressFallbackSessionSeed(userID, apiKeyID int64, groupID *int64) string {
	gid := int64(0)
	if groupID != nil {
		gid = *groupID
	}
	return fmt.Sprintf("openai_ws_ingress:%d:%d:%d", gid, userID, apiKeyID)
}

func isOpenAIWSUpgradeRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		return false
	}
	return strings.Contains(strings.ToLower(strings.TrimSpace(r.Header.Get("Connection"))), "upgrade")
}

func closeOpenAIClientWS(conn *coderws.Conn, status coderws.StatusCode, reason string) {
	if conn == nil {
		return
	}
	reason = strings.TrimSpace(reason)
	if len(reason) > 120 {
		reason = reason[:120]
	}
	_ = conn.Close(status, reason)
	_ = conn.CloseNow()
}

func openAICyberPolicyErrorText(decision service.CyberPolicyDecision) (errType string, message string) {
	errType = strings.TrimSpace(decision.ErrorType)
	if errType == "" {
		errType = "invalid_request_error"
	}
	message = strings.TrimSpace(decision.Message)
	if message == "" {
		message = "upstream cyber_policy blocked this session"
	}
	return errType, message
}

func closeOpenAIWSFailoverExhausted(conn *coderws.Conn, failoverErr *service.UpstreamFailoverError) {
	if failoverErr == nil {
		closeOpenAIClientWS(conn, coderws.StatusInternalError, "upstream websocket proxy failed")
		return
	}
	switch failoverErr.StatusCode {
	case http.StatusTooManyRequests:
		closeOpenAIClientWS(conn, coderws.StatusTryAgainLater, "upstream rate limit exceeded, please retry later")
	case 529, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		closeOpenAIClientWS(conn, coderws.StatusTryAgainLater, "upstream service temporarily unavailable")
	case http.StatusUnauthorized, http.StatusForbidden:
		closeOpenAIClientWS(conn, coderws.StatusPolicyViolation, "upstream websocket authentication failed")
	default:
		closeOpenAIClientWS(conn, coderws.StatusInternalError, "upstream websocket proxy failed")
	}
}

func writeContentModerationWSError(ctx context.Context, conn *coderws.Conn, decision *service.ContentModerationDecision) {
	if conn == nil || decision == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	message := strings.TrimSpace(decision.Message)
	if message == "" {
		message = "content moderation blocked this request"
	}
	payload, err := json.Marshal(gin.H{
		"event_id": "evt_content_moderation_blocked",
		"type":     "error",
		"error": gin.H{
			"type":    "invalid_request_error",
			"code":    contentModerationErrorCode(decision),
			"message": message,
		},
	})
	if err != nil {
		payload = []byte(`{"event_id":"evt_content_moderation_blocked","type":"error","error":{"type":"invalid_request_error","code":"content_policy_violation","message":"content moderation blocked this request"}}`)
	}
	writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = conn.Write(writeCtx, coderws.MessageText, payload)
}

func summarizeWSCloseErrorForLog(err error) (string, string) {
	statusCode := coderws.CloseStatus(err)
	var local *service.OpenAIWSClientCloseError
	if errors.As(err, &local) && local != nil {
		statusCode = local.StatusCode()
	}
	if statusCode == -1 {
		return "-", service.OpenAIWSErrorClassForLog(err)
	}
	return fmt.Sprintf("%d(%s)", int(statusCode), statusCode.String()), service.OpenAIWSErrorClassForLog(err)
}
