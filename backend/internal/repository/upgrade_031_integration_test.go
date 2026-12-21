//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestUpgrade031Postgres(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	suffix := uuid.NewString()
	group := mustCreateGroup(t, client, &service.Group{Name: suffix, Platform: service.PlatformOpenAI})
	user := mustCreateUser(t, client, &service.User{Email: suffix + "@example.com"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "sk-" + suffix})
	account := mustCreateAccount(t, client, &service.Account{Name: suffix, Type: service.AccountTypeOAuth, Platform: service.PlatformOpenAI, Status: service.StatusActive, Credentials: map[string]any{"access_token": "fresh"}})
	t.Cleanup(func() {
		ctx := context.Background()
		for _, q := range []string{"DELETE FROM scheduler_outbox WHERE account_id=$1", "DELETE FROM accounts WHERE id=$1"} {
			_, _ = integrationDB.ExecContext(ctx, q, account.ID)
		}
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM api_keys WHERE id=$1", key.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id=$1", user.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", group.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM auth_cache_invalidation_outbox WHERE cache_key=encode(sha256(convert_to($1,'UTF8')),'hex')", key.Key)
	})
	for _, price := range []any{0., .00000001, nil} {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM auth_cache_invalidation_outbox WHERE cache_key=encode(sha256(convert_to($1,'UTF8')),'hex')", key.Key)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "UPDATE groups SET image_price_8k=$1 WHERE id=$2", price, group.ID)
		require.NoError(t, err)
		var n int
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM auth_cache_invalidation_outbox WHERE cache_key=encode(sha256(convert_to($1,'UTF8')),'hex')", key.Key).Scan(&n))
		require.Equal(t, 1, n)
	}
	repo := newAccountRepositoryWithSQL(client, integrationDB, &schedulerCacheRecorder{})
	for i, token := range []string{"old", "fresh", "fresh"} {
		changed, err := repo.MarkOpenAIWhamRevokedIfCurrent(ctx, account.ID, map[string]any{"access_token": token}, nil)
		require.NoError(t, err)
		require.Equal(t, i == 1, changed)
	}
}

func TestUpgrade031SystemOnePostgres(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	group := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformComposite})
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM groups WHERE id=$1", group.ID)
	})
	repo := NewCompositeModelRouteRepository(client)
	for _, pair := range []struct {
		endpoint, platform string
		valid              bool
	}{
		{"systemone", "typesafe", true}, {"systemone", "ollama_cloud", true}, {"any", "ollama_cloud", true}, {"gemini", "gemini", true}, {"responses", "openai", true}, {"systemone", "openai", false}, {"any", "typesafe", false},
	} {
		row := &service.CompositeModelRoute{GroupID: group.ID, PublicModel: uuid.NewString(), MatchType: "exact", TargetPlatform: pair.platform, UpstreamModel: "jev-latest", Endpoint: pair.endpoint, Enabled: true}
		err := repo.Create(ctx, row)
		if pair.valid {
			require.NoError(t, err)
		} else {
			require.Error(t, err)
		}
	}
}

func TestReview031ImageUsagePostgres(t *testing.T) {
	ctx := t.Context()
	tx := testEntTx(t)
	client := tx.Client()
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.test"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-" + uuid.NewString()})
	account := mustCreateAccount(t, client, &service.Account{Name: uuid.NewString()})
	repo := newUsageLogRepositoryWithSQL(client, tx)
	for _, tc := range []struct {
		size, mode string
		videos     int
	}{{"4K", "image", 0}, {"8K", "image", 0}, {"8K", "token", 0}, {"mixed", "image", 0}, {"", "video", 0}, {"", "token", 1}, {"invalid", "image", 0}} {
		row := &service.UsageLog{UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID, RequestID: uuid.NewString(), Model: "gemini-nano-banana-3", ImageCount: 1, VideoCount: tc.videos, BillingMode: &tc.mode}
		if tc.size != "" {
			row.ImageSize = &tc.size
			row.ImageSizeBreakdown = map[string]int{tc.size: 1}
		}
		if tc.size == "mixed" {
			row.ImageSizeBreakdown = map[string]int{"4K": 1, "8K": 1}
			row.ImageCount = 2
		}
		inserted, err := repo.Create(ctx, row)
		if tc.size == "invalid" {
			require.ErrorContains(t, err, "usage_logs_image_billing_size_check")
			continue
		}
		require.NoError(t, err, tc)
		require.True(t, inserted)
		got, err := repo.GetByID(ctx, row.ID)
		require.NoError(t, err)
		require.Equal(t, row.ImageSize, got.ImageSize)
		require.Equal(t, row.ImageSizeBreakdown, got.ImageSizeBreakdown)
		require.Equal(t, row.VideoCount, got.VideoCount)
	}
}

func TestReview031ScheduledResultRevision(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	account := mustCreateAccount(t, client, &service.Account{Name: uuid.NewString()})
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM scheduler_outbox WHERE account_id=$1", account.ID)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM accounts WHERE id=$1", account.ID)
	})
	repo := NewScheduledTestPlanRepository(integrationDB)
	history := NewScheduledTestResultRepository(integrationDB)
	now := time.Now().UTC().Truncate(time.Microsecond)
	due := now.Add(-time.Minute)
	next := now.Add(time.Minute)
	old, err := repo.Create(ctx, &service.ScheduledTestPlan{AccountID: account.ID, ModelID: "before", Enabled: true, NextRunAt: &due, MaxResults: 1, CronExpression: "* * * * *"})
	require.NoError(t, err)
	result := &service.ScheduledTestResult{Status: "success", StartedAt: due, FinishedAt: now, ResponseText: "a\x00b"}
	edited := *old
	edited.ModelID = "after"
	current, err := repo.Update(ctx, &edited)
	require.NoError(t, err)
	accepted, err := repo.UpdateAfterRun(ctx, old, result, now, next)
	require.NoError(t, err)
	require.False(t, accepted)
	rows, err := history.ListByPlanID(ctx, current.ID, 5)
	require.NoError(t, err)
	require.Empty(t, rows)
	invalid := *result
	invalid.Status = "this-status-is-too-long-for-postgres"
	_, err = repo.UpdateAfterRun(ctx, current, &invalid, now, next)
	require.Error(t, err)
	for _, want := range []bool{true, false} {
		accepted, err = repo.UpdateAfterRun(ctx, current, result, now, next)
		require.NoError(t, err)
		require.Equal(t, want, accepted)
	}
	rows, err = history.ListByPlanID(ctx, current.ID, 5)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "ab", rows[0].ResponseText)
	current, err = repo.GetByID(ctx, current.ID)
	require.NoError(t, err)
	require.True(t, current.NextRunAt.Equal(next))
	current.Enabled = false
	disabled, err := repo.Update(ctx, current)
	require.NoError(t, err)
	accepted, err = repo.UpdateAfterRun(ctx, disabled, result, now, next)
	require.NoError(t, err)
	require.False(t, accepted)
}
