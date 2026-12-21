//go:build integration

package repository

import (
	"context"
	"strings"
	"testing"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestImageTaskPostgresBudgetAdmissionBeforeClaim(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	suffix := uuid.NewString()
	user := mustCreateUser(t, client, &service.User{Email: suffix + "@example.com"})
	t.Cleanup(func() {
		ctx := context.Background()
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM openai_image_tasks WHERE user_id=$1", user.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM api_keys WHERE user_id=$1", user.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id=$1", user.ID)
		require.NoError(t, err)
	})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-" + suffix})
	repo := NewOpenAIImageTaskRepository(integrationDB)
	task := &service.OpenAIImageTask{ID: suffix, OwnerID: "api_key:" + suffix, APIKeyID: key.ID, UserID: user.ID, UserConcurrency: 1, Endpoint: "/v1/images/generations", Model: "gpt-image-2.6-flare", RequestBody: []byte(`{"prompt":"` + strings.Repeat("x", 4096) + `"}`), RequestHeaders: map[string][]string{"Content-Type": {"application/json"}}}
	stored, created, err := repo.SubmitWithinLimit(ctx, task, 0)
	require.NoError(t, err)
	require.True(t, created)
	budget := pkghttputil.NewBodyBudget(32)
	scope := budget.Scope()
	claimed, err := repo.ClaimNext(pkghttputil.WithBodyReservation(ctx, scope), "budget-worker", time.Minute)
	require.ErrorIs(t, err, pkghttputil.ErrBodyBudgetExceeded)
	require.Nil(t, claimed)
	scope.Release()
	require.Zero(t, budget.Used())
	var status string
	var attempts int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT status,attempts FROM openai_image_tasks WHERE id=$1", stored.DBID).Scan(&status, &attempts))
	require.Equal(t, service.OpenAIImageTaskStatusQueued, status)
	require.Zero(t, attempts)
	budget = pkghttputil.NewBodyBudget(128 << 10)
	scope = budget.Scope()
	claimed, err = repo.ClaimNext(pkghttputil.WithBodyReservation(ctx, scope), "budget-worker", time.Minute)
	require.NoError(t, err)
	require.NotNil(t, claimed)
	require.Equal(t, task.ID, claimed.ID)
	require.Equal(t, task.RequestBody, claimed.RequestBody)
	require.GreaterOrEqual(t, budget.Used(), int64(2*len(task.RequestBody)))
	old := *claimed
	old.Attempts--
	require.ErrorIs(t, repo.MarkError(ctx, &old, 500, "stale", nil), service.ErrImageTaskOwnershipLost)
	require.NoError(t, repo.MarkSuccess(ctx, claimed, 200, []byte(`{}`)))
	require.NoError(t, repo.MarkSuccess(ctx, claimed, 200, []byte(`{}`)))
	require.ErrorIs(t, repo.MarkSuccess(ctx, claimed, 200, []byte(`{"different":true}`)), service.ErrImageTaskOwnershipLost)
	require.ErrorIs(t, repo.MarkError(ctx, claimed, 500, "late", nil), service.ErrImageTaskOwnershipLost)
	_, err = integrationDB.ExecContext(ctx, "UPDATE openai_image_tasks SET status='running',locked_by='budget-worker',locked_until=NOW()-interval '1 minute',finished_at=NULL WHERE id=$1", claimed.DBID)
	require.NoError(t, err)
	next, err := repo.ClaimNext(ctx, "budget-worker", time.Minute)
	require.NoError(t, err)
	require.Nil(t, next)
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT status,attempts FROM openai_image_tasks WHERE id=$1", claimed.DBID).Scan(&status, &attempts))
	require.Equal(t, service.OpenAIImageTaskStatusError, status)
	require.Equal(t, claimed.Attempts, attempts)
	require.ErrorIs(t, repo.MarkError(ctx, claimed, 500, "late", nil), service.ErrImageTaskOwnershipLost)

	// A queued task that exceeds memory headroom must not undo expiry of
	// a different running task each time a worker polls.
	_, err = integrationDB.ExecContext(ctx, "UPDATE openai_image_tasks SET status='running',locked_by='a',locked_until=NOW()-interval '1 minute',finished_at=NULL WHERE id=$1", claimed.DBID)
	require.NoError(t, err)
	task.ID = uuid.NewString()
	queued, created, err := repo.SubmitWithinLimit(ctx, task, 0)
	require.NoError(t, err)
	require.True(t, created)
	small := pkghttputil.NewBodyBudget(32).Scope()
	defer small.Release()
	_, err = repo.ClaimNext(pkghttputil.WithBodyReservation(ctx, small), "small", time.Minute)
	require.ErrorIs(t, err, pkghttputil.ErrBodyBudgetExceeded)
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT status FROM openai_image_tasks WHERE id=$1", claimed.DBID).Scan(&status))
	require.Equal(t, service.OpenAIImageTaskStatusError, status)
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT status, attempts FROM openai_image_tasks WHERE id=$1", queued.DBID).Scan(&status, &attempts))
	require.Equal(t, service.OpenAIImageTaskStatusQueued, status)
	require.Zero(t, attempts)
	scope.Release()
	require.Zero(t, budget.Used())
}
