package service

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func buildGeminiAIStudioInteractionsURL(baseURL string) (string, error) {
	base, query := splitRelayEndpoint(strings.TrimSpace(baseURL))
	trimmedBase := strings.TrimRight(base, "/")
	if trimmedBase == "" {
		return "", errors.New("gemini base url is required")
	}
	const path = "/v1beta/interactions"
	if strings.HasSuffix(trimmedBase, path) {
		return trimmedBase + query, nil
	}
	return strings.TrimSuffix(trimmedBase, "/v1beta") + path + query, nil
}

func buildVertexGeminiInteractionsURL(account *Account, model string) (string, error) {
	if account.IsVertexAPIKey() && account.VertexProjectID() == "" {
		return fmt.Sprintf("https://%s/v1/interactions", vertexAPIHost("global")), nil
	}
	projectID := strings.TrimSpace(account.VertexProjectID())
	if projectID == "" {
		return "", errors.New("vertex project_id is required")
	}
	location := strings.TrimSpace(vertexGeminiRequestLocation(account, model, ""))
	if location == "" {
		location = vertexDefaultLocation
	}
	if !vertexLocationPattern.MatchString(location) {
		return "", fmt.Errorf("invalid vertex location: %s", location)
	}
	host := vertexAPIHost(location)
	return fmt.Sprintf(
		"https://%s/v1/projects/%s/locations/%s/interactions",
		host,
		url.PathEscape(projectID),
		url.PathEscape(location),
	), nil
}

func IsGeminiInteractionsSupportedAccount(account *Account) bool {
	if account == nil || account.Platform != PlatformGemini {
		return false
	}
	switch account.Type {
	case AccountTypeAPIKey, AccountTypeServiceAccount:
		return true
	case AccountTypeOAuth:
		return !account.IsGeminiCodeAssist() && strings.TrimSpace(account.GetCredential("project_id")) == ""
	default:
		return false
	}
}

// Only an explicit refusal before creation can be retried. Some relays
// return a quota error alongside an interaction that is already running.
func geminiInteractionRejected(status int, body []byte) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
	default:
		return false
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() || root.Get("interaction").IsObject() || isTopLevelInteractionObject(body) ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(root.Get("event_type").String())), "interaction.") ||
		root.Get("outputs").IsArray() || root.Get("steps").IsArray() {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(root.Get("status").String())) {
	case "in_progress", "queued", "completed", "requires_action", "cancelled", "canceled":
		return false
	}
	rejection := root.Get("error")
	return rejection.IsObject() || (rejection.Type == gjson.String && strings.TrimSpace(rejection.Str) != "") ||
		root.Get("code").Int() == int64(status) || strings.TrimSpace(root.Get("message").Str) != ""
}

func isInteractionPartEvent(event string) bool {
	return strings.HasPrefix(event, "step.") || strings.HasPrefix(event, "content.")
}

func extractGeminiInteractionIDFromPayload(payload []byte) string {
	// The envelope's id may identify an event, not the conversation.
	value := gjson.GetBytes(payload, "interaction.id")
	if !value.Exists() && !gjson.GetBytes(payload, "interaction").IsObject() && isTopLevelInteractionObject(payload) {
		value = gjson.GetBytes(payload, "id")
	}
	if value.Type != gjson.String || len(value.Str) > 512 || value.Str != strings.TrimSpace(value.Str) {
		return ""
	}
	return value.Str
}

func isTopLevelInteractionObject(rawBytes []byte) bool {
	if !gjson.ValidBytes(rawBytes) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(gjson.GetBytes(rawBytes, "object").String()), "interaction") {
		return true
	}
	return !gjson.GetBytes(rawBytes, "event_type").Exists() && gjson.GetBytes(rawBytes, "id").Type == gjson.String
}

func isGeminiInteractionEmptyResponseBody(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return true
	}
	if !gjson.ValidBytes(trimmed) {
		return false
	}
	parsed := gjson.ParseBytes(trimmed)
	if !parsed.IsObject() {
		return false
	}
	hasKeys := false
	parsed.ForEach(func(_, _ gjson.Result) bool {
		hasKeys = true
		return false
	})
	return !hasKeys
}

