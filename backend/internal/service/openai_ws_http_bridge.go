package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	OpenAIWSMaxMessageBytesHeader                 = "X-Codex-WebSocket-Max-Message-Bytes"
	openAIWSClientReadLimitBytesDefault     int64 = 64 * 1024 * 1024
	openAIWSHTTPBridgeThresholdBytesDefault int64 = 15 * 1024 * 1024
	openAIWSHTTPBridgeErrorBodyLimitBytes         = 64 * 1024
)

func ResolveOpenAIWSClientReadLimitBytes(cfg *config.Config) int64 {
	if cfg == nil || cfg.Gateway.OpenAIWS.ClientReadLimitBytes <= 0 {
		return openAIWSClientReadLimitBytesDefault
	}
	return cfg.Gateway.OpenAIWS.ClientReadLimitBytes
}

func (s *OpenAIGatewayService) openAIWSHTTPBridgeEnabled() bool {
	return s != nil && s.cfg != nil && s.cfg.Gateway.OpenAIWS.HTTPBridgeEnabled
}

func (s *OpenAIGatewayService) openAIWSHTTPBridgeThresholdBytes() int64 {
	if s == nil || s.cfg == nil || s.cfg.Gateway.OpenAIWS.HTTPBridgeThresholdBytes <= 0 {
		return openAIWSHTTPBridgeThresholdBytesDefault
	}
	return s.cfg.Gateway.OpenAIWS.HTTPBridgeThresholdBytes
}

func (s *OpenAIGatewayService) openAIWSHTTPBridgeThreshold(account *Account) (int64, string) {
	threshold := s.openAIWSHTTPBridgeThresholdBytes()
	source := "default"
	if s != nil && s.cfg != nil && s.cfg.Gateway.OpenAIWS.HTTPBridgeThresholdBytes > 0 {
		source = "config"
	}
	if s != nil && account != nil && account.IsOpenAIOAuthLike() {
		if upstream := s.getOpenAIWSConnPool().messageLimits.get(account, time.Now()); upstream > 0 {
			margin := min(int64(1<<20), upstream/8)
			if upstream-margin < threshold {
				return upstream - margin, "upstream"
			}
		}
	}
	return threshold, source
}

func (s *OpenAIGatewayService) shouldBridgeOpenAIWSHTTP(account *Account, payloadBytes int, previousResponseID string) bool {
	if account != nil && account.Platform == PlatformGrok {
		return true
	}
	if !s.openAIWSHTTPBridgeEnabled() {
		return false
	}
	if strings.TrimSpace(previousResponseID) != "" {
		return false
	}
	threshold, _ := s.openAIWSHTTPBridgeThreshold(account)
	return threshold > 0 && int64(payloadBytes) >= threshold
}

func prepareOpenAIWSHTTPBridgeBody(payload []byte) ([]byte, error) {
	var body map[string]any
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, err
	}
	if body == nil {
		return nil, errors.New("response.create payload must be a JSON object")
	}
	delete(body, "type")
	delete(body, "generate")
	delete(body, "previous_response_id")
	delete(body, "client_metadata")
	body["stream"] = true
	return json.Marshal(body)
}

const wsReplayConnectionLimit = 64 << 20
const wsReplayProcessLimit = 512 << 20

var wsReplayBytes atomic.Int64
var errWSReplayLimit = errors.New("websocket replay history limit reached")

type wsReplayBudget struct{ used int64 }

func (b *wsReplayBudget) take(other *wsReplayBudget) {
	b.used += other.used
	other.used = 0
}

func (b *wsReplayBudget) retain(size int64) bool {
	if size > wsReplayConnectionLimit {
		return false
	}
	delta := size - b.used
	if delta > 0 {
		for {
			total := wsReplayBytes.Load()
			if delta > wsReplayProcessLimit-total {
				return false
			}
			if wsReplayBytes.CompareAndSwap(total, total+delta) {
				break
			}
		}
	} else if delta < 0 {
		wsReplayBytes.Add(delta)
	}
	b.used = size
	return true
}

