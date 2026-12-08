package service

import (
	"context"
	"strings"
	"time"
)

// ModelAvailabilityDiagnosis reports whether a requested model is configured
// for at least one account in a group, ignoring transient runtime state such as
// rate limits, quota auto-pauses, and temp-unschedulable markers.
type ModelAvailabilityDiagnosis struct {
	HasAccountsInPool bool
	HasModelSupport   bool
	RetryAfterSeconds int
}

type ModelAvailabilityDiagnoser interface {
	DiagnoseModelAvailabilityForPlatform(
		ctx context.Context,
		groupID *int64,
		requestedModel string,
		platform string,
	) ModelAvailabilityDiagnosis
}

func (s *GatewayService) DiagnoseModelAvailabilityForPlatform(
	ctx context.Context,
	groupID *int64,
	requestedModel string,
	platform string,
) ModelAvailabilityDiagnosis {
	if s == nil {
		return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}
	}
	requestedModel = strings.TrimSpace(requestedModel)
	if requestedModel == "" || strings.TrimSpace(platform) == "" {
		return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}
	}

	var accounts []Account
	var err error
	if s.schedulerSnapshot != nil {
		var found bool
		_, forced := ResolvedTargetPlatformFromContext(ctx)
		accounts, found = localAccountsForAvailability(ctx, s.schedulerSnapshot, groupID, platform, forced)
		if !found {
			return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}
		}
	} else {
		accounts, _, err = s.listSchedulableAccounts(ctx, groupID, platform, false)
	}
	if err != nil {
		return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}
	}

	diag := ModelAvailabilityDiagnosis{}
	var earliest time.Duration
	for i := range accounts {
		diag.HasAccountsInPool = true
		if s.isModelSupportedByAccountWithContext(ctx, &accounts[i], requestedModel) {
			diag.HasModelSupport = true
			wait := persistedAccountCooldown(ctx, &accounts[i], requestedModel)
			if wait <= 0 {
				return diag
			}
			if earliest == 0 || wait < earliest {
				earliest = wait
			}
		}
	}
	diag.RetryAfterSeconds = clientRetryAfterSeconds(earliest, s.cfg)
	return diag
}

func localAccountsForAvailability(ctx context.Context, snapshot *SchedulerSnapshotService, groupID *int64, platform string, forced bool) ([]Account, bool) {
	if ctx.Err() != nil || snapshot.localSnapshot == nil {
		return nil, false
	}
	bucket := snapshot.bucketFor(groupID, platform, snapshot.resolveMode(platform, forced))
	if !snapshot.localSnapshotEnabledForBucket(bucket) {
		return nil, false
	}
	return snapshot.localSnapshot.Get(bucket, time.Now())
}

func persistedAccountCooldown(ctx context.Context, account *Account, model string) time.Duration {
	wait := account.GetModelRateLimitRemainingTimeWithContext(ctx, model)
	now := time.Now()
	for _, until := range []*time.Time{account.RateLimitResetAt, account.OverloadUntil, account.TempUnschedulableUntil} {
		if until != nil && until.Sub(now) > wait {
			wait = until.Sub(now)
		}
	}
	return wait
}
