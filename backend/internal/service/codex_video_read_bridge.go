package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagetokens"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	// CodexVideoReadBridgeExtraKey is the canonical account.extra key for
	// per-account OpenAI OAuth server-side video_read bridge overrides.
	CodexVideoReadBridgeExtraKey = "codex_video_read_bridge"
	// CodexVideoReadBridgeLegacyExtraKey is the legacy alias for
	// CodexVideoReadBridgeExtraKey.
	CodexVideoReadBridgeLegacyExtraKey = "codex_video_read_bridge_enabled"
	featureKeyCodexVideoReadBridge     = CodexVideoReadBridgeExtraKey

	// maxOpenAIVideoTurnResponseBytes bounds a single inference turn's buffered
	// SSE/JSON response (text, reasoning, and video_read tool call) so one turn
	// can never claim the general 128 MiB response ceiling.
	maxOpenAIVideoTurnResponseBytes int64 = 8 << 20
	videoTurnInitialBufferBytes           = 32 * 1024
)

// CodexVideoReadBridgeOverride returns the channel-level override for OpenAI OAuth
// server-side video_read bridging. Nil means follow the global/account policy.
func (c *Channel) CodexVideoReadBridgeOverride(platform string) *bool {
	if c == nil || platform != PlatformOpenAI {
		return nil
	}
	return platformBoolOverride(c.FeaturesConfig, featureKeyCodexVideoReadBridge, platform)
}

// CodexVideoReadBridgeOverride returns the account-level override for OpenAI OAuth
// server-side video_read bridging. Nil means follow the channel/global policy.
func (a *Account) CodexVideoReadBridgeOverride() *bool {
	if a == nil || a.Platform != PlatformOpenAI || a.Extra == nil {
		return nil
	}
	if raw, exists := a.Extra[featureKeyCodexVideoReadBridge]; exists {
		if v, ok := raw.(bool); ok {
			return boolOverridePtr(v)
		}
		// Presence with null is the bulk-edit tombstone that clears legacy
		// aliases and nested settings without overwriting unrelated JSONB keys.
		return nil
	}
	if override := boolOverrideFromMap(a.Extra, CodexVideoReadBridgeLegacyExtraKey); override != nil {
		return override
	}
	openaiConfig, _ := a.Extra[PlatformOpenAI].(map[string]any)
	return boolOverrideFromMap(openaiConfig, featureKeyCodexVideoReadBridge, CodexVideoReadBridgeLegacyExtraKey)
}

// VideoStore returns the configured MP4 staging store for server-side video_read.
func (s *OpenAIGatewayService) VideoStore() *openaivideo.Store {
	if s == nil {
		return nil
	}
	s.openaiVideoStoreOnce.Do(func() {
		if s.openaiVideoStore == nil {
			s.openaiVideoStore = openaivideo.NewStore()
		}
	})
	return s.openaiVideoStore
}

func (s *OpenAIGatewayService) videoGroupDefault(ctx context.Context, groupID *int64) (bool, error) {
	if s != nil && s.channelService != nil && groupID != nil {
		ch, err := s.channelService.GetChannelForGroup(ctx, *groupID)
		if err != nil {
			slog.Warn("failed to resolve codex video read bridge channel override", "group_id", *groupID, "error", err)
			// Do not let a transient channel lookup failure bypass an explicit
			// channel-level disable by falling through to the global setting.
			return false, err
		}
		if override := ch.CodexVideoReadBridgeOverride(PlatformOpenAI); override != nil {
			return *override, nil
		}
	}
	return s.videoDefault(ctx)
}

// IsCodexVideoReadBridgeEnabled evaluates account -> channel -> global precedence
// for OpenAI OAuth server-side video_read bridging. When account is nil, only
// channel and global settings are consulted.
func (s *OpenAIGatewayService) IsCodexVideoReadBridgeEnabled(ctx context.Context, account *Account, apiKey *APIKey) bool {
	if account != nil {
		if videoToolUnavailable(account) || !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead) {
			return false
		}
		if override := account.CodexVideoReadBridgeOverride(); override != nil {
			return *override
		}
	}
	var groupID *int64
	if apiKey != nil {
		groupID = apiKey.GroupID
	}
	enabled, err := s.videoGroupDefault(ctx, groupID)
	return err == nil && enabled
}

