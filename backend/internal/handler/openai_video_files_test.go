package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func TestVideoFileCallerIsolation(t *testing.T) {
	subject := middleware2.AuthSubject{UserID: 10}
	owner, ok := videoCallerOwner(subject, &service.APIKey{ID: 1, UserID: 10, Key: "test-key"})
	if !ok {
		t.Fatal("valid owner rejected")
	}
	for _, key := range []*service.APIKey{nil, {ID: 1, UserID: 10}, {ID: 1, UserID: 11, Key: "test-key"}} {
		if _, ok := videoCallerOwner(subject, key); ok {
			t.Fatal("accepted missing key or mismatched user")
		}
	}
	for _, key := range []*service.APIKey{{ID: 2, UserID: 10, Key: "test-key"}, {ID: 1, UserID: 10, Key: "rotated-key"}} {
		if other, ok := videoCallerOwner(subject, key); !ok || owner == other {
			t.Fatal("different credentials share video files")
		}
	}
}

func TestVideoReadLocalFailuresAreAccountNeutral(t *testing.T) {
	for _, err := range []error{openaivideo.NewMemoryLimitError(), openaivideo.NewModerationError(403, ""), openaivideo.ErrUnsupported, &service.OpenAIFastBlockedError{}} {
		if !videoReadAccountNeutral(t.Context(), err) {
			t.Fatalf("local error affects health: %v", err)
		}
	}
	for _, err := range []error{openaivideo.NewPostUploadStatusError(503), errors.New("upstream disconnected")} {
		if videoReadAccountNeutral(t.Context(), err) {
			t.Fatalf("upstream failure lost: %v", err)
		}
	}
}

func TestVideoReadDisabledKeepsStagedReferencesLocal(t *testing.T) {
	const ref = `{"type":"input_video_reference","execution":"server","file_id":"file-0123456789abcdef0123456789abcdef"}`
	const request = `{"model":"gpt-5.4","tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_text","text":"inspect"},` + ref + `]}]}`
	h := &OpenAIGatewayHandler{gatewayService: &service.OpenAIGatewayService{}}
	for _, tc := range []struct {
		name, body string
		reject     bool
	}{
		{"valid", request, true},
		{"streaming", strings.Replace(request, `"model"`, `"stream":true,"model"`, 1), true},
		{"multiple", strings.Replace(request, ref, ref+","+strings.Replace(ref, "file-0123456789abcdef0123456789abcdef", "remote", 1), 1), true},
		{"remote", strings.Replace(request, "file-0123456789abcdef0123456789abcdef", "remote", 1), false},
		{"function", `{"tools":[{"type":"function","name":"video_read"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(tc.body))
			video, handled := h.prepareResponsesVideoRead(c, nil, &service.APIKey{}, middleware2.AuthSubject{}, []byte(tc.body), "gpt-5.4", false, false, service.PlatformOpenAI)
			if video != nil || handled != tc.reject || (handled && w.Code != http.StatusNotFound) || (!handled && c.Writer.Written()) {
				t.Fatalf("handled=%v code=%d", handled, w.Code)
			}
		})
	}
}

func TestVideoReadExternalReferenceDoesNotEnterAdmission(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())
	cancel()
	body := []byte(`{"tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":"provider-file-id"}]}]}`)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(parent, http.MethodPost, "/v1/responses", nil)
	h := &OpenAIGatewayHandler{gatewayService: &service.OpenAIGatewayService{}}
	_, handled := h.prepareResponsesVideoRead(c, nil, &service.APIKey{}, middleware2.AuthSubject{}, body, "gpt-5.4", false, false, service.PlatformOpenAI)
	if handled || c.Writer.Written() {
		t.Fatal("external file entered video admission")
	}
}

func TestVideoReadFileOnlyAttachedToForward(t *testing.T) {
	parent := service.WithResolvedUpstreamModel(t.Context(), "gpt-5.4")
	video := preparedVideoRead{id: "file-test", data: []byte("clip"), model: "alias"}
	ctx := video.forwardContext(parent)
	if openaivideo.HasAttachedFile(parent) || string(openaivideo.File(ctx)) != "clip" || openaivideo.ClientModel(ctx) != "alias" {
		t.Fatal("staged content escaped its forwarding context or was lost")
	}
	if model, ok := service.ResolvedUpstreamModelFromContext(ctx); !ok || model != "gpt-5.4" {
		t.Fatal("routing model lost")
	}
}

func TestVideoTurnImageOnlyUsageSettlesAfterError(t *testing.T) {
	usage := service.OpenAIUsage{ImageInputTokens: 12}
	result := &service.OpenAIForwardResult{Usage: usage, TurnUsages: []service.OpenAIUsage{usage}}
	if !openAIResponsesHasUsage(result) || !shouldSettleOpenAIForwardResultAfterError(nil, 0, result) {
		t.Fatal("provider image usage lost on failure")
	}
	result.TurnUsages = nil
	if openAIResponsesHasUsage(result) {
		t.Fatal("changed ordinary Responses usage predicate")
	}
}
