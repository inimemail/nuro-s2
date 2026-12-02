//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSchedulerSnapshotOutboxReplay(t *testing.T) {
	ctx := context.Background()
	rdb := testRedis(t)
	client := testEntClient(t)

	_, _ = integrationDB.ExecContext(ctx, "TRUNCATE scheduler_outbox")

	accountRepo := newAccountRepositoryWithSQL(client, integrationDB, nil)
	outboxRepo := NewSchedulerOutboxRepository(integrationDB)
	cache := NewSchedulerCache(rdb)

	cfg := &config.Config{
		RunMode: config.RunModeStandard,
		Gateway: config.GatewayConfig{
			Scheduling: config.GatewaySchedulingConfig{
				OutboxPollIntervalSeconds:  1,
				FullRebuildIntervalSeconds: 0,
				DbFallbackEnabled:          true,
			},
		},
	}

	account := &service.Account{
		Name:        "outbox-replay-" + time.Now().Format("150405.000000"),
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Concurrency: 3,
		Priority:    1,
		Credentials: map[string]any{},
		Extra:       map[string]any{},
	}
	require.NoError(t, accountRepo.Create(ctx, account))
	require.NoError(t, cache.SetAccount(ctx, account))

	svc := service.NewSchedulerSnapshotService(cache, outboxRepo, accountRepo, nil, cfg, nil)
	svc.Start()
	t.Cleanup(svc.Stop)

	require.NoError(t, accountRepo.UpdateLastUsed(ctx, account.ID))
	updated, err := accountRepo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.NotNil(t, updated.LastUsedAt)
	expectedUnix := updated.LastUsedAt.Unix()

	require.Eventually(t, func() bool {
		cached, err := cache.GetAccount(ctx, account.ID)
		if err != nil || cached == nil || cached.LastUsedAt == nil {
			return false
		}
		return cached.LastUsedAt.Unix() == expectedUnix
	}, 5*time.Second, 100*time.Millisecond)
}

func TestAdditionalProviderSnapshotsAcrossReplicasWithoutDBFallback(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	rdb := testRedis(t)
	cache := NewSchedulerCache(rdb)
	accounts := newAccountRepositoryWithSQL(client, integrationDB, cache)
	groups := NewGroupRepository(client, integrationDB)
	outbox := NewSchedulerOutboxRepository(integrationDB)
	cfg := &config.Config{
		RunMode: config.RunModeStandard,
		Gateway: config.GatewayConfig{Scheduling: config.GatewaySchedulingConfig{
			OutboxPollIntervalSeconds: 1, DbFallbackEnabled: false,
		}},
	}
	group := &service.Group{Name: "command-code-" + time.Now().Format("150405.000000"), Platform: service.PlatformCommandCode, Status: service.StatusActive}
	require.NoError(t, groups.Create(ctx, group))
	account := &service.Account{
		Name: "command-code-fixture", Platform: service.PlatformCommandCode, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{"api_key": "fixture"},
	}
	require.NoError(t, accounts.Create(ctx, account))
	require.NoError(t, accounts.BindGroups(ctx, account.ID, []int64{group.ID}))

	first := service.ProvideSchedulerSnapshotService(cache, outbox, accounts, groups, cfg, nil)
	second := service.ProvideSchedulerSnapshotService(cache, outbox, accounts, groups, cfg, nil)
	t.Cleanup(first.Stop)
	t.Cleanup(second.Stop)
	for _, replica := range []*service.SchedulerSnapshotService{first, second} {
		candidates, _, err := replica.ListSchedulableAccounts(ctx, &group.ID, account.Platform, false)
		require.NoError(t, err)
		require.Len(t, candidates, 1)
		require.Equal(t, account.ID, candidates[0].ID)
	}

	bucket := service.SchedulerBucket{GroupID: group.ID, Platform: account.Platform, Mode: service.SchedulerModeSingle}
	disabled, enabled := false, true
	_, err := accounts.BulkUpdate(ctx, []int64{account.ID}, service.AccountBulkUpdate{Schedulable: &disabled})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		rows, _, err := cache.GetSnapshot(ctx, bucket)
		return err == nil && len(rows) == 0
	}, 5*time.Second, 50*time.Millisecond)
	_, err = accounts.BulkUpdate(ctx, []int64{account.ID}, service.AccountBulkUpdate{Schedulable: &enabled})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		rows, _, err := second.ListSchedulableAccounts(ctx, &group.ID, account.Platform, false)
		return err == nil && len(rows) == 1 && rows[0].ID == account.ID && rows[0].Schedulable
	}, 5*time.Second, 50*time.Millisecond)
	require.NoError(t, accounts.Delete(ctx, account.ID))
	require.Eventually(t, func() bool {
		rows, _, err := cache.GetSnapshot(ctx, bucket)
		return err == nil && len(rows) == 0
	}, 5*time.Second, 50*time.Millisecond)
	require.Eventually(t, func() bool {
		rows, _, _ := second.ListSchedulableAccounts(ctx, &group.ID, account.Platform, false)
		return len(rows) == 0
	}, 5*time.Second, 50*time.Millisecond)
}

