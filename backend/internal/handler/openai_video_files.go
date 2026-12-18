package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

func videoCallerOwner(subject middleware2.AuthSubject, apiKey *service.APIKey) (openaivideo.OwnerHash, bool) {
	if apiKey == nil || apiKey.ID <= 0 || subject.UserID <= 0 || apiKey.UserID != subject.UserID {
		return openaivideo.OwnerHash{}, false
	}
	secret := strings.TrimSpace(apiKey.Key)
	return openaivideo.DeriveOwnerHash(subject.UserID, apiKey.ID, secret)
}

// IsVideoReadBridgeEnabledForAPIKey reports whether temporary MP4 staging and
// server-side video_read bridging are enabled for apiKey's group.
func (h *OpenAIGatewayHandler) IsVideoReadBridgeEnabledForAPIKey(ctx context.Context, apiKey *service.APIKey) bool {
	return h != nil && h.gatewayService != nil && h.gatewayService.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, apiKey)
}

// UploadVideoFile handles POST /v1/files for temporary private MP4 staging.
func (h *OpenAIGatewayHandler) UploadVideoFile(c *gin.Context) {
	apiKey, hasAPIKey := middleware2.GetAPIKeyFromContext(c)
	subject, hasSubject := middleware2.GetAuthSubjectFromContext(c)
	if !hasAPIKey || !hasSubject {
		openaivideo.RejectUnread(c)
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	if h == nil || h.gatewayService == nil {
		openaivideo.RejectUnread(c)
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	enabled, err := h.gatewayService.VideoAdmission(c.Request.Context(), apiKey)
	if err != nil {
		openaivideo.RejectUnread(c)
		h.errorResponse(c, 503, "server_error", "Temporary video storage unavailable")
		return
	}
	if !enabled {
		openaivideo.RejectUnread(c)
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": "Files API is not enabled",
			},
		})
		return
	}
	owner, ok := videoCallerOwner(subject, apiKey)
	h.gatewayService.VideoStore().Upload(c, owner, ok)
}

// DeleteVideoFile handles DELETE /v1/files/:file_id for staged MP4 cleanup.
func (h *OpenAIGatewayHandler) DeleteVideoFile(c *gin.Context) {
	apiKey, hasAPIKey := middleware2.GetAPIKeyFromContext(c)
	subject, hasSubject := middleware2.GetAuthSubjectFromContext(c)
	if !hasAPIKey || !hasSubject {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	if h == nil || h.gatewayService == nil {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": "Files API is not enabled",
			},
		})
		return
	}
	owner, ok := videoCallerOwner(subject, apiKey)
	store := h.gatewayService.VideoStore()
	hasStaged := store != nil && store.SharedEnabled() || store != nil && store.HasFile(owner, ok, c.Param("file_id"))
	if !hasStaged && !h.gatewayService.IsCodexVideoReadBridgeEnabledForAPIKey(c.Request.Context(), apiKey) {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": "Files API is not enabled",
			},
		})
		return
	}
	store.Delete(c, owner, ok)
}

// Keep the file and frame callback off the Gin request context, which may
// outlive the file lease through queued usage or audit work.
type preparedVideoRead struct {
	id       string
	owner    openaivideo.OwnerHash
	store    *openaivideo.Store
	data     []byte
	model    string
	moderate openaivideo.FrameModeratorFunc
	release  func()
}

func (v *preparedVideoRead) forwardContext(ctx context.Context) context.Context {
	ctx = openaivideo.WithFile(ctx, v.id, v.data)
	ctx = openaivideo.WithClientModel(ctx, v.model)
	return openaivideo.WithFrameModerator(ctx, v.moderate)
}

