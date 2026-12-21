package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/dgraph-io/ristretto"
)

const apiKeyAuthSnapshotVersion = 26 // v26: group 8K price, including explicit zero

var errAPIKeyAuthGroupPricingVersionChanged = errors.New("API key auth group pricing version changed")

type apiKeyAuthGroupPricingCacheEntry struct {
	version          int64
	videoModelPrices map[string]map[string]float64
	modelPricing     []ChannelModelPricing
}

type apiKeyAuthCacheConfig struct {
	l1Size        int
	l1TTL         time.Duration
	l2TTL         time.Duration
	negativeTTL   time.Duration
	jitterPercent int
	singleflight  bool
}

func newAPIKeyAuthCacheConfig(cfg *config.Config) apiKeyAuthCacheConfig {
	if cfg == nil {
		return apiKeyAuthCacheConfig{}
	}
	auth := cfg.APIKeyAuth
	return apiKeyAuthCacheConfig{
		l1Size:        auth.L1Size,
		l1TTL:         time.Duration(auth.L1TTLSeconds) * time.Second,
		l2TTL:         time.Duration(auth.L2TTLSeconds) * time.Second,
		negativeTTL:   time.Duration(auth.NegativeTTLSeconds) * time.Second,
		jitterPercent: auth.JitterPercent,
		singleflight:  auth.Singleflight,
	}
}

func (c apiKeyAuthCacheConfig) l1Enabled() bool {
	return c.l1Size > 0 && c.l1TTL > 0
}

func (c apiKeyAuthCacheConfig) l2Enabled() bool {
	return c.l2TTL > 0
}

func (c apiKeyAuthCacheConfig) negativeEnabled() bool {
	return c.negativeTTL > 0
}

// jitterTTL 为缓存 TTL 添加抖动，避免多个请求在同一时刻同时过期触发集中回源。
// 这里直接使用 rand/v2 的顶层函数：并发安全，无需全局互斥锁。
func (c apiKeyAuthCacheConfig) jitterTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return ttl
	}
	if c.jitterPercent <= 0 {
		return ttl
	}
	percent := c.jitterPercent
	if percent > 100 {
		percent = 100
	}
	delta := float64(percent) / 100
	randVal := rand.Float64()
	factor := 1 - delta + randVal*(2*delta)
	if factor <= 0 {
		return ttl
	}
	return time.Duration(float64(ttl) * factor)
}

func (s *APIKeyService) initAuthCache(cfg *config.Config) {
	s.authCfg = newAPIKeyAuthCacheConfig(cfg)
	if s.authCfg.negativeEnabled() {
		negativeSize := defaultNegativeAuthCacheSize
		if s.authCfg.l1Size > 0 && s.authCfg.l1Size < negativeSize {
			negativeSize = s.authCfg.l1Size
		}
		cache, err := ristretto.NewCache(&ristretto.Config{
			NumCounters: int64(negativeSize) * 10,
			MaxCost:     int64(negativeSize),
			BufferItems: 64,
		})
		if err == nil {
			s.authNegativeCacheL1 = cache
		}
	}
	if s.authCfg.l1Enabled() {
		cache, err := ristretto.NewCache(&ristretto.Config{
			NumCounters: int64(s.authCfg.l1Size) * 10,
			MaxCost:     int64(s.authCfg.l1Size),
			BufferItems: 64,
		})
		if err == nil {
			s.authCacheL1 = cache
		}
	}
}

