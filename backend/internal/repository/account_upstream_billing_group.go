package repository

import (
	"context"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// UpdateUpstreamBillingGroup applies display metadata only if the observation
// still owns the latest probe and the corresponding name or notes are unchanged.
func (r *accountRepository) UpdateUpstreamBillingGroup(ctx context.Context, account *service.Account, snapshot *service.UpstreamBillingProbeSnapshot, group service.BillingGroupInfo) error {
	credentials, err := json.Marshal(account.Credentials)
	if err != nil {
		return err
	}
	probe, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	var proxyIdentity []any
	if account.ProxyID != nil {
		proxy := account.Proxy
		if proxy == nil || proxy.ID != *account.ProxyID {
			return service.ErrUpstreamBillingProbeIdentityChanged
		}
		proxyIdentity = []any{proxy.Protocol, proxy.Host, proxy.Port, proxy.Username, proxy.Password, proxy.Status}
	}
	proxyJSON, err := json.Marshal(proxyIdentity)
	if err != nil {
		return err
	}
	_, err = r.sql.ExecContext(ctx, `
		UPDATE accounts
		SET name = CASE WHEN $7::text <> '' AND name = $9::text THEN $7 ELSE name END,
			notes = CASE WHEN $8::text <> '' AND notes IS NOT DISTINCT FROM $10::text THEN $8 ELSE notes END,
			updated_at = NOW()
		WHERE id = $1 AND platform = $2 AND type = $3 AND deleted_at IS NULL
			AND credentials = $4::jsonb AND proxy_id IS NOT DISTINCT FROM $5::bigint
			AND extra -> 'upstream_billing_probe' = $6::jsonb
			AND extra @> '{"upstream_billing_group_sync_enabled": true, "upstream_billing_probe_enabled": true}'::jsonb
			AND (($7 <> '' AND name = $9 AND name <> $7)
				OR ($8 <> '' AND notes IS NOT DISTINCT FROM $10 AND notes IS DISTINCT FROM $8))
			AND ($5 IS NULL OR EXISTS (
				SELECT 1 FROM proxies p
				WHERE p.id = $5 AND p.deleted_at IS NULL
					AND jsonb_build_array(p.protocol, p.host, p.port, COALESCE(p.username, ''), COALESCE(p.password, ''), p.status) = $11::jsonb
			))
	`, account.ID, account.Platform, account.Type, string(credentials), account.ProxyID, string(probe),
		group.Name, group.Description, account.Name, account.Notes, string(proxyJSON))
	return err
}
