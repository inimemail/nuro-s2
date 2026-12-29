package handler

import (
	"context"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"golang.org/x/sync/semaphore"
)

// alphaSearchLimiter bounds concurrent and queued Alpha Search requests per
// authenticated user. Entries are removed when the last request leaves.
type alphaSearchLimiter struct {
	limit int
	wait  time.Duration
	mu    sync.Mutex
	users map[int64]*alphaSearchSlots
}

type alphaSearchSlots struct {
	sem  *semaphore.Weighted
	refs int
}

func newAlphaSearchLimiter(cfg config.AlphaSearchConfig) *alphaSearchLimiter {
	if cfg.MaxConcurrentPerUser <= 0 || cfg.WaitTimeoutSeconds <= 0 {
		return nil
	}
	return &alphaSearchLimiter{
		limit: cfg.MaxConcurrentPerUser,
		wait:  time.Duration(cfg.WaitTimeoutSeconds) * time.Second,
		users: make(map[int64]*alphaSearchSlots),
	}
}

// acquire returns nil on cancellation, timeout, or when the bounded queue is full.
func (l *alphaSearchLimiter) acquire(ctx context.Context, userID int64) func() {
	if l == nil {
		return func() {}
	}
	l.mu.Lock()
	slots := l.users[userID]
	if slots == nil {
		slots = &alphaSearchSlots{sem: semaphore.NewWeighted(int64(l.limit))}
		l.users[userID] = slots
	}
	// Keep at most one active and two waiting batches per user's configured limit.
	if slots.refs >= alphaSearchMaxReferences(l.limit) {
		l.mu.Unlock()
		return nil
	}
	slots.refs++
	l.mu.Unlock()

	unref := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		slots.refs--
		if slots.refs == 0 {
			delete(l.users, userID)
		}
	}

	waitCtx, cancel := context.WithTimeout(ctx, l.wait)
	defer cancel()
	if err := slots.sem.Acquire(waitCtx, 1); err != nil {
		unref()
		return nil
	}
	return sync.OnceFunc(func() {
		slots.sem.Release(1)
		unref()
	})
}

func alphaSearchMaxReferences(limit int) int {
	maxInt := int(^uint(0) >> 1)
	if limit > maxInt/3 {
		return maxInt
	}
	return 3 * limit
}