func (h *OpenAIGatewayHandler) prepareResponsesVideoRead(
	c *gin.Context,
	reqLog *zap.Logger,
	apiKey *service.APIKey,
	subject middleware2.AuthSubject,
	body []byte,
	reqModel string,
	legacyCompact bool,
	nativeV2 bool,
	requestPlatform string,
) (video *preparedVideoRead, handled bool) {
	if h == nil || h.gatewayService == nil || !openaivideo.MayContainVideoReference(body) {
		return nil, false
	}
	fileID, matched, refErr := openaivideo.Reference(body)
	// Only the local file namespace is handled here. Keep provider files on
	// their original route even when the bridge is enabled.
	if !matched || !openaivideo.IsStagedFileID(fileID) {
		return nil, false
	}
	enabled, admissionErr := h.gatewayService.VideoAdmission(c.Request.Context(), apiKey)
	if admissionErr != nil {
		h.errorResponse(c, 503, "server_error", "Temporary video storage unavailable")
		return nil, true
	}
	if !enabled {
		h.errorResponse(c, http.StatusNotFound, "invalid_request_error", "Video file not found")
		return nil, true
	}
	if legacyCompact || nativeV2 {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "video_read is not supported on compaction requests")
		return nil, true
	}
	if !isBareOpenAIResponsesPath(c) {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "video_read is only supported on the root /v1/responses endpoint")
		return nil, true
	}
	if refErr != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", refErr.Error())
		return nil, true
	}
	owner, ownerOK := videoCallerOwner(subject, apiKey)
	store := h.gatewayService.VideoStore()
	var videoBytes []byte
	releaseFileLease := func() {}
	found := ownerOK
	if !store.SharedEnabled() {
		videoBytes, releaseFileLease, found = store.Acquire(owner, ownerOK, fileID)
	}
	if !found {
		h.errorResponse(c, http.StatusNotFound, "invalid_request_error", "Video file not found")
		return nil, true
	}
	if requestPlatform != service.PlatformOpenAI {
		if releaseFileLease != nil {
			releaseFileLease()
		}
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "video_read requires an OpenAI OAuth model")
		return nil, true
	}
	video = &preparedVideoRead{id: fileID, store: store, owner: owner, data: videoBytes, model: reqModel, release: releaseFileLease}
	if h.contentModerationService != nil {
		video.moderate = h.buildVideoFrameModerator(c, reqLog, apiKey, subject, reqModel)
	}
	return video, false
}

func (h *OpenAIGatewayHandler) buildVideoFrameModerator(
	c *gin.Context,
	reqLog *zap.Logger,
	apiKey *service.APIKey,
	subject middleware2.AuthSubject,
	reqModel string,
) openaivideo.FrameModeratorFunc {
	return func(ctx context.Context, frames []string) error {
		if len(frames) == 0 {
			return nil
		}
		for _, frame := range frames {
			if err := ctx.Err(); err != nil {
				return err
			}
			frame = strings.TrimSpace(frame)
			if frame == "" {
				continue
			}
			frameBody, err := json.Marshal(map[string]any{
				"input": []map[string]any{{
					"role": "user",
					"content": []map[string]string{{
						"type":      "input_image",
						"image_url": frame,
					}},
				}},
			})
			if err != nil {
				return err
			}
			decision := h.checkContentModeration(
				c,
				reqLog,
				apiKey,
				subject,
				service.ContentModerationProtocolOpenAIResponses,
				reqModel,
				frameBody,
			)
			if decision != nil && decision.Blocked {
				if err := ctx.Err(); err != nil {
					return err
				}
				return openaivideo.NewModerationError(contentModerationStatus(decision), decision.Message)
			}
		}
		return nil
	}
}

func videoReadAccountNeutral(ctx context.Context, err error) bool {
	var blocked *service.OpenAIFastBlockedError
	var effort *service.ReasoningEffortOverLimitError
	return ctx.Err() != nil || openaivideo.IsAccountNeutralError(err) ||
		errors.As(err, &blocked) || errors.As(err, &effort) || service.IsGPT63RequestError(err)
}

func (h *OpenAIGatewayHandler) AdminVideoStatus(c *gin.Context) {
	if h == nil || h.gatewayService == nil {
		response.Error(c, 503, "Video service unavailable")
		return
	}
	if c.Request.Method == http.MethodPut {
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		if c.ShouldBindJSON(&in) != nil || in.Enabled == nil {
			response.Error(c, 400, "enabled is required")
			return
		}
		if h.gatewayService.SetVideoDefault(c.Request.Context(), *in.Enabled) != nil {
			response.Error(c, 503, "Video storage unavailable")
			return
		}
	}
	status := h.gatewayService.VideoStatus(c.Request.Context())
	if status.MetadataUnavailable {
		response.Error(c, 503, "Video metadata unavailable")
		return
	}
	response.Success(c, status)
}

func (h *OpenAIGatewayHandler) VideoSchemaReady() bool {
	return h == nil || h.gatewayService.VideoSchemaReady()
}
func (h *OpenAIGatewayHandler) VideoMetrics() string {
	if h == nil {
		return ""
	}
	return h.gatewayService.VideoMetrics()
}
