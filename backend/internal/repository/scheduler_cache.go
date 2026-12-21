package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

const (
	schedulerBucketSetKey          = "sched:buckets"
	schedulerOutboxWatermarkKey    = "sched:outbox:watermark"
	schedulerAccountPrefix         = "sched:acc:"
	schedulerAccountMetaPrefix     = "sched:meta:"
	schedulerAccountLastUsedPrefix = "sched:acc:last_used:"
	schedulerActivePrefix          = "sched:active:"
	schedulerReadyPrefix           = "sched:ready:"
	schedulerVersionPrefix         = "sched:ver:"
	schedulerSnapshotPrefix        = "sched:"
	schedulerLockPrefix            = "sched:lock:"

	defaultSchedulerSnapshotMGetChunkSize  = 128
	defaultSchedulerSnapshotWriteChunkSize = 256
	schedulerLastUsedUpdateChunkSize       = 256

	// snapshotGraceTTLSeconds 旧快照过期的宽限期（秒）。
	// 替代立即 DEL，让正在读取旧版本的 reader 有足够时间完成 ZRANGE。
	snapshotGraceTTLSeconds = 60
)

var (
	// activateSnapshotScript 原子 CAS 切换快照版本。
	// 仅当新版本号 >= 当前激活版本时才切换，防止并发写入导致版本回滚。
	// 旧快照使用 EXPIRE 设置宽限期而非立即 DEL，避免与 reader 竞态。
	//
	// KEYS[1] = activeKey     (sched:active:{bucket})
	// KEYS[2] = readyKey      (sched:ready:{bucket})
	// KEYS[3] = bucketSetKey  (sched:buckets)
	// KEYS[4] = snapshotKey   (新写入的快照 key)
	// ARGV[1] = 新版本号字符串
	// ARGV[2] = bucket 字符串 (用于 SADD)
	// ARGV[3] = 快照 key 前缀 (用于构造旧快照 key)
	// ARGV[4] = 宽限期 TTL 秒数
	//
	// 返回 1 = 已激活, 0 = 版本过旧未激活
	activateSnapshotScript = redis.NewScript(`
local currentActive = redis.call('GET', KEYS[1])
local newVersion = tonumber(ARGV[1])

if currentActive ~= false then
	local curVersion = tonumber(currentActive)
	if curVersion and newVersion < curVersion then
		redis.call('DEL', KEYS[4])
		return 0
	end
end

redis.call('SET', KEYS[1], ARGV[1])
redis.call('SET', KEYS[2], '1')
redis.call('SADD', KEYS[3], ARGV[2])

if currentActive ~= false and currentActive ~= ARGV[1] then
	redis.call('EXPIRE', ARGV[3] .. currentActive, tonumber(ARGV[4]))
end

return 1
`)

	updateSchedulerLastUsedScript = redis.NewScript(`
local updated = 0
for index = 1, #ARGV do
	local key_index = (index - 1) * 2 + 1
	local candidate = tonumber(ARGV[index])
	if candidate == nil then
		return redis.error_reply('invalid last_used value')
	end
	if redis.call('EXISTS', KEYS[key_index]) == 1 then
		local current = tonumber(redis.call('GET', KEYS[key_index + 1]))
		if current == nil or candidate > current then
			redis.call('SET', KEYS[key_index + 1], ARGV[index])
			updated = updated + 1
		end
	end
end
return updated
`)
)

type schedulerCache struct {
	rdb            *redis.Client
	mgetChunkSize  int
	writeChunkSize int
}

func NewSchedulerCache(rdb *redis.Client) service.SchedulerCache {
	return newSchedulerCacheWithChunkSizes(rdb, defaultSchedulerSnapshotMGetChunkSize, defaultSchedulerSnapshotWriteChunkSize)
}

func newSchedulerCacheWithChunkSizes(rdb *redis.Client, mgetChunkSize, writeChunkSize int) service.SchedulerCache {
	if mgetChunkSize <= 0 {
		mgetChunkSize = defaultSchedulerSnapshotMGetChunkSize
	}
	if writeChunkSize <= 0 {
		writeChunkSize = defaultSchedulerSnapshotWriteChunkSize
	}
	return &schedulerCache{
		rdb:            rdb,
		mgetChunkSize:  mgetChunkSize,
		writeChunkSize: writeChunkSize,
	}
}