// VideoAdmission checks for eligible OAuth or explicitly enabled API key accounts. Never
// materialize all account credentials to authorize a file upload. Selection,
// health, model compatibility and leases remain owned by the scheduler.
func (s *OpenAIGatewayService) VideoAdmission(ctx context.Context, key *APIKey) (bool, error) {
	if s == nil || key == nil || ctx == nil {
		return false, nil
	}
	if key.Group != nil && key.Group.Platform != PlatformOpenAI && key.Group.Platform != PlatformComposite {
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	fallback, err := s.videoGroupDefault(ctx, key.GroupID)
	if err != nil {
		return false, err
	}
	if s.videoStorage == nil {
		return fallback, nil
	}
	simple := s.cfg != nil && s.cfg.RunMode == config.RunModeSimple
	return s.videoStorage.hasVideoAccount(ctx, key.GroupID, simple, fallback)
}

func (s *OpenAIGatewayService) IsCodexVideoReadBridgeEnabledForAPIKey(ctx context.Context, key *APIKey) bool {
	ok, err := s.VideoAdmission(ctx, key)
	return err == nil && ok
}

func resolveOpenAIVideoReadSchedulingModel(
	ctx context.Context,
	channelService *ChannelService,
	groupID *int64,
	account *Account,
	requestedModel string,
) string {
	requestedModel = strings.TrimSpace(requestedModel)
	if account == nil || requestedModel == "" {
		return requestedModel
	}
	if channelService != nil && groupID != nil && account.Platform != "" {
		scopedCtx := WithResolvedTargetPlatform(ctx, account.Platform)
		if mapping := channelService.ResolveChannelMapping(scopedCtx, *groupID, requestedModel); mapping.Mapped && strings.TrimSpace(mapping.MappedModel) != "" {
			requestedModel = strings.TrimSpace(mapping.MappedModel)
		}
	}
	return requestedModel
}

// CodexVideoReadModelUnsupported reports model mappings that cannot execute the
// video_read bridge on this account. The returned model is safe to show in a
// client-facing validation message because it is the resolved model name.
func (s *OpenAIGatewayService) CodexVideoReadModelUnsupported(ctx context.Context, groupID *int64, account *Account, requestedModel string) (string, bool) {
	effective := resolveOpenAIVideoReadSchedulingModel(ctx, s.channelService, groupID, account, requestedModel)
	_, model := resolveOpenAIVideoForwardMappedModels(ctx, account, effective)
	return model, isCodexSparkModel(model)
}

func resolveOpenAIVideoClientModel(ctx context.Context, forwardInputModel string) string {
	if m := strings.TrimSpace(openaivideo.ClientModel(ctx)); m != "" {
		return m
	}
	return forwardInputModel
}

// resolveOpenAIVideoForwardMappedModels keeps the account's ordinary billing model
// and the project's canonical upstream model mapping in the same shape used by
// normal Responses forwarding.
func resolveOpenAIVideoForwardMappedModels(ctx context.Context, account *Account, requestedModel string) (billingModel, upstreamModel string) {
	requestedModel = strings.TrimSpace(requestedModel)
	if resolved, ok := ResolvedUpstreamModelFromContext(ctx); ok {
		requestedModel = resolved
	}
	if account != nil {
		billingModel = strings.TrimSpace(account.GetMappedModel(requestedModel))
		upstreamModel = strings.TrimSpace(resolveOpenAIForwardModel(account, requestedModel, ""))
	}
	if billingModel == "" {
		billingModel = requestedModel
	}
	if upstreamModel == "" {
		upstreamModel = billingModel
	}
	return billingModel, upstreamModel
}

func (s *OpenAIGatewayService) forwardOpenAICodexVideoRead(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
) (*OpenAIForwardResult, error) {
	beginUpstreamResponseModelObservation(c)
	clearOpenAIResponsesNamespaceNames(c)
	SetActualOpenAIUpstreamEndpoint(c, "/v1/responses")
	rememberOpenAIResponsesInstructions(c, body)

	startTime := time.Now()
	apiKey := getAPIKeyFromContext(c)
	if account == nil ||
		!account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead) ||
		!s.IsCodexVideoReadBridgeEnabled(ctx, account, apiKey) {
		return nil, s.writeOpenAIVideoLocalError(c, http.StatusUnprocessableEntity, "invalid_request_error", openaivideo.ErrUnsupported.Error(), openaivideo.ErrUnsupported)
	}
	if s.httpUpstream == nil {
		return nil, s.writeOpenAIVideoLocalError(c, http.StatusBadGateway, "upstream_error", "Video upstream client is not configured", errors.New("httpUpstream is nil"))
	}

	restrictionResult := s.detectCodexClientRestriction(c, account, body)
	logCodexCLIOnlyDetection(ctx, c, account, getAPIKeyIDFromContext(c), restrictionResult, body)
	if restrictionResult.Enabled && !restrictionResult.Matched {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
		return nil, s.writeOpenAIVideoLocalError(
			c,
			http.StatusForbidden,
			"forbidden_error",
			CodexClientRestrictionMessage(restrictionResult),
			openaivideo.NewTurnError("codex_cli_only restriction: only codex official clients are allowed"),
		)
	}

	forwardInputModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	clientModel := resolveOpenAIVideoClientModel(ctx, forwardInputModel)
	billingModel, upstreamModel := resolveOpenAIVideoForwardMappedModels(ctx, account, forwardInputModel)
	if isCodexSparkModel(upstreamModel) {
		msg := fmt.Sprintf("model %s does not support video_read", upstreamModel)
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
		return nil, s.writeOpenAIVideoLocalError(
			c,
			http.StatusBadRequest,
			"invalid_request_error",
			msg,
			openaivideo.NewTurnError(msg),
		)
	}

	if account.Type == AccountTypeAPIKey {
		return s.forwardOpenAIAPIKeyVideoRead(ctx, c, account, body, clientModel, billingModel, upstreamModel, startTime)
	}
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, err
	}
	token = strings.TrimSpace(token)
	accountID := strings.TrimSpace(account.GetChatGPTAccountID())
	if token == "" || accountID == "" {
		return nil, s.writeOpenAIVideoLocalError(c, http.StatusUnprocessableEntity, "invalid_request_error", openaivideo.ErrUnsupported.Error(), openaivideo.ErrUnsupported)
	}

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}

	isCodexCLI := false
	if c != nil {
		isCodexCLI = openai.IsCodexOfficialClientByHeaders(c.GetHeader("User-Agent"), c.GetHeader("originator"))
	}
	if s.cfg != nil && s.cfg.Gateway.ForceCodexCLI {
		isCodexCLI = true
	}

	idleTimeout := resolveOpenAIVideoStreamIdleTimeout(s.cfg)
	drainTimeout := resolveOpenAIVideoDrainTimeout(s.cfg)
	remote := openaivideo.Remote{
		Token:                  token,
		AccountID:              accountID,
		FedRAMP:                account.IsChatGPTAccountFedRAMP(),
		HeaderTimeout:          idleTimeout,
		IdleReadTimeout:        idleTimeout,
		DisableIdleReadTimeout: s.cfg != nil && idleTimeout == 0,
		Do: func(req *http.Request) (*http.Response, error) {
			return s.doOpenAIVideoDirectHTTP(req, proxyURL, account)
		},
	}

	var (
		lastRespHeader      http.Header
		lastRequestID       string
		lastAttemptID       string
		lastResponseID      string
		lastServiceTier     *string
		lastReasoningEffort *string
		consumedUsage       OpenAIUsage
		turnUsages          []OpenAIUsage
		fastBlockedErr      *OpenAIFastBlockedError
		validationInputErr  error
	)

	resultModel := forwardInputModel
	if resultModel == "" {
		resultModel = clientModel
	}
	buildForwardResult := func(usage OpenAIUsage, responseID string, clientDisconnect bool) *OpenAIForwardResult {
		var copiedTurns []OpenAIUsage
		if len(turnUsages) > 0 {
			copiedTurns = append([]OpenAIUsage(nil), turnUsages...)
		}
		res := &OpenAIForwardResult{
			RequestID:                     lastRequestID,
			AttemptID:                     lastAttemptID,
			UpstreamHeaders:               lastRespHeader,
			ResponseHeaders:               lastRespHeader,
			ResponseID:                    responseID,
			Usage:                         usage,
			TurnUsages:                    copiedTurns,
			Model:                         resultModel,
			BillingModel:                  billingModel,
			UpstreamModel:                 upstreamModel,
			UpstreamResponseModel:         observedUpstreamResponseModel(c),
			UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
			UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c, false),
			ServiceTier:                   lastServiceTier,
			UpstreamEndpoint:              "/v1/responses",
			ReasoningEffort:               lastReasoningEffort,
			Stream:                        false,
			OpenAIWSMode:                  false,
			Duration:                      time.Since(startTime),
			ClientDisconnect:              clientDisconnect,
		}
		return res
	}
	partialResultOrNil := func(clientDisconnect bool) *OpenAIForwardResult {
		if !openAIUsageHasBillableTokens(consumedUsage) {
			return nil
		}
		return buildForwardResult(consumedUsage, lastResponseID, clientDisconnect)
	}
	workingLease := openaivideo.WorkingLeaseFromContext(ctx)
	if workingLease != nil {
		defer func() {
			_ = workingLease.SetTransformBytes(0)
			_ = workingLease.SetInferResponseBytes(0)
			_ = workingLease.SetTurnPayloadBytes(0)
		}()
	}
	currentModel, currentEffort, currentUpstream := billingModel, "", upstreamModel
	recordTurnUsage := func(attempt *OpenAIUpstreamAttempt, tu OpenAIUsage, requestedTier *string, observedTier string) bool {
		// Keep earlier authoritative turns intact if a later snapshot is malformed.
		next := consumedUsage
		accumulateOpenAIUsage(&next, tu)
		if _, valid := usagetokens.Add(next.InputTokens, next.OutputTokens); !valid || next.usageInvalid {
			return false
		}
		consumedUsage = next
		attempt.markUsageReceived()
		tu.TurnModel, tu.TurnEffort, tu.TurnUpstreamModel = currentModel, currentEffort, currentUpstream
		tu.RequestedServiceTier = optionalStringValue(requestedTier)
		tu.ObservedServiceTier = observedTier
		tu.HasTurnServiceTier = true
		tu.BillingServiceTier = ResolveBillingServiceTierForAccount(account, tu.RequestedServiceTier, observedTier)
		tu.HasBillingServiceTier = true
		slog.InfoContext(ctx, "codex video provider usage", "turn", len(turnUsages)+1, "account_id", account.ID, "model", tu.TurnUpstreamModel, "billing_model", tu.TurnModel, "effort", tu.TurnEffort, "requested_tier", tu.RequestedServiceTier, "observed_tier", tu.ObservedServiceTier, "billing_tier", tu.BillingServiceTier, "usage", tu)
		turnUsages = append(turnUsages, tu)
		return true
	}

	finalPayload, runErr := openaivideo.Run(ctx, body, remote, func(turnBody []byte, videoTurn *openaivideo.Turn) ([]byte, error) {
		if workingLease != nil {
			_ = workingLease.SetInferResponseBytes(0)
			// Reserve overlapping JSON decode + marshal scratch capacity before
			// prepareOpenAIVideoTurnPayload duplicates turnBody into a map and back.
			transformPeak := 2*int64(len(turnBody)) + 64<<10
			if err := workingLease.SetTransformBytes(transformPeak); err != nil {
				return nil, err
			}
			defer func() { _ = workingLease.SetTransformBytes(0) }()
		}
		preparedBody, promptCacheKey, serviceTier, reasoningEffort, prepErr := s.prepareOpenAIVideoTurnPayload(
			ctx, c, account, turnBody, forwardInputModel, billingModel, upstreamModel, isCodexCLI,
		)
		if prepErr != nil {
			if errors.As(prepErr, &fastBlockedErr) {
				return nil, prepErr
			}
			if !videoTurn.Uploaded() {
				validationInputErr = prepErr
			}
			return nil, prepErr
		}
		// Keep response instruction echo restoration consistent with ordinary
		// Responses forwarding after Codex instructions and policies are applied.
		syncOpenAIResponsesInstructions(c, preparedBody)
		if workingLease != nil {
			// Retain the exact preparedBody charge while the outbound HTTP request runs.
			if err := workingLease.SetTransformBytes(int64(len(preparedBody))); err != nil {
				return nil, err
			}
		}
		if len(turnUsages) == 0 {
			lastServiceTier = serviceTier
			lastReasoningEffort = reasoningEffort
		}

		attempt := newOpenAIUpstreamAttempt()
		upstreamReq, buildErr := s.buildUpstreamRequest(withOpenAIUpstreamAttempt(ctx, attempt), c, account, preparedBody, token, false, promptCacheKey, isCodexCLI)
		if buildErr != nil {
			return nil, buildErr
		}
		// Internal video_read turns are stateless non-Lite Codex requests; never
		// forward inbound Lite or turn-state headers across synthesized rounds.
		upstreamReq.Header.Del(responsesLiteHeaderKey)
		upstreamReq.Header.Del("X-Codex-Turn-State")
		upstreamReq.Header.Del("X-OpenAI-FedRAMP")
		if remote.FedRAMP {
			upstreamReq.Header.Set("X-OpenAI-FedRAMP", "true")
		}

		// Verify final outbound URL and identity before uploading or sending frames:
		// path suffixes, header overrides, or URL rewrites must never redirect media
		// to another endpoint, account, or host.
		if upstreamReq.URL == nil ||
			upstreamReq.URL.String() != chatgptCodexURL ||
			!strings.EqualFold(upstreamReq.Host, "chatgpt.com") ||
			upstreamReq.Header.Get("Authorization") != "Bearer "+token ||
			upstreamReq.Header.Get("ChatGPT-Account-ID") != accountID ||
			(upstreamReq.Header.Get("X-OpenAI-FedRAMP") == "true") != remote.FedRAMP {
			return nil, openaivideo.ErrUnsupported
		}

		if prepareErr := videoTurn.Prepare(ctx, preparedBody); prepareErr != nil {
			return nil, prepareErr
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		// Detach the already-prepared inference turn onto a bounded billing-drain
		// context so mid-turn client disconnects still collect that turn's usage,
		// while uploads/frame reads stay bound to ctx and subsequent rounds stop.
		turnReqCtx, cancelTurnReq := openAIVideoTurnContext(upstreamReq.Context(), drainTimeout)
		defer cancelTurnReq()
		upstreamReq = upstreamReq.WithContext(turnReqCtx)

		var turnHeaderTimedOut bool
		var turnHeaderMu sync.Mutex
		var turnHeaderTimer *time.Timer
		if idleTimeout > 0 {
			turnHeaderTimer = time.AfterFunc(idleTimeout, func() {
				turnHeaderMu.Lock()
				turnHeaderTimedOut = true
				turnHeaderMu.Unlock()
				cancelTurnReq()
			})
		}

		upstreamStart := time.Now()
		resp, doErr := s.doOpenAIVideoDirectHTTP(upstreamReq, proxyURL, account)
		if turnHeaderTimer != nil {
			turnHeaderTimer.Stop()
		}
		SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(upstreamStart).Milliseconds())
		if doErr != nil {
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			turnHeaderMu.Lock()
			timedOut := turnHeaderTimedOut
			turnHeaderMu.Unlock()
			if timedOut && ctx.Err() == nil {
				return nil, openaivideo.ErrIdleTimeout
			}
			return nil, doErr
		}
		// Attach the concrete attempt even if the response later stops mid-read.
		// The handler uses this ID to guarantee delivery of the aggregated usage.
		lastAttemptID = attempt.ID
		lastRespHeader = resp.Header.Clone()
		lastRequestID = resp.Header.Get("x-request-id")
		attempt.markResponse(resp.StatusCode, lastRequestID)
		idleRespBody := openaivideo.NewIdleTimeoutReader(resp.Body, idleTimeout, cancelTurnReq)
		defer func() { _ = idleRespBody.Close() }()
		resp.Body = idleRespBody

		currentEffort = optionalStringValue(reasoningEffort)
		finalTurnModel := strings.TrimSpace(gjson.GetBytes(preparedBody, "model").String())
		if finalTurnModel == "" {
			finalTurnModel = upstreamModel
		}
		currentUpstream = finalTurnModel
		currentModel = billingModel
		if finalTurnModel != upstreamModel {
			currentModel = finalTurnModel
		}
		if resp.StatusCode >= http.StatusBadRequest {
			errBody, _ := s.readOpenAIUpstreamError(resp)
			// Some Responses failures arrive as non-2xx HTTP replies with an
			// authoritative usage snapshot. Settle this turn before returning the
			// error. A post-upload error must never replay the inference.
			if usage, tier, ok := s.extractPartialOpenAIVideoTurnUsage(c, account, errBody, len(turnUsages) == 0); ok {
				lastServiceTier, lastReasoningEffort = serviceTier, reasoningEffort
				recordTurnUsage(attempt, usage, serviceTier, tier)
			}
			errBody = s.redactAgentIdentitySensitiveBody(turnReqCtx, account, errBody)
			if decision := DetectOpenAICyberPolicy(errBody); decision.Matched {
				code, cyberMsg := decision.Code, decision.Message
				MarkOpsCyberPolicy(c, CyberPolicyMark{
					Code:           code,
					Message:        cyberMsg,
					Body:           truncateString(string(errBody), 4096),
					UpstreamStatus: resp.StatusCode,
					UpstreamInTok:  consumedUsage.InputTokens,
					UpstreamOutTok: consumedUsage.OutputTokens,
				})
				setOpsUpstreamError(c, resp.StatusCode, cyberMsg, truncateString(string(errBody), 2048))
				if ctx.Err() == nil && c != nil && c.Writer != nil && !c.Writer.Written() {
					MarkResponseCommitted(c)
					c.JSON(resp.StatusCode, gin.H{"error": gin.H{
						"type": "invalid_request_error", "code": code, "message": "Request blocked by content policy",
					}})
				}
				return nil, openaivideo.NewPostUploadStatusError(resp.StatusCode)
			}
			upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(errBody)))
			setOpsUpstreamError(c, resp.StatusCode, upstreamMsg, "")
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:            opsUpstreamProxyID(account),
				ProxyName:          opsUpstreamProxyName(account),
				Platform:           account.Platform,
				AccountID:          account.ID,
				AccountName:        account.Name,
				UpstreamStatusCode: resp.StatusCode,
				UpstreamRequestID:  resp.Header.Get("x-request-id"),
				Kind:               "error",
				Message:            upstreamMsg,
			})
			s.handleFailoverSideEffects(turnReqCtx, resp, account, finalTurnModel)
			return nil, openaivideo.NewPostUploadStatusError(resp.StatusCode)
		}

		rawRespBody, readErr := readOpenAIVideoTurnResponseBody(
			resp.Body,
			isEventStreamResponse(resp.Header),
			resolveOpenAIVideoTurnResponseReadLimit(s.cfg),
			workingLease,
		)
		if readErr != nil {
			if partialUsage, observedTier, ok := s.extractPartialOpenAIVideoTurnUsage(c, account, rawRespBody, len(turnUsages) == 0); ok {
				lastServiceTier = serviceTier
				lastReasoningEffort = reasoningEffort
				recordTurnUsage(attempt, partialUsage, serviceTier, observedTier)
			}
			return nil, readErr
		}

		if account.UsesOpenAICodexProtocol() && !account.IsShadow() {
			if snapshot := ParseCodexRateLimitHeaders(resp.Header); snapshot != nil {
				s.updateCodexUsageSnapshot(turnReqCtx, account.ID, snapshot)
			}
		}

		if workingLease != nil && len(rawRespBody) > 0 {
			// Reserve scratch capacity for extracted terminal JSON while rawRespBody remains live.
			if err := workingLease.SetInferResponseBytes(int64(cap(rawRespBody) + len(rawRespBody))); err != nil {
				if partialUsage, observedTier, ok := s.extractPartialOpenAIVideoTurnUsage(c, account, rawRespBody, len(turnUsages) == 0); ok {
					lastServiceTier = serviceTier
					lastReasoningEffort = reasoningEffort
					recordTurnUsage(attempt, partialUsage, serviceTier, observedTier)
				}
				return nil, err
			}
		}
		turnJSON, turnUsage, hasTurnUsage, observedTurnTier, parseErr := s.extractOpenAIVideoTurnResponseJSON(c, resp, account, rawRespBody, finalTurnModel, &consumedUsage, len(turnUsages) == 0)
		billableTurnUsage := hasTurnUsage && openAIUsageHasBillableTokens(turnUsage)
		if turnUsage.usageInvalid || (billableTurnUsage && !recordTurnUsage(attempt, turnUsage, serviceTier, observedTurnTier)) {
			return nil, openaivideo.NewPostUploadStatusError(http.StatusBadGateway)
		}
		if billableTurnUsage {
			lastServiceTier = serviceTier
			lastReasoningEffort = reasoningEffort
		}
		if parseErr != nil {
			return nil, parseErr
		}
		if billableTurnUsage || openAIVideoTurnPayloadIsUsable(turnJSON) {
			lastServiceTier = serviceTier
			lastReasoningEffort = reasoningEffort
		}
		if workingLease != nil {
			// Retain the extracted turnJSON reservation across Run()'s parsing and synthesis.
			if err := workingLease.SetInferResponseBytes(int64(len(turnJSON))); err != nil {
				return nil, err
			}
		}
		if turnRespID := strings.TrimSpace(extractOpenAIResponseIDFromJSONBytes(turnJSON)); turnRespID != "" {
			lastResponseID = turnRespID
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return turnJSON, nil
	})

	if runErr != nil {
		if ctx.Err() != nil {
			return partialResultOrNil(true), ctx.Err()
		}
		if fastBlockedErr != nil {
			writeOpenAIFastPolicyBlockedResponse(c, fastBlockedErr)
			MarkResponseCommitted(c)
			return partialResultOrNil(false), fastBlockedErr
		}
		if validationInputErr != nil {
			var effortDenied *ReasoningEffortOverLimitError
			if errors.As(validationInputErr, &effortDenied) {
				MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
				writeOpenAIErrorJSON(c, http.StatusForbidden, gin.H{
					"error": gin.H{
						"type":    "permission_error",
						"message": validationInputErr.Error(),
					},
				})
				return partialResultOrNil(false), validationInputErr
			}
			return partialResultOrNil(false), s.writeOpenAIVideoLocalError(c, http.StatusBadRequest, "invalid_request_error", validationInputErr.Error(), openaivideo.NewTurnError(validationInputErr.Error()))
		}
		if statusErr, ok := errors.AsType[openaivideo.UpstreamStatusError](runErr); ok && statusErr.BeforeUpload() {
			respHeaders := statusErr.ResponseHeaders()
			respBody := statusErr.ResponseBody()
			upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
			setOpsUpstreamError(c, statusErr.StatusCode(), upstreamMsg, "")
			synthResp := &http.Response{
				StatusCode: statusErr.StatusCode(),
				Header:     respHeaders,
				Body:       io.NopCloser(bytes.NewReader(respBody)),
			}
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:            opsUpstreamProxyID(account),
				ProxyName:          opsUpstreamProxyName(account),
				Platform:           account.Platform,
				AccountID:          account.ID,
				AccountName:        account.Name,
				UpstreamStatusCode: statusErr.StatusCode(),
				UpstreamRequestID:  respHeaders.Get("x-request-id"),
				Kind:               "failover",
				Message:            upstreamMsg,
			})
			s.handleFailoverSideEffects(ctx, synthResp, account, upstreamModel)
			return nil, newOpenAIUpstreamFailoverError(
				statusErr.StatusCode(),
				respHeaders,
				respBody,
				upstreamMsg,
				false,
			)
		}
		result := partialResultOrNil(false)
		if status, ok := errors.AsType[openaivideo.UpstreamStatusError](runErr); ok && result != nil {
			result.TerminalEventType = status.TerminalEvent()
		}
		return result, s.writeOpenAIVideoPostUploadFailure(c, runErr)
	}

	if workingLease != nil {
		_ = workingLease.SetInferResponseBytes(0)
	}
	if clientModel != "" {
		fromModel := strings.TrimSpace(gjson.GetBytes(finalPayload, "model").String())
		if fromModel == "" {
			fromModel = firstNonEmpty(upstreamModel, forwardInputModel)
		}
		if fromModel != "" && fromModel != clientModel {
			finalPayload = s.replaceModelInResponseBody(finalPayload, fromModel, clientModel)
		}
	}
	finalPayload = ensureOpenAIResponseObjectCreatedAt(finalPayload)
	finalPayload = restoreOpenAIResponsesInstructionsEchoInResponse(c, finalPayload)
	if workingLease != nil {
		if err := workingLease.SetTurnPayloadBytes(int64(len(finalPayload))); err != nil {
			return partialResultOrNil(false), s.writeOpenAIVideoPostUploadFailure(c, err)
		}
	}

	usageValue := consumedUsage
	if len(turnUsages) == 0 {
		usageValue, _ = extractOpenAIUsageFromJSONBytes(finalPayload)
	}
	if c != nil && c.Writer != nil {
		if lastRespHeader != nil {
			responseheaders.WriteFilteredHeaders(c.Writer.Header(), lastRespHeader, s.responseHeaderFilter)
		}
		// Ensure Content-Type is explicitly application/json after copying filtered
		// upstream headers (which may carry text/event-stream from Codex SSE).
		c.Writer.Header().Set("Content-Type", "application/json")
		rememberVideoCapability(videoCapabilityKey(account), true)
		c.Data(http.StatusOK, "application/json", finalPayload)
	}

	result := buildForwardResult(usageValue, strings.TrimSpace(extractOpenAIResponseIDFromJSONBytes(finalPayload)), false)
	if gjson.GetBytes(finalPayload, "status").String() == "incomplete" {
		result.TerminalEventType = "response.incomplete"
	}
	return result, nil
}