func hasExplicitTextOnlyInteractionOutput(payload []byte, usage *ClaudeUsage) bool {
	if usage != nil && usage.ImageOutputTokens > 0 {
		return false
	}
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return false
	}
	root := gjson.ParseBytes(payload)
	if interaction := root.Get("interaction"); interaction.IsObject() {
		root = interaction
	}
	if outputs := root.Get("outputs"); outputs.IsArray() && len(outputs.Array()) > 0 {
		return countGeminiInteractionImageOutputs(payload) == 0
	}
	if steps := root.Get("steps"); steps.IsArray() && len(steps.Array()) > 0 {
		hasModelStepOutput := false
		steps.ForEach(func(_, step gjson.Result) bool {
			if strings.EqualFold(strings.TrimSpace(step.Get("type").String()), "thought") {
				return true
			}
			if (step.Get("outputs").IsArray() && len(step.Get("outputs").Array()) > 0) ||
				(step.Get("content").IsArray() && len(step.Get("content").Array()) > 0) {
				hasModelStepOutput = true
				return false
			}
			return true
		})
		if hasModelStepOutput {
			return countGeminiInteractionImageOutputs(payload) == 0
		}
	}
	return false
}

func detectGeminiInteractionFailureSignal(payload []byte) (geminiResponseSignal, bool) {
	payload = bytes.TrimSpace(payload)
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return geminiResponseSignal{}, false
	}
	root := gjson.ParseBytes(payload)
	eventType := strings.ToLower(strings.TrimSpace(root.Get("event_type").String()))
	interaction := root
	if nested := root.Get("interaction"); nested.IsObject() {
		interaction = nested
	}
	status := strings.ToLower(strings.TrimSpace(interaction.Get("status").String()))

	errObj := root.Get("error")
	if !errObj.IsObject() {
		errObj = interaction.Get("error")
	}

	isFailureEvent := errObj.IsObject() ||
		eventType == "error" ||
		eventType == "interaction.failed" ||
		status == "failed" ||
		status == "cancelled" ||
		status == "canceled"
	if !isFailureEvent {
		return detectGeminiResponseSignal(payload)
	}

	rawCode := ""
	httpStatus := 0
	message := ""
	if errObj.IsObject() {
		if codeField := errObj.Get("code"); codeField.Type == gjson.Number {
			if n := int(codeField.Int()); n >= 400 && n <= 599 {
				httpStatus = n
			}
		} else if codeField.Type == gjson.String {
			rawCode = strings.TrimSpace(codeField.String())
		}
		if rawStatus := strings.TrimSpace(errObj.Get("status").String()); rawStatus != "" {
			if rawCode == "" {
				rawCode = rawStatus
			}
			if httpStatus == 0 {
				httpStatus = geminiGoogleStatusToHTTPStatus(strings.ToUpper(rawStatus))
			}
		}
		message = strings.TrimSpace(errObj.Get("message").String())
	}
	if message == "" {
		for _, path := range []string{"status_details.message", "failure_reason", "message"} {
			if m := strings.TrimSpace(interaction.Get(path).String()); m != "" {
				message = m
				break
			}
		}
	}
	if message == "" {
		if status == "cancelled" || status == "canceled" {
			message = "Gemini interaction was cancelled"
		} else {
			message = "Gemini interaction failed"
		}
	}
	upperCode := strings.ToUpper(strings.TrimSpace(rawCode))
	switch upperCode {
	case "INVALID_REQUEST", "INVALID_REQUEST_ERROR", "INVALID_ARGUMENT", "FAILED_PRECONDITION", "OUT_OF_RANGE",
		"SAFETY", "IMAGE_SAFETY", "PROHIBITED_CONTENT", "IMAGE_PROHIBITED_CONTENT", "CONTENT_FILTER", "BLOCKLIST", "RECITATION":
		reason := upperCode
		return geminiResponseSignal{
			Kind:    geminiSignalContentFilter,
			Reason:  reason,
			Message: message,
			Status:  http.StatusBadRequest,
		}, true
	}
	if status == "cancelled" || status == "canceled" {
		return geminiResponseSignal{
			Kind:    geminiSignalContentFilter,
			Reason:  "CANCELLED",
			Message: message,
			Status:  http.StatusBadRequest,
		}, true
	}
	if httpStatus == 0 {
		switch upperCode {
		case "RESOURCE_EXHAUSTED", "RATE_LIMIT_EXCEEDED", "RATE_LIMIT":
			httpStatus = http.StatusTooManyRequests
		case "UNAUTHENTICATED":
			httpStatus = http.StatusUnauthorized
		case "PERMISSION_DENIED":
			httpStatus = http.StatusForbidden
		case "NOT_FOUND":
			httpStatus = http.StatusNotFound
		case "UNAVAILABLE", "OVERLOADED":
			httpStatus = http.StatusServiceUnavailable
		case "DEADLINE_EXCEEDED":
			httpStatus = http.StatusGatewayTimeout
		default:
			httpStatus = http.StatusBadGateway
		}
	}
	reason := upperCode
	if reason == "" {
		reason = "INTERACTION_FAILED"
	}
	return geminiResponseSignal{
		Kind:    geminiSignalError,
		Reason:  reason,
		Message: message,
		Status:  httpStatus,
		Detail:  truncateString(string(payload), 2048),
	}, true
}

