package handler

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestAlphaSearchLimiterBoundsPerUserAndReleasesEntries(t *testing.T) {
	limiter := newAlphaSearchLimiter(config.AlphaSearchConfig{MaxConcurrentPerUser: 1, WaitTimeoutSeconds: 1})
	release := limiter.acquire(context.Background(), 7)
	require.NotNil(t, release)

	// The queue is bounded to three total references for a one-slot user.
	second := make(chan func(), 1)
	go func() { second <- limiter.acquire(context.Background(), 7) }()
	waitForAlphaSearchRefs(t, limiter, 7, 2)
	third := make(chan func(), 1)
	go func() { third <- limiter.acquire(context.Background(), 7) }()
	waitForAlphaSearchRefs(t, limiter, 7, 3)
	require.Nil(t, limiter.acquire(context.Background(), 7), "requests beyond one active plus two waiters are rejected")
	release()
	releaseSecond := <-second
	require.NotNil(t, releaseSecond)
	releaseSecond()
	releaseThird := <-third
	require.NotNil(t, releaseThird)
	releaseThird()
	limiter.mu.Lock()
	require.Empty(t, limiter.users)
	limiter.mu.Unlock()
}

func waitForAlphaSearchRefs(t *testing.T, limiter *alphaSearchLimiter, userID int64, expected int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		limiter.mu.Lock()
		refs := limiter.users[userID].refs
		limiter.mu.Unlock()
		if refs == expected {
			return
		}
		time.Sleep(time.Millisecond)
	}
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	require.Equal(t, expected, limiter.users[userID].refs)
}

func TestAlphaSearchLimiterCanBeDisabled(t *testing.T) {
	require.Nil(t, newAlphaSearchLimiter(config.AlphaSearchConfig{}))
	require.Nil(t, newAlphaSearchLimiter(config.AlphaSearchConfig{MaxConcurrentPerUser: 1}))
}