// StartAuthCacheInvalidationSubscriber starts the Pub/Sub subscriber for L1 cache invalidation.
// This should be called after the service is fully initialized.
func (s *APIKeyService) StartAuthCacheInvalidationSubscriber(ctx context.Context) {
	if s.cache == nil || (s.authCacheL1 == nil && s.authNegativeCacheL1 == nil) {
		return
	}
	s.authInvalidationStart.Do(func() {
		subscriberCtx, cancel := context.WithCancel(ctx)
		subscriberCtx = withAuthCacheSubscriptionReady(subscriberCtx, func() {
			s.authInvalidationConnected.Store(true)
		})
		s.authInvalidationCancel = cancel
		s.authInvalidationWG.Add(1)
		go func() {
			defer s.authInvalidationWG.Done()
			backoff := time.Second
			for {
				err := s.cache.SubscribeAuthCacheInvalidation(subscriberCtx, func(cacheKey string) {
					s.invalidateLocalAuthCache(cacheKey)
				})
				wasConnected := s.authInvalidationConnected.Swap(false)
				if subscriberCtx.Err() != nil {
					return
				}
				if wasConnected {
					backoff = time.Second
				}
				s.authInvalidationFailures.Add(1)
				if err == nil {
					err = errors.New("auth cache invalidation subscription closed")
				}
				slog.Warn("auth cache invalidation subscriber failed; retrying", "error", err, "retry_in", backoff)
				timer := time.NewTimer(backoff)
				select {
				case <-subscriberCtx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
				if backoff < 30*time.Second {
					backoff *= 2
					if backoff > 30*time.Second {
						backoff = 30 * time.Second
					}
				}
			}
		}()
	})
}

type AuthCacheInvalidationSubscriberHealth struct {
	Connected bool   `json:"connected"`
	Failures  uint64 `json:"failures"`
}

func (s *APIKeyService) AuthCacheInvalidationSubscriberHealth() AuthCacheInvalidationSubscriberHealth {
	if s == nil {
		return AuthCacheInvalidationSubscriberHealth{}
	}
	return AuthCacheInvalidationSubscriberHealth{
		Connected: s.authInvalidationConnected.Load(),
		Failures:  s.authInvalidationFailures.Load(),
	}
}

func (s *APIKeyService) StopAuthCacheInvalidationSubscriber() {
	if s == nil {
		return
	}
	s.authInvalidationStop.Do(func() {
		if s.authInvalidationCancel != nil {
			s.authInvalidationCancel()
		}
		s.authInvalidationWG.Wait()
	})
}

func (s *APIKeyService) authCacheKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (s *APIKeyService) getAuthCacheEntry(ctx context.Context, cacheKey string) (*APIKeyAuthCacheEntry, bool) {
	if s.authCacheL1 != nil {
		if val, ok := s.authCacheL1.Get(cacheKey); ok {
			if entry, ok := val.(*APIKeyAuthCacheEntry); ok && entry != nil && (entry.localOrigin.IsZero() || time.Since(entry.localOrigin) < s.authCfg.l1TTL*(100+time.Duration(s.authCfg.jitterPercent))/100) {
				return entry, true
			}
		}
	}
	if s.authNegativeCacheL1 != nil {
		if val, ok := s.authNegativeCacheL1.Get(cacheKey); ok {
			if entry, ok := val.(*APIKeyAuthCacheEntry); ok && entry != nil && entry.NotFound {
				return entry, true
			}
		}
	}
	if s.cache == nil || !s.authCfg.l2Enabled() {
		return nil, false
	}
	started := time.Now()
	entry, err := s.cache.GetAuthCache(ctx, cacheKey)
	if err != nil || entry == nil {
		return nil, false
	}
	// Keep cache-owned entries immutable when an implementation shares them.
	localEntry := *entry
	localEntry.localOrigin = started
	entry = &localEntry
	s.setAuthCacheL1(cacheKey, entry)
	return entry, true
}

func (s *APIKeyService) setAuthCacheL1(cacheKey string, entry *APIKeyAuthCacheEntry) {
	if entry == nil {
		return
	}
	if entry.NotFound {
		if s.authNegativeCacheL1 != nil && s.authCfg.negativeTTL > 0 {
			_ = s.authNegativeCacheL1.SetWithTTL(cacheKey, entry, 1, s.authCfg.jitterTTL(s.authCfg.negativeTTL))
		}
		return
	}
	if s.authCacheL1 == nil {
		return
	}
	ttl := s.authCfg.l1TTL
	ttl = s.authCfg.jitterTTL(ttl)
	if !entry.localOrigin.IsZero() {
		ttl -= time.Since(entry.localOrigin)
	}
	if ttl <= 0 {
		return
	}
	_ = s.authCacheL1.SetWithTTL(cacheKey, entry, 1, ttl)
}

func (s *APIKeyService) setAuthCacheEntry(ctx context.Context, cacheKey string, entry *APIKeyAuthCacheEntry, ttl time.Duration) {
	if entry == nil {
		return
	}
	s.setAuthCacheL1(cacheKey, entry)
	if entry.NotFound || s.cache == nil || !s.authCfg.l2Enabled() {
		return
	}
	_ = s.cache.SetAuthCache(ctx, cacheKey, entry, s.authCfg.jitterTTL(ttl))
}

func (s *APIKeyService) deleteAuthCache(ctx context.Context, cacheKey string) {
	if s.authCacheL1 != nil {
		s.authCacheL1.Del(cacheKey)
	}
	if s.authNegativeCacheL1 != nil {
		s.authNegativeCacheL1.Del(cacheKey)
	}
	if s.cache == nil {
		return
	}
	_ = s.cache.DeleteAuthCache(ctx, cacheKey)
	// Publish invalidation message to other instances
	_ = s.cache.PublishAuthCacheInvalidation(ctx, cacheKey)
}

// invalidateLocalAuthCache is used by the durable cross-instance outbox worker.
// The worker owns Redis deletion and publication so a local pass never creates
// an unbounded retry path or duplicates the second safety pass.
func (s *APIKeyService) invalidateLocalAuthCache(cacheKey string) {
	if s == nil {
		return
	}
	if s.authCacheL1 != nil {
		s.authCacheL1.Del(cacheKey)
	}
	if s.authNegativeCacheL1 != nil {
		s.authNegativeCacheL1.Del(cacheKey)
	}
}

func (s *APIKeyService) loadAuthCacheEntry(ctx context.Context, key, cacheKey string) (*APIKeyAuthCacheEntry, error) {
	if s.authLookupSlots != nil {
		s.authLookupTotal.Add(1)
		select {
		case s.authLookupSlots <- struct{}{}:
			s.authLookupInFlight.Add(1)
			defer func() { <-s.authLookupSlots; s.authLookupInFlight.Add(-1) }()
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
			s.authLookupRejected.Add(1)
			return nil, ErrAPIKeyAuthOverloaded
		}
	}
	started := time.Now()
	apiKey, err := s.apiKeyRepo.GetByKeyForAuth(ctx, key)
	if err != nil {
		if errors.Is(err, ErrAPIKeyNotFound) {
			entry := &APIKeyAuthCacheEntry{NotFound: true}
			if s.authCfg.negativeEnabled() {
				// Invalid credentials are attacker-controlled and high-cardinality.
				// Keep their negative entries process-local and bounded; never amplify
				// random-key scans into Redis writes on the request path.
				s.setAuthCacheL1(cacheKey, entry)
			}
			return entry, nil
		}
		return nil, fmt.Errorf("get api key: %w", err)
	}
	apiKey.Key = key
	snapshot := s.snapshotFromAPIKey(ctx, apiKey)
	if snapshot == nil {
		return nil, fmt.Errorf("get api key: %w", ErrAPIKeyNotFound)
	}
	entry := &APIKeyAuthCacheEntry{Snapshot: snapshot, localOrigin: started}
	s.setAuthCacheEntry(ctx, cacheKey, entry, s.authCfg.l2TTL)
	return entry, nil
}

func (s *APIKeyService) applyAuthCacheEntry(ctx context.Context, key string, entry *APIKeyAuthCacheEntry) (*APIKey, bool, error) {
	if entry == nil {
		return nil, false, nil
	}
	if entry.NotFound {
		return nil, true, ErrAPIKeyNotFound
	}
	if entry.Snapshot == nil {
		return nil, false, nil
	}
	if entry.Snapshot.Version != apiKeyAuthSnapshotVersion {
		return nil, false, nil
	}
	apiKey := s.snapshotToAPIKey(key, entry.Snapshot)
	if err := s.hydrateDetachedAuthGroupPricing(ctx, apiKey, entry.Snapshot.Group); err != nil {
		if errors.Is(err, errAPIKeyAuthGroupPricingVersionChanged) {
			return nil, false, nil
		}
		return nil, true, err
	}
	return apiKey, true, nil
}

func apiKeyAuthGroupPricingVersion(group *Group) int64 {
	if group == nil || group.UpdatedAt.IsZero() {
		return 0
	}
	return group.UpdatedAt.UnixNano()
}

func apiKeyAuthGroupHasDetachedPricing(group *Group) bool {
	return group != nil && (len(group.VideoModelPrices) > 0 || len(group.ModelPricing) > 0)
}

func cloneAPIKeyAuthGroupPricing(group *Group) apiKeyAuthGroupPricingCacheEntry {
	if group == nil {
		return apiKeyAuthGroupPricingCacheEntry{}
	}
	return apiKeyAuthGroupPricingCacheEntry{
		version:          apiKeyAuthGroupPricingVersion(group),
		videoModelPrices: cloneGroupVideoModelPrices(group.VideoModelPrices),
		modelPricing:     cloneChannelModelPricingList(group.ModelPricing),
	}
}

func applyAPIKeyAuthGroupPricing(group *Group, pricing apiKeyAuthGroupPricingCacheEntry) {
	if group == nil {
		return
	}
	// Cached pricing is immutable after publication. Share it across API keys so
	// authentication does not deep-copy a potentially large table per request.
	group.VideoModelPrices = pricing.videoModelPrices
	group.ModelPricing = pricing.modelPricing
}

func (s *APIKeyService) cacheAPIKeyAuthGroupPricing(group *Group) {
	if s == nil || group == nil || group.ID <= 0 || !apiKeyAuthGroupHasDetachedPricing(group) {
		return
	}
	s.authGroupPricingCache.Store(group.ID, cloneAPIKeyAuthGroupPricing(group))
}

func (s *APIKeyService) hydrateDetachedAuthGroupPricing(ctx context.Context, apiKey *APIKey, snapshot *APIKeyAuthGroupSnapshot) error {
	if s == nil || apiKey == nil || apiKey.Group == nil || snapshot == nil || !snapshot.HasDetachedPricing {
		return nil
	}
	if cached, ok := s.authGroupPricingCache.Load(snapshot.ID); ok {
		if pricing, valid := cached.(apiKeyAuthGroupPricingCacheEntry); valid && pricing.version == snapshot.DetachedPricingVersion {
			applyAPIKeyAuthGroupPricing(apiKey.Group, pricing)
			return nil
		}
	}
	if s.groupRepo == nil {
		return errors.New("group repository is unavailable for detached auth pricing")
	}
	cacheKey := strconv.FormatInt(snapshot.ID, 10) + ":" + strconv.FormatInt(snapshot.DetachedPricingVersion, 10)
	value, err, _ := s.authGroupPricingSF.Do(cacheKey, func() (any, error) {
		if cached, ok := s.authGroupPricingCache.Load(snapshot.ID); ok {
			if pricing, valid := cached.(apiKeyAuthGroupPricingCacheEntry); valid && pricing.version == snapshot.DetachedPricingVersion {
				return pricing, nil
			}
		}
		// Authentication only needs the group's detached pricing payload here.
		// Avoid GetByID because it also loads account statistics that are unrelated
		// to request authentication and add extra queries on a cold group cache.
		group, loadErr := s.groupRepo.GetByIDLite(ctx, snapshot.ID)
		if loadErr != nil {
			return nil, loadErr
		}
		pricing := cloneAPIKeyAuthGroupPricing(group)
		if pricing.version != snapshot.DetachedPricingVersion {
			return nil, errAPIKeyAuthGroupPricingVersionChanged
		}
		s.authGroupPricingCache.Store(snapshot.ID, pricing)
		return pricing, nil
	})
	if err != nil {
		return fmt.Errorf("hydrate detached auth group pricing: %w", err)
	}
	pricing, ok := value.(apiKeyAuthGroupPricingCacheEntry)
	if !ok {
		return errors.New("hydrate detached auth group pricing: unexpected cache value")
	}
	applyAPIKeyAuthGroupPricing(apiKey.Group, pricing)
	return nil
}

func (s *APIKeyService) snapshotFromAPIKey(ctx context.Context, apiKey *APIKey) *APIKeyAuthSnapshot {
	if apiKey == nil || apiKey.User == nil {
		return nil
	}
	snapshot := &APIKeyAuthSnapshot{
		Version:               apiKeyAuthSnapshotVersion,
		APIKeyID:              apiKey.ID,
		UserID:                apiKey.UserID,
		GroupID:               apiKey.GroupID,
		Name:                  apiKey.Name,
		Status:                apiKey.Status,
		IPWhitelist:           apiKey.IPWhitelist,
		IPBlacklist:           apiKey.IPBlacklist,
		Quota:                 apiKey.Quota,
		GeminiCachePending:    apiKey.GeminiCachePending,
		GeminiCacheGeneration: apiKey.GeminiCacheGeneration,
		QuotaUsed:             apiKey.QuotaUsed,
		ExpiresAt:             apiKey.ExpiresAt,
		RateLimit5h:           apiKey.RateLimit5h,
		RateLimit1d:           apiKey.RateLimit1d,
		RateLimit7d:           apiKey.RateLimit7d,
		User: APIKeyAuthUserSnapshot{
			ID:                         apiKey.User.ID,
			Status:                     apiKey.User.Status,
			Role:                       apiKey.User.Role,
			Balance:                    apiKey.User.Balance,
			Concurrency:                apiKey.User.Concurrency,
			AllowedGroups:              apiKey.User.AllowedGroups,
			RestrictPublicGroups:       apiKey.User.RestrictPublicGroups,
			Email:                      apiKey.User.Email,
			Username:                   apiKey.User.Username,
			BalanceNotifyEnabled:       apiKey.User.BalanceNotifyEnabled,
			BalanceNotifyThresholdType: apiKey.User.BalanceNotifyThresholdType,
			BalanceNotifyThreshold:     apiKey.User.BalanceNotifyThreshold,
			BalanceNotifyExtraEmails:   apiKey.User.BalanceNotifyExtraEmails,
			TotalRecharged:             apiKey.User.TotalRecharged,
			RPMLimit:                   apiKey.User.RPMLimit,
		},
	}

	// 填充 (user, group) RPM override —— snapshot 构建时查一次 DB，后续请求零 DB 往返。
	if apiKey.GroupID != nil && *apiKey.GroupID > 0 && s.userGroupRateRepo != nil {
		override, err := s.userGroupRateRepo.GetRPMOverrideByUserAndGroup(ctx, apiKey.UserID, *apiKey.GroupID)
		if err == nil {
			snapshot.User.UserGroupRPMOverride = override
			snapshot.User.UserGroupRPMOverrideGroupID = *apiKey.GroupID
		}
		// Only failed lookups remain unknown; a successful nil is cached for this group.
	}
	if apiKey.Group != nil {
		s.cacheAPIKeyAuthGroupPricing(apiKey.Group)
		adaptiveTTFTPolicy := adaptiveTTFTSwitchPolicyForGroup(apiKey.Group)
		snapshot.Group = &APIKeyAuthGroupSnapshot{
			ID:                                apiKey.Group.ID,
			Name:                              apiKey.Group.Name,
			I18n:                              apiKey.Group.I18n.Clone(),
			Platform:                          apiKey.Group.Platform,
			IsExclusive:                       apiKey.Group.IsExclusive,
			Status:                            apiKey.Group.Status,
			SubscriptionType:                  apiKey.Group.SubscriptionType,
			RateMultiplier:                    apiKey.Group.RateMultiplier,
			UpstreamBillingGuardMaxMultiplier: apiKey.Group.UpstreamBillingGuardMaxMultiplier,
			UpstreamBillingGuardMinMultiplier: apiKey.Group.UpstreamBillingGuardMinMultiplier,
			PeakRateEnabled:                   apiKey.Group.PeakRateEnabled,
			PeakStart:                         apiKey.Group.PeakStart,
			PeakEnd:                           apiKey.Group.PeakEnd,
			PeakRateMultiplier:                apiKey.Group.PeakRateMultiplier,
			DailyLimitUSD:                     apiKey.Group.DailyLimitUSD,
			WeeklyLimitUSD:                    apiKey.Group.WeeklyLimitUSD,
			MonthlyLimitUSD:                   apiKey.Group.MonthlyLimitUSD,
			AllowImageGeneration:              apiKey.Group.AllowImageGeneration,
			ImageCountBilling:                 apiKey.Group.ImageCountBilling,
			AllowBatchImageGeneration:         apiKey.Group.AllowBatchImageGeneration,
			ImageRateIndependent:              apiKey.Group.ImageRateIndependent,
			ImageRateMultiplier:               apiKey.Group.ImageRateMultiplier,
			ImagePrice1K:                      apiKey.Group.ImagePrice1K,
			ImagePrice2K:                      apiKey.Group.ImagePrice2K,
			ImagePrice4K:                      apiKey.Group.ImagePrice4K,
			ImagePrice8K:                      apiKey.Group.ImagePrice8K,
			BatchImageDiscountMultiplier:      apiKey.Group.BatchImageDiscountMultiplier,
			BatchImageHoldMultiplier:          apiKey.Group.BatchImageHoldMultiplier,
			VideoRateIndependent:              apiKey.Group.VideoRateIndependent,
			VideoRateMultiplier:               apiKey.Group.VideoRateMultiplier,
			VideoPrice480P:                    apiKey.Group.VideoPrice480P,
			VideoPrice720P:                    apiKey.Group.VideoPrice720P,
			VideoPrice1080P:                   apiKey.Group.VideoPrice1080P,
			WebSearchPricePerCall:             apiKey.Group.WebSearchPricePerCall,
			SearchPricePer1K:                  apiKey.Group.SearchPricePer1K,
			AudioRealtimePricePerMin:          apiKey.Group.AudioRealtimePricePerMin,
			AudioTTSPricePerMillionChars:      apiKey.Group.AudioTTSPricePerMillionChars,
			AudioSTTPricePerHour:              apiKey.Group.AudioSTTPricePerHour,
			LongContextPricingEnabled:         apiKey.Group.LongContextPricingEnabled,
			// The auth query intentionally omits the large pricing columns, so the
			// compact snapshot cannot determine whether pricing is configured.
			// Use the group version as the hydration marker to preserve billing
			// correctness; the per-process group cache and singleflight collapse
			// the lookup to one read per group/version.
			HasDetachedPricing:                   apiKeyAuthGroupPricingVersion(apiKey.Group) > 0,
			DetachedPricingVersion:               apiKeyAuthGroupPricingVersion(apiKey.Group),
			ClaudeCodeOnly:                       apiKey.Group.ClaudeCodeOnly,
			FallbackGroupID:                      apiKey.Group.FallbackGroupID,
			FallbackGroupIDOnInvalidRequest:      apiKey.Group.FallbackGroupIDOnInvalidRequest,
			ModelRouting:                         apiKey.Group.ModelRouting,
			ModelRoutingEnabled:                  apiKey.Group.ModelRoutingEnabled,
			MCPXMLInject:                         apiKey.Group.MCPXMLInject,
			SupportedModelScopes:                 apiKey.Group.SupportedModelScopes,
			AllowMessagesDispatch:                apiKey.Group.AllowMessagesDispatch,
			AllowLive:                            apiKey.Group.AllowLive,
			EdgeProtectionEnabled:                apiKey.Group.EdgeProtectionEnabled,
			RequireOAuthOnly:                     apiKey.Group.RequireOAuthOnly,
			RequirePrivacySet:                    apiKey.Group.RequirePrivacySet,
			DefaultMappedModel:                   apiKey.Group.DefaultMappedModel,
			MessagesDispatchModelConfig:          apiKey.Group.MessagesDispatchModelConfig,
			ModelsListConfig:                     apiKey.Group.ModelsListConfig,
			CodexModelsManifestConfig:            apiKey.Group.CodexModelsManifestConfig,
			StrictModelPriorityOnModelMismatch:   apiKey.Group.StrictModelPriorityOnModelMismatch,
			AccountSchedulingStrategy:            NormalizeAccountSchedulingStrategy(apiKey.Group.AccountSchedulingStrategy),
			AdaptiveTTFTSwitchEnabled:            adaptiveTTFTPolicy.enabled,
			AdaptiveTTFTSwitchThresholdSeconds:   int(adaptiveTTFTPolicy.thresholdMs / 1000),
			AdaptiveHealthSampleFreshnessMinutes: int(adaptiveTTFTPolicy.sampleFreshness / time.Minute),
			RPMLimit:                             apiKey.Group.RPMLimit,
			ForceOpenAIFast:                      apiKey.Group.ForceOpenAIFast,
			MaxReasoningEffort:                   apiKey.Group.MaxReasoningEffort,
			MaxReasoningEffortOverLimit:          apiKey.Group.MaxReasoningEffortOverLimit,
			ReasoningEffortMappings:              apiKey.Group.ReasoningEffortMappings,
		}
	}
	return snapshot
}

func (s *APIKeyService) snapshotToAPIKey(key string, snapshot *APIKeyAuthSnapshot) *APIKey {
	if snapshot == nil {
		return nil
	}
	apiKey := &APIKey{
		ID:                    snapshot.APIKeyID,
		UserID:                snapshot.UserID,
		GroupID:               snapshot.GroupID,
		Key:                   key,
		Name:                  snapshot.Name,
		Status:                snapshot.Status,
		IPWhitelist:           snapshot.IPWhitelist,
		IPBlacklist:           snapshot.IPBlacklist,
		Quota:                 snapshot.Quota,
		GeminiCachePending:    snapshot.GeminiCachePending,
		GeminiCacheGeneration: snapshot.GeminiCacheGeneration,
		QuotaUsed:             snapshot.QuotaUsed,
		ExpiresAt:             snapshot.ExpiresAt,
		RateLimit5h:           snapshot.RateLimit5h,
		RateLimit1d:           snapshot.RateLimit1d,
		RateLimit7d:           snapshot.RateLimit7d,
		User: &User{
			ID:                          snapshot.User.ID,
			Status:                      snapshot.User.Status,
			Role:                        snapshot.User.Role,
			Balance:                     snapshot.User.Balance,
			Concurrency:                 snapshot.User.Concurrency,
			AllowedGroups:               snapshot.User.AllowedGroups,
			RestrictPublicGroups:        snapshot.User.RestrictPublicGroups,
			Email:                       snapshot.User.Email,
			Username:                    snapshot.User.Username,
			BalanceNotifyEnabled:        snapshot.User.BalanceNotifyEnabled,
			BalanceNotifyThresholdType:  snapshot.User.BalanceNotifyThresholdType,
			BalanceNotifyThreshold:      snapshot.User.BalanceNotifyThreshold,
			BalanceNotifyExtraEmails:    snapshot.User.BalanceNotifyExtraEmails,
			TotalRecharged:              snapshot.User.TotalRecharged,
			RPMLimit:                    snapshot.User.RPMLimit,
			UserGroupRPMOverride:        snapshot.User.UserGroupRPMOverride,
			UserGroupRPMOverrideGroupID: snapshot.User.UserGroupRPMOverrideGroupID,
		},
	}
	if snapshot.Group != nil {
		adaptiveTTFTPolicy := adaptiveTTFTSwitchPolicyFromValues(snapshot.Group.AdaptiveTTFTSwitchEnabled, snapshot.Group.AdaptiveTTFTSwitchThresholdSeconds, snapshot.Group.AdaptiveHealthSampleFreshnessMinutes)
		apiKey.Group = &Group{
			ID:                                   snapshot.Group.ID,
			Name:                                 snapshot.Group.Name,
			I18n:                                 snapshot.Group.I18n.Clone(),
			Platform:                             snapshot.Group.Platform,
			IsExclusive:                          snapshot.Group.IsExclusive,
			Status:                               snapshot.Group.Status,
			Hydrated:                             true,
			SubscriptionType:                     snapshot.Group.SubscriptionType,
			RateMultiplier:                       snapshot.Group.RateMultiplier,
			UpstreamBillingGuardMaxMultiplier:    snapshot.Group.UpstreamBillingGuardMaxMultiplier,
			UpstreamBillingGuardMinMultiplier:    snapshot.Group.UpstreamBillingGuardMinMultiplier,
			PeakRateEnabled:                      snapshot.Group.PeakRateEnabled,
			PeakStart:                            snapshot.Group.PeakStart,
			PeakEnd:                              snapshot.Group.PeakEnd,
			PeakRateMultiplier:                   snapshot.Group.PeakRateMultiplier,
			DailyLimitUSD:                        snapshot.Group.DailyLimitUSD,
			WeeklyLimitUSD:                       snapshot.Group.WeeklyLimitUSD,
			MonthlyLimitUSD:                      snapshot.Group.MonthlyLimitUSD,
			AllowImageGeneration:                 snapshot.Group.AllowImageGeneration,
			ImageCountBilling:                    snapshot.Group.ImageCountBilling,
			AllowBatchImageGeneration:            snapshot.Group.AllowBatchImageGeneration,
			ImageRateIndependent:                 snapshot.Group.ImageRateIndependent,
			ImageRateMultiplier:                  snapshot.Group.ImageRateMultiplier,
			ImagePrice1K:                         snapshot.Group.ImagePrice1K,
			ImagePrice2K:                         snapshot.Group.ImagePrice2K,
			ImagePrice4K:                         snapshot.Group.ImagePrice4K,
			ImagePrice8K:                         snapshot.Group.ImagePrice8K,
			BatchImageDiscountMultiplier:         snapshot.Group.BatchImageDiscountMultiplier,
			BatchImageHoldMultiplier:             snapshot.Group.BatchImageHoldMultiplier,
			VideoRateIndependent:                 snapshot.Group.VideoRateIndependent,
			VideoRateMultiplier:                  snapshot.Group.VideoRateMultiplier,
			VideoPrice480P:                       snapshot.Group.VideoPrice480P,
			VideoPrice720P:                       snapshot.Group.VideoPrice720P,
			VideoPrice1080P:                      snapshot.Group.VideoPrice1080P,
			WebSearchPricePerCall:                snapshot.Group.WebSearchPricePerCall,
			SearchPricePer1K:                     snapshot.Group.SearchPricePer1K,
			AudioRealtimePricePerMin:             snapshot.Group.AudioRealtimePricePerMin,
			AudioTTSPricePerMillionChars:         snapshot.Group.AudioTTSPricePerMillionChars,
			AudioSTTPricePerHour:                 snapshot.Group.AudioSTTPricePerHour,
			LongContextPricingEnabled:            snapshot.Group.LongContextPricingEnabled,
			ClaudeCodeOnly:                       snapshot.Group.ClaudeCodeOnly,
			FallbackGroupID:                      snapshot.Group.FallbackGroupID,
			FallbackGroupIDOnInvalidRequest:      snapshot.Group.FallbackGroupIDOnInvalidRequest,
			ModelRouting:                         snapshot.Group.ModelRouting,
			ModelRoutingEnabled:                  snapshot.Group.ModelRoutingEnabled,
			MCPXMLInject:                         snapshot.Group.MCPXMLInject,
			SupportedModelScopes:                 snapshot.Group.SupportedModelScopes,
			AllowMessagesDispatch:                snapshot.Group.AllowMessagesDispatch,
			AllowLive:                            snapshot.Group.AllowLive,
			EdgeProtectionEnabled:                snapshot.Group.EdgeProtectionEnabled,
			RequireOAuthOnly:                     snapshot.Group.RequireOAuthOnly,
			RequirePrivacySet:                    snapshot.Group.RequirePrivacySet,
			DefaultMappedModel:                   snapshot.Group.DefaultMappedModel,
			MessagesDispatchModelConfig:          snapshot.Group.MessagesDispatchModelConfig,
			ModelsListConfig:                     snapshot.Group.ModelsListConfig,
			CodexModelsManifestConfig:            snapshot.Group.CodexModelsManifestConfig,
			StrictModelPriorityOnModelMismatch:   snapshot.Group.StrictModelPriorityOnModelMismatch,
			AccountSchedulingStrategy:            NormalizeAccountSchedulingStrategy(snapshot.Group.AccountSchedulingStrategy),
			AdaptiveTTFTSwitchEnabled:            adaptiveTTFTPolicy.enabled,
			AdaptiveTTFTSwitchThresholdSeconds:   int(adaptiveTTFTPolicy.thresholdMs / 1000),
			AdaptiveHealthSampleFreshnessMinutes: int(adaptiveTTFTPolicy.sampleFreshness / time.Minute),
			RPMLimit:                             snapshot.Group.RPMLimit,
			ForceOpenAIFast:                      snapshot.Group.ForceOpenAIFast,
			MaxReasoningEffort:                   snapshot.Group.MaxReasoningEffort,
			MaxReasoningEffortOverLimit:          snapshot.Group.MaxReasoningEffortOverLimit,
			ReasoningEffortMappings:              snapshot.Group.ReasoningEffortMappings,
		}
	}
	s.compileAPIKeyIPRules(apiKey)
	return apiKey
}
