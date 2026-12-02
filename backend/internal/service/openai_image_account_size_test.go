package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIImageSizeFilterOnlyAppliesToExplicitEligibleRequests(t *testing.T) {
	ctx := context.Background()
	image := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Extra:    map[string]any{AccountExtraOpenAIImageSizeTiers: []any{"2K"}},
	}
	require.True(t, image.MatchesOpenAIImagePoolRequest(ctx, "gpt-5", ""))
	require.True(t, image.MatchesOpenAIImagePoolRequest(WithOpenAIImageAccountSize(ctx, "auto"), "gpt-image-1", ""))
	require.True(t, image.MatchesOpenAIImagePoolRequest(WithOpenAIImageAccountSize(ctx, "2048x1152"), "gpt-image-1", ""))
	require.False(t, image.MatchesOpenAIImagePoolRequest(WithOpenAIImageAccountSize(ctx, "3840x2160"), "gpt-image-1", ""))

	image.Platform = PlatformGrok
	require.True(t, image.MatchesOpenAIImagePoolRequest(WithOpenAIImageAccountSize(ctx, "3840x2160"), "grok-imagine-image", ""))
	image.Platform = PlatformOpenAI
	delete(image.Extra, AccountExtraOpenAIImageSizeTiers)
	require.True(t, image.MatchesOpenAIImagePoolRequest(WithOpenAIImageAccountSize(ctx, "3840x2160"), "gpt-image-1", ""))
}