func countGeminiImageOutputs(payload []byte) int {
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return 0
	}
	count := 0
	gjson.GetBytes(payload, "candidates").ForEach(func(_, candidate gjson.Result) bool {
		rasterCount := 0
		svgCount := 0
		// Borrow substrings only for this candidate. Ordinary inline outputs
		// need no additional image-sized copy.
		type pairKey struct{ mime, data string }
		var pairs map[pairKey]int
		candidate.Get("content.parts").ForEach(func(_, part gjson.Result) bool {
			if part.Get("thought").Bool() {
				return true
			}
			kind, mime, content, file := geminiPartImageInfo(part)
			if kind != geminiImagePartNone {
				if value, ok := geminiImageIdentity(mime, content, file); ok {
					if pairs == nil {
						pairs = make(map[pairKey]int)
					}
					key := pairKey{mime, value}
					if len(pairs) < geminiImageObservationLimit || pairs[key] != 0 {
						sign := 1
						if file {
							sign = -1
						}
						mirror := pairs[key]*sign < 0
						pairs[key] += sign
						if mirror {
							return true
						}
					}
				}
			}
			switch kind {
			case geminiImagePartRaster:
				rasterCount++
			case geminiImagePartSVG:
				svgCount++
			}
			return true
		})
		count += max(rasterCount, svgCount)
		return true
	})
	return count
}

type geminiImagePartKind uint8

const (
	geminiImagePartNone geminiImagePartKind = iota
	geminiImagePartRaster
	geminiImagePartSVG
)

func geminiPartImageKind(part gjson.Result) geminiImagePartKind {
	kind, _, _, _ := geminiPartImageInfo(part)
	return kind
}
func geminiPartImageInfo(part gjson.Result) (geminiImagePartKind, string, string, bool) {
	for _, key := range []string{"inlineData", "inline_data", "fileData", "file_data"} {
		image := part.Get(key)
		mimeType := image.Get("mimeType")
		if !mimeType.Exists() {
			mimeType = image.Get("mime_type")
		}
		normalizedMIME := geminiImageMediaType(mimeType.String())
		kind := geminiImageKindForMIME(normalizedMIME)
		if kind == geminiImagePartNone {
			continue
		}
		data := image.Get("data")
		if key == "fileData" || key == "file_data" {
			data = image.Get("fileUri")
			if !data.Exists() {
				data = image.Get("file_uri")
			}
		}
		// 只认带有实际数据或 URI 的图片 part；同一个 part 最多计费一次。
		if data.Type == gjson.String && strings.TrimSpace(data.String()) != "" {
			return kind, normalizedMIME, data.Str, key == "fileData" || key == "file_data"
		}
	}
	return geminiImagePartNone, "", "", false
}

