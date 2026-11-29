//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestContentModerationProviderAuditDoesNotCountTowardAutoBan(t *testing.T) {
	ctx := context.Background()
	user := mustCreateUser(t, integrationEntClient, &service.User{})
	repo := NewContentModerationRepository(integrationDB)
	for _, action := range []string{
		service.ContentModerationActionImageSafety,
		service.ContentModerationActionHashBlock,
		service.ContentModerationActionKeywordBlock,
	} {
		// Include historical audit records that were initially flagged.
		require.NoError(t, repo.CreateLog(ctx, &service.ContentModerationLog{
			UserID:  &user.ID,
			Action:  action,
			Flagged: true,
			Mode:    service.ContentModerationModePreBlock,
		}))
	}

	count, err := repo.CountFlaggedByUserSince(ctx, user.ID, time.Now().Add(-time.Minute))
	require.NoError(t, err)
	require.Equal(t, 1, count)
}