func (s *OpenAIGatewayService) prepareOpenAIVideoTurnPayload(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	turnBody []byte,
	originalModel string,
	billingModel string,
	upstreamModel string,
	isCodexCLI bool,
) ([]byte, string, *string, *string, error) {
	working := turnBody
	if upstreamModel != "" && strings.TrimSpace(gjson.GetBytes(working, "model").String()) != upstreamModel {
		patched, err := sjson.SetBytes(working, "model", upstreamModel)
		if err != nil {
			return nil, "", nil, nil, fmt.Errorf("set video turn model: %w", err)
		}
		working = patched
	}

	if err := validateGPT61SolRequestBody(working, originalModel, upstreamModel); err != nil {
		return nil, "", nil, nil, err
	}
	normalizedGPT63, err := prepareGPT63UpstreamRequest(ctx, account, upstreamModel, working)
	if err != nil {
		return nil, "", nil, nil, err
	}
	working = normalizedGPT63

	var decoded map[string]any
	decoder := json.NewDecoder(bytes.NewReader(working))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return nil, "", nil, nil, fmt.Errorf("decode video turn payload: %w", err)
	}

	if reasoning, ok := decoded["reasoning"].(map[string]any); ok {
		if effort, _ := reasoning["effort"].(string); strings.TrimSpace(effort) == "minimal" {
			reasoning["effort"] = "none"
		}
	}
	textFormatType := strings.TrimSpace(gjson.GetBytes(working, "text.format.type").String())

	omitPromotedSystem := !strings.EqualFold(textFormatType, "json_object")
	codexResult := applyCodexOAuthTransformWithOptions(decoded, codexOAuthTransformOptions{
		IsCodexCLI:                          isCodexCLI,
		IsCompact:                           false,
		OmitPromotedSystemMessagesFromInput: omitPromotedSystem,
	})
	ensureOpenAIVideoReasoningInclude(decoded)

	clientPromptCacheKey, _ := decoded["prompt_cache_key"].(string)
	_ = applyCodexClientMetadata(decoded, account)
	stageCodexFingerprintIDs(c, nil)
	var clientHeaders http.Header
	if c != nil && c.Request != nil {
		clientHeaders = c.Request.Header
	}
	fpIDs := resolveCodexFingerprintIDsFromRequest(account, clientHeaders)
	if fpIDs != nil {
		_ = applyCodexFingerprintClientMetadata(decoded, fpIDs)
	}
	stageCodexFingerprintIDs(c, fpIDs)
	if account != nil && account.IsOpenAIUpstreamStrongIsolationEnabled() {
		// The video bridge builds its own per-turn payload and bypasses Forward's
		// ordinary Responses isolation pass. Reuse the protected helper here so
		// synthesized turns cannot reintroduce client session metadata.
		applyOpenAIUpstreamStrongIsolationMap(decoded, true)
	}

	finalModel := upstreamModel
	if codexResult.NormalizedModel != "" {
		finalModel = codexResult.NormalizedModel
	}
	if !SupportsVerbosity(finalModel) {
		if textMap, ok := decoded["text"].(map[string]any); ok {
			delete(textMap, "verbosity")
		}
	}
	delete(decoded, "previous_response_id")

	rawTier, _ := decoded["service_tier"].(string)
	rawTier = strings.TrimSpace(rawTier)
	if rawTier != "" {
		if normTier := normalizedOpenAIServiceTierValue(rawTier); normTier != "" {
			action, errMsg := s.evaluateOpenAIFastPolicy(ctx, account, finalModel, normTier)
			switch action {
			case BetaPolicyActionBlock:
				msg := errMsg
				if msg == "" {
					msg = fmt.Sprintf("openai service_tier=%s is not allowed for model %s", normTier, finalModel)
				}
				return nil, "", nil, nil, &OpenAIFastBlockedError{Message: msg}
			case BetaPolicyActionFilter:
				delete(decoded, "service_tier")
			case OpenAIFastPolicyActionForcePriority:
				decoded["service_tier"] = OpenAIFastTierPriority
			default:
				decoded["service_tier"] = normTier
			}
		}
	} else if s.shouldForceOpenAIFastPriorityForMissingTier(ctx, account, finalModel) {
		decoded["service_tier"] = OpenAIFastTierPriority
	}

	preparedBody, err := json.Marshal(decoded)
	if err != nil {
		return nil, "", nil, nil, fmt.Errorf("serialize video turn payload: %w", err)
	}

	promptCacheKey := strings.TrimSpace(clientPromptCacheKey)
	if promptCacheKey == "" {
		if currentKey, ok := decoded["prompt_cache_key"].(string); ok && currentKey != "" {
			promptCacheKey = currentKey
		} else if codexResult.PromptCacheKey != "" {
			promptCacheKey = codexResult.PromptCacheKey
		}
	}

	serviceTier := normalizeOpenAIServiceTier(gjson.GetBytes(preparedBody, "service_tier").String())
	reasoningEffort := extractOpenAIReasoningEffortFromBody(preparedBody, finalModel, billingModel, originalModel)
	return preparedBody, promptCacheKey, serviceTier, reasoningEffort, nil
}