func geminiImageMediaType(value string) string {
	media, _, _ := strings.Cut(value, ";")
	return strings.ToLower(strings.TrimSpace(media))
}

func geminiImageKindForMIME(mimeType string) geminiImagePartKind {
	if isGeminiInlineImageMIMEType(mimeType) {
		return geminiImagePartRaster
	}
	if mimeType == "image/svg+xml" {
		return geminiImagePartSVG
	}
	return geminiImagePartNone
}

type interactionStreamImageTracker struct {
	stepTypes     map[int]string
	deltaSteps    map[int]geminiCandidateImages
	deltaParts    int
	deltaCount    int
	snapshotMax   int
	seenDeltaKeys map[string]struct{}
}

func newInteractionStreamImageTracker() *interactionStreamImageTracker {
	return &interactionStreamImageTracker{
		stepTypes:     make(map[int]string),
		deltaSteps:    make(map[int]geminiCandidateImages),
		seenDeltaKeys: make(map[string]struct{}),
	}
}

func (t *interactionStreamImageTracker) Observe(payload []byte) int {
	return t.observeEvent(payload, "")
}

func (t *interactionStreamImageTracker) observeEvent(payload []byte, event string) int {
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return 0
	}
	root := gjson.ParseBytes(payload)

	// Track step types announced by step.start / content.start frames.
	if step := root.Get("step"); step.IsObject() {
		stepType := strings.ToLower(strings.TrimSpace(step.Get("type").String()))
		if stepType != "" && len(stepType) <= 64 && len(t.stepTypes) < geminiImageObservationLimit {
			idx := int(root.Get("index").Int())
			if step.Get("index").Exists() {
				idx = int(step.Get("index").Int())
			}
			t.stepTypes[idx] = strings.Clone(stepType)
		}
	}
	if content := root.Get("content"); content.IsObject() {
		contentType := strings.ToLower(strings.TrimSpace(content.Get("type").String()))
		if contentType != "" && len(contentType) <= 64 && len(t.stepTypes) < geminiImageObservationLimit && root.Get("index").Exists() {
			idx := int(root.Get("index").Int())
			// A nested image does not turn a thought step into a model output.
			if t.stepTypes[idx] != "thought" {
				t.stepTypes[idx] = strings.Clone(contentType)
			}
		}
	}

	// Count complete snapshot frames (e.g. interaction.completed).
	if snap := countGeminiInteractionImageOutputs(payload); snap > t.snapshotMax {
		t.snapshotMax = snap
	}

	// Accumulate non-thought incremental image deltas when final frames omit outputs.
	if delta := root.Get("delta"); delta.IsObject() {
		idx := -1
		if root.Get("index").Exists() {
			idx = int(root.Get("index").Int())
		}
		if idx >= 0 && t.stepTypes[idx] == "thought" {
			return max(t.snapshotMax, t.deltaCount)
		}
		kind := interactionOutputImageKind(delta)
		if kind != geminiImagePartNone {
			dedupKey := ""
			if idx >= 0 {
				contentIdx := -1
				if root.Get("content_index").Exists() {
					contentIdx = int(root.Get("content_index").Int())
				} else if root.Get("output_index").Exists() {
					contentIdx = int(root.Get("output_index").Int())
				}
				if contentIdx >= 0 {
					dedupKey = fmt.Sprintf("%d:%d:%d", idx, contentIdx, kind)
				}
			}
			// Without an output position, deduplicate only explicit event IDs.
			// Identical layers with distinct IDs are separate generated images.
			if dedupKey == "" && (isInteractionPartEvent(event) || isInteractionPartEvent(root.Get("event_type").String())) {
				if id := root.Get("id"); id.Type == gjson.String && len(id.Str) > 0 && len(id.Str) <= 512 {
					dedupKey = fmt.Sprintf("event:%d:%d:%s", idx, kind, id.Str)
				}
			}
			alreadySeen := false
			if dedupKey != "" {
				if _, exists := t.seenDeltaKeys[dedupKey]; exists || len(t.seenDeltaKeys) >= geminiImageObservationLimit {
					alreadySeen = true
				} else {
					t.seenDeltaKeys[dedupKey] = struct{}{}
				}
			}
			if !alreadySeen && t.deltaParts < geminiImageObservationLimit {
				// As in a complete steps[] snapshot, only pair an SVG with a
				// preview in the same step. Independent steps can mix formats.
				t.deltaParts++
				counts := t.deltaSteps[idx]
				before := max(counts.raster, counts.svg)
				if kind == geminiImagePartRaster {
					counts.raster++
				} else {
					counts.svg++
				}
				t.deltaCount += max(counts.raster, counts.svg) - before
				t.deltaSteps[idx] = counts
			}
		}
	}

	return max(t.snapshotMax, t.deltaCount)
}