func replayBytes(items []json.RawMessage) int64 {
	var size int64
	for _, item := range items {
		size += replayItemBytes(len(item))
	}
	return size
}

func replayItemBytes(length int) int64 {
	return int64(length) + 64
}

func (b *wsReplayBudget) mergeToolOutput(history []json.RawMessage, collector *openAIWSToolCallReplayCollector) ([]json.RawMessage, bool) {
	defer collector.reset()
	size := replayBytes(history) + replayBytes(collector.items)
	if collector.overflow || size > wsReplayConnectionLimit {
		return nil, false
	}
	// Transfer the live reservation before resizing it to retained history.
	b.take(&collector.budget)
	if !b.retain(size) {
		return nil, false
	}
	if len(collector.items) == 0 {
		return history, true
	}
	combined := make([]json.RawMessage, 0, len(history)+len(collector.items))
	combined = append(combined, history...)
	return append(combined, collector.items...), true
}

type openAIWSToolCallReplayCollector struct {
	items    []json.RawMessage
	seen     map[string]struct{}
	budget   wsReplayBudget
	overflow bool
}

func (c *openAIWSToolCallReplayCollector) AddEvent(eventType string, message []byte) {
	if c == nil || c.overflow {
		return
	}
	switch strings.TrimSpace(eventType) {
	case "response.output_item.done":
		c.addItem(gjson.Get(openAIWSPayloadStringView(message), "item"))
	case "response.completed", "response.done":
		output := gjson.Get(openAIWSPayloadStringView(message), "response.output")
		if !output.IsArray() {
			return
		}
		output.ForEach(func(_, item gjson.Result) bool {
			c.addItem(item)
			return !c.overflow
		})
	}
}

func (c *openAIWSToolCallReplayCollector) reset() {
	c.items = nil
	c.seen = nil
	c.overflow = false
	c.budget.retain(0)
}

func (c *openAIWSToolCallReplayCollector) addItem(item gjson.Result) {
	if c.overflow || !item.Exists() || item.Type != gjson.JSON {
		return
	}
	raw := strings.TrimSpace(item.Raw)
	if raw == "" || !strings.HasPrefix(raw, "{") {
		return
	}
	if !isCodexToolCallContextItemType(item.Get("type").String()) {
		return
	}
	key := strings.TrimSpace(item.Get("id").String())
	if key == "" {
		key = strings.TrimSpace(item.Get("call_id").String())
	}
	if key == "" {
		key = raw
	}
	if c.seen == nil {
		c.seen = make(map[string]struct{})
	}
	if _, ok := c.seen[key]; ok {
		return
	}
	if !c.budget.retain(c.budget.used + replayItemBytes(len(raw)) + int64(len(key))) {
		c.overflow = true
		c.items = nil
		c.seen = nil
		c.budget.retain(0)
		return
	}
	c.seen[strings.Clone(key)] = struct{}{}
	c.items = append(c.items, json.RawMessage(raw))
}

func buildOpenAIWSHTTPBridgeErrorEvent(statusCode int, message string) []byte {
	_ = message
	event := map[string]any{
		"type":            "response.failed",
		"sequence_number": 0,
		"status":          statusCode,
		"response": map[string]any{
			"status": "failed",
			"output": []any{},
			"error": map[string]any{
				"type":    "upstream_error",
				"message": safeUpstreamErrorMessage,
			},
		},
	}
	body, err := json.Marshal(event)
	if err != nil {
		return []byte(`{"type":"response.failed","sequence_number":0,"response":{"status":"failed","output":[],"error":{"type":"upstream_error","message":"Upstream request failed"}}}`)
	}
	return body
}

func buildOpenAIWSBridgeMissingParentEvent() []byte {
	return []byte(`{"type":"response.failed","sequence_number":0,"status":400,"response":{"status":"failed","output":[],"error":{"type":"invalid_request_error","code":"previous_response_not_found","message":"Previous response not found"}}}`)
}

func normalizeOpenAIWSBridgeWindowID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > 128 || strings.ContainsAny(id, "\r\n\x00") {
		return ""
	}
	return id
}