func (c *schedulerCache) GetSnapshot(ctx context.Context, bucket service.SchedulerBucket) ([]*service.Account, bool, error) {
	readyKey := schedulerBucketKey(schedulerReadyPrefix, bucket)
	readyVal, err := c.rdb.Get(ctx, readyKey).Result()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if readyVal != "1" {
		return nil, false, nil
	}

	activeKey := schedulerBucketKey(schedulerActivePrefix, bucket)
	activeVal, err := c.rdb.Get(ctx, activeKey).Result()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}

	snapshotKey := schedulerSnapshotKey(bucket, activeVal)
	ids, err := c.rdb.ZRange(ctx, snapshotKey, 0, -1).Result()
	if err != nil {
		return nil, false, err
	}
	if len(ids) == 0 {
		// 空快照视为缓存未命中，触发数据库回退查询
		// 这解决了新分组创建后立即绑定账号时的竞态条件问题
		return nil, false, nil
	}

	// Interleave metadata and last-used keys so hydration needs one MGET pass.
	// Keeping the two values adjacent also avoids a mutable side lookup map.
	keys := make([]string, 0, len(ids)*2)
	for _, id := range ids {
		keys = append(keys, schedulerAccountMetaKey(id))
		keys = append(keys, schedulerLastUsedKey(id))
	}
	values, err := c.mgetChunked(ctx, keys)
	if err != nil {
		return nil, false, err
	}

	accounts := make([]*service.Account, 0, len(ids))
	for i := 0; i < len(values); i += 2 {
		val := values[i]
		if val == nil {
			return nil, false, nil
		}
		account, err := decodeCachedAccount(val)
		if err != nil {
			return nil, false, err
		}
		discardLegacyRelayGrant(account)
		if err := applySchedulerLastUsed(account, values[i+1]); err != nil {
			return nil, false, err
		}
		accounts = append(accounts, account)
	}

	return accounts, true, nil
}

func (c *schedulerCache) SetSnapshot(ctx context.Context, bucket service.SchedulerBucket, accounts []service.Account) error {
	// Phase 1: 分配新版本号并写入快照数据。
	// INCR 保证每个调用方获得唯一递增版本号。
	// 写入的 snapshotKey 是新的版本化 key，reader 尚不知晓，因此无竞态。
	versionKey := schedulerBucketKey(schedulerVersionPrefix, bucket)
	version, err := c.rdb.Incr(ctx, versionKey).Result()
	if err != nil {
		return err
	}

	versionStr := strconv.FormatInt(version, 10)
	snapshotKey := schedulerSnapshotKey(bucket, versionStr)

	cacheableAccounts, err := c.writeAccounts(ctx, accounts)
	if err != nil {
		return err
	}

	if len(cacheableAccounts) > 0 {
		// 使用序号作为 score，保持数据库返回的排序语义。
		members := make([]redis.Z, 0, len(cacheableAccounts))
		for idx, account := range cacheableAccounts {
			members = append(members, redis.Z{
				Score:  float64(idx),
				Member: strconv.FormatInt(account.ID, 10),
			})
		}
		pipe := c.rdb.Pipeline()
		for start := 0; start < len(members); start += c.writeChunkSize {
			end := start + c.writeChunkSize
			if end > len(members) {
				end = len(members)
			}
			pipe.ZAdd(ctx, snapshotKey, members[start:end]...)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return err
		}
	}

	// Phase 2: 原子 CAS 激活版本。
	// Lua 脚本保证：仅当新版本 >= 当前激活版本时才切换 active 指针，
	// 防止并发写入导致版本回滚。
	// 旧快照使用 EXPIRE 宽限期而非立即 DEL，避免 reader 竞态。
	activeKey := schedulerBucketKey(schedulerActivePrefix, bucket)
	readyKey := schedulerBucketKey(schedulerReadyPrefix, bucket)
	snapshotKeyPrefix := fmt.Sprintf("%s%d:%s:%s:v", schedulerSnapshotPrefix, bucket.GroupID, bucket.Platform, bucket.Mode)

	keys := []string{activeKey, readyKey, schedulerBucketSetKey, snapshotKey}
	args := []any{versionStr, bucket.String(), snapshotKeyPrefix, snapshotGraceTTLSeconds}

	_, err = activateSnapshotScript.Run(ctx, c.rdb, keys, args...).Result()
	if err != nil {
		return err
	}

	return nil
}