func TestAdditionalProviderUsageRejectsStaleSnapshotAndCredentialRotation(t *testing.T) {
	ctx := t.Context()
	repo := newAccountRepositoryWithSQL(testEntClient(t), integrationDB, nil)
	account := &service.Account{
		Name: "cline-usage-fixture", Platform: service.PlatformCline, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"api_key": "fixture-old"},
	}
	require.NoError(t, repo.Create(ctx, account))
	observed, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)

	newer := map[string]any{"cline_balance_updated_at": "2026-12-01T01:00:00.123Z", "cline_balance": 4.25}
	applied, err := repo.UpdateAdditionalProviderUsage(ctx, observed, newer)
	require.NoError(t, err)
	require.True(t, applied)

	older := map[string]any{"cline_balance_updated_at": "2026-12-01T01:00:00Z", "cline_balance": 1.5}
	applied, err = repo.UpdateAdditionalProviderUsage(ctx, observed, older)
	require.NoError(t, err)
	require.False(t, applied)

	reset := time.Now().UTC().Add(time.Hour)
	require.NoError(t, repo.SetAdditionalProviderModelRateLimit(ctx, observed, "cline:pass", reset, "live_limit", nil))
	require.NoError(t, repo.SetAdditionalProviderModelRateLimit(ctx, observed, "cline:pass", reset.Add(time.Hour), "stale_probe", []byte("null")))

	rotated, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, 4.25, rotated.Extra["cline_balance"])
	limits := rotated.Extra["model_rate_limits"].(map[string]any)
	require.Equal(t, "live_limit", limits["cline:pass"].(map[string]any)["reason"])
	rotated.Credentials["api_key"] = "fixture-new"
	require.NoError(t, repo.Update(ctx, rotated))

	applied, err = repo.UpdateAdditionalProviderUsage(ctx, observed, map[string]any{
		"cline_balance_updated_at": "2026-12-01T02:00:00Z", "cline_balance": 0,
	})
	require.NoError(t, err)
	require.False(t, applied)
	require.NoError(t, repo.SetAdditionalProviderModelRateLimit(ctx, observed, "cline:pass", reset, "old_key", nil))
	current, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.NotContains(t, current.Extra, "model_rate_limits")

	applied, err = repo.UpdateAdditionalProviderUsage(ctx, current, newer)
	require.NoError(t, err)
	require.True(t, applied)
	require.NoError(t, repo.SetAdditionalProviderModelRateLimit(ctx, current, "cline:pass", reset, "current_key", nil))
	_, err = repo.BulkUpdate(ctx, []int64{account.ID}, service.AccountBulkUpdate{
		Credentials: map[string]any{"api_key": "fixture-bulk"}, Extra: map[string]any{"fixture_extra": true},
	})
	require.NoError(t, err)
	current, err = repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, "fixture-bulk", current.GetCredential("api_key"))
	require.Equal(t, true, current.Extra["fixture_extra"])
	require.NotContains(t, current.Extra, "model_rate_limits")
	require.NotContains(t, current.Extra, "cline_balance")
}
