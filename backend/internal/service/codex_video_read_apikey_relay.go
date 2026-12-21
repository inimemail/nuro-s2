package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const openAIVideoAPIKeyFilesPurpose = "user_data"
const maxOpenAIAPIKeyFileIDLen = 256

var videoRelayCleanupFailures atomic.Uint64

type videoRelayAdmission struct{}

func WithVideoRelayAdmission(ctx context.Context, decision *ContentModerationDecision) context.Context {
	return context.WithValue(ctx, videoRelayAdmission{}, VideoRelayReviewAllowed(decision))
}

func (s *OpenAIGatewayService) resolveOpenAIAPIKeyVideoReadURLs(account *Account) (filesURL, responsesURL string, err error) {
	if account == nil || account.Type != AccountTypeAPIKey {
		return "", "", errors.New("account must be an OpenAI API key account")
	}
	baseURL := strings.TrimSpace(account.GetOpenAIBaseURL())
	if baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	validatedURL, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return "", "", err
	}
	base, _ := splitRelayEndpoint(validatedURL)
	// The validator trims trailing slashes, even when part of a query value.
	_, query := splitRelayEndpoint(baseURL)
	return buildOpenAIFilesURL(base) + query, buildOpenAIResponsesURLForPlatform(account.Platform, base) + query, nil
}

func isValidUpstreamVideoFileID(id string) bool {
	if len(id) == 0 || len(id) > maxOpenAIAPIKeyFileIDLen {
		return false
	}
	if id == "." || id == ".." || strings.Contains(id, "..") {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c <= 0x20 || c >= 0x7f {
			return false
		}
		switch c {
		case '/', '\\', '?', '#', '%':
			return false
		}
	}
	return true
}

func sanitizeMultipartHeaderFilename(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	buf := make([]byte, 0, len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x20 || c == 0x7f || c == '"' || c == '\\' {
			continue
		}
		buf = append(buf, c)
	}
	cleaned := strings.TrimSpace(string(buf))
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return "video.mp4"
	}
	return cleaned
}

func buildZeroCopyVideoMultipartBody(filename string, videoData []byte) (contentType string, contentLength int64, openBody func() io.ReadCloser) {
	boundary := multipart.NewWriter(io.Discard).Boundary()
	safeFilename := sanitizeMultipartHeaderFilename(filename)

	prefixBytes := []byte("--" + boundary +
		"\r\nContent-Disposition: form-data; name=\"purpose\"\r\n\r\n" +
		openAIVideoAPIKeyFilesPurpose +
		"\r\n--" + boundary +
		"\r\nContent-Disposition: form-data; name=\"file\"; filename=\"" +
		safeFilename +
		"\"\r\nContent-Type: video/mp4\r\n\r\n")
	suffixBytes := []byte("\r\n--" + boundary + "--\r\n")
	contentType = "multipart/form-data; boundary=" + boundary
	contentLength = int64(len(prefixBytes)) + int64(len(videoData)) + int64(len(suffixBytes))
	openBody = func() io.ReadCloser {
		return io.NopCloser(io.MultiReader(
			bytes.NewReader(prefixBytes),
			bytes.NewReader(videoData),
			bytes.NewReader(suffixBytes),
		))
	}
	return contentType, contentLength, openBody
}

func validateOpenAIAPIKeyVideoResponsePayload(payload []byte) bool {
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return false
	}
	root := gjson.ParseBytes(payload)
	if !root.IsObject() || root.Get("error").IsObject() {
		return false
	}
	status := strings.ToLower(strings.TrimSpace(root.Get("status").String()))
	switch status {
	case "failed", "cancelled", "canceled":
		return false
	case "incomplete":
		if len(root.Get("output").Array()) > 0 || root.Get("incomplete_details").IsObject() {
			return true
		}
		usage, ok := extractOpenAIUsageFromJSONBytes(payload)
		return ok && openAIUsageHasBillableTokens(usage)
	default:
		return openAIVideoTurnPayloadIsUsable(payload)
	}
}