func (c *schedulerCache) GetAccount(ctx context.Context, accountID int64) (*service.Account, error) {
	id := strconv.FormatInt(accountID, 10)
	values, err := c.rdb.MGet(ctx, schedulerAccountKey(id), schedulerLastUsedKey(id)).Result()
	if err != nil {
		return nil, err
	}
	if len(values) != 2 || values[0] == nil {
		return nil, nil
	}
	account, err := decodeCachedAccount(values[0])
	if err != nil {
		return nil, err
	}
	if err := applySchedulerLastUsed(account, values[1]); err != nil {
		return nil, err
	}
	return account, nil
}

func (c *schedulerCache) SetAccount(ctx context.Context, account *service.Account) error {
	if account == nil || account.ID <= 0 {
		return nil
	}
	cacheableAccounts, err := c.writeAccounts(ctx, []service.Account{*account})
	if err != nil {
		return err
	}
	if len(cacheableAccounts) == 0 {
		return c.DeleteAccount(ctx, account.ID)
	}
	return nil
}

func (c *schedulerCache) DeleteAccount(ctx context.Context, accountID int64) error {
	if accountID <= 0 {
		return nil
	}
	id := strconv.FormatInt(accountID, 10)
	return c.rdb.Del(ctx, schedulerAccountKey(id), schedulerAccountMetaKey(id), schedulerLastUsedKey(id)).Err()
}

func (c *schedulerCache) UpdateLastUsed(ctx context.Context, updates map[int64]time.Time) error {
	if len(updates) == 0 {
		return nil
	}

	pipe := c.rdb.Pipeline()
	queued := 0
	keys := make([]string, 0, schedulerLastUsedUpdateChunkSize*2)
	args := make([]any, 0, schedulerLastUsedUpdateChunkSize)
	queueBatch := func() {
		if len(args) == 0 {
			return
		}
		updateSchedulerLastUsedScript.Eval(ctx, pipe, keys, args...)
		queued++
		keys = make([]string, 0, schedulerLastUsedUpdateChunkSize*2)
		args = make([]any, 0, schedulerLastUsedUpdateChunkSize)
	}
	for id, usedAt := range updates {
		if id <= 0 {
			continue
		}
		millis, err := schedulerLastUsedMillis(usedAt)
		if err != nil {
			slog.Warn("scheduler cache removes account with unencodable payload",
				"account_id", id,
				"error", err,
			)
			idText := strconv.FormatInt(id, 10)
			pipe.Del(ctx, schedulerAccountKey(idText), schedulerAccountMetaKey(idText), schedulerLastUsedKey(idText))
			queued++
			continue
		}
		idText := strconv.FormatInt(id, 10)
		keys = append(keys, schedulerAccountKey(idText), schedulerLastUsedKey(idText))
		args = append(args, millis)
		if len(args) >= schedulerLastUsedUpdateChunkSize {
			queueBatch()
		}
	}
	queueBatch()
	if queued == 0 {
		return nil
	}
	_, err := pipe.Exec(ctx)
	return err
}

func (c *schedulerCache) TryLockBucket(ctx context.Context, bucket service.SchedulerBucket, ttl time.Duration) (bool, error) {
	key := schedulerBucketKey(schedulerLockPrefix, bucket)
	return c.rdb.SetNX(ctx, key, time.Now().UnixNano(), ttl).Result()
}

func (c *schedulerCache) UnlockBucket(ctx context.Context, bucket service.SchedulerBucket) error {
	key := schedulerBucketKey(schedulerLockPrefix, bucket)
	return c.rdb.Del(ctx, key).Err()
}

