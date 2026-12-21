package handler

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type systemOneSlotFixture struct {
	service.ConcurrencyCache
	full                        bool
	waiting, attempts, released int
}

func (s *systemOneSlotFixture) IncrementAccountWaitCount(context.Context, int64, int) (bool, error) {
	if s.full {
		return false, nil
	}
	s.waiting++
	return true, nil
}
func (s *systemOneSlotFixture) DecrementAccountWaitCount(context.Context, int64) error {
	s.waiting--
	return nil
}
func (s *systemOneSlotFixture) AcquireAccountSlot(context.Context, int64, int, string) (bool, error) {
	s.attempts++
	return true, nil
}
func (s *systemOneSlotFixture) ReleaseAccountSlot(context.Context, int64, string) error {
	s.released++
	return nil
}

func TestUpgrade031SystemOneSlot(t *testing.T) {
	for _, status := range []int{503, 429, 200} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/v1/systemone", nil)
		cache := &systemOneSlotFixture{full: status == 429}
		h := &GatewayHandler{concurrencyHelper: NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, 0)}
		var plan *service.AccountWaitPlan
		if status != 503 {
			plan = &service.AccountWaitPlan{MaxConcurrency: 1, MaxWaiting: 1, Timeout: time.Second}
		}
		release, ok := h.waitSystemOneAccount(c, &service.Account{ID: 1, Platform: service.PlatformTypeSafe}, plan)
		require.Equal(t, status, w.Code)
		require.Equal(t, status == 200, ok)
		require.Zero(t, cache.waiting)
		if ok {
			require.Equal(t, 1, cache.attempts)
			release()
			release()
			require.Equal(t, 1, cache.released)
		} else {
			require.Zero(t, cache.attempts)
			require.Nil(t, release)
		}
	}
}

func TestReview031EmptyModelCatalog(t *testing.T) {
	for _, platform := range []string{service.PlatformOllamaCloud, service.PlatformTypeSafe, service.PlatformComposite, service.PlatformOpenAI} {
		empty := []string{}
		fallback := modelListingFallback(platform, empty)
		require.Empty(t, fallback)
		require.Empty(t, filterModelsByCustomList(empty, fallback, []string{"jev-latest", "claude-sonnet-4-5", "gpt-5"}))
	}
	require.NotEmpty(t, modelListingFallback(service.PlatformOpenAI, nil))
}
