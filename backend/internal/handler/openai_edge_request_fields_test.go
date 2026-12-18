package handler

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestEdgePrepareFieldPolicyBeforeLease(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.MaxBodySize = 1024
	cfg.Gateway.OpenAIEdgeRS.InternalAPIEnabled = true
	cfg.Gateway.OpenAIEdgeRS.InternalSecret = "local-fixture"
	handler := &OpenAIGatewayHandler{cfg: cfg}
	api := gin.New()
	reached := 0
	api.POST("/prepare", handler.ValidateOpenAIEdgePrepareFields, func(c *gin.Context) {
		reached++
		var request service.OpenAIEdgePrepareRequest
		require.NoError(t, c.ShouldBindJSON(&request))
		require.Equal(t, "fixture", request.EdgeRequestID)
		c.Status(http.StatusOK)
	})

	for _, test := range []struct {
		name, secret, clientBody string
		want                     int
	}{
		{"missing internal secret", "", `{"model":"fixture"}`, http.StatusUnauthorized},
		{"conflicting raw WS fields", "local-fixture", `{"model":"fixture","model":"fixture"}`, http.StatusBadRequest},
		{"oversized decoded client body", "local-fixture", strings.Repeat(" ", 1025), http.StatusRequestEntityTooLarge},
		{"valid client fields", "local-fixture", `{"model":"fixture"}`, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			body, err := json.Marshal(service.OpenAIEdgePrepareRequest{
				EdgeRequestID: "fixture", BodyRawBase64: base64.StdEncoding.EncodeToString([]byte(test.clientBody)),
			})
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "/prepare", strings.NewReader(string(body)))
			request.Header.Set(openAIEdgeSecretHeader, test.secret)
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			api.ServeHTTP(recorder, request)
			require.Equal(t, test.want, recorder.Code)
		})
	}
	require.Equal(t, 1, reached)
}

func TestEdgePrepareVideoBeforeLease(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.OpenAIEdgeRS.InternalAPIEnabled = true
	cfg.Gateway.OpenAIEdgeRS.InternalSecret = "local-fixture"
	h := &OpenAIGatewayHandler{cfg: cfg}
	api := gin.New()
	for _, path := range []string{"/prepare", "/v2/claim"} {
		api.POST(path, h.ValidateOpenAIEdgePrepareFields, func(c *gin.Context) {
			c.Status(http.StatusNoContent)
		})
	}
	const local = "file-0123456789abcdef0123456789abcdef"
	const video = `{"model":"gpt-5.4","stream":true,"tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[{"type":"input_video_reference","execution":"server","file_id":"` + local + `"}]}]}`
	for _, tc := range []struct {
		name, path, client string
		raw, fallback      bool
	}{
		{"local", "/prepare", video, false, true},
		{"raw claim", "/v2/claim", video, true, true},
		{"escaped marker", "/prepare", strings.Replace(video, "input_video_reference", `input_video_\u0072eference`, 1), true, true},
		{"provider file", "/prepare", strings.Replace(video, local, "external", 1), false, false},
		{"ordinary text", "/v2/claim", `{"stream":true,"input":"input_video_reference video_read"}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := true
			payload := service.OpenAIEdgePrepareRequest{EdgeRequestID: "video-fixture", Method: http.MethodPost, Path: "/v1/responses", Stream: &stream}
			if tc.raw {
				payload.BodyRawBase64 = base64.StdEncoding.EncodeToString([]byte(tc.client))
			} else {
				payload.Body = json.RawMessage(tc.client)
			}
			body, err := json.Marshal(payload)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(string(body)))
			req.Header.Set(openAIEdgeSecretHeader, "local-fixture")
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, req)
			if !tc.fallback {
				require.Equal(t, http.StatusNoContent, rec.Code)
				return
			}
			require.Equal(t, http.StatusOK, rec.Code)
			var plan service.OpenAIEdgePlan
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &plan))
			require.Equal(t, service.OpenAIEdgeActionFallbackGo, plan.Action)
			require.Equal(t, payload.EdgeRequestID, plan.EdgeRequestID)
		})
	}
}