// Check the decoded strings when the relay uses JSON escapes. A short
// opaque ID (for example "9") must not match a token count or other number.
func videoRelayEchoesFileID(payload []byte, id string) bool {
	if id == "" {
		return false
	}
	embedded := len(id) >= 8 || strings.HasPrefix(id, "file-")
	if !bytes.Contains(payload, []byte{'\\'}) {
		if !embedded {
			return bytes.Contains(payload, []byte(`"`+id+`"`))
		}
		// A numeric remote ID can coincide with a timestamp. Only a
		// decoded string match constitutes an echo.
		if !bytes.Contains(payload, []byte(id)) {
			return false
		}
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	for {
		token, err := dec.Token()
		if err != nil {
			return err != io.EOF
		}
		if s, ok := token.(string); ok && (s == id || (embedded && strings.Contains(s, id))) {
			return true
		}
	}
}

func relayReferencePath(body []byte, local string) (string, error) {
	id, matched, err := openaivideo.Reference(body)
	if err != nil || !matched || id != local || !openaivideo.IsStagedFileID(id) {
		return "", openaivideo.ErrUnsupported
	}
	for i, item := range gjson.GetBytes(body, "input").Array() {
		for j, part := range item.Get("content").Array() {
			if part.Get("type").String() == "input_video_reference" && part.Get("file_id").String() == id {
				return fmt.Sprintf("input.%d.content.%d.file_id", i, j), nil
			}
		}
	}
	return "", openaivideo.ErrUnsupported
}

func (s *OpenAIGatewayService) forwardOpenAIAPIKeyVideoRead(ctx context.Context, c *gin.Context, a *Account, body []byte, client, billing, model string, start time.Time) (*OpenAIForwardResult, error) {
	reject := func() (*OpenAIForwardResult, error) {
		return nil, s.writeOpenAIVideoLocalError(c, 422, "invalid_request_error", openaivideo.ErrUnsupported.Error(), openaivideo.ErrUnsupported)
	}
	fail := func() (*OpenAIForwardResult, error) {
		return nil, s.writeOpenAIVideoPostUploadFailure(c, errors.New("video relay request failed"))
	}
	if ctx.Value(videoRelayAdmission{}) != true || !a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead) || !a.HasVideoRelayKey() || len(openaivideo.File(ctx)) == 0 {
		return reject()
	}
	files, responses, err := s.resolveOpenAIAPIKeyVideoReadURLs(a)
	if err != nil {
		return reject()
	}
	path, err := relayReferencePath(body, openaivideo.FileID(ctx))
	if err != nil {
		return reject()
	}
	if a.IsOpenAIPassthroughEnabled() {
		// Use the model actually sent for policy checks and upstream observations.
		model = strings.TrimSpace(gjson.GetBytes(body, "model").String())
		if model == "" || isCodexSparkModel(model) {
			return reject()
		}
	} else if model != "" {
		body, err = sjson.SetBytes(body, "model", model)
		if err != nil {
			return reject()
		}
	}
	if validateGPT61SolRequestBody(body, client, model) != nil {
		return reject()
	}
	body, err = prepareGPT63UpstreamRequest(ctx, a, model, body)
	if err != nil {
		return reject()
	}
	body, err = s.applyOpenAIFastPolicyToBody(ctx, a, model, body)
	if err != nil {
		return reject()
	}
	if a.IsOpenAIUpstreamStrongIsolationEnabled() {
		body, _, err = applyOpenAIUpstreamStrongIsolationBody(body, false)
		if err != nil {
			return reject()
		}
	}
	proxy := ""
	if a.ProxyID != nil && a.Proxy != nil {
		proxy = a.Proxy.URL()
	}
	send := func(req *http.Request) (*http.Response, error) {
		req.GetBody = nil
		req.Header.Set("Authorization", "Bearer "+a.GetOpenAIApiKey())
		req.Header.Set("Accept", "application/json")
		a.ApplyHeaderOverrides(req.Header)
		return s.doOpenAIVideoDirectHTTP(req, proxy, a)
	}
	uploadCtx, cancel := context.WithTimeout(ctx, openaivideo.DefaultUploadTimeout)
	defer cancel()
	mime, length, open := buildZeroCopyVideoMultipartBody("video.mp4", openaivideo.File(ctx))
	req, err := http.NewRequestWithContext(uploadCtx, http.MethodPost, files, open())
	if err != nil {
		return fail()
	}
	req.ContentLength = length
	req.Header.Set("Content-Type", mime)
	uploaded, err := send(req)
	if err != nil {
		return fail()
	}
	raw, err := readUpstreamResponseBodyLimited(uploaded.Body, 1<<20)
	uploaded.Body.Close()
	cancel()
	if err != nil || uploaded.StatusCode < 200 || uploaded.StatusCode >= 300 || !gjson.ValidBytes(raw) {
		return fail()
	}
	file := gjson.GetBytes(raw, "id")
	if file.Type != gjson.String || !isValidUpstreamVideoFileID(file.Str) {
		return fail()
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		endpoint, query := splitRelayEndpoint(files)
		deleteURL := endpoint + "/" + url.PathEscape(file.Str) + query
		del, e := http.NewRequestWithContext(cleanup, http.MethodDelete, deleteURL, nil)
		if e == nil {
			res, e := send(del)
			if e == nil {
				res.Body.Close()
				if res.StatusCode/100 == 2 || res.StatusCode == 404 {
					return
				}
			}
		}
		videoRelayCleanupFailures.Add(1)
	}()
	body, err = sjson.SetBytes(body, path, file.Str)
	if err != nil {
		return fail()
	}
	inference, stop := context.WithTimeout(ctx, 30*time.Minute)
	defer stop()
	req, err = http.NewRequestWithContext(inference, http.MethodPost, responses, bytes.NewReader(body))
	if err != nil {
		return fail()
	}
	req.Header.Set("Content-Type", "application/json")
	attempt := newOpenAIUpstreamAttemptIDForAccount(a)
	resp, err := send(req)
	if err != nil {
		return fail()
	}
	defer resp.Body.Close()
	limit := resolveOpenAIVideoTurnResponseReadLimit(s.cfg)
	if resp.StatusCode/100 != 2 {
		// A relay may return usage alongside a failed turn. Keep that usage
		// for settlement without returning the error body or retrying inference.
		limit = min(limit, 1<<20)
	}
	payload, err := readOpenAIVideoTurnResponseBody(resp.Body, false, limit, openaivideo.WorkingLeaseFromContext(ctx))
	if err != nil || !gjson.ValidBytes(payload) {
		return fail()
	}
	status := strings.ToLower(strings.TrimSpace(gjson.GetBytes(payload, "status").String()))
	switch status {
	case "queued", "in_progress", "cancelling":
		// No polling or replay. An intermediate snapshot is not final usage.
		return fail()
	}
	usage, ok := extractOpenAIUsageFromJSONBytes(payload)
	result := &OpenAIForwardResult{RequestID: resp.Header.Get("x-request-id"), AttemptID: attempt, UpstreamRequestBodyStarted: true, UpstreamStatusCode: resp.StatusCode, ResponseID: gjson.GetBytes(payload, "id").String(), Model: client, BillingModel: billing, UpstreamModel: model, UpstreamResponseModel: gjson.GetBytes(payload, "model").String(), Usage: usage, Duration: time.Since(start), ServiceTier: extractOpenAIServiceTierFromBody(body), ReasoningEffort: extractOpenAIReasoningEffortFromBody(body, model, billing, client)}
	switch status {
	case "completed", "failed", "incomplete", "cancelled", "canceled":
		result.TerminalEventType = "response." + status
	}
	if resp.StatusCode/100 != 2 || !validateOpenAIAPIKeyVideoResponsePayload(payload) || videoRelayEchoesFileID(payload, file.Str) {
		_, e := fail()
		// Preserve neutral terminal states even when the provider sends
		// no usage. The handler skips settlement for an unbilled turn.
		neutralTerminal := status == "cancelled" || status == "canceled" || status == "incomplete"
		if (ok && openAIUsageHasBillableTokens(usage)) || (resp.StatusCode/100 == 2 && neutralTerminal) {
			return result, e
		}
		return nil, e
	}
	if client != "" && result.UpstreamResponseModel != "" && result.UpstreamResponseModel != client {
		payload = s.replaceModelInResponseBody(payload, result.UpstreamResponseModel, client)
	}
	MarkResponseCommitted(c)
	c.Data(http.StatusOK, "application/json", payload)
	return result, nil
}

var videoReviewExclusions atomic.Uint64

func VideoRelayReviewAllowed(decision *ContentModerationDecision) bool {
	if decision == nil || decision.VideoFrameReviewRequired || !decision.Allowed || decision.Blocked {
		videoReviewExclusions.Add(1)
		return false
	}
	return true
}