func (s *OpenAIGatewayService) doOpenAIVideoDirectHTTP(
	req *http.Request,
	proxyURL string,
	account *Account,
) (*http.Response, error) {
	// Video upload, MCP sampling and inference have their own bounded stage and
	// idle deadlines. Keep them out of the ordinary text/Responses header-timeout
	// pool so media latency cannot be misclassified as a text-pool failure.
	reqCtx := WithHTTPUpstreamProfile(req.Context(), HTTPUpstreamProfileOpenAIMedia)
	reqCtx = WithHTTPUpstreamRedirectsDisabled(reqCtx)
	req = req.WithContext(reqCtx)
	resp, err := s.httpUpstream.Do(req, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= http.StatusMultipleChoices && resp.StatusCode < http.StatusBadRequest {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("unexpected redirect status %d", resp.StatusCode)
	}
	return resp, nil
}

func ensureOpenAIVideoReasoningInclude(reqBody map[string]any) {
	if reqBody == nil {
		return
	}
	const encrypted = "reasoning.encrypted_content"
	switch existing := reqBody["include"].(type) {
	case nil:
		reqBody["include"] = []any{encrypted}
	case []any:
		for _, v := range existing {
			if s, ok := v.(string); ok && s == encrypted {
				return
			}
		}
		reqBody["include"] = append(existing, encrypted)
	case []string:
		for _, s := range existing {
			if s == encrypted {
				return
			}
		}
		out := make([]any, 0, len(existing)+1)
		for _, s := range existing {
			out = append(out, s)
		}
		out = append(out, encrypted)
		reqBody["include"] = out
	}
}

func resolveOpenAIVideoStreamIdleTimeout(cfg *config.Config) time.Duration {
	if cfg == nil {
		return openaivideo.DefaultIdleReadTimeout
	}
	if cfg.Gateway.StreamDataIntervalTimeout <= 0 {
		return 0
	}
	return time.Duration(cfg.Gateway.StreamDataIntervalTimeout) * time.Second
}

// Only a disconnected client starts the short billing grace period. Bound a
// live turn independently even if the operator has disabled idle timeouts.
func openAIVideoTurnContext(parent context.Context, drain time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 30*time.Minute)
	stop := context.AfterFunc(parent, func() {
		timer := time.NewTimer(drain)
		defer timer.Stop()
		select {
		case <-timer.C:
			cancel()
		case <-ctx.Done():
		}
	})
	return ctx, func() { stop(); cancel() }
}