// countGeminiInteractionImageOutputs counts billable image outputs in Interactions API
// responses (top-level outputs, or steps[].outputs when top-level outputs is absent),
// skipping thought blocks and counting SVG + preview pairs without double-charging.
func countGeminiInteractionImageOutputs(payload []byte) int {
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return 0
	}
	root := gjson.ParseBytes(payload)
	if interaction := root.Get("interaction"); interaction.IsObject() {
		root = interaction
	}

	countList := func(outputs gjson.Result) int {
		rasterCount := 0
		svgCount := 0
		outputs.ForEach(func(_, item gjson.Result) bool {
			switch interactionOutputImageKind(item) {
			case geminiImagePartRaster:
				rasterCount++
			case geminiImagePartSVG:
				svgCount++
			}
			return true
		})
		return max(rasterCount, svgCount)
	}

	if outputs := root.Get("outputs"); outputs.IsArray() && len(outputs.Array()) > 0 {
		return countList(outputs)
	}
	if steps := root.Get("steps"); steps.IsArray() {
		total := 0
		steps.ForEach(func(_, step gjson.Result) bool {
			if strings.EqualFold(strings.TrimSpace(step.Get("type").String()), "thought") {
				return true
			}
			if outputs := step.Get("outputs"); outputs.IsArray() && len(outputs.Array()) > 0 {
				total += countList(outputs)
				return true
			}
			if content := step.Get("content"); content.IsArray() && len(content.Array()) > 0 {
				total += countList(content)
			}
			return true
		})
		if total > 0 {
			return total
		}
	}
	return countGeminiImageOutputs(payload)
}

func interactionOutputImageKind(item gjson.Result) geminiImagePartKind {
	if !item.IsObject() {
		return geminiImagePartNone
	}
	itemType := strings.ToLower(strings.TrimSpace(item.Get("type").String()))
	if itemType == "thought" || item.Get("thought").Bool() {
		return geminiImagePartNone
	}
	mimeType := item.Get("mime_type")
	if !mimeType.Exists() {
		mimeType = item.Get("mimeType")
	}
	normalizedMIME := geminiImageMediaType(mimeType.String())
	kind := geminiImageKindForMIME(normalizedMIME)
	if kind == geminiImagePartNone && itemType == "image" {
		kind = geminiImagePartRaster
	}
	if kind == geminiImagePartNone {
		return geminiImagePartNone
	}
	for _, field := range []string{"data", "uri", "url", "file_uri", "fileUri"} {
		val := item.Get(field)
		if val.Type == gjson.String && strings.TrimSpace(val.String()) != "" {
			return kind
		}
	}
	return geminiImagePartNone
}

type geminiInteractionRouteKey struct{}

// WithGeminiInteractionRoute scopes pricing to the explicit Gemini target.
// Usage workers start from a separate context and must restore this scope.
func WithGeminiInteractionRoute(ctx context.Context) context.Context {
	return context.WithValue(WithResolvedTargetPlatform(ctx, PlatformGemini), geminiInteractionRouteKey{}, true)
}

const GeminiInteractionIDKey = "gemini.completed.interaction"

