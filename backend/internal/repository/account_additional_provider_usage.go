package repository

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

// UpdateAdditionalProviderUsage binds an observation to the credentials and
// proxy used for the probe. Account edits may race a probe on another replica.
func (r *accountRepository) UpdateAdditionalProviderUsage(ctx context.Context, account *service.Account, updates map[string]any) (bool, error) {
	payload, err := json.Marshal(updates)
	if err != nil {
		return false, err
	}
	credentials, err := json.Marshal(account.Credentials)
	if err != nil {
		return false, err
	}
	result, err := clientFromContext(ctx, r.client).ExecContext(ctx, `
		UPDATE accounts
		SET extra = COALESCE(extra, '{}'::jsonb) || $1::jsonb, updated_at = NOW()
		WHERE id = $2 AND platform = $3 AND type = $4 AND deleted_at IS NULL
		AND credentials = $5::jsonb AND proxy_id IS NOT DISTINCT FROM $6
		AND NOT EXISTS (
			SELECT 1 FROM jsonb_each($1::jsonb) AS new(field, value)
			WHERE field IN ($7, $8, $9) AND extra->>field ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?Z$'
			AND replace(extra->>field, 'Z', '') > replace(new.value #>> '{}', 'Z', '')
		)
	`, string(payload), account.ID, account.Platform, account.Type, string(credentials), account.ProxyID,
		account.Platform+"_usage_updated_at", account.Platform+"_balance_updated_at", account.Platform+"_catalog_updated_at")
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	r.syncSchedulerAccountSnapshotUnlessTransactional(ctx, account.ID)
	return true, nil
}

// SetAdditionalProviderModelRateLimit updates the same credential identity that
// produced the limit. A probe also supplies the exact previous observation.
func (r *accountRepository) SetAdditionalProviderModelRateLimit(ctx context.Context, account *service.Account, scope string, resetAt time.Time, reason string, observed []byte) error {
	credentials, err := json.Marshal(account.Credentials)
	if err != nil {
		return err
	}
	limit, err := json.Marshal(map[string]string{
		"rate_limited_at":     time.Now().UTC().Format(time.RFC3339),
		"rate_limit_reset_at": resetAt.UTC().Format(time.RFC3339),
		"reason":              reason,
		"owner_token":         uuid.NewString(),
	})
	if err != nil {
		return err
	}
	var expected any
	if observed != nil {
		expected = string(observed)
	}
	result, err := clientFromContext(ctx, r.client).ExecContext(ctx, `
		UPDATE accounts SET extra = jsonb_set(
			jsonb_set(COALESCE(extra, '{}'::jsonb), '{model_rate_limits}',
				COALESCE(extra->'model_rate_limits', '{}'::jsonb)),
			ARRAY['model_rate_limits', $1], $2::jsonb), updated_at = NOW()
		WHERE id = $3 AND platform = $4 AND type = $5 AND deleted_at IS NULL
		AND credentials = $6::jsonb AND proxy_id IS NOT DISTINCT FROM $7
		AND ($8::jsonb IS NULL OR COALESCE(extra->'model_rate_limits'->$1, 'null'::jsonb) = $8::jsonb)
		AND COALESCE(extra->'model_rate_limits'->$1->>'rate_limit_reset_at', '') <= $9
	`, scope, string(limit), account.ID, account.Platform, account.Type, string(credentials), account.ProxyID, expected, resetAt.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return err
	}
	r.syncSchedulerAccountSnapshotUnlessTransactional(ctx, account.ID)
	return enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &account.ID, nil, nil)
}