func resolveOpenAIVideoDrainTimeout(cfg *config.Config) time.Duration {
	idle := resolveOpenAIVideoStreamIdleTimeout(cfg)
	const maxDrainTimeout = 30 * time.Second
	if idle > 0 && idle < maxDrainTimeout {
		return idle
	}
	return maxDrainTimeout
}

func resolveOpenAIVideoTurnResponseReadLimit(cfg *config.Config) int64 {
	limit := resolveUpstreamResponseReadLimit(cfg)
	if limit <= 0 || limit > maxOpenAIVideoTurnResponseBytes {
		return maxOpenAIVideoTurnResponseBytes
	}
	return limit
}

func isOpenAIVideoTerminalSSEEvent(eventType string) bool {
	switch eventType {
	case "response.completed", "response.done", "response.failed", "response.incomplete", "response.cancelled", "response.canceled", "error":
		return true
	default:
		return false
	}
}

func readOpenAIVideoTurnResponseBody(reader io.Reader, isSSEHeader bool, maxBytes int64, lease *openaivideo.WorkingLease) ([]byte, error) {
	if reader == nil {
		return nil, errors.New("response body is nil")
	}
	if maxBytes <= 0 || maxBytes > maxOpenAIVideoTurnResponseBytes {
		maxBytes = maxOpenAIVideoTurnResponseBytes
	}

	initialCap := int(min(int64(videoTurnInitialBufferBytes), maxBytes))
	if lease != nil {
		if err := lease.SetInferResponseBytes(int64(initialCap)); err != nil {
			return nil, err
		}
	}

	var (
		raw              = make([]byte, 0, initialCap)
		chunk            = make([]byte, 16*1024)
		scanOffset       int
		searchOffset     int
		currentEvent     string
		currentDataSpans [][2]int
		sawSSE           = isSSEHeader
		sawTerminal      bool
	)

	inspectTerminalPayload := func(payload []byte, evType string) {
		trimmed := bytes.TrimSpace(payload)
		if bytes.Equal(trimmed, []byte("[DONE]")) {
			sawTerminal = true
			return
		}
		if gjson.ValidBytes(trimmed) {
			evType = effectiveOpenAISSEEventType(trimmed, evType)
		}
		if isOpenAIVideoTerminalSSEEvent(evType) {
			sawTerminal = true
		}
	}

	processLine := func(lineStart, lineEnd int) error {
		for lineEnd > lineStart && raw[lineEnd-1] == '\r' {
			lineEnd--
		}
		line := raw[lineStart:lineEnd]
		if len(line) == 0 {
			if !sawSSE || (currentEvent == "" && len(currentDataSpans) == 0) {
				currentEvent = ""
				currentDataSpans = currentDataSpans[:0]
				return nil
			}
			evType := currentEvent
			spans := currentDataSpans
			currentEvent = ""
			currentDataSpans = currentDataSpans[:0]
			switch len(spans) {
			case 0:
				if isOpenAIVideoTerminalSSEEvent(evType) {
					sawTerminal = true
				}
			case 1:
				inspectTerminalPayload(raw[spans[0][0]:spans[0][1]], evType)
			default:
				joinLen := len(spans) - 1
				for _, sp := range spans {
					joinLen += sp[1] - sp[0]
				}
				if lease != nil && joinLen > 0 {
					if err := lease.SetInferResponseBytes(int64(cap(raw) + joinLen)); err != nil {
						return err
					}
				}
				joined := make([]byte, 0, joinLen)
				for i, sp := range spans {
					if i > 0 {
						joined = append(joined, '\n')
					}
					joined = append(joined, raw[sp[0]:sp[1]]...)
				}
				inspectTerminalPayload(joined, evType)
				if lease != nil && joinLen > 0 {
					_ = lease.SetInferResponseBytes(int64(cap(raw)))
				}
			}
			return nil
		}
		if line[0] == ':' {
			return nil
		}
		if after, ok := bytes.CutPrefix(line, []byte("event:")); ok {
			sawSSE = true
			currentEvent = strings.TrimSpace(string(after))
			return nil
		}
		if _, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			sawSSE = true
			dataStart := lineStart + len("data:")
			if dataStart < lineEnd && raw[dataStart] == ' ' {
				dataStart++
			}
			currentDataSpans = append(currentDataSpans, [2]int{dataStart, lineEnd})
		}
		return nil
	}

	for {
		n, readErr := reader.Read(chunk[:min(int64(len(chunk)), maxBytes-int64(len(raw))+1)])
		if n > 0 {
			prevLen := len(raw)
			need := prevLen + n
			exceeded := int64(need) > maxBytes
			if exceeded {
				need = int(maxBytes)
				n = need - prevLen
			}
			if need > cap(raw) {
				nextCap := max(cap(raw)*2, videoTurnInitialBufferBytes)
				if nextCap < need {
					nextCap = need
				}
				if int64(nextCap) > maxBytes {
					nextCap = int(maxBytes)
				}
				if lease != nil {
					// Account for both the old slice and the new slice briefly overlapping during copy.
					if err := lease.SetInferResponseBytes(int64(cap(raw) + nextCap)); err != nil {
						return raw, err
					}
				}
				grown := make([]byte, len(raw), nextCap)
				copy(grown, raw)
				raw = grown
				if lease != nil {
					_ = lease.SetInferResponseBytes(int64(nextCap))
				}
			}
			raw = append(raw, chunk[:n]...)
			if searchOffset < scanOffset {
				searchOffset = scanOffset
			}
			if searchOffset < prevLen {
				searchOffset = prevLen
			}
			for {
				nl := bytes.IndexByte(raw[searchOffset:], '\n')
				if nl < 0 {
					searchOffset = len(raw)
					break
				}
				lineEnd := searchOffset + nl
				lineStart := scanOffset
				scanOffset = lineEnd + 1
				searchOffset = scanOffset
				if err := processLine(lineStart, lineEnd); err != nil {
					return raw, err
				}
				if sawTerminal {
					return raw[:scanOffset], nil
				}
			}
			if exceeded {
				return raw, fmt.Errorf("%w: limit=%d", ErrUpstreamResponseBodyTooLarge, maxBytes)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return raw, nil
			}
			return raw, readErr
		}
	}
}