func (c *schedulerCache) ListBuckets(ctx context.Context) ([]service.SchedulerBucket, error) {
	raw, err := c.rdb.SMembers(ctx, schedulerBucketSetKey).Result()
	if err != nil {
		return nil, err
	}
	out := make([]service.SchedulerBucket, 0, len(raw))
	for _, entry := range raw {
		bucket, ok := service.ParseSchedulerBucket(entry)
		if !ok {
			continue
		}
		out = append(out, bucket)
	}
	return out, nil
}

func (c *schedulerCache) GetOutboxWatermark(ctx context.Context) (int64, error) {
	val, err := c.rdb.Get(ctx, schedulerOutboxWatermarkKey).Result()
	if err == redis.Nil {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	id, err := strconv.ParseInt(val, 10, 64)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func (c *schedulerCache) SetOutboxWatermark(ctx context.Context, id int64) error {
	return c.rdb.Set(ctx, schedulerOutboxWatermarkKey, strconv.FormatInt(id, 10), 0).Err()
}

func schedulerBucketKey(prefix string, bucket service.SchedulerBucket) string {
	return fmt.Sprintf("%s%d:%s:%s", prefix, bucket.GroupID, bucket.Platform, bucket.Mode)
}

func schedulerSnapshotKey(bucket service.SchedulerBucket, version string) string {
	return fmt.Sprintf("%s%d:%s:%s:v%s", schedulerSnapshotPrefix, bucket.GroupID, bucket.Platform, bucket.Mode, version)
}

func schedulerAccountKey(id string) string {
	return schedulerAccountPrefix + id
}

func schedulerAccountMetaKey(id string) string {
	return schedulerAccountMetaPrefix + id
}

func schedulerLastUsedKey(id string) string {
	return schedulerAccountLastUsedPrefix + id
}

func schedulerLastUsedMillis(value time.Time) (int64, error) {
	if _, err := value.MarshalJSON(); err != nil {
		return 0, err
	}
	return value.UTC().UnixMilli(), nil
}

func applySchedulerLastUsed(account *service.Account, value any) error {
	if account == nil || value == nil {
		return nil
	}
	var raw string
	switch typed := value.(type) {
	case string:
		raw = typed
	case []byte:
		raw = string(typed)
	default:
		return fmt.Errorf("unexpected last_used cache type: %T", value)
	}
	millis, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid last_used cache value: %w", err)
	}
	lastUsedAt := time.UnixMilli(millis).UTC()
	if account.LastUsedAt == nil || lastUsedAt.After(*account.LastUsedAt) {
		account.LastUsedAt = ptrTime(lastUsedAt)
	}
	return nil
}

func ptrTime(t time.Time) *time.Time {
	return &t
}

func decodeCachedAccount(val any) (*service.Account, error) {
	var payload []byte
	switch raw := val.(type) {
	case string:
		payload = []byte(raw)
	case []byte:
		payload = raw
	default:
		return nil, fmt.Errorf("unexpected account cache type: %T", val)
	}
	var account service.Account
	if err := json.Unmarshal(payload, &account); err != nil {
		return nil, err
	}
	return &account, nil
}

func (c *schedulerCache) writeAccounts(ctx context.Context, accounts []service.Account) ([]service.Account, error) {
	if len(accounts) == 0 {
		return nil, nil
	}

	pipe := c.rdb.Pipeline()
	cacheableAccounts := make([]service.Account, 0, len(accounts))
	pending := 0
	flush := func() error {
		if pending == 0 {
			return nil
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return err
		}
		pipe = c.rdb.Pipeline()
		pending = 0
		return nil
	}

	for _, account := range accounts {
		fullPayload, metaPayload, err := marshalSchedulerCacheAccount(account)
		if err != nil {
			slog.Warn("scheduler cache skips account with unencodable payload",
				"account_id", account.ID,
				"error", err,
			)
			// Remove any previous entry. Otherwise a sticky lookup can still
			// resolve the stale payload even though the account was excluded
			// from the rebuilt snapshot.
			id := strconv.FormatInt(account.ID, 10)
			pipe.Del(ctx, schedulerAccountKey(id), schedulerAccountMetaKey(id), schedulerLastUsedKey(id))
			pending++
			if pending >= c.writeChunkSize {
				if err := flush(); err != nil {
					return nil, err
				}
			}
			continue
		}

		id := strconv.FormatInt(account.ID, 10)
		pipe.Set(ctx, schedulerAccountKey(id), fullPayload, 0)
		pipe.Set(ctx, schedulerAccountMetaKey(id), metaPayload, 0)
		cacheableAccounts = append(cacheableAccounts, account)
		pending++
		if pending >= c.writeChunkSize {
			if err := flush(); err != nil {
				return nil, err
			}
		}
	}

	if err := flush(); err != nil {
		return nil, err
	}
	return cacheableAccounts, nil
}

func marshalSchedulerCacheAccount(account service.Account) ([]byte, []byte, error) {
	account.UpstreamBillingGuardGroupBlocked = false
	fullPayload, err := json.Marshal(account)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal account: %w", err)
	}
	metaPayload, err := json.Marshal(buildSchedulerMetadataAccount(account))
	if err != nil {
		return nil, nil, fmt.Errorf("marshal account metadata: %w", err)
	}
	return fullPayload, metaPayload, nil
}

