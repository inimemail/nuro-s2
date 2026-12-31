package handler

import (
	"net/http"
	"slices"
	"strings"

	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *OpenAIGatewayHandler) ModelCatalog() *service.OpenAIModelCatalog {
	if h == nil {
		return nil
	}
	return h.gatewayService.ModelCatalog()
}

// HandleCatalog leaves forced providers, composite groups and legacy mode on
// their original handlers. Only admin endpoints receive source diagnostics.
func (h *OpenAIGatewayHandler) HandleCatalog(c *gin.Context, detail bool) bool {
	return h.handleModelCatalog(c, detail, false)
}

func (h *OpenAIGatewayHandler) handleModelCatalog(c *gin.Context, detail, codex bool) bool {
	catalog := h.ModelCatalog()
	if catalog == nil {
		return false
	}
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || key == nil || key.Group == nil || key.Group.Platform != service.PlatformOpenAI {
		return false
	}
	if forced, ok := middleware.GetForcePlatformFromContext(c); ok && forced != "" && forced != service.PlatformOpenAI {
		return false
	}
	version := strings.TrimSpace(c.Query("client_version"))
	if codex && version == "" {
		version = service.DefaultCodexCatalogVersion
	}
	path := strings.TrimPrefix(c.Param("model"), "/")
	if detail {
		if strings.HasSuffix(c.Request.URL.Path, "/") && !strings.Contains(strings.TrimSuffix(path, "/"), "/") {
			target := *c.Request.URL
			target.Path = strings.TrimSuffix(target.Path, "/")
			target.RawPath = strings.TrimSuffix(target.RawPath, "/")
			c.Redirect(http.StatusMovedPermanently, target.RequestURI())
			return true
		}
		path = strings.TrimSpace(path)
		if path == "" {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "model not found"}})
			return true
		}
		version = ""
	}
	c.Header("Cache-Control", "private, no-cache")
	result, err := catalog.List(c.Request.Context(), key.Group, version, false, 0)
	if err != nil || result.Ready == 0 || (version != "" && result.Manifest == nil) {
		c.Header("Retry-After", "3")
		h.errorResponse(c, http.StatusServiceUnavailable, "upstream_error", "Model list temporarily unavailable")
		return true
	}
	if result.Refreshing {
		c.Header("X-Models-Refreshing", "true")
	}
	if detail {
		if !slices.Contains(result.Models, path) {
			if result.Refreshing {
				c.Header("Retry-After", "3")
				h.errorResponse(c, 503, "upstream_error", "Model list is refreshing")
				return true
			}
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "model not found"}})
			return true
		}
		c.JSON(http.StatusOK, openAIListModel(path))
	} else if version != "" {
		m := result.Manifest
		result.RecordClient(key)
		c.Header("ETag", m.ETag)
		if service.CodexModelsManifestETagMatches(c.GetHeader("If-None-Match"), m.ETag) {
			c.Status(http.StatusNotModified)
		} else {
			c.Data(http.StatusOK, "application/json", m.Body)
		}
	} else {
		writeOpenAIModelsList(c, result.Models)
	}
	return true
}
