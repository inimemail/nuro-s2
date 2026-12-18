package handler

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (h *GatewayHandler) nonStreamSlotContext(ctx context.Context, stream bool) (*service.AnthropicSlotGuard, context.Context, func()) {
	if stream || h.cfg == nil || h.cfg.Gateway.NonStreamClientDisconnectTimeout <= 0 {
		return nil, ctx, func() {}
	}
	return service.NewAnthropicSlotGuard(ctx, time.Duration(h.cfg.Gateway.NonStreamClientDisconnectTimeout)*time.Second)
}
