package service

import (
	"context"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

func (s *OpenAIGatewayService) DiagnoseModelAvailabilityForPlatform(
	ctx context.Context,
	groupID *int64,
	requestedModel string,
	platform string,
) ModelAvailabilityDiagnosis {
	if s == nil {
		return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}
	}
	requestedModel = strings.TrimSpace(requestedModel)
	if requestedModel == "" {
		return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}
	}
	if strings.TrimSpace(platform) == "" {
		platform = PlatformOpenAI
	}

	var accounts []Account
	var err error
	if s.schedulerSnapshot != nil {
		var found bool
		accounts, found = localAccountsForAvailability(ctx, s.schedulerSnapshot, groupID, platform, false)
		if !found {
			return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}
		}
	} else {
		accounts, err = s.listSchedulableAccountsForPlatform(ctx, groupID, platform)
	}
	if err != nil {
		return ModelAvailabilityDiagnosis{HasAccountsInPool: true, HasModelSupport: true}
	}

	diag := ModelAvailabilityDiagnosis{}
	var earliest time.Duration
	allLimited := true
	for i := range accounts {
		diag.HasAccountsInPool = true
		if supportsOpenAIRequestModel(&accounts[i], requestedModel, false) {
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

func (s *OpenAIGatewayService) listSchedulableAccountsForPlatform(ctx context.Context, groupID *int64, platform string) ([]Account, error) {
	platform = strings.TrimSpace(platform)
	if platform == "" || platform == PlatformOpenAI {
		return s.listSchedulableAccounts(ctx, groupID)
	}
	if s.schedulerSnapshot != nil {
		accounts, _, err := listSchedulableAccountsForRequest(ctx, s.schedulerSnapshot, groupID, platform, false)
		return accounts, err
	}
	if s.cfg != nil && s.cfg.RunMode == config.RunModeSimple {
		return s.accountRepo.ListSchedulableByPlatform(ctx, platform)
	}
	if groupID != nil {
		return s.accountRepo.ListSchedulableByGroupIDAndPlatform(ctx, *groupID, platform)
	}
	return s.accountRepo.ListSchedulableUngroupedByPlatform(ctx, platform)
}
