package repository

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

const proxyLatencyKeyPrefix = "proxy:latency:"

var setProxyLatencySnapshotScript = redis.NewScript(`
local incoming = cjson.decode(ARGV[1])
local raw = redis.call('GET', KEYS[1])
if raw then
    local ok, existing = pcall(cjson.decode, raw)
    if ok and type(existing) == 'table' then
        local old_revision = tonumber(existing.proxy_revision) or 0
        local new_revision = tonumber(incoming.proxy_revision) or 0
        if old_revision > new_revision then return 'OK' end
        local same_revision = old_revision == new_revision
        local old_latency = tonumber(existing.latency_checked_at_unix_milli) or 0
        local new_latency = tonumber(incoming.latency_checked_at_unix_milli) or 0
        local has_old_latency = existing.latency_checked_at ~= nil or
            existing.latency_ms ~= nil or existing.ip_address ~= nil or
            existing.success ~= nil
        if same_revision and (old_latency > new_latency or (new_latency == 0 and has_old_latency)) then
            for _, field in ipairs({
                'success', 'latency_ms', 'message', 'latency_checked_at',
                'latency_checked_at_unix_milli', 'ip_address', 'country',
                'country_code', 'region', 'city', 'updated_at'
            }) do
                incoming[field] = existing[field]
            end
        end

        local old_quality = tonumber(existing.quality_checked_at_unix_milli) or 0
        if old_quality == 0 then
            old_quality = (tonumber(existing.quality_checked_at) or 0) * 1000
        end
        local new_quality = tonumber(incoming.quality_checked_at_unix_milli) or 0
        local has_old_quality = existing.quality_checked_at ~= nil or
            existing.quality_status ~= nil or existing.quality_score ~= nil or
            existing.quality_grade ~= nil
        local compatible_quality = same_revision or (old_revision == 0 and old_quality * 1000 >= new_revision)
        if compatible_quality and (old_quality > new_quality or (new_quality == 0 and has_old_quality)) then
            for _, field in ipairs({
                'quality_status', 'quality_score', 'quality_grade',
                'quality_summary', 'quality_checked_at',
                'quality_checked_at_unix_milli', 'quality_cf_ray'
            }) do
                incoming[field] = existing[field]
            end
        end
    end
end
return redis.call('SET', KEYS[1], cjson.encode(incoming))
`)

func proxyLatencyKey(proxyID int64) string {
	return fmt.Sprintf("%s%d", proxyLatencyKeyPrefix, proxyID)
}

type proxyLatencyCache struct {
	rdb *redis.Client
}

func NewProxyLatencyCache(rdb *redis.Client) service.ProxyLatencyCache {
	return &proxyLatencyCache{rdb: rdb}
}

func (c *proxyLatencyCache) GetProxyLatencies(ctx context.Context, proxyIDs []int64) (map[int64]*service.ProxyLatencyInfo, error) {
	results := make(map[int64]*service.ProxyLatencyInfo)
	if len(proxyIDs) == 0 {
		return results, nil
	}

	keys := make([]string, 0, len(proxyIDs))
	for _, id := range proxyIDs {
		keys = append(keys, proxyLatencyKey(id))
	}

	values, err := c.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return results, err
	}

	for i, raw := range values {
		if raw == nil {
			continue
		}
		var payload []byte
		switch v := raw.(type) {
		case string:
			payload = []byte(v)
		case []byte:
			payload = v
		default:
			continue
		}
		var info service.ProxyLatencyInfo
		if err := json.Unmarshal(payload, &info); err != nil {
			continue
		}
		results[proxyIDs[i]] = &info
	}

	return results, nil
}

func (c *proxyLatencyCache) SetProxyLatency(ctx context.Context, proxyID int64, info *service.ProxyLatencyInfo) error {
	if info == nil {
		return nil
	}
	snapshot := *info
	if snapshot.LatencyCheckedAt.IsZero() {
		snapshot.LatencyCheckedAt = snapshot.UpdatedAt
	}
	if snapshot.LatencyCheckedAtUnixMilli == 0 && !snapshot.LatencyCheckedAt.IsZero() {
		snapshot.LatencyCheckedAtUnixMilli = snapshot.LatencyCheckedAt.UnixMilli()
	}
	if snapshot.QualityCheckedAtUnixMilli == 0 && snapshot.QualityCheckedAt != nil {
		snapshot.QualityCheckedAtUnixMilli = *snapshot.QualityCheckedAt * 1000
	}
	payload, err := json.Marshal(&snapshot)
	if err != nil {
		return err
	}
	return setProxyLatencySnapshotScript.Run(ctx, c.rdb, []string{proxyLatencyKey(proxyID)}, payload).Err()
}
