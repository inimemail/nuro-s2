package service

import (
	"context"
	"sync"
	"time"
)

type nonStreamGraceKey struct{}

// A guard belongs to one non-streaming client request. Slot cancellation follows
// the client unless an Anthropic HTTP request is already being built or sent.
type AnthropicSlotGuard struct {
	mu     sync.Mutex
	active context.Context
	grace  time.Duration
}

func NewAnthropicSlotGuard(ctx context.Context, grace time.Duration) (*AnthropicSlotGuard, context.Context, func()) {
	g := &AnthropicSlotGuard{grace: grace}
	slots, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		g.mu.Lock()
		active := g.active
		g.mu.Unlock()
		if active != nil {
			select {
			case <-active.Done():
			case <-slots.Done():
			}
		}
		cancel()
	})
	return g, slots, func() { stop(); cancel() }
}

type anthropicAttempt struct {
	guard    *AnthropicSlotGuard
	outbound context.Context
}

func (a anthropicAttempt) start(ctx context.Context) context.Context {
	a.guard.mu.Lock()
	defer a.guard.mu.Unlock()
	if ctx.Err() != nil {
		return ctx
	}
	a.guard.active = a.outbound
	return a.outbound
}

// Only the outbound HTTP request uses the grace context. Selection, retries,
// and queue admission continue observing the original cancellation.
func (g *AnthropicSlotGuard) ForwardContext(ctx context.Context, account *Account) (context.Context, func()) {
	if g == nil || account == nil || account.Platform != PlatformAnthropic {
		return ctx, func() {}
	}
	base := context.WithoutCancel(ctx)
	end := func() {}
	if deadline, ok := ctx.Deadline(); ok {
		base, end = context.WithDeadline(base, deadline)
	}
	outbound, cancel := context.WithCancel(base)
	stop := context.AfterFunc(ctx, func() {
		timer := time.NewTimer(g.grace)
		defer timer.Stop()
		select {
		case <-timer.C:
			cancel()
		case <-outbound.Done():
		}
	})
	return context.WithValue(ctx, nonStreamGraceKey{}, anthropicAttempt{guard: g, outbound: outbound}), func() { stop(); cancel(); end() }
}