func (s *OpenAIGatewayService) extractPartialOpenAIVideoTurnUsage(c *gin.Context, account *Account, rawBody []byte, observeWhenUnbilled bool) (OpenAIUsage, string, bool) {
	if len(rawBody) == 0 {
		return OpenAIUsage{}, "", false
	}
	turnObserver := &upstreamResponseModelObserver{}
	if bodyHasSSEFraming(rawBody) {
		bodyText := unsafe.String(unsafe.SliceData(rawBody), len(rawBody))
		observeOpenAIVideoSSE(turnObserver, bodyText)
		_, usage, ok := s.extractAuthoritativeOpenAIVideoSSEUsage(bodyText)
		billable := ok && openAIUsageHasBillableTokens(usage)
		if billable || observeWhenUnbilled {
			if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
				observeOpenAIVideoSSE(observer, bodyText)
			}
		}
		if billable {
			return usage, openAIVideoObserverServiceTier(turnObserver, account), true
		}
		return OpenAIUsage{}, "", false
	}
	if !gjson.ValidBytes(rawBody) {
		return OpenAIUsage{}, "", false
	}
	evType := strings.TrimSpace(gjson.GetBytes(rawBody, "type").String())
	if usage, ok := extractOpenAIUsageFromJSONBytes(openAIVideoUsageSnapshot(rawBody, evType)); ok && openAIUsageHasBillableTokens(usage) {
		turnObserver.ObserveOpenAI(rawBody, evType)
		if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
			observer.ObserveOpenAI(rawBody, evType)
		}
		return usage, openAIVideoObserverServiceTier(turnObserver, account), true
	}
	if observeWhenUnbilled {
		if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
			observer.ObserveOpenAI(rawBody, evType)
		}
	}
	return OpenAIUsage{}, "", false
}

