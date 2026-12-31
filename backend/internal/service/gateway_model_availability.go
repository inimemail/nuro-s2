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
	AllRateLimited    bool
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
	allLimited := true
	for i := range accounts {
		diag.HasAccountsInPool = true
		if s.isModelSupportedByAccountWithContext(ctx, &accounts[i], requestedModel) {
			diag.HasModelSupport = true
			wait, limited := persistedAccountCooldown(ctx, &accounts[i], requestedModel)
			allLimited = allLimited && limited && accounts[i].Platform == platform
			if wait <= 0 {
				return diag
			}
			if earliest == 0 || wait < earliest {
				earliest = wait
			}
		}
	}
	diag.RetryAfterSeconds = clientRetryAfterSeconds(earliest, s.cfg)
	diag.AllRateLimited = diag.HasModelSupport && allLimited && diag.RetryAfterSeconds > 0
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

// A cooldown can come from overload or temporary suspension. Report a rate
// limit only when lifting that limit alone would make this account eligible.
func persistedAccountCooldown(ctx context.Context, account *Account, model string) (time.Duration, bool) {
	wait := account.GetModelRateLimitRemainingTimeWithContext(ctx, model)
	now := time.Now()
	if until := account.RateLimitResetAt; until != nil && until.Sub(now) > wait {
		wait = until.Sub(now)
	}
	rateLimited := wait > 0
	for _, until := range []*time.Time{account.OverloadUntil, account.TempUnschedulableUntil} {
		if until != nil && until.Sub(now) > wait {
			wait = until.Sub(now)
		}
	}
	if !rateLimited || account.IsShadow() || account.IsImagePoolMode() || account.Platform == PlatformCline || account.Platform == PlatformCommandCode {
		return wait, false
	}
	eligible := *account
	eligible.RateLimitResetAt = nil
	return wait, eligible.IsSchedulable()
}
