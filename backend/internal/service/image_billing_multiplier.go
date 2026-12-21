package service

import "math"

func resolveImageRateMultiplier(apiKey *APIKey, effectiveGroupMultiplier float64) float64 {
	if apiKey != nil && apiKey.Group != nil && apiKey.Group.ImageRateIndependent {
		if apiKey.Group.ImageRateMultiplier < 0 {
			return 0
		}
		return apiKey.Group.ImageRateMultiplier
	}
	return effectiveGroupMultiplier
}

func resolveVideoRateMultiplier(apiKey *APIKey, effectiveGroupMultiplier float64) float64 {
	if apiKey != nil && apiKey.Group != nil && apiKey.Group.VideoRateIndependent {
		if apiKey.Group.VideoRateMultiplier < 0 {
			return 0
		}
		return apiKey.Group.VideoRateMultiplier
	}
	return effectiveGroupMultiplier
}

func independentImageTokenRateApplies(apiKey *APIKey, cost *CostBreakdown) bool {
	return apiKey != nil && apiKey.Group != nil && apiKey.Group.ImageRateIndependent &&
		cost != nil && (cost.BillingMode == "" || cost.BillingMode == string(BillingModeToken)) &&
		(cost.ImageInputCost > 0 || cost.ImageOutputCost > 0)
}

func applyIndependentImageTokenRate(apiKey *APIKey, cost *CostBreakdown, tokenRate, imageRate float64) {
	if !independentImageTokenRateApplies(apiKey, cost) {
		return
	}
	nonImage := cost.InputCost + cost.OutputCost + cost.CacheCreationCost + cost.CacheReadCost
	images := cost.ImageInputCost + cost.ImageOutputCost
	cost.ActualCost = nonImage*math.Max(tokenRate, 0) + images*math.Max(imageRate, 0)
}

func imageUsageRateMultiplier(apiKey *APIKey, cost *CostBreakdown, tokenRate, imageRate float64) float64 {
	if cost == nil || cost.BillingMode != string(BillingModeToken) || independentImageTokenRateApplies(apiKey, cost) {
		return imageRate
	}
	return tokenRate
}