func (s *OpenAIGatewayService) extractAuthoritativeOpenAIVideoSSEUsage(bodyText string) ([]byte, OpenAIUsage, bool) {
	var usage OpenAIUsage
	var mergedRaw []byte
	forEachOpenAISSEFrame(bodyText, func(eventType string, data []byte) {
		data = openAIVideoUsageSnapshot(data, eventType)
		s.parseSSEUsageBytesWithType(data, eventType, &usage)
		rawObj, hasObj := extractRawOpenAIUsageJSONObject(data)
		if !hasObj {
			return
		}
		if openAIStreamEventTypeIsTerminal(eventType) {
			if parsed, ok := extractOpenAIUsageFromJSONBytes(data); ok && openAIUsageHasTokens(&parsed) {
				mergedRaw = append(mergedRaw[:0], rawObj...)
				return
			}
			if len(mergedRaw) == 0 {
				mergedRaw = append(mergedRaw[:0], rawObj...)
			}
			return
		}
		mergedRaw = mergeRawOpenAIUsageJSONNonZero(mergedRaw, rawObj, 0)
	})
	if !openAIUsageHasBillableTokens(usage) {
		return nil, OpenAIUsage{}, false
	}
	return mergedRaw, usage, true
}

func extractRawOpenAIUsageJSONObject(data []byte) ([]byte, bool) {
	if len(data) == 0 || !bytes.Contains(data, []byte(`"usage"`)) || !gjson.ValidBytes(data) {
		return nil, false
	}
	for _, path := range []string{"usage", "response.usage", "data.usage", "data.response.usage"} {
		res := gjson.GetBytes(data, path)
		if res.IsObject() {
			return []byte(res.Raw), true
		}
	}
	return nil, false
}

func mergeRawOpenAIUsageJSONNonZero(dst []byte, srcObj []byte, depth int) []byte {
	if len(dst) == 0 {
		return append([]byte(nil), srcObj...)
	}
	if depth >= 8 {
		return dst
	}
	parsed := gjson.ParseBytes(srcObj)
	if !parsed.IsObject() {
		return dst
	}
	out := dst
	parsed.ForEach(func(key, val gjson.Result) bool {
		name := strings.TrimSpace(key.String())
		if name == "" || strings.ContainsAny(name, ".\\") {
			return true
		}
		switch {
		case val.Type == gjson.Number && val.Float() > 0:
			if patched, err := sjson.SetRawBytes(out, name, []byte(val.Raw)); err == nil {
				out = patched
			}
		case val.IsObject():
			existing := gjson.GetBytes(out, name)
			var sub []byte
			if existing.IsObject() {
				sub = mergeRawOpenAIUsageJSONNonZero([]byte(existing.Raw), []byte(val.Raw), depth+1)
			} else {
				sub = []byte(val.Raw)
			}
			if patched, err := sjson.SetRawBytes(out, name, sub); err == nil {
				out = patched
			}
		}
		return true
	})
	return out
}

func (s *OpenAIGatewayService) extractOpenAIVideoTurnResponseJSON(
	c *gin.Context,
	resp *http.Response,
	account *Account,
	rawBody []byte,
	mappedModel string,
	priorUsage *OpenAIUsage,
	observeWhenUnbilled bool,
) ([]byte, OpenAIUsage, bool, string, error) {
	turnObserver := &upstreamResponseModelObserver{}
	looksSSE := bodyHasSSEFraming(rawBody)
	if looksSSE {
		bodyText := unsafe.String(unsafe.SliceData(rawBody), len(rawBody))
		terminalType, terminalPayload := observeOpenAIVideoSSE(turnObserver, bodyText)
		observedTier := openAIVideoObserverServiceTier(turnObserver, account)
		rawSSEUsageJSON, sseUsage, hasSSEUsage := s.extractAuthoritativeOpenAIVideoSSEUsage(bodyText)
		commitSSEObservation := func(hasBillable bool) {
			if hasBillable || observeWhenUnbilled {
				if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
					observeOpenAIVideoSSE(observer, bodyText)
				}
			}
		}
		if terminalType == "response.failed" || terminalType == "error" {
			failedUsage, hasFailedUsage := extractOpenAIUsageFromJSONBytes(openAIVideoUsageSnapshot(terminalPayload, terminalType))
			if (!hasFailedUsage || !openAIUsageHasBillableTokens(failedUsage)) && hasSSEUsage {
				failedUsage = sseUsage
				hasFailedUsage = true
			}
			commitSSEObservation(hasFailedUsage && openAIUsageHasBillableTokens(failedUsage))
			if decision := DetectOpenAICyberPolicy(terminalPayload); decision.Matched {
				code, cyberMsg := decision.Code, decision.Message
				inTok := failedUsage.InputTokens
				outTok := failedUsage.OutputTokens
				if priorUsage != nil {
					inTok += priorUsage.InputTokens
					outTok += priorUsage.OutputTokens
				}
				MarkOpsCyberPolicy(c, CyberPolicyMark{
					Code:           code,
					Message:        cyberMsg,
					Body:           truncateString(string(terminalPayload), 4096),
					UpstreamStatus: resp.StatusCode,
					UpstreamInTok:  inTok,
					UpstreamOutTok: outTok,
				})
				setOpsUpstreamError(c, http.StatusBadRequest, cyberMsg, truncateString(string(terminalPayload), 2048))
				if c != nil && (c.Request == nil || c.Request.Context().Err() == nil) && c.Writer != nil && !c.Writer.Written() {
					responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
					c.Writer.Header().Set("Content-Type", "application/json")
					msg := "Request blocked by content policy"
					MarkResponseCommitted(c)
					c.JSON(http.StatusBadRequest, gin.H{
						"error": gin.H{
							"type":    "invalid_request_error",
							"code":    code,
							"message": msg,
						},
					})
				}
				return nil, failedUsage, hasFailedUsage, observedTier, openaivideo.NewPostUploadStatusError(http.StatusBadRequest)
			}
			msg := extractOpenAISSEErrorMessage(terminalPayload)
			if openAIStreamFailedEventShouldFailover(terminalPayload, msg) {
				failoverErr := s.newOpenAIStreamFailoverError(c, account, false, resp.Header.Get("x-request-id"), terminalPayload, msg)
				if failoverErr != nil {
					return nil, failedUsage, hasFailedUsage, observedTier, openaivideo.NewPostUploadStatusError(failoverErr.StatusCode)
				}
			}
			return nil, failedUsage, hasFailedUsage, observedTier, openaivideo.NewPostUploadStatusError(http.StatusBadGateway)
		}
		response := openAIVideoTerminalResponse(terminalPayload)
		if terminalType == "response.cancelled" || terminalType == "response.canceled" {
			commitSSEObservation(hasSSEUsage)
			return nil, sseUsage, hasSSEUsage, observedTier, openaivideo.NewUnfinishedTurnError(strings.TrimPrefix(terminalType, "response."))
		}
		if !response.IsObject() {
			commitSSEObservation(hasSSEUsage && openAIUsageHasBillableTokens(sseUsage))
			return nil, sseUsage, hasSSEUsage, observedTier, openaivideo.NewPostUploadStatusError(http.StatusBadGateway)
		}
		finalResponse := []byte(response.Raw)
		if terminalType == "response.incomplete" {
			finalResponse, _ = sjson.SetBytes(finalResponse, "status", "incomplete")
		}
		termUsage, hasTermUsage := extractOpenAIUsageFromJSONBytes(finalResponse)
		if (!hasTermUsage || !openAIUsageHasBillableTokens(termUsage)) && hasSSEUsage {
			if len(rawSSEUsageJSON) > 0 {
				if patched, err := sjson.SetRawBytes(finalResponse, "usage", rawSSEUsageJSON); err == nil {
					finalResponse = patched
				}
			}
		}
		if len(gjson.GetBytes(finalResponse, "output").Array()) == 0 {
			if outputJSON, reconstructed := reconstructResponseOutputFromSSE(bodyText); reconstructed {
				if patched, err := sjson.SetRawBytes(finalResponse, "output", outputJSON); err == nil {
					finalResponse = patched
				}
			}
		}
		corrected := s.correctToolCallsInResponseBody(finalResponse)
		turnUsage, hasTurnUsage := extractOpenAIUsageFromJSONBytes(corrected)
		if (!hasTurnUsage || !openAIUsageHasBillableTokens(turnUsage)) && hasSSEUsage {
			turnUsage = sseUsage
			hasTurnUsage = true
		}
		commitSSEObservation((hasTurnUsage && openAIUsageHasBillableTokens(turnUsage)) || openAIVideoTurnPayloadIsUsable(corrected))
		return corrected, turnUsage, hasTurnUsage, observedTier, nil
	}

	if !gjson.ValidBytes(rawBody) {
		return nil, OpenAIUsage{}, false, "", openaivideo.NewPostUploadStatusError(http.StatusBadGateway)
	}
	evType := strings.TrimSpace(gjson.GetBytes(rawBody, "type").String())
	turnObserver.ObserveOpenAI(rawBody, evType)
	corrected := s.correctToolCallsInResponseBody(rawBody)
	turnUsage, hasTurnUsage := extractOpenAIUsageFromJSONBytes(corrected)
	if (hasTurnUsage && openAIUsageHasBillableTokens(turnUsage)) || openAIVideoTurnPayloadIsUsable(corrected) || observeWhenUnbilled {
		if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
			observer.ObserveOpenAI(rawBody, evType)
		}
	}
	return corrected, turnUsage, hasTurnUsage, openAIVideoObserverServiceTier(turnObserver, account), nil
}