func (s *OpenAIGatewayService) proxyOpenAIWSHTTPBridgeTurn(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	token string,
	payload []byte,
	payloadBytes int,
	originalModel string,
	imageBillingModel string,
	imageSizeTier string,
	imageInputSize string,
	grokCacheIdentity string,
	turn int,
	replayCollector *openAIWSToolCallReplayCollector,
	writeClientMessage func([]byte) error,
) (*OpenAIForwardResult, error) {
	if s == nil {
		return nil, errors.New("service is nil")
	}
	if s.httpUpstream == nil {
		return nil, errors.New("openai http upstream is nil")
	}
	if account == nil {
		return nil, errors.New("account is nil")
	}
	if writeClientMessage == nil {
		return nil, errors.New("client websocket writer is nil")
	}

	body, err := prepareOpenAIWSHTTPBridgeBody(payload)
	if err != nil {
		return nil, fmt.Errorf("prepare http bridge body: %w", err)
	}

	if body, err = compactOpenAIWSHTTPBridgeAdditionalToolsIDs(account, body); err != nil {
		return nil, fmt.Errorf("normalize http bridge additional_tools ids: %w", err)
	}
	upstreamCtx, releaseUpstreamCtx := detachUpstreamContext(ctx)
	var upstreamReq *http.Request
	if account.Platform == PlatformGrok {
		upstreamModel := resolveGrokWSUpstreamModel(account, body, originalModel)
		grokIntentSourceBody := body
		body, err = patchGrokResponsesBody(body, upstreamModel)
		if err == nil {
			body, err = applyGrokResponsesCacheIdentity(body, grokIntentSourceBody, grokCacheIdentity, account.IsGrokOAuth())
		}
		if err == nil {
			body, err = applyGrokFreeRequestToolCacheRoute(c, body, grokIntentSourceBody, account, grokCacheIdentity)
		}
		if err == nil {
			upstreamReq, err = buildGrokResponsesRequest(upstreamCtx, c, account, body, token, grokCacheIdentity, s.cfg)
		}
	} else {
		upstreamReq, err = s.buildUpstreamRequestOpenAIPassthrough(upstreamCtx, c, account, body, token)
	}
	releaseUpstreamCtx()
	if err != nil {
		return nil, fmt.Errorf("build websocket HTTP bridge request: %w", err)
	}

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	if c != nil {
		c.Set("openai_passthrough", true)
		c.Set("openai_ws_http_bridge", true)
	}

	turnStart := time.Now()
	compressCodexHTTPRequest(upstreamReq, account)
	resp, err := s.httpUpstream.Do(upstreamReq, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		if turn == 1 {
			return nil, s.handleOpenAIUpstreamTransportError(ctx, c, account, err, true)
		}
		safeErr := sanitizeUpstreamErrorMessage(err.Error())
		if safeErr == "" {
			safeErr = "upstream request failed"
		}
		setOpsUpstreamError(c, http.StatusBadGateway, safeErr, "")
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
			ProxyID:            opsUpstreamProxyID(account),
			ProxyName:          opsUpstreamProxyName(account),
			Platform:           account.Platform,
			AccountID:          account.ID,
			AccountName:        account.Name,
			UpstreamStatusCode: http.StatusBadGateway,
			Kind:               "request_error",
			Message:            safeErr,
		})
		_ = writeClientMessage(buildOpenAIWSHTTPBridgeErrorEvent(http.StatusBadGateway, "Upstream request failed"))
		return nil, fmt.Errorf("upstream http bridge request failed: %s", safeErr)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, openAIWSHTTPBridgeErrorBodyLimitBytes))
		if resp.StatusCode == http.StatusBadRequest && extractUpstreamErrorCode(respBody) == openAIWSFallbackReasonInvalidEncryptedContent {
			s.markOpenAIWSInvalidEncryptedContentLineageFromPayload(c, body, "ingress_ws_http_bridge_invalid_encrypted_lineage_mark", account.ID, turn)
		}
		if account.Platform == PlatformGrok {
			s.handleGrokAccountUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody)
		}
		upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
		if upstreamMsg == "" {
			upstreamMsg = http.StatusText(resp.StatusCode)
		}
		upstreamDetail := ""
		if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
			maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
			if maxBytes <= 0 {
				maxBytes = 2048
			}
			upstreamDetail = truncateString(string(respBody), maxBytes)
		}
		setOpsUpstreamError(c, resp.StatusCode, upstreamMsg, upstreamDetail)
		if account.Platform != PlatformGrok {
			_ = s.handleOpenAIAccountUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, originalModel)
		}
		if turn == 1 && s.shouldFailoverOpenAIAccountResponse(ctx, account, resp.StatusCode, upstreamMsg, respBody) {
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:              opsUpstreamProxyID(account),
				ProxyName:            opsUpstreamProxyName(account),
				Platform:             account.Platform,
				AccountID:            account.ID,
				AccountName:          account.Name,
				UpstreamStatusCode:   resp.StatusCode,
				UpstreamRequestID:    resp.Header.Get("x-request-id"),
				Passthrough:          true,
				Kind:                 "failover",
				Message:              upstreamMsg,
				Detail:               upstreamDetail,
				UpstreamResponseBody: upstreamDetail,
			})
			decision := s.classifyOpenAIPoolFailover(ctx, account, resp.StatusCode, upstreamMsg, respBody)
			return nil, &UpstreamFailoverError{
				StatusCode:             resp.StatusCode,
				ResponseBody:           respBody,
				ResponseHeaders:        resp.Header.Clone(),
				Message:                upstreamMsg,
				RetryableOnSameAccount: decision.RetryableOnSameAccount,
				RetryRuleKey:           decision.RetryRuleKey,
				RetryRuleLimit:         decision.RetryRuleLimit,
				SkipPoolSoftCooldown:   decision.SkipSoftCooldown,
			}
		}
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
			ProxyID:              opsUpstreamProxyID(account),
			ProxyName:            opsUpstreamProxyName(account),
			Platform:             account.Platform,
			AccountID:            account.ID,
			AccountName:          account.Name,
			UpstreamStatusCode:   resp.StatusCode,
			UpstreamRequestID:    resp.Header.Get("x-request-id"),
			Passthrough:          true,
			Kind:                 "http_error",
			Message:              upstreamMsg,
			Detail:               upstreamDetail,
			UpstreamResponseBody: upstreamDetail,
		})
		_ = writeClientMessage(buildOpenAIWSHTTPBridgeErrorEvent(resp.StatusCode, upstreamMsg))
		return nil, fmt.Errorf("upstream http bridge error: status=%d message=%s", resp.StatusCode, upstreamMsg)
	}
	if account.Platform == PlatformGrok {
		s.updateGrokUsageFromResponse(ctx, account, resp.Header, resp.StatusCode)
	}

	var createdAtStamper responsesCreatedAtStamper
	responseID := ""
	usage := OpenAIUsage{}
	imageCounter := newOpenAIImageOutputCounter()
	var firstTokenMs *int
	reqStream := openAIWSPayloadBoolFromRaw(body, "stream", true)
	eventCount := 0
	tokenEventCount := 0
	terminalEventCount := 0
	firstEventType := ""
	lastEventType := ""
	sawDone := false
	terminalEventType := ""
	wroteDownstream := false
	clientDisconnected := false
	cyberBlocked := false
	mappedModel := ""
	needModelReplace := false
	var mappedModelBytes []byte
	if originalModel != "" {
		mappedModel = strings.TrimSpace(gjson.GetBytes(body, "model").String())
		if mappedModel == "" {
			mappedModel = normalizeOpenAIModelForUpstream(account, account.GetMappedModel(originalModel))
		}
		needModelReplace = mappedModel != "" && mappedModel != originalModel
		if needModelReplace {
			mappedModelBytes = []byte(mappedModel)
		}
	}

	resultWithUsage := func() *OpenAIForwardResult {
		imageCount := imageCounter.Count()
		result := &OpenAIForwardResult{
			RequestID:                     responseID,
			Usage:                         usage,
			Model:                         originalModel,
			UpstreamModel:                 mappedModel,
			UpstreamResponseModel:         observedUpstreamResponseModel(c),
			UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
			ServiceTier:                   extractOpenAIServiceTierFromBody(body),
			ReasoningEffort:               extractOpenAIReasoningEffortFromBody(body, mappedModel, originalModel),
			Stream:                        reqStream,
			OpenAIWSMode:                  true,
			TerminalEventType:             terminalEventType,
			ResponseHeaders:               cloneHeader(resp.Header),
			Duration:                      time.Since(turnStart),
			FirstTokenMs:                  firstTokenMs,
			ClientDisconnect:              clientDisconnected,
			CyberBlocked:                  cyberBlocked,
		}
		if imageCount > 0 {
			result.ImageCount = imageCount
			result.ImageSize = imageSizeTier
			result.ImageInputSize = imageInputSize
			result.ImageOutputSizes = imageCounter.Sizes()
			result.BillingModel = imageBillingModel
		}
		return result
	}

	scanner := bufio.NewScanner(resp.Body)
	maxLineSize := defaultMaxLineSize
	if s.cfg != nil && s.cfg.Gateway.MaxLineSize > 0 {
		maxLineSize = s.cfg.Gateway.MaxLineSize
	}
	scanBuf := getSSEScannerBuf64K()
	scanner.Buffer(scanBuf[:0], maxLineSize)
	defer putSSEScannerBuf64K(scanBuf)
	emitFailedTerminal := func() {
		if !wroteDownstream || clientDisconnected {
			return
		}
		if err := writeClientMessage(createdAtStamper.Failed(nil, false)); err != nil {
			if isOpenAIWSClientDisconnectError(err) {
				clientDisconnected = true
				return
			}
			return
		}
		wroteDownstream = true
	}

	for scanner.Scan() {
		line := scanner.Text()
		data, ok := extractOpenAISSEDataLine(line)
		if !ok {
			continue
		}
		trimmedData := strings.TrimSpace(data)
		if trimmedData == "" {
			continue
		}
		if trimmedData == "[DONE]" {
			sawDone = true
			continue
		}

		originalUpstreamMessage := []byte(trimmedData)
		if normalized, changed := normalizeCompletedImageGenerationStatus(originalUpstreamMessage); changed {
			originalUpstreamMessage = normalized
		}
		originalEventType, eventResponseID, _ := parseOpenAIWSEventEnvelope(originalUpstreamMessage)
		if observer := upstreamResponseModelObserverFromContext(c); observer != nil {
			observer.ObserveOpenAI(originalUpstreamMessage, originalEventType)
		}
		createdAtStamper.Observe(originalUpstreamMessage, originalEventType)
		upstreamMessage, eventType, _ := normalizeOpenAIWSUpstreamEventForSafety(originalUpstreamMessage, originalEventType)
		if responseID == "" && eventResponseID != "" {
			responseID = eventResponseID
		}
		if eventType != "" {
			eventCount++
			if firstEventType == "" {
				firstEventType = eventType
			}
			lastEventType = eventType
		}
		if isOpenAIWSTokenEvent(eventType) {
			tokenEventCount++
			if firstTokenMs == nil {
				ms := int(time.Since(turnStart).Milliseconds())
				firstTokenMs = &ms
			}
		}
		if openAIWSEventShouldParseUsage(originalEventType) {
			parseOpenAIWSResponseUsageFromCompletedEvent(originalUpstreamMessage, &usage)
		}
		imageCounter.AddSSEData(upstreamMessage)
		if eventType == "error" || eventType == "response.failed" {
			decision := s.handleOpenAICyberPolicyEvent(c, account, false, resp.Header.Get("x-request-id"), originalUpstreamMessage, body)
			cyberBlocked = decision.Matched
		}

		if needModelReplace && len(mappedModelBytes) > 0 && openAIWSEventMayContainModel(eventType) && strings.Contains(trimmedData, mappedModel) {
			upstreamMessage = replaceOpenAIWSMessageModel(upstreamMessage, mappedModel, originalModel)
		}
		if s.toolCorrector != nil && openAIWSEventMayContainToolCalls(eventType) && openAIWSMessageLikelyContainsToolCalls(upstreamMessage) {
			if corrected, changed := s.toolCorrector.CorrectToolCallsInSSEBytes(upstreamMessage); changed {
				upstreamMessage = corrected
			}
		}
		replayCollector.AddEvent(eventType, upstreamMessage)
		clientMessage := sanitizeOpenAIWSErrorEventForClient(upstreamMessage, eventType, wroteDownstream)
		clientMessage = createdAtStamper.StampForClient(clientMessage, eventType, originalEventType, originalUpstreamMessage)

		if eventType == "error" {
			errCodeRaw, errTypeRaw, errMsgRaw := parseOpenAIWSErrorEventFields(originalUpstreamMessage)
			if reason, _ := classifyOpenAIWSErrorEventFromRaw(errCodeRaw, errTypeRaw, errMsgRaw); reason == openAIWSFallbackReasonInvalidEncryptedContent {
				s.markOpenAIWSInvalidEncryptedContentLineageFromPayload(c, body, "ingress_ws_http_bridge_invalid_encrypted_lineage_mark", account.ID, turn)
			}
			s.persistOpenAIWSRateLimitSignal(ctx, account, resp.Header, originalUpstreamMessage, errCodeRaw, errTypeRaw, errMsgRaw)
			errMessage := sanitizeUpstreamErrorMessage(strings.TrimSpace(errMsgRaw))
			if errMessage == "" {
				errMessage = "upstream error event"
			}
			statusCode := openAIWSErrorHTTPStatusFromRaw(errCodeRaw, errTypeRaw)
			if turn == 1 && !wroteDownstream && s.shouldFailoverOpenAIAccountResponse(ctx, account, statusCode, errMessage, originalUpstreamMessage) {
				if account.Platform == PlatformGrok {
					s.handleGrokAccountUpstreamError(ctx, account, statusCode, resp.Header, originalUpstreamMessage)
				} else {
					_ = s.handleOpenAIAccountUpstreamError(ctx, account, statusCode, resp.Header, originalUpstreamMessage, originalModel)
				}
				decision := s.classifyOpenAIPoolFailover(ctx, account, statusCode, errMessage, originalUpstreamMessage)
				return nil, &UpstreamFailoverError{
					StatusCode:             statusCode,
					ResponseBody:           originalUpstreamMessage,
					ResponseHeaders:        resp.Header.Clone(),
					Message:                errMessage,
					RetryableOnSameAccount: decision.RetryableOnSameAccount,
					RetryRuleKey:           decision.RetryRuleKey,
					RetryRuleLimit:         decision.RetryRuleLimit,
					SkipPoolSoftCooldown:   decision.SkipSoftCooldown,
				}
			}
		}

		if !clientDisconnected {
			if err := writeClientMessage(clientMessage); err != nil {
				if isOpenAIWSClientDisconnectError(err) {
					clientDisconnected = true
					closeStatus, closeReason := summarizeOpenAIWSReadCloseError(err)
					logOpenAIWSModeInfo(
						"ingress_ws_http_bridge_client_disconnected_drain account_id=%d turn=%d close_status=%s close_reason=%s",
						account.ID,
						turn,
						closeStatus,
						truncateOpenAIWSLogValue(closeReason, openAIWSHeaderValueMaxLen),
					)
				} else {
					return nil, wrapOpenAIWSIngressTurnError(
						"write_client",
						fmt.Errorf("write client websocket event: %w", err),
						wroteDownstream,
					)
				}
			} else {
				wroteDownstream = true
			}
		}

		if eventType == "error" {
			_, _, errMsgRaw := parseOpenAIWSErrorEventFields(originalUpstreamMessage)
			errMessage := sanitizeUpstreamErrorMessage(strings.TrimSpace(errMsgRaw))
			if errMessage == "" {
				errMessage = "upstream error event"
			}
			return resultWithUsage(), errors.New(errMessage)
		}
		if isOpenAIWSTerminalEvent(eventType) {
			terminalEventType = eventType
			terminalEventCount++
			firstTokenMsValue := -1
			if firstTokenMs != nil {
				firstTokenMsValue = *firstTokenMs
			}
			logOpenAIWSModeInfo(
				"ingress_ws_http_bridge_turn_completed account_id=%d turn=%d response_id=%s payload_bytes=%d duration_ms=%d events=%d token_events=%d terminal_events=%d first_event=%s last_event=%s first_token_ms=%d client_disconnected=%v",
				account.ID,
				turn,
				truncateOpenAIWSLogValue(responseID, openAIWSIDValueMaxLen),
				payloadBytes,
				time.Since(turnStart).Milliseconds(),
				eventCount,
				tokenEventCount,
				terminalEventCount,
				truncateOpenAIWSLogValue(firstEventType, openAIWSLogValueMaxLen),
				truncateOpenAIWSLogValue(lastEventType, openAIWSLogValueMaxLen),
				firstTokenMsValue,
				clientDisconnected,
			)
			if eventType == "response.failed" {
				return resultWithUsage(), errors.New("upstream response failed")
			}
			return resultWithUsage(), nil
		}
	}
	if err := scanner.Err(); err != nil {
		streamErr := fmt.Errorf("read upstream http bridge stream: %w", err)
		if turn == 1 && !wroteDownstream {
			return nil, s.handleOpenAIUpstreamTransportError(ctx, c, account, streamErr, true)
		}
		emitFailedTerminal()
		return resultWithUsage(), streamErr
	}
	terminalErr := errors.New("upstream http bridge stream ended before terminal event")
	if sawDone {
		terminalErr = errors.New("upstream http bridge stream sent [DONE] before terminal event")
	}
	if turn == 1 && !wroteDownstream {
		return nil, s.handleOpenAIUpstreamTransportError(ctx, c, account, terminalErr, true)
	}
	emitFailedTerminal()
	return resultWithUsage(), terminalErr
}

