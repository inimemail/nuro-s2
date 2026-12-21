package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"
)

type videoProbeEntry struct {
	available bool
	until     time.Time
}

var videoCapabilities = struct {
	sync.Mutex
	entries map[[32]byte]videoProbeEntry
	group   singleflight.Group
	unknown atomic.Uint64
}{entries: make(map[[32]byte]videoProbeEntry)}

func videoCapabilityKey(a *Account) [32]byte {
	return sha256.Sum256([]byte(fmt.Sprintf("%d/%q/%q/%q/%q/%q", a.ID, a.GetChatGPTAccountID(), a.GetCredential("workspace_id"), a.GetCredential("plan_type"), a.GetCredential("token_version"), a.GetOpenAIAccessToken())))
}

func rememberVideoCapability(key [32]byte, ok bool) {
	ttl := 15 * time.Minute
	if ok {
		ttl = 30 * time.Minute
	}
	videoCapabilities.Lock()
	defer videoCapabilities.Unlock()
	if len(videoCapabilities.entries) >= 4096 {
		for k := range videoCapabilities.entries {
			delete(videoCapabilities.entries, k)
			break
		}
	}
	videoCapabilities.entries[key] = videoProbeEntry{ok, time.Now().Add(ttl)}
}

func videoToolUnavailable(a *Account) bool {
	if a.Type != AccountTypeOAuth || a.GetOpenAIAccessToken() == "" {
		return false
	}
	key := videoCapabilityKey(a)
	videoCapabilities.Lock()
	defer videoCapabilities.Unlock()
	entry, ok := videoCapabilities.entries[key]
	return ok && !entry.available && time.Now().Before(entry.until)
}

func (s *AccountTestService) testVideoTool(c *gin.Context, a *Account) error {
	if !a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead) || a.Type != AccountTypeOAuth || a.GetChatGPTAccountID() == "" || a.GetOpenAIAccessToken() == "" || s.httpUpstream == nil {
		return s.sendErrorAndEnd(c, "Direct OAuth video account required")
	}
	c.Header("Content-Type", "text/event-stream")
	s.sendEvent(c, TestEvent{Type: "test_start", Model: "video_read"})
	key := videoCapabilityKey(a)
	v, err, _ := videoCapabilities.group.Do(string(key[:]), func() (any, error) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		proxy := ""
		if a.ProxyID != nil && a.Proxy != nil {
			proxy = a.Proxy.URL()
		}
		transport := OpenAIGatewayService{httpUpstream: s.httpUpstream}
		remote := openaivideo.Remote{AccountID: a.GetChatGPTAccountID(), Token: a.GetOpenAIAccessToken(), FedRAMP: a.IsChatGPTAccountFedRAMP(), Do: func(req *http.Request) (*http.Response, error) {
			return transport.doOpenAIVideoDirectHTTP(req, proxy, a)
		}}
		ok, e := remote.ProbeVideoTool(ctx)
		if e == nil {
			rememberVideoCapability(key, ok)
		} else {
			videoCapabilities.unknown.Add(1)
		}
		return ok, e
	})
	if err != nil {
		return s.sendErrorAndEnd(c, "Video tool availability unknown")
	}
	if v != true {
		return s.sendErrorAndEnd(c, "Video tool unavailable")
	}
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}