func (c *schedulerCache) mgetChunked(ctx context.Context, keys []string) ([]any, error) {
	if len(keys) == 0 {
		return []any{}, nil
	}

	out := make([]any, 0, len(keys))
	chunkSize := schedulerMGetKeyChunkSize(c.mgetChunkSize, len(keys))
	for start := 0; start < len(keys); start += chunkSize {
		end := start + chunkSize
		if end > len(keys) {
			end = len(keys)
		}
		part, err := c.rdb.MGet(ctx, keys[start:end]...).Result()
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
	}
	return out, nil
}

// snapshot_mget_chunk_size historically represented accounts because each
// account had one metadata key. LastUsedAt adds an adjacent side key, so keep
// the configured batch size in account units and fetch both values in the same
// MGET. This preserves the pre-upgrade number of request-path Redis round trips.
func schedulerMGetKeyChunkSize(configuredAccounts, keyCount int) int {
	if keyCount <= 0 {
		return 1
	}
	if configuredAccounts <= 0 {
		configuredAccounts = defaultSchedulerSnapshotMGetChunkSize
	}
	accountCount := (keyCount + 1) / 2
	if configuredAccounts > accountCount {
		configuredAccounts = accountCount
	}
	return max(configuredAccounts*2, 1)
}

func buildSchedulerMetadataAccount(account service.Account) service.Account {
	metadata := service.Account{
		ID:                          account.ID,
		Name:                        account.Name,
		Platform:                    account.Platform,
		Type:                        account.Type,
		Concurrency:                 account.Concurrency,
		LoadFactor:                  account.LoadFactor,
		Priority:                    account.Priority,
		RateMultiplier:              account.RateMultiplier,
		Status:                      account.Status,
		LastUsedAt:                  account.LastUsedAt,
		ExpiresAt:                   account.ExpiresAt,
		AutoPauseOnExpired:          account.AutoPauseOnExpired,
		Schedulable:                 account.Schedulable,
		UpstreamBillingGuardEnabled: account.UpstreamBillingGuardEnabled,
		// Binding-scoped protection only needs the last successful observation;
		// limits, the account probe toggle, and the minimal unsupported marker for
		// manual values are carried below with scheduler metadata. Legacy
		// account-global guard fields stay out of the hot snapshot payload because
		// they no longer affect scheduling.
		UpstreamBillingGuardObservedMultiplier: account.UpstreamBillingGuardObservedMultiplier,
		RateLimitedAt:                          account.RateLimitedAt,
		RateLimitResetAt:                       account.RateLimitResetAt,
		OverloadUntil:                          account.OverloadUntil,
		TempUnschedulableUntil:                 account.TempUnschedulableUntil,
		TempUnschedulableReason:                account.TempUnschedulableReason,
		SessionWindowStart:                     account.SessionWindowStart,
		SessionWindowEnd:                       account.SessionWindowEnd,
		SessionWindowStatus:                    account.SessionWindowStatus,
		ParentAccountID:                        account.ParentAccountID,
		QuotaDimension:                         account.QuotaDimension,
		AccountGroups:                          filterSchedulerAccountGroups(account.Platform, account.AccountGroups),
		GroupIDs:                               filterSchedulerGroupIDs(account.GroupIDs, account.AccountGroups),
		Credentials:                            filterSchedulerCredentials(account.Credentials),
		Extra:                                  filterSchedulerExtra(account.Extra),
	}
	if account.Platform == service.PlatformOpenAI && account.Type == service.AccountTypeAPIKey {
		delete(metadata.Extra, service.CodexVideoReadBridgeExtraKey)
		if enabled, _ := account.Extra[service.CodexVideoReadBridgeExtraKey].(bool); enabled && account.HasVideoRelayKey() {
			if metadata.Extra == nil {
				metadata.Extra = map[string]any{}
			}
			metadata.Extra[service.CodexVideoReadBridgeExtraKey] = true
			metadata.Extra[service.VideoRelaySnapshotKey] = true
		}
	}
	if service.IsSystemOnePlatform(account.Platform) && account.Extra["allowed_models"] != nil {
		if metadata.Extra == nil {
			metadata.Extra = map[string]any{}
		}
		metadata.Extra["allowed_models"] = account.Extra["allowed_models"]
	}
	if account.IsGrokOAuth() {
		if tier := service.ResolvedGrokAccountSubscriptionTier(&account); tier != "" {
			if metadata.Credentials == nil {
				metadata.Credentials = make(map[string]any)
			}
			metadata.Credentials["subscription_tier"] = tier
		}
	}
	if service.IsAdditionalAPIKeyProvider(account.Platform) {
		for _, key := range []string{"api_protocol", "api_base_urls", "protocol_rules"} {
			if value := account.Credentials[key]; value != nil {
				if metadata.Credentials == nil {
					metadata.Credentials = make(map[string]any)
				}
				metadata.Credentials[key] = value
			}
		}
		for _, key := range []string{"command_code_model_protocols", "command_code_purchased_credits",
			"cline_5h_reset_at", "cline_weekly_reset_at", "cline_monthly_reset_at"} {
			if value := account.Extra[key]; value != nil {
				if metadata.Extra == nil {
					metadata.Extra = make(map[string]any)
				}
				metadata.Extra[key] = value
			}
		}
	}
	return metadata
}

