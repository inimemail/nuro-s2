package service

import (
	"context"
	"slices"
	"strings"
)

const AccountExtraOpenAIImageSizeTiers = "openai_image_size_tiers"

type openAIImageAccountSizeKey struct{}

func WithOpenAIImageAccountSize(ctx context.Context, size string) context.Context {
	tier, known := ClassifyImageBillingTier(size)
	if !known {
		return ctx
	}
	return context.WithValue(ctx, openAIImageAccountSizeKey{}, tier)
}

func (a *Account) supportsOpenAIImageAccountSize(ctx context.Context) bool {
	if a == nil || a.Platform != PlatformOpenAI || ctx == nil {
		return true
	}
	tier, _ := ctx.Value(openAIImageAccountSizeKey{}).(string)
	if tier == "" {
		return true
	}
	var configured []string
	switch values := a.Extra[AccountExtraOpenAIImageSizeTiers].(type) {
	case []string:
		configured = values
	case []any:
		for _, item := range values {
			if value, ok := item.(string); ok {
				configured = append(configured, value)
			}
		}
	}
	valid := false
	for _, value := range configured {
		value = strings.ToUpper(strings.TrimSpace(value))
		if slices.Contains([]string{ImageBillingSize1K, ImageBillingSize2K, ImageBillingSize4K, ImageBillingSize8K}, value) {
			valid = true
			if value == tier {
				return true
			}
		}
	}
	return !valid
}