func openAIVideoTurnPayloadIsUsable(payload []byte) bool {
	if len(payload) == 0 || gjson.GetBytes(payload, "error").IsObject() {
		return false
	}
	status := strings.ToLower(strings.TrimSpace(gjson.GetBytes(payload, "status").String()))
	switch status {
	case "failed", "cancelled", "canceled":
		return false
	case "incomplete":
		return len(gjson.GetBytes(payload, "output").Array()) > 0 || gjson.GetBytes(payload, "incomplete_details").IsObject()
	default:
		return openAIResponsesOutputHasVisibleProduct(gjson.GetBytes(payload, "output"))
	}
}

func (s *OpenAIGatewayService) writeOpenAIVideoLocalError(
	c *gin.Context,
	status int,
	errType string,
	message string,
	cause error,
) error {
	if c != nil && c.Writer != nil && !c.Writer.Written() {
		MarkResponseCommitted(c)
		c.JSON(status, gin.H{
			"error": gin.H{
				"type":    errType,
				"message": message,
			},
		})
	}
	if cause != nil {
		return cause
	}
	return errors.New(message)
}

func (s *OpenAIGatewayService) writeOpenAIVideoPostUploadFailure(c *gin.Context, err error) error {
	if modErr, ok := errors.AsType[openaivideo.ModerationError](err); ok {
		return s.writeOpenAIVideoLocalError(c, modErr.StatusCode(), "content_policy_violation", modErr.Error(), modErr)
	}
	if memErr, ok := errors.AsType[openaivideo.MemoryLimitError](err); ok {
		return s.writeOpenAIVideoLocalError(c, memErr.StatusCode(), "server_error", memErr.Error(), memErr)
	}
	if turnErr, ok := errors.AsType[openaivideo.TurnError](err); ok {
		return s.writeOpenAIVideoLocalError(c, turnErr.StatusCode(), "invalid_request_error", turnErr.Error(), turnErr)
	}
	if statusErr, ok := errors.AsType[openaivideo.UpstreamStatusError](err); ok {
		setOpsUpstreamError(c, statusErr.StatusCode(), statusErr.Error(), "")
		switch statusErr.StatusCode() {
		case http.StatusBadRequest:
			return s.writeOpenAIVideoLocalError(c, http.StatusBadRequest, "invalid_request_error", "Video upstream rejected the request", statusErr)
		case http.StatusTooManyRequests:
			return s.writeOpenAIVideoLocalError(c, http.StatusTooManyRequests, "rate_limit_error", "Upstream rate limit exceeded, please retry later", statusErr)
		case http.StatusUnprocessableEntity:
			return s.writeOpenAIVideoLocalError(c, http.StatusUnprocessableEntity, "invalid_request_error", statusErr.Error(), statusErr)
		default:
			return s.writeOpenAIVideoLocalError(c, http.StatusBadGateway, "upstream_error", "Video upstream request failed", statusErr)
		}
	}
	return s.writeOpenAIVideoLocalError(c, http.StatusBadGateway, "upstream_error", "Video upstream request failed", err)
}

func openAIUsageHasBillableTokens(u OpenAIUsage) bool {
	return openAIUsageHasTokens(&u)
}

func accumulateOpenAIUsage(dst *OpenAIUsage, add OpenAIUsage) {
	if dst == nil {
		return
	}
	dst.usageInvalid = dst.usageInvalid || add.usageInvalid
	sum := func(field *int, value int) {
		total, valid := usagetokens.Add(*field, value)
		if !valid {
			dst.usageInvalid = true
			return
		}
		*field = total
	}
	sum(&dst.InputTokens, add.InputTokens)
	sum(&dst.ImageInputTokens, add.ImageInputTokens)
	sum(&dst.ImageCacheReadTokens, add.ImageCacheReadTokens)
	sum(&dst.OutputTokens, add.OutputTokens)
	sum(&dst.CacheCreationInputTokens, add.CacheCreationInputTokens)
	sum(&dst.CacheCreation5mTokens, add.CacheCreation5mTokens)
	sum(&dst.CacheCreation1hTokens, add.CacheCreation1hTokens)
	sum(&dst.CacheReadInputTokens, add.CacheReadInputTokens)
	sum(&dst.ImageOutputTokens, add.ImageOutputTokens)
}

// Keep per-request channel prices singular while evaluating token intervals per inference.
func (s *OpenAIGatewayService) videoAccountStatsCost(ctx context.Context, accountID, groupID int64, result *OpenAIForwardResult, total float64, longContext bool) *float64 {
	if s.channelService == nil {
		return nil
	}
	channel, err := s.channelService.GetChannelForGroup(ctx, groupID)
	if err != nil || channel == nil {
		return nil
	}
	platform := s.channelService.GetGroupPlatform(ctx, groupID)
	var sum, perRequest float64
	var found bool
	largestContext := -1
	for _, turn := range result.TurnUsages {
		model := firstNonEmpty(turn.TurnUpstreamModel, result.UpstreamModel, result.Model)
		tokens := videoTurnTokens(turn)
		var part *float64
		requestMode := false
		for _, rule := range channel.AccountStatsPricingRules {
			if !matchAccountStatsRule(&rule, accountID, groupID) {
				continue
			}
			pricing := findPricingForModel(rule.Pricing, platform, strings.ToLower(model))
			if pricing == nil {
				continue
			}
			part = calculateStatsCost(pricing, tokens, 1, turn.BillingServiceTier)
			requestMode = part != nil && (pricing.BillingMode == BillingModePerRequest || pricing.BillingMode == BillingModeImage)
			break
		}
		if requestMode {
			if turn.InputTokens > largestContext {
				largestContext = turn.InputTokens
				perRequest = *part
			}
			found = true
			continue
		}
		if part == nil && channel.ApplyPricingToAccountStats {
			if total <= 0 {
				return nil
			}
			return &total
		}
		if part == nil && s.billingService != nil {
			part = tryModelFilePricingWithPolicy(s.billingService, model, tokens, longContext)
		}
		if part != nil {
			sum += *part
			found = true
		}
	}
	if !found {
		return nil
	}
	sum += perRequest
	return &sum
}