func filterSchedulerAccountGroups(accountPlatform string, accountGroups []service.AccountGroup) []service.AccountGroup {
	if len(accountGroups) == 0 {
		return nil
	}

	filtered := make([]service.AccountGroup, 0, len(accountGroups))
	for _, ag := range accountGroups {
		if ag.GroupID <= 0 {
			continue
		}
		filteredGroup := service.AccountGroup{
			AccountID: ag.AccountID,
			GroupID:   ag.GroupID,
			Priority:  ag.Priority,
			CreatedAt: ag.CreatedAt,
		}
		policyMatchesAccount := ag.Group == nil || ag.Group.Platform == "" || ag.Group.Platform == accountPlatform
		if policyMatchesAccount {
			filteredGroup.UpstreamBillingGuardMaxMultiplier = cloneFloat64Ptr(ag.UpstreamBillingGuardMaxMultiplier)
			filteredGroup.UpstreamBillingGuardMinMultiplier = cloneFloat64Ptr(ag.UpstreamBillingGuardMinMultiplier)
			filteredGroup.UpstreamBillingGuardOverrideMaxMultiplier = cloneFloat64Ptr(ag.UpstreamBillingGuardOverrideMaxMultiplier)
			filteredGroup.UpstreamBillingGuardOverrideMinMultiplier = cloneFloat64Ptr(ag.UpstreamBillingGuardOverrideMinMultiplier)
			filteredGroup.GroupUpstreamBillingGuardMaxMultiplier = cloneFloat64Ptr(ag.GroupUpstreamBillingGuardMaxMultiplier)
			filteredGroup.GroupUpstreamBillingGuardMinMultiplier = cloneFloat64Ptr(ag.GroupUpstreamBillingGuardMinMultiplier)
			filteredGroup.GroupPolicyLoaded = ag.GroupPolicyLoaded
		} else {
			// Preserve the membership while making the explicit absence of an
			// applicable policy survive removal of the hydrated Group object.
			filteredGroup.GroupPolicyLoaded = true
		}
		filtered = append(filtered, filteredGroup)
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}

func filterSchedulerGroupIDs(groupIDs []int64, accountGroups []service.AccountGroup) []int64 {
	if len(groupIDs) == 0 && len(accountGroups) == 0 {
		return nil
	}

	seen := make(map[int64]struct{}, len(groupIDs)+len(accountGroups))
	filtered := make([]int64, 0, len(groupIDs)+len(accountGroups))
	for _, id := range groupIDs {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		filtered = append(filtered, id)
	}
	for _, ag := range accountGroups {
		if ag.GroupID <= 0 {
			continue
		}
		if _, ok := seen[ag.GroupID]; ok {
			continue
		}
		seen[ag.GroupID] = struct{}{}
		filtered = append(filtered, ag.GroupID)
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}

func filterSchedulerCredentials(credentials map[string]any) map[string]any {
	if len(credentials) == 0 {
		return nil
	}
	keys := []string{
		"model_mapping",
		"compact_model_mapping",
		"base_url",
		"auth_mode",
		"gemini_explicit_cache_enabled",
		"gemini_explicit_cache_max_ttl_seconds",
		"api_key",
		"project_id",
		"oauth_type",
		"pool_mode",
		"pool_soft_cooldown_enabled",
		"pool_soft_cooldown_error_threshold",
		"image_pool_mode",
		"prompt_cache_boost_enabled",
		"prompt_cache_boost_level",
		"prompt_cache_boost_upstream_hit_priority_enabled",
		"prompt_cache_smart_routing_enabled",
		"prompt_cache_account_relay_enabled",
		"prompt_cache_key_optimization_enabled",
		"prompt_cache_long_context_enhancement_enabled",
		"openai_prompt_cache_creation_optimization_enabled",
		"openai_prompt_cache_creation_optimization_mode",
		"openai_downstream_cache_markup_enabled",
		"openai_downstream_cache_markup_threshold_tokens",
		"openai_downstream_cache_markup_percent_bps",
		"upstream_strong_isolation_enabled",
		"anthropic_cache_boost_enabled",
		"anthropic_cache_boost_level",
		"anthropic_cache_boost_upstream_hit_priority_enabled",
		"anthropic_upstream_strong_isolation_enabled",
		"pool_mode_retry_count",
		"pool_mode_retry_status_codes",
		"pool_mode_builtin_retry_enabled",
		"upstream_concurrency_race_enabled",
		"upstream_concurrency_race_retry_count",
		"upstream_concurrency_race_retry_delay_ms",
		"upstream_concurrency_race_max_elapsed_ms",
		"upstream_concurrency_race_http_rules",
		"upstream_concurrency_race_transport_enabled",
		"upstream_concurrency_race_transport_retry_count",
		"openai_capabilities",
		"seedance_enabled",
		"seedance_max_inflight",
	}
	filtered := make(map[string]any)
	for _, key := range keys {
		if value, ok := credentials[key]; ok && value != nil {
			filtered[key] = value
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}

func filterSchedulerExtra(extra map[string]any) map[string]any {
	if len(extra) == 0 {
		return nil
	}
	keys := []string{
		service.UpstreamBillingProbeEnabledExtraKey,
		service.AdaptiveUpstreamMultiplierFactorExtraKey,
		service.ManualUpstreamMultiplierExtraKey,
		"mixed_scheduling",
		"allow_overages",
		"privacy_mode",
		"window_cost_limit",
		"window_cost_sticky_reserve",
		"max_sessions",
		"session_idle_timeout_minutes",
		"base_rpm",
		"rpm_strategy",
		"rpm_sticky_buffer",
		"quota_limit",
		"quota_used",
		"quota_daily_limit",
		"quota_daily_used",
		"quota_daily_start",
		"quota_daily_reset_mode",
		"quota_daily_reset_hour",
		"quota_weekly_limit",
		"quota_weekly_used",
		"quota_weekly_start",
		"quota_weekly_reset_mode",
		"quota_weekly_reset_day",
		"quota_weekly_reset_hour",
		"quota_reset_timezone",
		"anthropic_kiro",
		"anthropic_passthrough",
		"web_search_emulation",
		"openai_passthrough",
		"openai_passthrough_model_filter",
		service.AccountExtraOpenAIImageSizeTiers,
		"openai_oauth_passthrough",
		"openai_oauth_responses_websockets_v2_enabled",
		"openai_oauth_responses_websockets_v2_mode",
		"openai_apikey_responses_websockets_v2_enabled",
		"openai_apikey_responses_websockets_v2_mode",
		"responses_websockets_v2_enabled",
		"openai_ws_enabled",
		"openai_ws_force_http",
		"openai_responses_mode",
		"openai_responses_supported",
		"openai_compact_mode",
		"openai_compact_supported",
		"openai_compact_last_error",
		"openai_native_compact_supported",
		"openai_long_context_billing_enabled",
		service.OpenAIIgnoreDefaultServiceTierDowngradeExtraKey,
		"codex_auto_reset_mode",
		"codex_5h_used_percent",
		"codex_7d_used_percent",
		"codex_5h_reset_at",
		"codex_7d_reset_at",
		"codex_5h_reset_after_seconds",
		"codex_7d_reset_after_seconds",
		"codex_usage_updated_at",
		"model_rate_limits",
		"auto_pause_5h_threshold",
		"auto_pause_7d_threshold",
		"auto_pause_5h_disabled",
		"auto_pause_7d_disabled",
		service.GrokMediaEligibleExtraKey,
		service.GrokBillingSnapshotExtraKey,
	}
	filtered := make(map[string]any)
	for _, key := range keys {
		if value, ok := extra[key]; ok && value != nil {
			filtered[key] = value
		}
	}
	// Carry only the effective override. A canonical null must also suppress
	// legacy nested values when rebuilding a compact snapshot.
	if override := (&service.Account{Platform: service.PlatformOpenAI, Extra: extra}).CodexVideoReadBridgeOverride(); override != nil {
		filtered[service.CodexVideoReadBridgeExtraKey] = *override
	}
	// Manual upstream multipliers are valid only when the upstream explicitly
	// reported unsupported billing discovery. Keep just that small status marker
	// in the scheduler snapshot; the full probe payload can be large and is not
	// needed by request routing. Without this marker, the compact Redis snapshot
	// loses the manual override's activation condition and treats the value as
	// absent even though the database/group statistics still recognize it.
	if probe, ok := extra[service.UpstreamBillingProbeExtraKey].(map[string]any); ok {
		if status, ok := probe["status"].(string); ok && status == service.UpstreamBillingProbeStatusUnsupported {
			filtered[service.UpstreamBillingProbeExtraKey] = map[string]any{"status": status}
		} else {
			delete(filtered, service.UpstreamBillingProbeExtraKey)
		}
	} else {
		delete(filtered, service.UpstreamBillingProbeExtraKey)
	}
	if _, unsupported := filtered[service.UpstreamBillingProbeExtraKey]; !unsupported {
		// Do not carry a stale/manual value without its required source status.
		delete(filtered, service.ManualUpstreamMultiplierExtraKey)
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}

func cloneFloat64Ptr(value *float64) *float64 {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

// Older compact snapshots also contain api_key and may have folded a
// nested OAuth override into the canonical key. Never accept that as opt-in.
func discardLegacyRelayGrant(a *service.Account) {
	if a != nil && a.Platform == service.PlatformOpenAI && a.Type == service.AccountTypeAPIKey {
		if marked, _ := a.Extra[service.VideoRelaySnapshotKey].(bool); !marked {
			delete(a.Extra, service.CodexVideoReadBridgeExtraKey)
		}
	}
}
