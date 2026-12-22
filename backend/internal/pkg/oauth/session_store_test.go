package oauth

import (
	"github.com/stretchr/testify/require"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestOAuthLifecycle032(t *testing.T) {
	s := NewSessionStore()
	defer s.Stop()
	require.Equal(t, 30*time.Minute, SessionTTL)
	s.Set("old", &OAuthSession{CreatedAt: time.Now().Add(-31 * time.Minute)})
	_, ok := s.Get("old")
	require.False(t, ok)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := strconv.Itoa(i)
			s.Set(id, &OAuthSession{CreatedAt: time.Now(), State: id})
			if v, ok := s.Get(id); !ok || v.State != id {
				t.Error("session missing")
			}
			s.Delete(id)
			if _, ok := s.Get(id); ok {
				t.Error("deleted session still visible")
			}
			s.Stop()
		}()
	}
	wg.Wait()
}