func resolveGrokWSCacheIdentity(c *gin.Context, account *Account, seedPayload, currentPayload []byte, originalModel string) (string, error) {
	body, err := prepareOpenAIWSHTTPBridgeBody(seedPayload)
	if err != nil {
		return "", err
	}
	upstreamModel := resolveGrokWSUpstreamModel(account, currentPayload, originalModel)
	return resolveGrokCacheIdentity(c, body, "", upstreamModel), nil
}

func resolveGrokWSUpstreamModel(account *Account, body []byte, originalModel string) string {
	upstreamModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	originalModel = strings.TrimSpace(originalModel)
	if account != nil && originalModel != "" && (upstreamModel == "" || upstreamModel == originalModel) {
		if mappedModel := normalizeOpenAIModelForUpstream(account, account.GetMappedModel(originalModel)); mappedModel != "" {
			upstreamModel = mappedModel
		}
	}
	if upstreamModel == "" {
		upstreamModel = "grok-4.3"
	}
	return upstreamModel
}

// compactOpenAIWSHTTPBridgeAdditionalToolsIDs gives a WebSocket frame that the
// HTTP bridge forwards upstream over HTTP the same additional_tools id
// compaction an OAuth HTTP request gets in
// normalizeOpenAIResponsesCompatibilityBodyWithOptions. WebSocket frames keep
// the client's ids; once bridged, the frame is an HTTP request again.
func compactOpenAIWSHTTPBridgeAdditionalToolsIDs(account *Account, body []byte) ([]byte, error) {
	if account == nil || !account.IsOpenAI() || !account.IsOpenAIOAuthLike() {
		return body, nil
	}
	next, changed, err := normalizeCodexAdditionalToolsIDsBody(body)
	if err != nil {
		return body, err
	}
	if !changed {
		return body, nil
	}
	return next, nil
}
