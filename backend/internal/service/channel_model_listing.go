package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"
)

// Model catalogs use a single immutable channel lookup. A missing active channel
// leaves the existing provider catalog intact. Failed lookups never open a list.
func (s *ChannelService) listingPolicy(ctx context.Context, id int64) (*channelLookup, error) {
	if s == nil || id <= 0 {
		return nil, nil
	}
	lk, err := s.lookupGroupChannel(ctx, id)
	if err != nil || lk == nil || !lk.channel.RestrictModels {
		return nil, err
	}
	return lk, nil
}

func (lk *channelLookup) allowsListing(id int64, platform, model string, accounts []Account) bool {
	if lk == nil {
		return true
	}
	view := *lk
	if platform != "" {
		view.platform = platform
	}
	mapping := resolveMapping(&view, id, model)
	target := billingModelForRestriction(mapping.BillingModelSource, model, mapping.MappedModel)
	if target != "" {
		return !checkRestricted(&view, id, target)
	}
	if len(accounts) == 0 {
		return !checkRestricted(&view, id, mapping.MappedModel)
	}
	for i := range accounts {
		a := &accounts[i]
		if (platform == "" || a.Platform == platform) && a.IsModelSupported(mapping.MappedModel) && !checkRestricted(&view, id, a.GetMappedModel(mapping.MappedModel)) {
			return true
		}
	}
	return false
}

func (s *GatewayService) FilterChannelCatalog(ctx context.Context, id *int64, platform string, models []string) ([]string, bool) {
	if id == nil || platform == PlatformComposite {
		return models, false
	}
	lk, err := s.channelService.listingPolicy(ctx, *id)
	if err != nil {
		return []string{}, true
	}
	if lk == nil {
		return models, false
	}
	var accounts []Account
	if lk.channel.BillingModelSource == BillingModelSourceUpstream && s.accountRepo != nil {
		accounts, err = s.accountRepo.ListSchedulableByGroupID(ctx, *id)
		if err != nil || len(accounts) == 0 {
			return []string{}, true
		}
	}
	result := make([]string, 0, len(models))
	for _, model := range models {
		if lk.allowsListing(*id, platform, model, accounts) {
			result = append(result, model)
		}
	}
	return result, true
}

func (s *GatewayService) filterCompositeListing(ctx context.Context, id int64, endpoint string, models []string, accounts []Account, routes []CompositeModelRoute) []string {
	var lk *channelLookup
	if s.channelService != nil && id > 0 {
		var err error
		lk, err = s.channelService.lookupGroupChannel(ctx, id)
		if err != nil {
			return []string{}
		}
	}
	restricted := lk != nil && lk.channel.RestrictModels
	// System One requires an explicit grant even on unrestricted channels.
	// Keep unrelated catalogs on their original fast path.
	if !restricted {
		if endpoint != "" && endpoint != CompositeRouteEndpointSystemOne {
			return models
		}
		hasNative := false
		for _, route := range routes {
			if route.Enabled && route.Endpoint == CompositeRouteEndpointSystemOne {
				hasNative = true
				break
			}
		}
		if !hasNative {
			return models
		}
	}
	out := make([]string, 0, len(models))
	for _, model := range models {
		route, matched := matchCompositeRoute(routes, model, normalizeCompositeRouteEndpoint(endpoint))
		// The general catalog also contains exact endpoint-only aliases.
		// Check each available endpoint against its own winning route.
		if endpoint == "" {
			explicit := false
			available := false
			for _, candidate := range routes {
				if !candidate.Enabled || normalizeCompositeRouteMatchType(candidate.MatchType) != CompositeRouteMatchExact || strings.TrimSpace(candidate.PublicModel) != model {
					continue
				}
				explicit = true
				winner, ok := matchCompositeRoute(routes, model, normalizeCompositeRouteEndpoint(candidate.Endpoint))
				if ok && ((!restricted && winner.Endpoint != CompositeRouteEndpointSystemOne) || lk.allowsCompositeRoute(id, model, winner, accounts)) {
					available = true
					break
				}
			}
			if available {
				out = append(out, model)
				continue
			}
			if !matched {
				if native, ok := matchCompositeRoute(routes, model, CompositeRouteEndpointSystemOne); ok {
					// A native-only route cannot shadow a model served on a
					// regular endpoint with the same public name.
					if target, detected := DetectCompositeModelPlatform(model); detected && lk.allowsCompositeRoute(id, model, CompositeModelRoute{TargetPlatform: target}, accounts) {
						out = append(out, model)
						continue
					}
					route, matched = native, true
				}
			}
			if explicit && !matched {
				continue
			}
		}
		if !restricted && route.Endpoint != CompositeRouteEndpointSystemOne {
			out = append(out, model)
			continue
		}
		if !matched {
			route.TargetPlatform, _ = DetectCompositeModelPlatform(model)
		}
		if lk.allowsCompositeRoute(id, model, route, accounts) {
			out = append(out, model)
		}
	}
	return out
}

func (lk *channelLookup) allowsCompositeRoute(id int64, model string, route CompositeModelRoute, accounts []Account) bool {
	target := model
	platform := route.TargetPlatform
	if strings.TrimSpace(route.UpstreamModel) != "" {
		target = route.UpstreamModel
	}
	for i := range accounts {
		a := &accounts[i]
		if platform != "" && a.Platform != platform {
			continue
		}
		if lk == nil {
			if (route.Endpoint == CompositeRouteEndpointSystemOne && a.SupportsSystemOne(target)) || (route.Endpoint != CompositeRouteEndpointSystemOne && a.IsModelSupported(target)) {
				return true
			}
			continue
		}
		view := *lk
		view.platform = a.Platform
		mapped := resolveMapping(&view, id, target)
		if route.Endpoint == CompositeRouteEndpointSystemOne && !a.SupportsSystemOne(mapped.MappedModel) {
			continue
		}
		if a.IsModelSupported(mapped.MappedModel) && view.allowsListing(id, a.Platform, target, accounts[i:i+1]) {
			return true
		}
	}
	return false
}

func (s *OpenAIGatewayService) filterChannelManifest(ctx context.Context, group *Group, account *Account, body []byte) ([]byte, error) {
	if group == nil {
		return body, nil
	}
	lk, err := s.channelService.listingPolicy(ctx, group.ID)
	if err != nil || lk == nil {
		return body, err
	}
	var envelope map[string]json.RawMessage
	if err = json.Unmarshal(body, &envelope); err != nil {
		return nil, err
	}
	var models []json.RawMessage
	if err = json.Unmarshal(envelope["models"], &models); err != nil {
		return nil, err
	}
	filtered := make([]json.RawMessage, 0, len(models))
	for _, raw := range models {
		slug := strings.TrimSpace(gjson.GetBytes(raw, "slug").String())
		if slug != "" && lk.allowsListing(group.ID, account.Platform, slug, []Account{*account}) {
			filtered = append(filtered, raw)
		}
	}
	if len(filtered) == len(models) {
		return body, nil
	}
	envelope["models"], err = json.Marshal(filtered)
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope)
}
