package service

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

type providerBucketRepairContextKey struct{}

var errProviderBucketBusy = errors.New("provider snapshot bucket is already rebuilding")

type additionalProviderSchedulerCache struct {
	SchedulerCache
	accounts AccountRepository
	groups   GroupRepository
	snapshot *SchedulerSnapshotService
}

func (c additionalProviderSchedulerCache) TryLockBucket(ctx context.Context, bucket SchedulerBucket, ttl time.Duration) (bool, error) {
	locked, err := c.SchedulerCache.TryLockBucket(ctx, bucket, ttl)
	if err == nil && !locked && ctx.Value(providerBucketRepairContextKey{}) == true {
		return false, errProviderBucketBusy
	}
	return locked, err
}

func (c additionalProviderSchedulerCache) ListBuckets(ctx context.Context) ([]SchedulerBucket, error) {
	buckets, err := c.SchedulerCache.ListBuckets(ctx)
	if err != nil {
		return nil, err
	}
	if len(buckets) == 0 {
		buckets, err = c.snapshot.defaultBuckets(ctx)
		if err != nil {
			return nil, err
		}
	}
	appendGroup := func(groupID int64, platform string) {
		buckets = append(buckets,
			SchedulerBucket{GroupID: groupID, Platform: platform, Mode: SchedulerModeSingle},
			SchedulerBucket{GroupID: groupID, Platform: platform, Mode: SchedulerModeForced})
	}
	for _, platform := range []string{PlatformCommandCode, PlatformCline, PlatformOllamaCloud} {
		appendGroup(0, platform)
		if c.groups == nil {
			continue
		}
		groups, err := c.groups.ListActiveByPlatform(ctx, platform)
		if err != nil {
			// A provider discovery failure must not prevent existing buckets from rebuilding.
			continue
		}
		for _, group := range groups {
			appendGroup(group.ID, platform)
		}
	}
	if c.accounts != nil {
		accounts, err := c.accounts.ListSchedulableByPlatforms(ctx, []string{PlatformCommandCode, PlatformCline, PlatformOllamaCloud})
		if err == nil {
			for _, account := range accounts {
				for _, groupID := range account.GroupIDs {
					appendGroup(groupID, account.Platform)
				}
			}
		}
	}
	return dedupeBuckets(buckets), nil
}

type additionalProviderSchedulerOutbox struct {
	SchedulerOutboxRepository
	snapshot *SchedulerSnapshotService
	// Only the snapshot service's outbox polling worker calls ListAfter.
	pendingBuckets  map[batchSeenKey]struct{}
	pendingAccounts map[int64]struct{}
}

func (o *additionalProviderSchedulerOutbox) ListAfter(ctx context.Context, afterID int64, limit int) ([]SchedulerOutboxEvent, error) {
	events, err := o.SchedulerOutboxRepository.ListAfter(ctx, afterID, limit)
	if err != nil {
		return nil, err
	}
	if o.pendingBuckets == nil {
		o.pendingBuckets = make(map[batchSeenKey]struct{})
		o.pendingAccounts = make(map[int64]struct{})
	}
	for _, event := range events {
		switch event.EventType {
		case SchedulerOutboxEventAccountChanged:
			platform, _ := event.Payload["deleted_provider_platform"].(string)
			if IsAdditionalAPIKeyProvider(platform) {
				o.queueProviderBuckets(platform, parseInt64Slice(event.Payload["group_ids"]))
			}
		case SchedulerOutboxEventAccountBulkChanged:
			if changed, _ := event.Payload["account_eligibility_changed"].(bool); changed {
				for _, id := range parseInt64Slice(event.Payload["account_ids"]) {
					if id > 0 {
						o.pendingAccounts[id] = struct{}{}
					}
				}
			}
		}
	}
	if len(o.pendingAccounts) != 0 || len(o.pendingBuckets) != 0 {
		rebuildCtx, cancel := context.WithTimeout(context.WithValue(ctx, providerBucketRepairContextKey{}, true), 2*time.Second)
		defer cancel()
		o.rebuildProviderBuckets(rebuildCtx)
	}
	return events, nil
}

func (o *additionalProviderSchedulerOutbox) queueProviderBuckets(platform string, groupIDs []int64) {
	o.pendingBuckets[batchSeenKey{0, platform}] = struct{}{}
	for _, id := range o.snapshot.normalizeGroupIDs(groupIDs) {
		o.pendingBuckets[batchSeenKey{id, platform}] = struct{}{}
	}
}

// Provider bucket repairs retry independently so a transient rebuild failure
// cannot stop normal outbox events or hold the shared watermark.
func (o *additionalProviderSchedulerOutbox) rebuildProviderBuckets(ctx context.Context) {
	if len(o.pendingAccounts) != 0 && o.snapshot.accountRepo != nil {
		ids := make([]int64, 0, min(len(o.pendingAccounts), 200))
		for id := range o.pendingAccounts {
			ids = append(ids, id)
			if len(ids) == cap(ids) {
				break
			}
		}
		accounts, err := o.snapshot.accountRepo.GetByIDs(ctx, ids)
		if err != nil {
			logger.LegacyPrintf("service.scheduler_snapshot", "[Scheduler] provider bulk account lookup failed: %v", err)
		} else {
			for _, account := range accounts {
				if account != nil && IsAdditionalAPIKeyProvider(account.Platform) {
					o.queueProviderBuckets(account.Platform, account.GroupIDs)
				}
			}
			for _, id := range ids {
				delete(o.pendingAccounts, id)
			}
		}
	}
	for key := range o.pendingBuckets {
		if ctx.Err() != nil {
			return
		}
		if err := o.snapshot.rebuildBucketsForPlatform(ctx, key.platform, []int64{key.groupID}, "provider_account_membership", nil); err != nil {
			if !errors.Is(err, errProviderBucketBusy) {
				logger.LegacyPrintf("service.scheduler_snapshot", "[Scheduler] provider bucket rebuild failed: platform=%s group=%d err=%v", key.platform, key.groupID, err)
			}
			continue
		}
		delete(o.pendingBuckets, key)
	}
}