func (s *GeminiMessagesCompatService) ForwardInteractions(ctx context.Context, c *gin.Context, account *Account, model string, stream bool, body []byte) (*ForwardResult, error) {
	if !IsGeminiInteractionsSupportedAccount(account) {
		return nil, s.writeGoogleError(c, 400, "Unsupported interaction account")
	}
	c.Set(GeminiInteractionIDKey, "")
	beginUpstreamResponseModelObservation(c).beginTurn()
	result, err := s.ForwardNative(ctx, c, account, model, "interactions", stream, body)
	if result != nil {
		result.UpstreamResponseModel = observedUpstreamResponseModel(c)
		result.UpstreamResponseModelConflict = observedUpstreamResponseModelConflict(c)
	}
	return result, err
}

func (s *GeminiMessagesCompatService) readInteraction(c *gin.Context, resp *http.Response, stream bool, start time.Time) (*geminiNativeStreamResult, error) {
	r := &geminiNativeStreamResult{usage: &ClaudeUsage{}}
	tracker := newInteractionStreamImageTracker()
	var snap geminiUsageSnapshot
	done := false
	id := ""
	failureStatus := http.StatusBadGateway
	models := beginUpstreamResponseModelObservation(c)
	observe := func(raw []byte, eventName string) bool {
		if !gjson.ValidBytes(raw) || !gjson.ParseBytes(raw).IsObject() {
			return false
		}
		observeGeminiQueries(c, raw)
		if u := snap.observeInteraction(raw); u != nil {
			r.usage = u
		}
		if count := tracker.observeEvent(raw, eventName); count > 0 {
			c.Set(geminiObservedImageCountKey, count)
		}
		event := strings.ToLower(strings.TrimSpace(gjson.GetBytes(raw, "event_type").String()))
		status := ""
		// The SSE event name can carry the only indication that id/status
		// belongs to an intermediate step rather than to the interaction.
		if !isInteractionPartEvent(eventName) && !isInteractionPartEvent(event) {
			if v := extractGeminiInteractionIDFromPayload(raw); v != "" {
				id = strings.Clone(v)
			}
			status = strings.ToLower(strings.TrimSpace(gjson.GetBytes(raw, "interaction.status").String()))
			if status == "" {
				status = strings.ToLower(strings.TrimSpace(gjson.GetBytes(raw, "status").String()))
			}
			if event == "interaction.completed" || event == "interaction.complete" || status == "completed" || eventName == "interaction.completed" || eventName == "interaction.complete" {
				done = true
			}
			models.Observe(firstTrimmedGJSONModel(gjson.GetBytes(raw, "interaction.model"), gjson.GetBytes(raw, "model")), done || !stream)
		}
		if status == "cancelled" || status == "canceled" || event == "interaction.cancelled" || event == "interaction.canceled" ||
			eventName == "interaction.cancelled" || eventName == "interaction.canceled" {
			r.neutralOutcome = true
			r.failedOutcome = false
			done = true
		} else if sig, failed := detectGeminiInteractionFailureSignal(raw); failed {
			r.failedOutcome = true
			if sig.Status == http.StatusBadRequest {
				failureStatus = http.StatusBadRequest
				r.neutralOutcome = true
			}
			sig.Message, sig.Detail = "Interaction did not complete", ""
			s.markGeminiResponseSignal(c, nil, sig, stream, "")
		}
		if r.firstTokenMs == nil && stream {
			ms := int(time.Since(start).Milliseconds())
			r.firstTokenMs = &ms
		}
		return true
	}
	responseheaders.WriteFilteredHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	if !stream {
		data, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
		if err != nil {
			return nil, err
		}
		if !observe(data, "") {
			return nil, s.writeGoogleError(c, 502, "Invalid interaction response")
		}
		if isGeminiInteractionEmptyResponseBody(data) && !r.neutralOutcome {
			r.failedOutcome = true
		}
		if r.failedOutcome || r.neutralOutcome {
			_ = s.writeGoogleError(c, failureStatus, "Interaction did not complete")
		} else {
			c.Data(resp.StatusCode, "application/json", data)
		}
	} else {
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		scan := bufio.NewScanner(resp.Body)
		limit := int(min(resolveUpstreamResponseReadLimit(s.cfg), int64(64<<20)))
		scan.Buffer(make([]byte, min(32*1024, limit)), limit)
		// An SSE event may span several data lines. Classify before committing
		// any of it, so a failed first event can still use a normal HTTP error.
		var frame, payload []byte
		var event string
		for {
			scanned := scan.Scan()
			if !scanned && (scan.Err() != nil || len(frame) == 0) {
				break
			}
			// Some upstreams end with a single newline after the final data
			// line. Only accept a complete JSON event at clean EOF.
			var line []byte
			if scanned {
				line = scan.Bytes()
			}
			if len(line) > 0 {
				if len(line)+len(frame)+1 > limit {
					r.failedOutcome = true
					break
				}
				field, value, _ := bytes.Cut(line, []byte(":"))
				value = bytes.TrimPrefix(value, []byte(" "))
				switch string(field) {
				case "event":
					if len(value) > 64 || bytes.IndexFunc(value, func(r rune) bool {
						return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-')
					}) >= 0 {
						r.failedOutcome = true
					}
					if r.failedOutcome {
						break
					}
					event = string(value)
				case "data":
					payload = append(payload, value...)
					payload = append(payload, '\n')
				default:
					continue
				}
				if r.failedOutcome {
					break
				}
				frame = append(frame, line...)
				frame = append(frame, '\n')
				continue
			}
			data := bytes.TrimSpace(payload)
			if len(data) == 0 {
				if event == "interaction.cancelled" || event == "interaction.canceled" {
					r.neutralOutcome = true
					break
				}
				if event == "error" || event == "interaction.failed" {
					r.failedOutcome = true
					break
				}
				frame, payload, event = frame[:0], payload[:0], ""
				continue
			}
			if bytes.Equal(data, []byte("[DONE]")) {
				break
			}
			if !observe(data, event) || event == "error" || event == "interaction.failed" {
				r.failedOutcome = true
			}
			if r.failedOutcome || r.neutralOutcome {
				break
			}
			if !scanned && !done {
				r.failedOutcome = true
				break
			}
			if !r.clientDisconnect {
				if _, err := c.Writer.Write(append(frame, '\n')); err != nil {
					r.clientDisconnect = true
				} else {
					c.Writer.Flush()
				}
			}
			if done {
				break
			}
			frame, payload, event = frame[:0], payload[:0], ""
			if cap(frame) > 128<<10 {
				frame = nil
			}
			if cap(payload) > 128<<10 {
				payload = nil
			}
		}
		if !r.clientDisconnect && !r.neutralOutcome && !done {
			r.failedOutcome = true
		}
		if (r.failedOutcome || r.neutralOutcome) && !r.clientDisconnect {
			if !c.Writer.Written() {
				c.Header("Content-Type", "application/json; charset=utf-8")
				_ = s.writeGoogleError(c, failureStatus, "Interaction did not complete")
			} else {
				_, _ = c.Writer.WriteString("event: error\ndata: {\"event_type\":\"error\",\"error\":{\"message\":\"Interaction did not complete\"}}\n\n")
				c.Writer.Flush()
			}
		}
	}
	if !r.failedOutcome && !r.neutralOutcome && !r.clientDisconnect && id != "" {
		c.Set(GeminiInteractionIDKey, id)
	}
	return r, nil
}

func geminiNativeActionURL(base, model, action string, stream bool) (string, error) {
	if action == "interactions" {
		return buildGeminiAIStudioInteractionsURL(base)
	}
	return buildGeminiAIStudioModelActionURL(base, model, action, stream)
}

func vertexNativeActionURL(account *Account, model, action string, stream bool) (string, error) {
	if action == "interactions" {
		return buildVertexGeminiInteractionsURL(account, model)
	}
	return buildVertexGeminiAccountURL(account, model, action, stream)
}
