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

func TestReview031ImageAccount8K(t *testing.T) {
	ctx := context.Background()
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{AccountExtraOpenAIImageSizeTiers: []any{"8k"}}}
	for _, tc := range []struct {
		size    string
		allowed bool
	}{{"auto", true}, {"1024x1024", false}, {"4096x4096", false}, {"4097x4096", true}, {"8K", true}} {
		require.Equal(t, tc.allowed, a.MatchesOpenAIImagePoolRequest(WithOpenAIImageAccountSize(ctx, tc.size), "gpt-image-1", ""), tc.size)
	}
	a.Extra[AccountExtraOpenAIImageSizeTiers] = []string{"1K", "2K", "4K"}
	require.False(t, a.MatchesOpenAIImagePoolRequest(WithOpenAIImageAccountSize(ctx, "8K"), "gpt-image-1", ""))
	a.Extra[AccountExtraOpenAIImageSizeTiers] = []string{"4K", "8K"}
	require.True(t, a.MatchesOpenAIImagePoolRequest(WithOpenAIImageAccountSize(ctx, "8K"), "gpt-image-1", ""))
}
