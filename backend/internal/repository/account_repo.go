// Package repository 实现数据访问层（Repository Pattern）。
//
// 该包提供了与数据库交互的所有操作，包括 CRUD、复杂查询和批量操作。
// 采用 Repository 模式将数据访问逻辑与业务逻辑分离，便于测试和维护。
//
// 主要特性：
//   - 使用 Ent ORM 进行类型安全的数据库操作
//   - 对于复杂查询（如批量更新、聚合统计）使用原生 SQL
//   - 提供统一的错误翻译机制，将数据库错误转换为业务错误
//   - 支持软删除，所有查询自动过滤已删除记录
package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"math"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	dbaccountgroup "github.com/Wei-Shaw/sub2api/ent/accountgroup"
	dbgroup "github.com/Wei-Shaw/sub2api/ent/group"
	dbpredicate "github.com/Wei-Shaw/sub2api/ent/predicate"
	dbproxy "github.com/Wei-Shaw/sub2api/ent/proxy"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"

	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
)

// accountRepository 实现 service.AccountRepository 接口。
// 提供 AI API 账户的完整数据访问功能。
//
// 设计说明：
//   - client: Ent 客户端，用于类型安全的 ORM 操作
//   - sql: 原生 SQL 执行器，用于复杂查询和批量操作
//   - schedulerCache: 调度器缓存，用于在账号状态变更时同步快照
type accountRepository struct {
	client *dbent.Client // Ent ORM 客户端
	sql    sqlExecutor   // 原生 SQL 执行接口
	// schedulerCache 用于在账号状态变更时主动同步快照到缓存，
	// 确保粘性会话能及时感知账号不可用状态。
	// Used to proactively sync account snapshot to cache when status changes,
	// ensuring sticky sessions can promptly detect unavailable accounts.
	schedulerCache service.SchedulerCache
}

var schedulerNeutralExtraKeyPrefixes = []string{
	"codex_primary_",
	"codex_secondary_",
	"codex_5h_",
	"codex_7d_",
	"passive_usage_",
}

var schedulerNeutralExtraKeys = map[string]struct{}{
	"antigravity_force_token_refresh":              {},
	"antigravity_force_token_refresh_at":           {},
	"antigravity_force_token_refresh_reason":       {},
	"codex_usage_updated_at":                       {},
	service.GrokBillingSnapshotExtraKey:            {},
	service.GrokModelCatalogExtraKey:               {},
	service.GrokQuotaSnapshotExtraKey:              {},
	"session_window_utilization":                   {},
	service.UpstreamBillingProbeExtraKey:           {},
	service.UpstreamBillingProbeEnabledExtraKey:    {},
	service.UpstreamBillingRateSyncEnabledExtraKey: {},
	service.ManualUpstreamMultiplierExtraKey:       {},
}

const codexFingerprintSeedPattern = "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"

func ensureCodexFingerprintSeedExpression(extraExpr string) string {
	seed := "(" + extraExpr + " ->> 'codex_fingerprint_seed')"
	valid := "(" + seed + " ~ '" + codexFingerprintSeedPattern + "' AND " + seed + " <> '00000000-0000-0000-0000-000000000000')"
	return "CASE WHEN platform = 'openai' AND type IN ('oauth', 'setup-token') THEN jsonb_set(" + extraExpr + ", '{codex_fingerprint_seed}', CASE WHEN " + valid + " THEN to_jsonb(" + seed + ") ELSE to_jsonb(gen_random_uuid()::text) END, true) ELSE " + extraExpr + " END"
}

// NewAccountRepository 创建账户仓储实例。
// 这是对外暴露的构造函数，返回接口类型以便于依赖注入。
func NewAccountRepository(client *dbent.Client, sqlDB *sql.DB, schedulerCache service.SchedulerCache) service.AccountRepository {
	return newAccountRepositoryWithSQL(client, sqlDB, schedulerCache)
}

// newAccountRepositoryWithSQL 是内部构造函数，支持依赖注入 SQL 执行器。
// 这种设计便于单元测试时注入 mock 对象。
func newAccountRepositoryWithSQL(client *dbent.Client, sqlq sqlExecutor, schedulerCache service.SchedulerCache) *accountRepository {
	return &accountRepository{client: client, sql: sqlq, schedulerCache: schedulerCache}
}

func (r *accountRepository) Create(ctx context.Context, account *service.Account) error {
	if err := createAccountRecord(ctx, r.client, account); err != nil {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &account.ID, nil, buildSchedulerGroupPayload(account.GroupIDs)); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue account create failed: account=%d err=%v", account.ID, err)
	}
	return nil
}

func createAccountRecord(ctx context.Context, client *dbent.Client, account *service.Account) error {
	if account == nil {
		return service.ErrAccountNilInput
	}

	builder := client.Account.Create().
		SetName(account.Name).
		SetNillableNotes(account.Notes).
		SetPlatform(account.Platform).
		SetType(account.Type).
		SetCredentials(normalizeJSONMap(account.Credentials)).
		SetExtra(normalizeJSONMap(account.Extra)).
		SetConcurrency(account.Concurrency).
		SetPriority(account.Priority).
		SetStatus(account.Status).
		SetErrorMessage(account.ErrorMessage).
		SetSchedulable(account.Schedulable).
		SetAutoPauseOnExpired(account.AutoPauseOnExpired)

	if account.RateMultiplier != nil {
		builder.SetRateMultiplier(*account.RateMultiplier)
	}
	if account.LoadFactor != nil {
		builder.SetLoadFactor(*account.LoadFactor)
	}

	if account.ProxyID != nil {
		builder.SetProxyID(*account.ProxyID)
	}
	if account.LastUsedAt != nil {
		builder.SetLastUsedAt(*account.LastUsedAt)
	}
	if account.ExpiresAt != nil {
		builder.SetExpiresAt(*account.ExpiresAt)
	}
	if account.RateLimitedAt != nil {
		builder.SetRateLimitedAt(*account.RateLimitedAt)
	}
	if account.RateLimitResetAt != nil {
		builder.SetRateLimitResetAt(*account.RateLimitResetAt)
	}
	if account.OverloadUntil != nil {
		builder.SetOverloadUntil(*account.OverloadUntil)
	}
	if account.SessionWindowStart != nil {
		builder.SetSessionWindowStart(*account.SessionWindowStart)
	}
	if account.SessionWindowEnd != nil {
		builder.SetSessionWindowEnd(*account.SessionWindowEnd)
	}
	if account.SessionWindowStatus != "" {
		builder.SetSessionWindowStatus(account.SessionWindowStatus)
	}
	builder.SetQuotaDimension(dbaccount.QuotaDimension(account.QuotaDimensionOrDefault()))
	if account.ParentAccountID != nil {
		builder.SetParentAccountID(*account.ParentAccountID)
	}

	created, err := builder.Save(ctx)
	if err != nil {
		return translatePersistenceError(err, service.ErrAccountNotFound, nil)
	}

	account.ID = created.ID
	account.CreatedAt = created.CreatedAt
	account.UpdatedAt = created.UpdatedAt
	return nil
}

func (r *accountRepository) GetByID(ctx context.Context, id int64) (*service.Account, error) {
	m, err := r.client.Account.Query().Where(dbaccount.IDEQ(id)).Only(ctx)
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrAccountNotFound, nil)
	}

	accounts, err := r.accountsToService(ctx, []*dbent.Account{m})
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, service.ErrAccountNotFound
	}
	return &accounts[0], nil
}

func (r *accountRepository) GetByIDs(ctx context.Context, ids []int64) ([]*service.Account, error) {
	if len(ids) == 0 {
		return []*service.Account{}, nil
	}

	// De-duplicate while preserving order of first occurrence.
	uniqueIDs := make([]int64, 0, len(ids))
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		return []*service.Account{}, nil
	}

	entAccounts, err := r.client.Account.
		Query().
		Where(dbaccount.IDIn(uniqueIDs...)).
		WithProxy().
		All(ctx)
	if err != nil {
		return nil, err
	}
	if len(entAccounts) == 0 {
		return []*service.Account{}, nil
	}

	accountIDs := make([]int64, 0, len(entAccounts))
	entByID := make(map[int64]*dbent.Account, len(entAccounts))
	for _, acc := range entAccounts {
		entByID[acc.ID] = acc
		accountIDs = append(accountIDs, acc.ID)
	}

	groupsByAccount, groupIDsByAccount, accountGroupsByAccount, err := r.loadAccountGroups(ctx, accountIDs)
	if err != nil {
		return nil, err
	}

	outByID := make(map[int64]*service.Account, len(entAccounts))
	for _, entAcc := range entAccounts {
		out := accountEntityToService(entAcc)
		if out == nil {
			continue
		}

		// Prefer the preloaded proxy edge when available.
		if entAcc.Edges.Proxy != nil {
			out.Proxy = proxyEntityToService(entAcc.Edges.Proxy)
		}

		if groups, ok := groupsByAccount[entAcc.ID]; ok {
			out.Groups = groups
		}
		if groupIDs, ok := groupIDsByAccount[entAcc.ID]; ok {
			out.GroupIDs = groupIDs
		}
		if ags, ok := accountGroupsByAccount[entAcc.ID]; ok {
			out.AccountGroups = ags
		}
		outByID[entAcc.ID] = out
	}

	// Preserve input order (first occurrence), and ignore missing IDs.
	out := make([]*service.Account, 0, len(uniqueIDs))
	for _, id := range uniqueIDs {
		if _, ok := entByID[id]; !ok {
			continue
		}
		if acc, ok := outByID[id]; ok && acc != nil {
			out = append(out, acc)
		}
	}

	return out, nil
}

// ExistsByID 检查指定 ID 的账号是否存在。
// 相比 GetByID，此方法性能更优，因为：
//   - 使用 Exist() 方法生成 SELECT EXISTS 查询，只返回布尔值
//   - 不加载完整的账号实体及其关联数据（Groups、Proxy 等）
//   - 适用于删除前的存在性检查等只需判断有无的场景
func (r *accountRepository) ExistsByID(ctx context.Context, id int64) (bool, error) {
	exists, err := r.client.Account.Query().Where(dbaccount.IDEQ(id)).Exist(ctx)
	if err != nil {
		return false, err
	}
	return exists, nil
}

func (r *accountRepository) GetByCRSAccountID(ctx context.Context, crsAccountID string) (*service.Account, error) {
	if crsAccountID == "" {
		return nil, nil
	}

	// 使用 sqljson.ValueEQ 生成 JSON 路径过滤，避免手写 SQL 片段导致语法兼容问题。
	m, err := r.client.Account.Query().
		Where(func(s *entsql.Selector) {
			s.Where(sqljson.ValueEQ(dbaccount.FieldExtra, crsAccountID, sqljson.Path("crs_account_id")))
		}).
		Only(ctx)
	if err != nil {
		if dbent.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}

	accounts, err := r.accountsToService(ctx, []*dbent.Account{m})
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, nil
	}
	return &accounts[0], nil
}

func (r *accountRepository) ListCRSAccountIDs(ctx context.Context) (map[string]int64, error) {
	rows, err := r.sql.QueryContext(ctx, `
		SELECT id, extra->>'crs_account_id'
		FROM accounts
		WHERE deleted_at IS NULL
			AND extra->>'crs_account_id' IS NOT NULL
			AND extra->>'crs_account_id' != ''
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	result := make(map[string]int64)
	for rows.Next() {
		var id int64
		var crsID string
		if err := rows.Scan(&id, &crsID); err != nil {
			return nil, err
		}
		result[crsID] = id
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *accountRepository) Update(ctx context.Context, account *service.Account) error {
	if account == nil {
		return nil
	}
	preserveProbeSnapshot := service.IsUpstreamBillingProbeIdentity(account.Platform, account.Type)
	preserveGrokRuntimeSnapshots := account.Platform == service.PlatformGrok
	preserveAdditionalUsage := service.IsAdditionalAPIKeyProvider(account.Platform)
	preserveRuntimeSnapshot := preserveProbeSnapshot || preserveGrokRuntimeSnapshots || preserveAdditionalUsage
	client := clientFromContext(ctx, r.client)
	var ownedTx *dbent.Tx
	if preserveRuntimeSnapshot && dbent.TxFromContext(ctx) == nil {
		tx, err := r.client.Tx(ctx)
		if err != nil && !errors.Is(err, dbent.ErrTxStarted) {
			return err
		}
		if err == nil {
			ownedTx = tx
			client = tx.Client()
			defer func() { _ = tx.Rollback() }()
		}
	}
	schedulable := account.Schedulable
	if account.Status == service.StatusError {
		schedulable = false
	}

	builder := client.Account.UpdateOneID(account.ID).
		SetName(account.Name).
		SetNillableNotes(account.Notes).
		SetPlatform(account.Platform).
		SetType(account.Type).
		SetCredentials(normalizeJSONMap(account.Credentials)).
		SetConcurrency(account.Concurrency).
		SetPriority(account.Priority).
		SetStatus(account.Status).
		SetErrorMessage(account.ErrorMessage).
		SetSchedulable(schedulable).
		SetAutoPauseOnExpired(account.AutoPauseOnExpired)
	if service.IsUpstreamBillingProbeIdentity(account.Platform, account.Type) {
		builder.SetUpstreamBillingGuardEnabled(account.UpstreamBillingGuardEnabled).
			SetUpstreamBillingGuardBlocked(false)
	}
	if !preserveRuntimeSnapshot {
		builder.SetExtra(normalizeJSONMap(account.Extra))
	}
	autoProbeEnabled, _ := account.Extra[service.UpstreamBillingProbeEnabledExtraKey].(bool)
	guardRequiresAutoProbePredicate := service.IsUpstreamBillingProbeIdentity(account.Platform, account.Type) && account.UpstreamBillingGuardEnabled && !autoProbeEnabled
	if guardRequiresAutoProbePredicate {
		// Preserve the guard/probe invariant even when a normal account update
		// races with the dedicated guard endpoint.
		builder.Where(dbaccount.UpstreamBillingGuardEnabledEQ(false))
	}
	if !service.IsUpstreamBillingProbeIdentity(account.Platform, account.Type) {
		// The guard is meaningful only for supported API-key accounts. Clear its
		// runtime decision when an account changes identity so a stale blocked
		// flag cannot suppress an unrelated credential type. Keep the configured
		// threshold for a future API-key conversion, but force a fresh probe.
		builder.SetUpstreamBillingGuardEnabled(false).
			SetUpstreamBillingGuardBlocked(false).
			ClearUpstreamBillingGuardObservedMultiplier().
			ClearUpstreamBillingGuardEvaluatedAt()
	}

	if account.RateMultiplier != nil {
		builder.SetRateMultiplier(*account.RateMultiplier)
	}
	if account.LoadFactor != nil {
		builder.SetLoadFactor(*account.LoadFactor)
	} else {
		builder.ClearLoadFactor()
	}

	if account.ProxyID != nil {
		builder.SetProxyID(*account.ProxyID)
	} else {
		builder.ClearProxyID()
	}
	if account.LastUsedAt != nil {
		builder.SetLastUsedAt(*account.LastUsedAt)
	} else {
		builder.ClearLastUsedAt()
	}
	if account.ExpiresAt != nil {
		builder.SetExpiresAt(*account.ExpiresAt)
	} else {
		builder.ClearExpiresAt()
	}
	if account.RateLimitedAt != nil {
		builder.SetRateLimitedAt(*account.RateLimitedAt)
	} else {
		builder.ClearRateLimitedAt()
	}
	if account.RateLimitResetAt != nil {
		builder.SetRateLimitResetAt(*account.RateLimitResetAt)
	} else {
		builder.ClearRateLimitResetAt()
	}
	if account.OverloadUntil != nil {
		builder.SetOverloadUntil(*account.OverloadUntil)
	} else {
		builder.ClearOverloadUntil()
	}
	if account.SessionWindowStart != nil {
		builder.SetSessionWindowStart(*account.SessionWindowStart)
	} else {
		builder.ClearSessionWindowStart()
	}
	if account.SessionWindowEnd != nil {
		builder.SetSessionWindowEnd(*account.SessionWindowEnd)
	} else {
		builder.ClearSessionWindowEnd()
	}
	if account.SessionWindowStatus != "" {
		builder.SetSessionWindowStatus(account.SessionWindowStatus)
	} else {
		builder.ClearSessionWindowStatus()
	}
	builder.SetQuotaDimension(dbaccount.QuotaDimension(account.QuotaDimensionOrDefault()))
	builder.SetNillableParentAccountID(account.ParentAccountID)
	if account.Notes == nil {
		builder.ClearNotes()
	}

	if preserveAdditionalUsage {
		current, err := client.Account.Query().Where(dbaccount.IDEQ(account.ID)).ForUpdate().Only(ctx)
		if err != nil {
			return translatePersistenceError(err, service.ErrAccountNotFound, nil)
		}
		extra := make(map[string]any, len(account.Extra))
		for key, value := range account.Extra {
			if key != "model_rate_limits" && !strings.HasPrefix(key, account.Platform+"_") {
				extra[key] = value
			}
		}
		if reflect.DeepEqual(current.Credentials, account.Credentials) && reflect.DeepEqual(current.ProxyID, account.ProxyID) {
			for key, value := range current.Extra {
				if key == "model_rate_limits" || strings.HasPrefix(key, account.Platform+"_") {
					extra[key] = value
				}
			}
		}
		account.Extra = extra
		builder.SetExtra(extra)
	}
	updated, err := builder.Save(ctx)
	if err != nil {
		if guardRequiresAutoProbePredicate && dbent.IsNotFound(err) {
			current, loadErr := r.GetByID(ctx, account.ID)
			if loadErr == nil && current.UpstreamBillingGuardEnabled {
				return service.ErrUpstreamBillingProbeRequiredByGuard
			}
		}
		return translatePersistenceError(err, service.ErrAccountNotFound, nil)
	}
	if preserveProbeSnapshot {
		if err := updateAccountExtraPreservingUpstreamBillingProbeSnapshot(ctx, client, account.ID, account.Extra); err != nil {
			return err
		}
	}
	if preserveGrokRuntimeSnapshots {
		if err := updateAccountExtraPreservingGrokRuntimeSnapshots(ctx, client, account.ID, account.Extra); err != nil {
			return err
		}
	}
	if ownedTx != nil {
		if err := ownedTx.Commit(); err != nil {
			return err
		}
	}
	account.UpdatedAt = updated.UpdatedAt
	if err := enqueueSchedulerOutbox(ctx, sqlExecutorFromContext(ctx, r.sql), service.SchedulerOutboxEventAccountChanged, &account.ID, nil, buildSchedulerGroupPayload(account.GroupIDs)); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue account update failed: account=%d err=%v", account.ID, err)
	}
	// 普通账号编辑（如 model_mapping / credentials）也需要立即刷新单账号快照，
	// 否则网关在 outbox worker 延迟或异常时仍可能读到旧配置。
	r.syncSchedulerAccountSnapshotUnlessTransactional(ctx, account.ID)
	return nil
}

// UpdateWithAccountBillingSettings serializes admin ownership changes with
// probe-driven rate write-back. A nil rateMultiplier preserves the value in
// the locked row instead of replaying the value from a stale edit form.
func (r *accountRepository) UpdateWithAccountBillingSettings(
	ctx context.Context,
	account *service.Account,
	probeEnabled *bool,
	rateSyncEnabled *bool,
	rateMultiplier *float64,
) error {
	if account == nil {
		return nil
	}
	if dbent.TxFromContext(ctx) != nil {
		return r.updateWithAccountBillingSettingsLocked(ctx, account, probeEnabled, rateSyncEnabled, rateMultiplier, true)
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)
	if err := r.updateWithAccountBillingSettingsLocked(txCtx, account, probeEnabled, rateSyncEnabled, rateMultiplier, true); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.syncSchedulerAccountSnapshot(context.WithoutCancel(ctx), account.ID)
	return nil
}

func (r *accountRepository) updateWithAccountBillingSettingsLocked(
	ctx context.Context,
	account *service.Account,
	probeEnabled *bool,
	rateSyncEnabled *bool,
	rateMultiplier *float64,
	validateGuardGroups bool,
) error {
	exec := sqlExecutorFromContext(ctx, r.sql)
	var (
		extraJSON       string
		credentialsJSON string
		platform        string
		accountType     string
		proxyID         sql.NullInt64
		currentRate     float64
	)
	rows, err := exec.QueryContext(ctx, `
		SELECT COALESCE(extra, '{}'::jsonb)::text,
			COALESCE(credentials, '{}'::jsonb)::text,
			platform, type, proxy_id, rate_multiplier
		FROM accounts
		WHERE id = $1 AND deleted_at IS NULL
		FOR UPDATE
	`, account.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return service.ErrAccountNotFound
	}
	if err := rows.Scan(&extraJSON, &credentialsJSON, &platform, &accountType, &proxyID, &currentRate); err != nil {
		return err
	}
	// Release the active result set before issuing writes on the same locked
	// transaction connection. PostgreSQL drivers may reject a second statement
	// while QueryContext rows are still open.
	if err := rows.Close(); err != nil {
		return err
	}

	currentExtra := make(map[string]any)
	if err := json.Unmarshal([]byte(extraJSON), &currentExtra); err != nil {
		return err
	}
	mergedExtra := copyJSONMap(normalizeJSONMap(account.Extra))
	if mergedExtra == nil {
		mergedExtra = make(map[string]any)
	}
	for _, key := range []string{
		service.UpstreamBillingProbeEnabledExtraKey,
		service.UpstreamBillingRateSyncEnabledExtraKey,
		service.UpstreamBillingProbeExtraKey,
		service.OllamaCloudUsageSessionExtraKey,
		service.OllamaCloudUsageAutoRefreshExtraKey,
		service.OllamaCloudUsageSnapshotExtraKey,
	} {
		delete(mergedExtra, key)
	}

	probeIdentity := service.IsUpstreamBillingProbeIdentity(account.Platform, account.Type)
	currentProbe, currentProbePresent := currentExtra[service.UpstreamBillingProbeEnabledExtraKey].(bool)
	currentSync, currentSyncPresent := currentExtra[service.UpstreamBillingRateSyncEnabledExtraKey].(bool)
	if probeEnabled != nil {
		currentProbe, currentProbePresent = *probeEnabled, true
	}
	if rateSyncEnabled != nil {
		currentSync, currentSyncPresent = *rateSyncEnabled, true
	}
	if !probeIdentity || !currentProbe {
		currentSync = false
		if currentSyncPresent || rateSyncEnabled != nil || (probeEnabled != nil && !*probeEnabled) {
			currentSyncPresent = true
		}
	}
	if probeIdentity && currentProbePresent {
		mergedExtra[service.UpstreamBillingProbeEnabledExtraKey] = currentProbe
	}
	if probeIdentity && currentSyncPresent {
		mergedExtra[service.UpstreamBillingRateSyncEnabledExtraKey] = currentSync
	}

	currentCredentials := make(map[string]any)
	if err := json.Unmarshal([]byte(credentialsJSON), &currentCredentials); err != nil {
		return err
	}
	currentCanonical, _ := json.Marshal(normalizeJSONMap(currentCredentials))
	requestedCanonical, _ := json.Marshal(normalizeJSONMap(account.Credentials))
	requestedProxyID := int64(0)
	requestedProxyValid := account.ProxyID != nil
	if requestedProxyValid {
		requestedProxyID = *account.ProxyID
	}
	identityUnchanged := platform == account.Platform && accountType == account.Type &&
		string(currentCanonical) == string(requestedCanonical) &&
		proxyID.Valid == requestedProxyValid && (!proxyID.Valid || proxyID.Int64 == requestedProxyID)
	ollamaGroupIdentityUnchanged := ollamaCloudUsageGroupIdentityUnchanged(
		platform,
		accountType,
		currentCredentials,
		account,
	)
	ollamaProxyIdentityUnchanged := proxyID.Valid == requestedProxyValid &&
		(!proxyID.Valid || proxyID.Int64 == requestedProxyID)
	if identityUnchanged {
		if snapshot, ok := currentExtra[service.UpstreamBillingProbeExtraKey]; ok {
			mergedExtra[service.UpstreamBillingProbeExtraKey] = snapshot
		}
	} else {
		if _, err := exec.ExecContext(ctx, `
			UPDATE accounts
			SET extra = COALESCE(extra, '{}'::jsonb) - $1
			WHERE id = $2 AND deleted_at IS NULL
		`, service.UpstreamBillingProbeExtraKey, account.ID); err != nil {
			return err
		}
	}
	if ollamaGroupIdentityUnchanged {
		for _, key := range []string{
			service.OllamaCloudUsageSessionExtraKey,
			service.OllamaCloudUsageAutoRefreshExtraKey,
		} {
			if value, ok := currentExtra[key]; ok {
				mergedExtra[key] = value
			}
		}
		if ollamaProxyIdentityUnchanged {
			if snapshot, ok := currentExtra[service.OllamaCloudUsageSnapshotExtraKey]; ok {
				mergedExtra[service.OllamaCloudUsageSnapshotExtraKey] = snapshot
			}
		}
	}
	for key, value := range currentExtra {
		if service.IsOpenCodeGoUsageManagedKey(key) {
			mergedExtra[key] = value
		}
	}
	if !identityUnchanged {
		for _, key := range []string{service.OpenCodeGoUsageSnapshotKey, service.OpenCodeGoUsageScopeKey, service.OpenCodeGoUsageIdentityKey} {
			delete(mergedExtra, key)
		}
		if _, err := exec.ExecContext(ctx, `UPDATE accounts SET extra=COALESCE(extra,'{}'::jsonb)-ARRAY['opencode_go_usage_snapshot','opencode_go_usage_scope','opencode_go_usage_identity']::text[] WHERE id=$1 AND deleted_at IS NULL`, account.ID); err != nil {
			return err
		}
	}
	account.Extra = mergedExtra
	if rateMultiplier == nil {
		managedRate, managed := service.UpstreamBillingProbeSyncRateForAccount(account)
		if currentSync && managed {
			// Reconcile factor edits immediately from the raw probe snapshot. Do
			// not multiply currentRate: it may already be a synchronized value.
			account.RateMultiplier = &managedRate
		} else {
			preserved := currentRate
			account.RateMultiplier = &preserved
		}
	} else {
		account.RateMultiplier = rateMultiplier
	}
	if err := r.Update(ctx, account); err != nil {
		return err
	}
	if !validateGuardGroups || !account.UpstreamBillingGuardEnabled {
		return nil
	}
	return ensureEnabledBillingGuardHasConfiguredGroup(ctx, exec, account)
}

func ensureEnabledBillingGuardHasConfiguredGroup(ctx context.Context, exec sqlExecutor, account *service.Account) error {
	if account == nil || !account.UpstreamBillingGuardEnabled {
		return nil
	}
	// The service validates the selected group policy before opening this
	// transaction. Recheck against the locked account's final identity so a
	// concurrent group-policy edit cannot commit an enabled guard without a
	// qualifying same-platform group. A later policy removal is handled by the
	// group repository reconciliation path.
	var hasConfiguredGroup bool
	rows, err := exec.QueryContext(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM account_groups ag
			JOIN groups g ON g.id = ag.group_id AND g.deleted_at IS NULL
			WHERE ag.account_id = $1
				AND g.platform = $2
				AND g.platform IN ('openai', 'anthropic', 'gemini', 'grok', 'antigravity', 'kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go')
					AND (g.upstream_billing_guard_max_multiplier IS NOT NULL OR g.upstream_billing_guard_min_multiplier IS NOT NULL)
		)
	`, account.ID, account.Platform)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return errors.New("billing guard group validation returned no row")
	}
	if err := rows.Scan(&hasConfiguredGroup); err != nil {
		return err
	}
	if !hasConfiguredGroup {
		return service.ErrUpstreamBillingGuardRequiresGroupLimit
	}
	return nil
}

func ollamaCloudUsageGroupIdentityUnchanged(
	currentPlatform string,
	currentType string,
	currentCredentials map[string]any,
	requested *service.Account,
) bool {
	current := &service.Account{
		Platform:    currentPlatform,
		Type:        currentType,
		Credentials: currentCredentials,
	}
	return service.IsOllamaCloudUsageAccount(current) &&
		service.IsOllamaCloudUsageAccount(requested) &&
		reflect.DeepEqual(currentCredentials["api_key"], requested.Credentials["api_key"])
}

func updateAccountExtraPreservingUpstreamBillingProbeSnapshot(ctx context.Context, exec sqlExecutor, accountID int64, extra map[string]any) error {
	payload := copyJSONMap(normalizeJSONMap(extra))
	delete(payload, service.UpstreamBillingProbeExtraKey)
	for key := range payload {
		if service.IsOpenCodeGoUsageManagedKey(key) {
			delete(payload, key)
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	result, err := exec.ExecContext(ctx, `
		UPDATE accounts
		SET extra = $1::jsonb || CASE
			WHEN COALESCE(extra, '{}'::jsonb) ? ($2::text)
				THEN jsonb_build_object($2::text, extra -> ($2::text))
			ELSE '{}'::jsonb
        END || COALESCE((SELECT jsonb_object_agg(key,value) FROM jsonb_each(COALESCE(accounts.extra,'{}'::jsonb))
         WHERE key IN ('opencode_go_usage_auto_refresh','opencode_go_usage_source','opencode_go_usage_snapshot','opencode_go_usage_scope','opencode_go_usage_identity')), '{}'::jsonb)
        WHERE id = $3
			AND deleted_at IS NULL
	`, string(raw), service.UpstreamBillingProbeExtraKey, accountID)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return service.ErrAccountNotFound
	}
	return nil
}

func updateAccountExtraPreservingGrokRuntimeSnapshots(ctx context.Context, exec sqlExecutor, accountID int64, extra map[string]any) error {
	payload := copyJSONMap(normalizeJSONMap(extra))
	delete(payload, service.GrokBillingSnapshotExtraKey)
	delete(payload, service.GrokQuotaSnapshotExtraKey)
	delete(payload, service.GrokModelCatalogExtraKey)
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	result, err := exec.ExecContext(ctx, `
		UPDATE accounts
		SET extra = $1::jsonb || CASE
			WHEN COALESCE(extra, '{}'::jsonb) ? ($2::text)
				THEN jsonb_build_object($2::text, extra -> ($2::text))
			ELSE '{}'::jsonb
		END || CASE
			WHEN COALESCE(extra, '{}'::jsonb) ? ($3::text)
				THEN jsonb_build_object($3::text, extra -> ($3::text))
			ELSE '{}'::jsonb
		END || CASE
            WHEN COALESCE(extra, '{}'::jsonb) ? ($5::text) THEN jsonb_build_object($5::text,extra->($5::text)) ELSE '{}'::jsonb
        END
		WHERE id = $4
			AND deleted_at IS NULL
	`, string(raw), service.GrokBillingSnapshotExtraKey, service.GrokQuotaSnapshotExtraKey, accountID, service.GrokModelCatalogExtraKey)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return service.ErrAccountNotFound
	}
	return nil
}

// UpdateAccountWithGroupConfig commits the account row, group bindings,
// binding-level upstream billing guard limits, and optional shadow proxy
// propagation as one unit. Scheduler cache refresh is deferred until after
// commit so readers never observe state that can still be rolled back.
func (r *accountRepository) UpdateAccountWithGroupConfig(
	ctx context.Context,
	account *service.Account,
	groupIDs *[]int64,
	guardLimits *map[int64]float64,
	propagateProxyToShadows bool,
) error {
	if account == nil {
		return nil
	}
	if outerTx := dbent.TxFromContext(ctx); outerTx != nil {
		shadowIDs, err := r.updateAccountWithGroupConfig(ctx, account, groupIDs, guardLimits, propagateProxyToShadows)
		if err != nil {
			return err
		}
		outerTx.OnCommit(func(next dbent.Committer) dbent.Committer {
			return dbent.CommitFunc(func(commitCtx context.Context, tx *dbent.Tx) error {
				if err := next.Commit(commitCtx, tx); err != nil {
					return err
				}
				// commitCtx is the context captured when the transaction was
				// created, before callers attached the transaction itself with
				// dbent.NewTxContext. Using it here avoids carrying a committed
				// Tx into post-commit database reads.
				refreshCtx := context.WithoutCancel(commitCtx)
				r.syncSchedulerAccountSnapshot(refreshCtx, account.ID)
				for _, shadowID := range shadowIDs {
					r.syncSchedulerAccountSnapshot(refreshCtx, shadowID)
				}
				return nil
			})
		})
		return nil
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return fmt.Errorf("begin account group config transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	txCtx := dbent.NewTxContext(ctx, tx)
	shadowIDs, err := r.updateAccountWithGroupConfig(txCtx, account, groupIDs, guardLimits, propagateProxyToShadows)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit account group config transaction: %w", err)
	}
	refreshCtx := context.WithoutCancel(ctx)
	r.syncSchedulerAccountSnapshot(refreshCtx, account.ID)
	for _, shadowID := range shadowIDs {
		r.syncSchedulerAccountSnapshot(refreshCtx, shadowID)
	}
	return nil
}

// UpdateAccountWithGroupConfigAndBillingSettings keeps the local atomic group
// edit behavior while also applying the probe/sync ownership rules under the
// same account row lock.
func (r *accountRepository) UpdateAccountWithGroupConfigAndBillingSettings(
	ctx context.Context,
	account *service.Account,
	groupIDs *[]int64,
	guardLimits *map[int64]float64,
	propagateProxyToShadows bool,
	probeEnabled *bool,
	rateSyncEnabled *bool,
	rateMultiplier *float64,
) error {
	if account == nil {
		return nil
	}
	apply := func(txCtx context.Context) ([]int64, error) {
		if err := r.updateWithAccountBillingSettingsLocked(txCtx, account, probeEnabled, rateSyncEnabled, rateMultiplier, false); err != nil {
			return nil, fmt.Errorf("update account billing settings: %w", err)
		}
		if groupIDs != nil {
			if err := r.BindGroups(txCtx, account.ID, *groupIDs); err != nil {
				return nil, fmt.Errorf("bind account groups: %w", err)
			}
		}
		if guardLimits != nil {
			if err := r.UpdateUpstreamBillingGuardGroupLimits(txCtx, account.ID, *guardLimits); err != nil {
				return nil, fmt.Errorf("update account group guard limits: %w", err)
			}
		}
		if err := ensureEnabledBillingGuardHasConfiguredGroup(txCtx, sqlExecutorFromContext(txCtx, r.sql), account); err != nil {
			return nil, fmt.Errorf("validate account billing guard groups: %w", err)
		}
		shadowIDs := make([]int64, 0)
		if propagateProxyToShadows {
			shadows, err := r.ListShadowsByParent(txCtx, account.ID)
			if err != nil {
				return nil, fmt.Errorf("list account shadows: %w", err)
			}
			for _, shadow := range shadows {
				if shadow == nil {
					continue
				}
				shadow.ProxyID = account.ProxyID
				shadow.Proxy = nil
				if err := r.Update(txCtx, shadow); err != nil {
					return nil, fmt.Errorf("update shadow account %d proxy: %w", shadow.ID, err)
				}
				shadowIDs = append(shadowIDs, shadow.ID)
			}
		}
		return shadowIDs, nil
	}
	if outerTx := dbent.TxFromContext(ctx); outerTx != nil {
		shadowIDs, err := apply(ctx)
		if err != nil {
			return err
		}
		outerTx.OnCommit(func(next dbent.Committer) dbent.Committer {
			return dbent.CommitFunc(func(commitCtx context.Context, tx *dbent.Tx) error {
				if err := next.Commit(commitCtx, tx); err != nil {
					return err
				}
				refreshCtx := context.WithoutCancel(commitCtx)
				r.syncSchedulerAccountSnapshot(refreshCtx, account.ID)
				for _, shadowID := range shadowIDs {
					r.syncSchedulerAccountSnapshot(refreshCtx, shadowID)
				}
				return nil
			})
		})
		return nil
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return fmt.Errorf("begin account group billing transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	shadowIDs, err := apply(dbent.NewTxContext(ctx, tx))
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit account group billing transaction: %w", err)
	}
	refreshCtx := context.WithoutCancel(ctx)
	r.syncSchedulerAccountSnapshot(refreshCtx, account.ID)
	for _, shadowID := range shadowIDs {
		r.syncSchedulerAccountSnapshot(refreshCtx, shadowID)
	}
	return nil
}

func (r *accountRepository) UpdateAccountWithGroupConfigAndBillingSettingsWithBounds(
	ctx context.Context, account *service.Account, groupIDs *[]int64,
	guardMaxLimits, guardMinLimits *map[int64]float64, propagateProxyToShadows bool,
	probeEnabled, rateSyncEnabled *bool, rateMultiplier *float64,
) error {
	if account == nil {
		return nil
	}
	apply := func(txCtx context.Context) ([]int64, error) {
		if err := r.updateWithAccountBillingSettingsLocked(txCtx, account, probeEnabled, rateSyncEnabled, rateMultiplier, false); err != nil {
			return nil, err
		}
		if groupIDs != nil {
			if err := r.BindGroups(txCtx, account.ID, *groupIDs); err != nil {
				return nil, err
			}
		}
		if guardMaxLimits != nil || guardMinLimits != nil {
			if err := r.updateUpstreamBillingGuardGroupBounds(txCtx, account.ID, guardMinLimits, guardMaxLimits); err != nil {
				return nil, err
			}
		}
		if err := ensureEnabledBillingGuardHasConfiguredGroup(txCtx, sqlExecutorFromContext(txCtx, r.sql), account); err != nil {
			return nil, err
		}
		shadowIDs := make([]int64, 0)
		if propagateProxyToShadows {
			shadows, err := r.ListShadowsByParent(txCtx, account.ID)
			if err != nil {
				return nil, err
			}
			for _, shadow := range shadows {
				if shadow == nil {
					continue
				}
				shadow.ProxyID, shadow.Proxy = account.ProxyID, nil
				if err := r.Update(txCtx, shadow); err != nil {
					return nil, err
				}
				shadowIDs = append(shadowIDs, shadow.ID)
			}
		}
		return shadowIDs, nil
	}
	if dbent.TxFromContext(ctx) != nil {
		shadowIDs, err := apply(ctx)
		if err != nil {
			return err
		}
		dbent.TxFromContext(ctx).OnCommit(func(next dbent.Committer) dbent.Committer {
			return dbent.CommitFunc(func(commitCtx context.Context, tx *dbent.Tx) error {
				if err := next.Commit(commitCtx, tx); err != nil {
					return err
				}
				refreshCtx := context.WithoutCancel(commitCtx)
				r.syncSchedulerAccountSnapshot(refreshCtx, account.ID)
				for _, shadowID := range shadowIDs {
					r.syncSchedulerAccountSnapshot(refreshCtx, shadowID)
				}
				return nil
			})
		})
		return nil
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	shadowIDs, err := apply(dbent.NewTxContext(ctx, tx))
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	refreshCtx := context.WithoutCancel(ctx)
	r.syncSchedulerAccountSnapshot(refreshCtx, account.ID)
	for _, shadowID := range shadowIDs {
		r.syncSchedulerAccountSnapshot(refreshCtx, shadowID)
	}
	return nil
}

func (r *accountRepository) updateUpstreamBillingGuardGroupBounds(ctx context.Context, accountID int64, minLimits, maxLimits *map[int64]float64) error {
	exec := sqlExecutorFromContext(ctx, r.sql)
	if exec == nil {
		return errors.New("account group billing guard SQL executor is unavailable")
	}
	requested := make(map[int64]struct{})
	validate := func(values *map[int64]float64) error {
		if values == nil {
			return nil
		}
		for id, value := range *values {
			if id <= 0 || value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
				return errors.New("account group billing guard bounds must use positive group IDs and finite values >= 0")
			}
			requested[id] = struct{}{}
		}
		return nil
	}
	if err := validate(minLimits); err != nil {
		return err
	}
	if err := validate(maxLimits); err != nil {
		return err
	}
	requestedIDs := make([]int64, 0, len(requested))
	for id := range requested {
		requestedIDs = append(requestedIDs, id)
	}
	sort.Slice(requestedIDs, func(i, j int) bool { return requestedIDs[i] < requestedIDs[j] })
	if len(requestedIDs) > 0 {
		rows, err := exec.QueryContext(ctx, `SELECT requested.group_id FROM unnest($2::bigint[]) requested(group_id) WHERE NOT EXISTS (SELECT 1 FROM account_groups WHERE account_id = $1 AND group_id = requested.group_id) LIMIT 1`, accountID, pq.Array(requestedIDs))
		if err != nil {
			return err
		}
		missing := rows.Next()
		_ = rows.Close()
		if missing {
			return infraerrors.Conflict("UPSTREAM_BILLING_GUARD_GROUP_BINDING_CHANGED", "account group bindings changed while updating the billing guard; reload and retry")
		}
	}
	args := []any{accountID}
	buildAssignment := func(values *map[int64]float64, column string) string {
		if values == nil {
			return column
		}
		if len(*values) == 0 {
			return "NULL::double precision"
		}
		ids := make([]int64, 0, len(*values))
		for id := range *values {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		var b strings.Builder
		b.WriteString("CASE group_id")
		for _, id := range ids {
			groupArg, valueArg := len(args)+1, len(args)+2
			b.WriteString(fmt.Sprintf(" WHEN $%d::bigint THEN $%d::double precision", groupArg, valueArg))
			args = append(args, id, (*values)[id])
		}
		b.WriteString(" ELSE NULL::double precision END")
		return b.String()
	}
	minExpr := buildAssignment(minLimits, "upstream_billing_guard_min_multiplier")
	maxExpr := buildAssignment(maxLimits, "upstream_billing_guard_max_multiplier")
	rows, err := exec.QueryContext(ctx, `UPDATE account_groups SET upstream_billing_guard_min_multiplier = `+minExpr+`, upstream_billing_guard_max_multiplier = `+maxExpr+` WHERE account_id = $1 AND (upstream_billing_guard_min_multiplier IS DISTINCT FROM (`+minExpr+`) OR upstream_billing_guard_max_multiplier IS DISTINCT FROM (`+maxExpr+`)) RETURNING group_id`, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	changed := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		changed = append(changed, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(changed) == 0 {
		return nil
	}
	payload := buildSchedulerGroupPayload(changed)
	if err := enqueueSchedulerOutbox(ctx, exec, service.SchedulerOutboxEventAccountChanged, &accountID, nil, payload); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue account group billing guard bounds update failed: account=%d err=%v", accountID, err)
	}
	return nil
}

func (r *accountRepository) updateAccountWithGroupConfig(
	ctx context.Context,
	account *service.Account,
	groupIDs *[]int64,
	guardLimits *map[int64]float64,
	propagateProxyToShadows bool,
) ([]int64, error) {
	if err := r.Update(ctx, account); err != nil {
		return nil, fmt.Errorf("update account row: %w", err)
	}
	if groupIDs != nil {
		if err := r.BindGroups(ctx, account.ID, *groupIDs); err != nil {
			return nil, fmt.Errorf("bind account groups: %w", err)
		}
	}
	if guardLimits != nil {
		if err := r.UpdateUpstreamBillingGuardGroupLimits(ctx, account.ID, *guardLimits); err != nil {
			return nil, fmt.Errorf("update account group guard limits: %w", err)
		}
	}
	shadowIDs := make([]int64, 0)
	if propagateProxyToShadows {
		shadows, err := r.ListShadowsByParent(ctx, account.ID)
		if err != nil {
			return nil, fmt.Errorf("list account shadows: %w", err)
		}
		for _, shadow := range shadows {
			if shadow == nil {
				continue
			}
			shadow.ProxyID = account.ProxyID
			shadow.Proxy = nil
			if err := r.Update(ctx, shadow); err != nil {
				return nil, fmt.Errorf("update shadow account %d proxy: %w", shadow.ID, err)
			}
			shadowIDs = append(shadowIDs, shadow.ID)
		}
	}
	return shadowIDs, nil
}

func (r *accountRepository) UpdateCredentials(ctx context.Context, id int64, credentials map[string]any) error {
	_, err := r.client.Account.UpdateOneID(id).
		SetCredentials(normalizeJSONMap(credentials)).
		Save(ctx)
	if err != nil {
		return translatePersistenceError(err, service.ErrAccountNotFound, nil)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}

func (r *accountRepository) UpdateGrokOAuthCredentialsIfUnchanged(
	ctx context.Context,
	id int64,
	expectedCredentials map[string]any,
	expectedProxyID *int64,
	credentials map[string]any,
) (bool, error) {
	return r.updateOAuthCredentialsIfUnchanged(ctx, id, service.PlatformGrok, expectedCredentials, expectedProxyID, credentials)
}

func (r *accountRepository) UpdateOpenAIOAuthCredentialsIfUnchanged(
	ctx context.Context,
	id int64,
	expectedCredentials map[string]any,
	expectedProxyID *int64,
	credentials map[string]any,
) (bool, error) {
	return r.updateOAuthCredentialsIfUnchanged(ctx, id, service.PlatformOpenAI, expectedCredentials, expectedProxyID, credentials)
}

func (r *accountRepository) updateOAuthCredentialsIfUnchanged(
	ctx context.Context,
	id int64,
	platform string,
	expectedCredentials map[string]any,
	expectedProxyID *int64,
	credentials map[string]any,
) (bool, error) {
	if r == nil || r.sql == nil {
		return false, errors.New("account repository SQL executor is not configured")
	}
	expectedJSON, err := json.Marshal(normalizeJSONMap(expectedCredentials))
	if err != nil {
		return false, err
	}
	credentialsJSON, err := json.Marshal(normalizeJSONMap(credentials))
	if err != nil {
		return false, err
	}
	result, err := r.sql.ExecContext(ctx, `
		WITH updated AS (
			UPDATE accounts AS a
			SET credentials = $1::jsonb, updated_at = NOW()
			WHERE a.id = $2
				AND a.deleted_at IS NULL
				AND a.platform = $3
				AND a.type = $4
				AND ($3 <> 'openai' OR a.parent_account_id IS NULL)
				AND a.credentials = $5::jsonb
				AND a.proxy_id IS NOT DISTINCT FROM $6
			RETURNING a.id
		)
		INSERT INTO scheduler_outbox (event_type, account_id, group_id, payload)
		SELECT $7, updated.id, NULL, NULL FROM updated
	`,
		string(credentialsJSON), id, platform, service.AccountTypeOAuth,
		string(expectedJSON), expectedProxyID, service.SchedulerOutboxEventAccountChanged,
	)
	if err != nil {
		return false, err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil || rowsAffected == 0 {
		return false, err
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return true, nil
}

func (r *accountRepository) SetGrokOAuthErrorIfCredentialsUnchanged(
	ctx context.Context,
	id int64,
	expectedCredentials map[string]any,
	expectedProxyID *int64,
	errorMsg string,
) (bool, error) {
	return r.updateGrokOAuthSchedulingStateIfCredentialsUnchanged(
		ctx, id, expectedCredentials, expectedProxyID, nil, errorMsg, true,
	)
}

func (r *accountRepository) SetGrokOAuthTempUnschedulableIfCredentialsUnchanged(
	ctx context.Context,
	id int64,
	expectedCredentials map[string]any,
	expectedProxyID *int64,
	until time.Time,
	reason string,
) (bool, error) {
	return r.updateGrokOAuthSchedulingStateIfCredentialsUnchanged(
		ctx, id, expectedCredentials, expectedProxyID, &until, reason, false,
	)
}

func (r *accountRepository) updateGrokOAuthSchedulingStateIfCredentialsUnchanged(
	ctx context.Context,
	id int64,
	expectedCredentials map[string]any,
	expectedProxyID *int64,
	until *time.Time,
	message string,
	permanent bool,
) (bool, error) {
	if r == nil || r.sql == nil {
		return false, errors.New("account repository SQL executor is not configured")
	}
	expectedJSON, err := json.Marshal(normalizeJSONMap(expectedCredentials))
	if err != nil {
		return false, err
	}
	status := service.StatusActive
	schedulable := true
	var tempUntil any
	if permanent {
		status = service.StatusError
		schedulable = false
	} else if until != nil {
		tempUntil = *until
	}
	result, err := r.sql.ExecContext(ctx, `
		WITH updated AS (
			UPDATE accounts AS a
			SET status = $1,
				error_message = CASE WHEN $2 THEN $3 ELSE a.error_message END,
				schedulable = $4,
				temp_unschedulable_until = CASE WHEN $2 THEN a.temp_unschedulable_until ELSE $5 END,
				temp_unschedulable_reason = CASE WHEN $2 THEN a.temp_unschedulable_reason ELSE $3 END,
				updated_at = NOW()
			WHERE a.id = $6
				AND a.deleted_at IS NULL
				AND a.platform = $7
				AND a.type = $8
				AND a.status = $9
				AND a.schedulable IS TRUE
				AND a.credentials = $10::jsonb
				AND a.proxy_id IS NOT DISTINCT FROM $11
			RETURNING a.id
		)
		INSERT INTO scheduler_outbox (event_type, account_id, group_id, payload)
		SELECT $12, updated.id, NULL, NULL FROM updated
	`,
		status, permanent, message, schedulable, tempUntil, id,
		service.PlatformGrok, service.AccountTypeOAuth, service.StatusActive,
		string(expectedJSON), expectedProxyID, service.SchedulerOutboxEventAccountChanged,
	)
	if err != nil {
		return false, err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil || rowsAffected == 0 {
		return false, err
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return true, nil
}

func (r *accountRepository) Delete(ctx context.Context, id int64) error {
	// 使用事务保证账号与关联分组的删除原子性
	tx, err := r.client.Tx(ctx)
	if err != nil && !errors.Is(err, dbent.ErrTxStarted) {
		return err
	}

	var txClient *dbent.Client
	if err == nil {
		defer func() { _ = tx.Rollback() }()
		txClient = tx.Client()
	} else {
		// 已处于外部事务中（ErrTxStarted），复用当前 client
		txClient = r.client
	}
	// Keep the account -> account_groups lock order consistent with BindGroups
	// and composite account edits. This avoids a delete/rebind deadlock where
	// each transaction holds one side and waits for the other.
	lockedAccount, err := txClient.Account.Query().
		Where(dbaccount.IDEQ(id)).
		ForUpdate().
		Select(dbaccount.FieldPlatform).
		Only(ctx)
	if err != nil {
		return translatePersistenceError(err, service.ErrAccountNotFound, nil)
	}
	var groupIDs []int64
	if err := txClient.AccountGroup.Query().
		Where(dbaccountgroup.AccountIDEQ(id)).
		Select(dbaccountgroup.FieldGroupID).
		Scan(ctx, &groupIDs); err != nil {
		return err
	}

	if _, err := txClient.AccountGroup.Delete().Where(dbaccountgroup.AccountIDEQ(id)).Exec(ctx); err != nil {
		return err
	}
	if _, err := txClient.ExecContext(ctx, "DELETE FROM scheduled_test_plans WHERE account_id = $1", id); err != nil {
		return err
	}
	if _, err := txClient.Account.Delete().Where(dbaccount.IDEQ(id)).Exec(ctx); err != nil {
		return err
	}

	if tx != nil {
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	r.deleteSchedulerAccountSnapshot(ctx, id)
	payload := buildSchedulerGroupPayload(groupIDs)
	if service.IsAdditionalAPIKeyProvider(lockedAccount.Platform) {
		if payload == nil {
			payload = make(map[string]any)
		}
		payload["deleted_provider_platform"] = lockedAccount.Platform
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, payload); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue account delete failed: account=%d err=%v", id, err)
	}
	return nil
}

func (r *accountRepository) List(ctx context.Context, params pagination.PaginationParams) ([]service.Account, *pagination.PaginationResult, error) {
	return r.ListWithFilters(ctx, params, "", "", "", "", 0, "", "")
}

func (r *accountRepository) ListWithFilters(ctx context.Context, params pagination.PaginationParams, platform, accountType, status, search string, groupID int64, privacyMode, poolMode string) ([]service.Account, *pagination.PaginationResult, error) {
	q := r.client.Account.Query()

	if platform != "" {
		q = q.Where(dbaccount.PlatformEQ(platform))
	}
	if accountType != "" {
		q = q.Where(dbaccount.TypeEQ(accountType))
	}
	if status != "" {
		switch status {
		case service.StatusActive:
			q = q.Where(
				dbaccount.StatusEQ(status),
				dbaccount.SchedulableEQ(true),
				dbaccount.Or(
					dbaccount.RateLimitResetAtIsNil(),
					dbaccount.RateLimitResetAtLTE(time.Now()),
				),
				dbpredicate.Account(func(s *entsql.Selector) {
					col := s.C("temp_unschedulable_until")
					s.Where(entsql.Or(
						entsql.IsNull(col),
						entsql.LTE(col, entsql.Expr("NOW()")),
					))
				}),
			)
		case "rate_limited":
			q = q.Where(
				dbaccount.StatusEQ(service.StatusActive),
				dbaccount.RateLimitResetAtGT(time.Now()),
				dbpredicate.Account(func(s *entsql.Selector) {
					col := s.C("temp_unschedulable_until")
					s.Where(entsql.Or(
						entsql.IsNull(col),
						entsql.LTE(col, entsql.Expr("NOW()")),
					))
				}),
			)
		case "temp_unschedulable":
			q = q.Where(
				dbaccount.StatusEQ(service.StatusActive),
				dbpredicate.Account(func(s *entsql.Selector) {
					col := s.C("temp_unschedulable_until")
					s.Where(entsql.And(
						entsql.Not(entsql.IsNull(col)),
						entsql.GT(col, entsql.Expr("NOW()")),
					))
				}),
			)
		case "unschedulable":
			q = q.Where(
				dbaccount.StatusEQ(service.StatusActive),
				dbaccount.SchedulableEQ(false),
				dbaccount.Or(
					dbaccount.RateLimitResetAtIsNil(),
					dbaccount.RateLimitResetAtLTE(time.Now()),
				),
				dbpredicate.Account(func(s *entsql.Selector) {
					col := s.C("temp_unschedulable_until")
					s.Where(entsql.Or(
						entsql.IsNull(col),
						entsql.LTE(col, entsql.Expr("NOW()")),
					))
				}),
			)
		default:
			q = q.Where(dbaccount.StatusEQ(status))
		}
	}
	if search != "" {
		q = q.Where(dbaccount.NameContainsFold(search))
	}
	if groupID == service.AccountListGroupUngrouped {
		q = q.Where(dbaccount.Not(dbaccount.HasAccountGroups()))
	} else if groupID > 0 {
		q = q.Where(dbaccount.HasAccountGroupsWith(dbaccountgroup.GroupIDEQ(groupID)))
	}
	if privacyMode != "" {
		q = q.Where(dbpredicate.Account(func(s *entsql.Selector) {
			path := sqljson.Path("privacy_mode")
			switch privacyMode {
			case service.AccountPrivacyModeUnsetFilter:
				s.Where(entsql.Or(
					entsql.Not(sqljson.HasKey(dbaccount.FieldExtra, path)),
					sqljson.ValueEQ(dbaccount.FieldExtra, "", path),
				))
			default:
				s.Where(sqljson.ValueEQ(dbaccount.FieldExtra, privacyMode, path))
			}
		}))
	}
	if poolMode != "" {
		q = q.Where(dbpredicate.Account(func(s *entsql.Selector) {
			poolPath := sqljson.Path("pool_mode")
			imagePoolPath := sqljson.Path("image_pool_mode")
			switch poolMode {
			case service.AccountPoolModeNonPoolFilter:
				s.Where(entsql.Or(
					entsql.Not(sqljson.HasKey(dbaccount.FieldCredentials, poolPath)),
					sqljson.ValueEQ(dbaccount.FieldCredentials, false, poolPath),
				))
			case service.AccountPoolModePoolFilter:
				s.Where(sqljson.ValueEQ(dbaccount.FieldCredentials, true, poolPath))
			case service.AccountPoolModeImagePoolFilter:
				s.Where(entsql.And(
					sqljson.ValueEQ(dbaccount.FieldCredentials, true, poolPath),
					sqljson.ValueEQ(dbaccount.FieldCredentials, true, imagePoolPath),
				))
			case service.AccountPoolModeTextPoolFilter:
				s.Where(entsql.And(
					sqljson.ValueEQ(dbaccount.FieldCredentials, true, poolPath),
					entsql.Or(
						entsql.Not(sqljson.HasKey(dbaccount.FieldCredentials, imagePoolPath)),
						sqljson.ValueEQ(dbaccount.FieldCredentials, false, imagePoolPath),
					),
				))
			}
		}))
	}

	total, err := q.Count(ctx)
	if err != nil {
		return nil, nil, err
	}

	accountsQuery := q.
		Offset(params.Offset()).
		Limit(params.Limit())
	for _, order := range accountListOrder(params) {
		accountsQuery = accountsQuery.Order(order)
	}

	accounts, err := accountsQuery.All(ctx)
	if err != nil {
		return nil, nil, err
	}

	outAccounts, err := r.accountsToService(ctx, accounts)
	if err != nil {
		return nil, nil, err
	}
	return outAccounts, paginationResultFromTotal(int64(total), params), nil
}

func (r *accountRepository) ListOpsAccountsForStats(ctx context.Context, platformFilter string, groupIDFilter *int64) ([]service.Account, error) {
	if r == nil || r.client == nil {
		return []service.Account{}, nil
	}

	q := r.client.Account.Query()
	if platformFilter = strings.TrimSpace(platformFilter); platformFilter != "" {
		q = q.Where(dbaccount.PlatformEQ(platformFilter))
	}
	if groupIDFilter != nil && *groupIDFilter > 0 {
		q = q.Where(dbaccount.HasAccountGroupsWith(dbaccountgroup.GroupIDEQ(*groupIDFilter)))
	}

	accounts, err := q.
		Select(
			dbaccount.FieldID,
			dbaccount.FieldName,
			dbaccount.FieldPlatform,
			dbaccount.FieldConcurrency,
			dbaccount.FieldLoadFactor,
			dbaccount.FieldStatus,
			dbaccount.FieldErrorMessage,
			dbaccount.FieldSchedulable,
			dbaccount.FieldUpstreamBillingGuardBlocked,
			dbaccount.FieldRateLimitResetAt,
			dbaccount.FieldOverloadUntil,
			dbaccount.FieldTempUnschedulableUntil,
		).
		Order(dbent.Asc(dbaccount.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}

	accountIDs := make([]int64, 0, len(accounts))
	for _, acc := range accounts {
		if acc != nil {
			accountIDs = append(accountIDs, acc.ID)
		}
	}
	groupsByAccount, groupIDsByAccount, accountGroupsByAccount, err := r.loadAccountGroups(ctx, accountIDs)
	if err != nil {
		return nil, err
	}

	out := make([]service.Account, 0, len(accounts))
	for _, acc := range accounts {
		if acc == nil {
			continue
		}
		item := service.Account{
			ID:                          acc.ID,
			Name:                        acc.Name,
			Platform:                    acc.Platform,
			Concurrency:                 acc.Concurrency,
			LoadFactor:                  acc.LoadFactor,
			Status:                      acc.Status,
			ErrorMessage:                derefString(acc.ErrorMessage),
			Schedulable:                 acc.Schedulable,
			UpstreamBillingGuardBlocked: acc.UpstreamBillingGuardBlocked,
			RateLimitResetAt:            acc.RateLimitResetAt,
			OverloadUntil:               acc.OverloadUntil,
			TempUnschedulableUntil:      acc.TempUnschedulableUntil,
		}
		if groups, ok := groupsByAccount[acc.ID]; ok {
			item.Groups = groups
		}
		if groupIDs, ok := groupIDsByAccount[acc.ID]; ok {
			item.GroupIDs = groupIDs
		}
		if accountGroups, ok := accountGroupsByAccount[acc.ID]; ok {
			item.AccountGroups = accountGroups
		}
		out = append(out, item)
	}
	return out, nil
}

func accountListOrder(params pagination.PaginationParams) []func(*entsql.Selector) {
	sortBy := strings.ToLower(strings.TrimSpace(params.SortBy))
	sortOrder := params.NormalizedSortOrder(pagination.SortOrderAsc)

	field := dbaccount.FieldName
	defaultOrder := true
	switch sortBy {
	case "", "name":
		field = dbaccount.FieldName
	case "id":
		field = dbaccount.FieldID
		defaultOrder = false
	case "status":
		field = dbaccount.FieldStatus
		defaultOrder = false
	case "schedulable":
		field = dbaccount.FieldSchedulable
		defaultOrder = false
	case "priority":
		field = dbaccount.FieldPriority
		defaultOrder = false
	case "rate_multiplier":
		field = dbaccount.FieldRateMultiplier
		defaultOrder = false
	case "last_used_at":
		field = dbaccount.FieldLastUsedAt
		defaultOrder = false
	case "expires_at":
		field = dbaccount.FieldExpiresAt
		defaultOrder = false
	case "created_at":
		field = dbaccount.FieldCreatedAt
		defaultOrder = false
	}

	if sortOrder == pagination.SortOrderDesc {
		return []func(*entsql.Selector){dbent.Desc(field), dbent.Desc(dbaccount.FieldID)}
	}
	if defaultOrder {
		return []func(*entsql.Selector){dbent.Asc(dbaccount.FieldName), dbent.Asc(dbaccount.FieldID)}
	}
	return []func(*entsql.Selector){dbent.Asc(field), dbent.Asc(dbaccount.FieldID)}
}

func (r *accountRepository) ListByGroup(ctx context.Context, groupID int64) ([]service.Account, error) {
	accounts, err := r.queryAccountsByGroup(ctx, groupID, accountGroupQueryOptions{
		status: service.StatusActive,
	})
	if err != nil {
		return nil, err
	}
	return accounts, nil
}

func (r *accountRepository) ListActive(ctx context.Context) ([]service.Account, error) {
	accounts, err := r.client.Account.Query().
		Where(dbaccount.StatusEQ(service.StatusActive)).
		Order(dbent.Asc(dbaccount.FieldPriority)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return r.accountsToService(ctx, accounts)
}

func (r *accountRepository) ListByPlatform(ctx context.Context, platform string) ([]service.Account, error) {
	accounts, err := r.client.Account.Query().
		Where(
			dbaccount.PlatformEQ(platform),
			dbaccount.StatusEQ(service.StatusActive),
		).
		Order(dbent.Asc(dbaccount.FieldPriority)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return r.accountsToService(ctx, accounts)
}

func (r *accountRepository) UpdateLastUsed(ctx context.Context, id int64) error {
	now := time.Now()
	_, err := r.client.Account.Update().
		Where(dbaccount.IDEQ(id)).
		SetLastUsedAt(now).
		Save(ctx)
	if err != nil {
		return err
	}
	payload := map[string]any{
		"last_used": map[string]int64{
			strconv.FormatInt(id, 10): now.Unix(),
		},
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountLastUsed, &id, nil, payload); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue last used failed: account=%d err=%v", id, err)
	}
	return nil
}

func (r *accountRepository) BatchUpdateLastUsed(ctx context.Context, updates map[int64]time.Time) error {
	if len(updates) == 0 {
		return nil
	}

	ids := make([]int64, 0, len(updates))
	args := make([]any, 0, len(updates)*2+1)
	caseSQL := "UPDATE accounts SET last_used_at = GREATEST(last_used_at, CASE id"

	idx := 1
	for id, ts := range updates {
		caseSQL += " WHEN $" + itoa(idx) + " THEN $" + itoa(idx+1) + "::timestamptz"
		args = append(args, id, ts)
		ids = append(ids, id)
		idx += 2
	}

	// last_used is activity, not a configuration revision; it has its own outbox.
	caseSQL += " END) WHERE id = ANY($" + itoa(idx) + ") AND deleted_at IS NULL"
	args = append(args, pq.Array(ids))

	_, err := r.sql.ExecContext(ctx, caseSQL, args...)
	if err != nil {
		return err
	}
	lastUsedPayload := make(map[string]int64, len(updates))
	for id, ts := range updates {
		lastUsedPayload[strconv.FormatInt(id, 10)] = ts.Unix()
	}
	payload := map[string]any{"last_used": lastUsedPayload}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountLastUsed, nil, nil, payload); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue batch last used failed: err=%v", err)
	}
	return nil
}

func (r *accountRepository) SetError(ctx context.Context, id int64, errorMsg string) error {
	_, err := r.client.Account.Update().
		Where(dbaccount.IDEQ(id)).
		SetStatus(service.StatusError).
		SetErrorMessage(errorMsg).
		SetSchedulable(false).
		Save(ctx)
	if err != nil {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue set error failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}

// syncSchedulerAccountSnapshot 在账号状态变更时主动同步快照到调度器缓存。
// 当账号被设置为错误、禁用、不可调度或临时不可调度时调用，
// 确保调度器和粘性会话逻辑能及时感知账号的最新状态，避免继续使用不可用账号。
//
// syncSchedulerAccountSnapshot proactively syncs account snapshot to scheduler cache
// when account status changes. Called when account is set to error, disabled,
// unschedulable, or temporarily unschedulable, ensuring scheduler and sticky session
// logic can promptly detect the latest account state and avoid using unavailable accounts.
func (r *accountRepository) syncSchedulerAccountSnapshot(ctx context.Context, accountID int64) {
	if r == nil || r.schedulerCache == nil || accountID <= 0 {
		return
	}
	account, err := r.GetByID(ctx, accountID)
	if err != nil {
		logger.LegacyPrintf("repository.account", "[Scheduler] sync account snapshot read failed: id=%d err=%v", accountID, err)
		return
	}
	if err := r.schedulerCache.SetAccount(ctx, account); err != nil {
		logger.LegacyPrintf("repository.account", "[Scheduler] sync account snapshot write failed: id=%d err=%v", accountID, err)
	}
}

func (r *accountRepository) syncSchedulerAccountSnapshotUnlessTransactional(ctx context.Context, accountID int64) {
	if dbent.TxFromContext(ctx) != nil {
		return
	}
	r.syncSchedulerAccountSnapshot(ctx, accountID)
}

func (r *accountRepository) deleteSchedulerAccountSnapshot(ctx context.Context, accountID int64) {
	if r == nil || r.schedulerCache == nil || accountID <= 0 {
		return
	}
	if err := r.schedulerCache.DeleteAccount(ctx, accountID); err != nil {
		logger.LegacyPrintf("repository.account", "[Scheduler] delete account snapshot failed: id=%d err=%v", accountID, err)
	}
}

func (r *accountRepository) syncSchedulerAccountSnapshots(ctx context.Context, accountIDs []int64) {
	if r == nil || r.schedulerCache == nil || len(accountIDs) == 0 {
		return
	}

	uniqueIDs := make([]int64, 0, len(accountIDs))
	seen := make(map[int64]struct{}, len(accountIDs))
	for _, id := range accountIDs {
		if id <= 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		return
	}

	accounts, err := r.GetByIDs(ctx, uniqueIDs)
	if err != nil {
		logger.LegacyPrintf("repository.account", "[Scheduler] batch sync account snapshot read failed: count=%d err=%v", len(uniqueIDs), err)
		return
	}

	for _, account := range accounts {
		if account == nil {
			continue
		}
		if err := r.schedulerCache.SetAccount(ctx, account); err != nil {
			logger.LegacyPrintf("repository.account", "[Scheduler] batch sync account snapshot write failed: id=%d err=%v", account.ID, err)
		}
	}
}

func (r *accountRepository) ClearError(ctx context.Context, id int64) error {
	_, err := r.client.Account.Update().
		Where(dbaccount.IDEQ(id)).
		SetStatus(service.StatusActive).
		SetErrorMessage("").
		Save(ctx)
	if err != nil {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue clear error failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}

func (r *accountRepository) AddToGroup(ctx context.Context, accountID, groupID int64, priority int) error {
	_, err := r.client.AccountGroup.Create().
		SetAccountID(accountID).
		SetGroupID(groupID).
		SetPriority(priority).
		Save(ctx)
	if err != nil {
		return err
	}
	payload := buildSchedulerGroupPayload([]int64{groupID})
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountGroupsChanged, &accountID, nil, payload); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue add to group failed: account=%d group=%d err=%v", accountID, groupID, err)
	}
	return nil
}

func (r *accountRepository) RemoveFromGroup(ctx context.Context, accountID, groupID int64) error {
	_, err := r.client.AccountGroup.Delete().
		Where(
			dbaccountgroup.AccountIDEQ(accountID),
			dbaccountgroup.GroupIDEQ(groupID),
		).
		Exec(ctx)
	if err != nil {
		return err
	}
	payload := buildSchedulerGroupPayload([]int64{groupID})
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountGroupsChanged, &accountID, nil, payload); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue remove from group failed: account=%d group=%d err=%v", accountID, groupID, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, accountID)
	return nil
}

func (r *accountRepository) GetGroups(ctx context.Context, accountID int64) ([]service.Group, error) {
	groups, err := r.client.Group.Query().
		Where(
			dbgroup.HasAccountsWith(dbaccount.IDEQ(accountID)),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}

	outGroups := make([]service.Group, 0, len(groups))
	for i := range groups {
		outGroups = append(outGroups, *groupEntityToService(groups[i]))
	}
	return outGroups, nil
}

func (r *accountRepository) BindGroups(ctx context.Context, accountID int64, groupIDs []int64) error {
	client := clientFromContext(ctx, r.client)
	// 使用事务保证删除旧绑定与创建新绑定的原子性。调用方已开启
	// 外层事务时直接复用，避免账号字段与分组绑定分开提交。
	var ownedTx *dbent.Tx
	txClient := client
	if dbent.TxFromContext(ctx) == nil {
		tx, txErr := client.Tx(ctx)
		if txErr != nil && !errors.Is(txErr, dbent.ErrTxStarted) {
			return txErr
		}
		if txErr == nil {
			ownedTx = tx
			txClient = tx.Client()
			defer func() { _ = tx.Rollback() }()
		}
	}
	// Serialize every binding replacement for the same account. Locking the
	// parent row before reading the old bindings prevents two concurrent
	// delete-and-recreate transactions from both reading the same snapshot and
	// leaving a union of their requested groups behind.
	if _, err := txClient.Account.Query().
		Where(dbaccount.IDEQ(accountID)).
		ForUpdate().
		OnlyID(ctx); err != nil {
		return translatePersistenceError(err, service.ErrAccountNotFound, nil)
	}
	// Lock every target group before deleting bindings. A concurrent group
	// cascade delete locks the group first; waiting here (before touching the
	// join rows) prevents a group<->binding lock cycle during the later FK
	// checks on inserts. Sort the lock order to avoid cross-group deadlocks.
	targetGroupIDs := make([]int64, 0, len(groupIDs))
	seenTargetGroups := make(map[int64]struct{}, len(groupIDs))
	for _, groupID := range groupIDs {
		if _, seen := seenTargetGroups[groupID]; seen {
			continue
		}
		seenTargetGroups[groupID] = struct{}{}
		targetGroupIDs = append(targetGroupIDs, groupID)
	}
	sort.Slice(targetGroupIDs, func(i, j int) bool { return targetGroupIDs[i] < targetGroupIDs[j] })
	if len(targetGroupIDs) > 0 {
		lockedGroupIDs, err := txClient.Group.Query().
			Where(dbgroup.IDIn(targetGroupIDs...)).
			Order(dbent.Asc(dbgroup.FieldID)).
			ForUpdate().
			IDs(ctx)
		if err != nil {
			return err
		}
		if len(lockedGroupIDs) != len(targetGroupIDs) {
			return service.ErrGroupNotFound
		}
	}
	existingBindings, err := txClient.AccountGroup.Query().
		Where(dbaccountgroup.AccountIDEQ(accountID)).
		All(ctx)
	if err != nil {
		return err
	}
	existingGroupIDs := make([]int64, 0, len(existingBindings))
	existingLimits := make(map[int64]*float64, len(existingBindings))
	existingMinLimits := make(map[int64]*float64, len(existingBindings))
	for _, binding := range existingBindings {
		existingGroupIDs = append(existingGroupIDs, binding.GroupID)
		if binding.UpstreamBillingGuardMaxMultiplier != nil {
			value := *binding.UpstreamBillingGuardMaxMultiplier
			existingLimits[binding.GroupID] = &value
		}
		if binding.UpstreamBillingGuardMinMultiplier != nil {
			value := *binding.UpstreamBillingGuardMinMultiplier
			existingMinLimits[binding.GroupID] = &value
		}
	}

	if _, err := txClient.AccountGroup.Delete().Where(dbaccountgroup.AccountIDEQ(accountID)).Exec(ctx); err != nil {
		return err
	}

	if len(groupIDs) > 0 {
		builders := make([]*dbent.AccountGroupCreate, 0, len(groupIDs))
		for i, groupID := range groupIDs {
			builder := txClient.AccountGroup.Create().
				SetAccountID(accountID).
				SetGroupID(groupID).
				SetPriority(i + 1)
			if limit := existingLimits[groupID]; limit != nil {
				builder = builder.SetUpstreamBillingGuardMaxMultiplier(*limit)
			}
			if limit := existingMinLimits[groupID]; limit != nil {
				builder = builder.SetUpstreamBillingGuardMinMultiplier(*limit)
			}
			builders = append(builders, builder)
		}

		if _, err := txClient.AccountGroup.CreateBulk(builders...).Save(ctx); err != nil {
			return err
		}
	}

	if ownedTx != nil {
		if err := ownedTx.Commit(); err != nil {
			return err
		}
	}
	payload := buildSchedulerGroupPayload(mergeGroupIDs(existingGroupIDs, groupIDs))
	if err := enqueueSchedulerOutbox(ctx, sqlExecutorFromContext(ctx, r.sql), service.SchedulerOutboxEventAccountGroupsChanged, &accountID, nil, payload); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue bind groups failed: account=%d err=%v", accountID, err)
	}
	r.syncSchedulerAccountSnapshotUnlessTransactional(ctx, accountID)
	return nil
}

func (r *accountRepository) UpdateUpstreamBillingGuardGroupLimits(ctx context.Context, accountID int64, limits map[int64]float64) error {
	client := sqlExecutorFromContext(ctx, r.sql)
	if client == nil {
		return errors.New("account group billing guard SQL executor is unavailable")
	}
	args := []any{accountID}
	limitGroupIDs := make([]int64, 0, len(limits))
	for groupID, limit := range limits {
		if groupID <= 0 || limit < 0 || math.IsNaN(limit) || math.IsInf(limit, 0) {
			return errors.New("account group billing guard limits must use positive group IDs and finite values >= 0")
		}
		limitGroupIDs = append(limitGroupIDs, groupID)
	}
	sort.Slice(limitGroupIDs, func(i, j int) bool { return limitGroupIDs[i] < limitGroupIDs[j] })
	assignmentExpr := "NULL::double precision"
	if len(limitGroupIDs) > 0 {
		var caseExpr strings.Builder
		caseExpr.WriteString("CASE group_id")
		for _, groupID := range limitGroupIDs {
			limit := limits[groupID]
			groupArg := len(args) + 1
			limitArg := groupArg + 1
			caseExpr.WriteString(fmt.Sprintf(" WHEN $%d::bigint THEN $%d::double precision", groupArg, limitArg))
			args = append(args, groupID, limit)
		}
		caseExpr.WriteString(" ELSE NULL::double precision END")
		assignmentExpr = caseExpr.String()
	}
	requestedGroupsArg := len(args) + 1
	args = append(args, pq.Array(limitGroupIDs))
	rows, err := client.QueryContext(ctx, `
		WITH requested(group_id) AS (
			SELECT unnest($`+strconv.Itoa(requestedGroupsArg)+`::bigint[])
		), missing AS (
			SELECT requested.group_id
			FROM requested
			WHERE NOT EXISTS (
				SELECT 1
				FROM account_groups
				WHERE account_id = $1
					AND group_id = requested.group_id
			)
		), updated AS (
			UPDATE account_groups
			SET upstream_billing_guard_max_multiplier = `+assignmentExpr+`
			WHERE account_id = $1
				AND NOT EXISTS (SELECT 1 FROM missing)
				AND upstream_billing_guard_max_multiplier IS DISTINCT FROM (`+assignmentExpr+`)
			RETURNING group_id
		)
		SELECT group_id, FALSE AS is_missing FROM updated
		UNION ALL
		SELECT group_id, TRUE AS is_missing FROM missing
		ORDER BY group_id
	`, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	changedGroupIDs := make([]int64, 0)
	for rows.Next() {
		var groupID int64
		var missing bool
		if err := rows.Scan(&groupID, &missing); err != nil {
			return err
		}
		if missing {
			return infraerrors.Conflict(
				"UPSTREAM_BILLING_GUARD_GROUP_BINDING_CHANGED",
				"account group bindings changed while updating the billing guard; reload and retry",
			).WithCause(fmt.Errorf("account %d is not bound to group %d", accountID, groupID))
		}
		changedGroupIDs = append(changedGroupIDs, groupID)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(changedGroupIDs) == 0 {
		return nil
	}
	payload := buildSchedulerGroupPayload(changedGroupIDs)
	if err := enqueueSchedulerOutbox(ctx, sqlExecutorFromContext(ctx, r.sql), service.SchedulerOutboxEventAccountChanged, &accountID, nil, payload); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue account group billing guard update failed: account=%d err=%v", accountID, err)
	}
	r.syncSchedulerAccountSnapshotUnlessTransactional(ctx, accountID)
	return nil
}

func (r *accountRepository) UpdateUpstreamBillingGuardGroupMinLimits(ctx context.Context, accountID int64, limits map[int64]float64) error {
	client := sqlExecutorFromContext(ctx, r.sql)
	if client == nil {
		return errors.New("account group billing guard SQL executor is unavailable")
	}
	args := []any{accountID}
	ids := make([]int64, 0, len(limits))
	for groupID, limit := range limits {
		if groupID <= 0 || limit < 0 || math.IsNaN(limit) || math.IsInf(limit, 0) {
			return errors.New("account group billing guard minimum limits must use positive group IDs and finite values >= 0")
		}
		ids = append(ids, groupID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	assignment := "NULL::double precision"
	if len(ids) > 0 {
		var b strings.Builder
		b.WriteString("CASE group_id")
		for _, groupID := range ids {
			groupArg, valueArg := len(args)+1, len(args)+2
			b.WriteString(fmt.Sprintf(" WHEN $%d::bigint THEN $%d::double precision", groupArg, valueArg))
			args = append(args, groupID, limits[groupID])
		}
		b.WriteString(" ELSE NULL::double precision END")
		assignment = b.String()
	}
	requestedArg := len(args) + 1
	args = append(args, pq.Array(ids))
	rows, err := client.QueryContext(ctx, `
		WITH requested(group_id) AS (
			SELECT unnest($`+strconv.Itoa(requestedArg)+`::bigint[])
		), missing AS (
			SELECT requested.group_id FROM requested
			WHERE NOT EXISTS (SELECT 1 FROM account_groups WHERE account_id = $1 AND group_id = requested.group_id)
		), updated AS (
			UPDATE account_groups
			SET upstream_billing_guard_min_multiplier = `+assignment+`
			WHERE account_id = $1
				AND NOT EXISTS (SELECT 1 FROM missing)
				AND upstream_billing_guard_min_multiplier IS DISTINCT FROM (`+assignment+`)
			RETURNING group_id
		)
		SELECT group_id, FALSE AS is_missing FROM updated
		UNION ALL SELECT group_id, TRUE AS is_missing FROM missing
		ORDER BY group_id`, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	changedIDs := make([]int64, 0)
	for rows.Next() {
		var groupID int64
		var missing bool
		if err := rows.Scan(&groupID, &missing); err != nil {
			return err
		}
		if missing {
			return infraerrors.Conflict("UPSTREAM_BILLING_GUARD_GROUP_BINDING_CHANGED", "account group bindings changed while updating the billing guard; reload and retry")
		}
		changedIDs = append(changedIDs, groupID)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(changedIDs) == 0 {
		return nil
	}
	payload := buildSchedulerGroupPayload(changedIDs)
	if err := enqueueSchedulerOutbox(ctx, sqlExecutorFromContext(ctx, r.sql), service.SchedulerOutboxEventAccountChanged, &accountID, nil, payload); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue account group billing guard minimum update failed: account=%d err=%v", accountID, err)
	}
	r.syncSchedulerAccountSnapshotUnlessTransactional(ctx, accountID)
	return nil
}

func (r *accountRepository) ListSchedulable(ctx context.Context) ([]service.Account, error) {
	now := time.Now()
	accounts, err := r.client.Account.Query().
		Where(
			dbaccount.StatusEQ(service.StatusActive),
			dbaccount.SchedulableEQ(true),
			tempUnschedulablePredicate(),
			notExpiredPredicate(now),
			dbaccount.Or(dbaccount.OverloadUntilIsNil(), dbaccount.OverloadUntilLTE(now)),
			dbaccount.Or(dbaccount.RateLimitResetAtIsNil(), dbaccount.RateLimitResetAtLTE(now)),
		).
		Order(dbent.Asc(dbaccount.FieldPriority)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return r.accountsToService(ctx, accounts)
}

func (r *accountRepository) ListSchedulableByGroupID(ctx context.Context, groupID int64) ([]service.Account, error) {
	return r.queryAccountsByGroup(ctx, groupID, accountGroupQueryOptions{
		status:      service.StatusActive,
		schedulable: true,
	})
}

func (r *accountRepository) ListSchedulableCapacityByGroupIDs(ctx context.Context, groupIDs []int64) ([]service.GroupAccountCapacityRow, error) {
	groupIDs = uniquePositiveInt64s(groupIDs)
	if len(groupIDs) == 0 {
		return []service.GroupAccountCapacityRow{}, nil
	}
	if r.sql == nil {
		rows := make([]service.GroupAccountCapacityRow, 0)
		for _, groupID := range groupIDs {
			accounts, err := r.ListSchedulableByGroupID(ctx, groupID)
			if err != nil {
				return nil, err
			}
			for i := range accounts {
				acc := &accounts[i]
				if acc.UpstreamBillingGuardGroupBlocked {
					continue
				}
				rows = append(rows, service.GroupAccountCapacityRow{
					GroupID:             groupID,
					AccountID:           acc.ID,
					Concurrency:         acc.Concurrency,
					Extra:               copyJSONMap(acc.Extra),
					SessionWindowStart:  acc.SessionWindowStart,
					SessionWindowEnd:    acc.SessionWindowEnd,
					SessionWindowStatus: acc.SessionWindowStatus,
				})
			}
		}
		return rows, nil
	}

	now := time.Now()
	rows, err := r.sql.QueryContext(ctx, `
		SELECT
			ag.group_id,
			a.id AS account_id,
			a.concurrency,
			COALESCE(a.extra, '{}'::jsonb)::text AS extra,
			a.session_window_start,
			a.session_window_end,
			COALESCE(a.session_window_status, '') AS session_window_status
		FROM account_groups ag
		JOIN accounts a ON a.id = ag.account_id
		JOIN groups g ON g.id = ag.group_id AND g.deleted_at IS NULL
		WHERE ag.group_id = ANY($1)
			AND a.deleted_at IS NULL
			AND a.status = $2
			AND a.schedulable = TRUE
			AND NOT (
				a.platform = g.platform
				AND a.type = $4
				AND g.platform = ANY($5)
				AND a.upstream_billing_guard_enabled = TRUE
				AND (g.upstream_billing_guard_max_multiplier IS NOT NULL OR g.upstream_billing_guard_min_multiplier IS NOT NULL)
				AND (
					(COALESCE(a.extra -> 'upstream_billing_probe_enabled', 'false'::jsonb) <> 'true'::jsonb
						AND NOT (`+upstreamBillingGuardManualMultiplierConfiguredSQL+`))
					OR COALESCE(
						`+upstreamBillingGuardObservedOutOfBoundsSQL+`,
						FALSE
					)
				)
			)
			AND (a.temp_unschedulable_until IS NULL OR a.temp_unschedulable_until <= $3)
			AND (a.expires_at IS NULL OR a.expires_at > $3 OR a.auto_pause_on_expired = FALSE)
			AND (a.overload_until IS NULL OR a.overload_until <= $3)
			AND (a.rate_limit_reset_at IS NULL OR a.rate_limit_reset_at <= $3)
		ORDER BY ag.group_id ASC, ag.priority ASC, a.priority ASC, a.id ASC
		`, pq.Array(groupIDs), service.StatusActive, now, service.AccountTypeAPIKey, pq.Array(service.AllowedQuotaPlatforms))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]service.GroupAccountCapacityRow, 0)
	for rows.Next() {
		var row service.GroupAccountCapacityRow
		var extraRaw string
		if err := rows.Scan(
			&row.GroupID,
			&row.AccountID,
			&row.Concurrency,
			&extraRaw,
			&row.SessionWindowStart,
			&row.SessionWindowEnd,
			&row.SessionWindowStatus,
		); err != nil {
			return nil, err
		}
		if extraRaw != "" && extraRaw != "null" {
			var extra map[string]any
			if err := json.Unmarshal([]byte(extraRaw), &extra); err != nil {
				return nil, err
			}
			row.Extra = extra
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *accountRepository) ListSchedulableByPlatform(ctx context.Context, platform string) ([]service.Account, error) {
	now := time.Now()
	accounts, err := r.client.Account.Query().
		Where(
			dbaccount.PlatformEQ(platform),
			dbaccount.StatusEQ(service.StatusActive),
			dbaccount.SchedulableEQ(true),
			tempUnschedulablePredicate(),
			notExpiredPredicate(now),
			dbaccount.Or(dbaccount.OverloadUntilIsNil(), dbaccount.OverloadUntilLTE(now)),
			dbaccount.Or(dbaccount.RateLimitResetAtIsNil(), dbaccount.RateLimitResetAtLTE(now)),
		).
		Order(dbent.Asc(dbaccount.FieldPriority)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return r.accountsToService(ctx, accounts)
}

func (r *accountRepository) ListSchedulableByGroupIDAndPlatform(ctx context.Context, groupID int64, platform string) ([]service.Account, error) {
	// 单平台查询复用多平台逻辑，保持过滤条件与排序策略一致。
	return r.queryAccountsByGroup(ctx, groupID, accountGroupQueryOptions{
		status:      service.StatusActive,
		schedulable: true,
		platforms:   []string{platform},
	})
}

func (r *accountRepository) ListSchedulableByPlatforms(ctx context.Context, platforms []string) ([]service.Account, error) {
	if len(platforms) == 0 {
		return nil, nil
	}
	// 仅返回可调度的活跃账号，并过滤处于过载/限流窗口的账号。
	// 代理与分组信息统一在 accountsToService 中批量加载，避免 N+1 查询。
	now := time.Now()
	accounts, err := r.client.Account.Query().
		Where(
			dbaccount.PlatformIn(platforms...),
			dbaccount.StatusEQ(service.StatusActive),
			dbaccount.SchedulableEQ(true),
			tempUnschedulablePredicate(),
			notExpiredPredicate(now),
			dbaccount.Or(dbaccount.OverloadUntilIsNil(), dbaccount.OverloadUntilLTE(now)),
			dbaccount.Or(dbaccount.RateLimitResetAtIsNil(), dbaccount.RateLimitResetAtLTE(now)),
		).
		Order(dbent.Asc(dbaccount.FieldPriority)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return r.accountsToService(ctx, accounts)
}

func (r *accountRepository) ListSchedulableUngroupedByPlatform(ctx context.Context, platform string) ([]service.Account, error) {
	now := time.Now()
	accounts, err := r.client.Account.Query().
		Where(
			dbaccount.PlatformEQ(platform),
			dbaccount.StatusEQ(service.StatusActive),
			dbaccount.SchedulableEQ(true),
			dbaccount.Not(dbaccount.HasAccountGroups()),
			tempUnschedulablePredicate(),
			notExpiredPredicate(now),
			dbaccount.Or(dbaccount.OverloadUntilIsNil(), dbaccount.OverloadUntilLTE(now)),
			dbaccount.Or(dbaccount.RateLimitResetAtIsNil(), dbaccount.RateLimitResetAtLTE(now)),
		).
		Order(dbent.Asc(dbaccount.FieldPriority)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return r.accountsToService(ctx, accounts)
}

func (r *accountRepository) ListSchedulableUngroupedByPlatforms(ctx context.Context, platforms []string) ([]service.Account, error) {
	if len(platforms) == 0 {
		return nil, nil
	}
	now := time.Now()
	accounts, err := r.client.Account.Query().
		Where(
			dbaccount.PlatformIn(platforms...),
			dbaccount.StatusEQ(service.StatusActive),
			dbaccount.SchedulableEQ(true),
			dbaccount.Not(dbaccount.HasAccountGroups()),
			tempUnschedulablePredicate(),
			notExpiredPredicate(now),
			dbaccount.Or(dbaccount.OverloadUntilIsNil(), dbaccount.OverloadUntilLTE(now)),
			dbaccount.Or(dbaccount.RateLimitResetAtIsNil(), dbaccount.RateLimitResetAtLTE(now)),
		).
		Order(dbent.Asc(dbaccount.FieldPriority)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return r.accountsToService(ctx, accounts)
}

func (r *accountRepository) ListSchedulableByGroupIDAndPlatforms(ctx context.Context, groupID int64, platforms []string) ([]service.Account, error) {
	if len(platforms) == 0 {
		return nil, nil
	}
	// 复用按分组查询逻辑，保证分组优先级 + 账号优先级的排序与筛选一致。
	return r.queryAccountsByGroup(ctx, groupID, accountGroupQueryOptions{
		status:      service.StatusActive,
		schedulable: true,
		platforms:   platforms,
	})
}

func (r *accountRepository) SetRateLimited(ctx context.Context, id int64, resetAt time.Time) error {
	now := time.Now()
	_, err := r.client.Account.Update().
		Where(dbaccount.IDEQ(id)).
		SetRateLimitedAt(now).
		SetRateLimitResetAt(resetAt).
		Save(ctx)
	if err != nil {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue rate limit failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}

// SetRateLimitedIfLater atomically extends an account-level rate limit so a
// stale concurrent response cannot shorten an already observed reset window.
func (r *accountRepository) SetRateLimitedIfLater(ctx context.Context, id int64, resetAt time.Time) error {
	now := time.Now()
	updated, err := r.client.Account.Update().
		Where(
			dbaccount.IDEQ(id),
			dbaccount.Or(
				dbaccount.RateLimitResetAtIsNil(),
				dbaccount.RateLimitResetAtLT(resetAt),
			),
		).
		SetRateLimitedAt(now).
		SetRateLimitResetAt(resetAt).
		Save(ctx)
	if err != nil {
		return err
	}
	if updated == 0 {
		r.syncSchedulerAccountSnapshot(ctx, id)
		return nil
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue extended rate limit failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}

// SetRateLimitedIfUnchanged applies an async recovery horizon only when the
// account row still represents the generation observed by the caller. This
// prevents a late usage probe from resurrecting a cooldown after an admin
// clear, credential change, or newer 429.
func (r *accountRepository) SetRateLimitedIfUnchanged(ctx context.Context, id int64, expectedUpdatedAt time.Time, expectedLimitedAt, expectedResetAt *time.Time, resetAt time.Time) (bool, error) {
	preds := []dbpredicate.Account{dbaccount.IDEQ(id), dbaccount.UpdatedAtEQ(expectedUpdatedAt)}
	if expectedLimitedAt == nil {
		preds = append(preds, dbaccount.RateLimitedAtIsNil())
	} else {
		preds = append(preds, dbaccount.RateLimitedAtEQ(*expectedLimitedAt))
	}
	if expectedResetAt == nil {
		preds = append(preds, dbaccount.RateLimitResetAtIsNil())
	} else {
		preds = append(preds, dbaccount.RateLimitResetAtEQ(*expectedResetAt))
	}
	updated, err := r.client.Account.Update().Where(preds...).SetRateLimitedAt(time.Now()).SetRateLimitResetAt(resetAt).Save(ctx)
	if err != nil || updated == 0 {
		if err == nil {
			r.syncSchedulerAccountSnapshot(ctx, id)
		}
		return updated > 0, err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue rate limit CAS failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return true, nil
}

func (r *accountRepository) ClearRateLimitIfObserved(
	ctx context.Context,
	id int64,
	observedLimitedAt, observedResetAt time.Time,
) (bool, error) {
	updated, err := r.client.Account.Update().
		Where(
			dbaccount.IDEQ(id),
			dbaccount.PlatformEQ(service.PlatformGrok),
			dbaccount.TypeEQ(service.AccountTypeOAuth),
			dbaccount.RateLimitedAtEQ(observedLimitedAt),
			dbaccount.RateLimitResetAtEQ(observedResetAt),
		).
		ClearRateLimitedAt().
		ClearRateLimitResetAt().
		Save(ctx)
	if err != nil {
		return false, err
	}
	if updated == 0 {
		r.syncSchedulerAccountSnapshot(ctx, id)
		return false, nil
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue observed rate-limit clear failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return true, nil
}

func (r *accountRepository) SetModelRateLimit(ctx context.Context, id int64, scope string, resetAt time.Time, reason ...string) error {
	if scope == "" {
		return nil
	}
	now := time.Now().UTC()
	payload := map[string]string{
		"rate_limited_at":     now.Format(time.RFC3339),
		"rate_limit_reset_at": resetAt.UTC().Format(time.RFC3339),
	}
	if len(reason) > 0 {
		if value := strings.TrimSpace(reason[0]); value != "" {
			payload["reason"] = value
		}
	}
	// A unique observation owner fences delayed quota recovery, even when two
	// limits have identical second-resolution timestamps and reset times.
	if scope == "claude-fable-5" && payload["reason"] == "anthropic_7d_oi_window_exhausted" {
		payload["owner_token"] = uuid.NewString()
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	client := clientFromContext(ctx, r.client)
	result, err := client.ExecContext(
		ctx,
		`UPDATE accounts SET 
			extra = jsonb_set(
				jsonb_set(COALESCE(extra, '{}'::jsonb), '{model_rate_limits}'::text[], COALESCE(extra->'model_rate_limits', '{}'::jsonb), true),
				ARRAY['model_rate_limits', $1]::text[],
				$2::jsonb,
				true
			),
			updated_at = NOW()
		WHERE id = $3 AND deleted_at IS NULL`,
		scope,
		raw,
		id,
	)
	if err != nil {
		return err
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return service.ErrAccountNotFound
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue model rate limit failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}

func (r *accountRepository) SetOverloaded(ctx context.Context, id int64, until time.Time) error {
	_, err := r.client.Account.Update().
		Where(dbaccount.IDEQ(id)).
		SetOverloadUntil(until).
		Save(ctx)
	if err != nil {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue overload failed: account=%d err=%v", id, err)
	}
	return nil
}

func (r *accountRepository) SetTempUnschedulable(ctx context.Context, id int64, until time.Time, reason string) error {
	_, err := r.sql.ExecContext(ctx, `
		UPDATE accounts
		SET temp_unschedulable_until = $1,
			temp_unschedulable_reason = $2,
			updated_at = NOW()
		WHERE id = $3
			AND deleted_at IS NULL
			AND (temp_unschedulable_until IS NULL OR temp_unschedulable_until < $1)
	`, until, reason, id)
	if err != nil {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue temp unschedulable failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}

func (r *accountRepository) ClearTempUnschedulable(ctx context.Context, id int64) error {
	_, err := r.sql.ExecContext(ctx, `
		UPDATE accounts
		SET temp_unschedulable_until = NULL,
			temp_unschedulable_reason = NULL,
			updated_at = NOW()
		WHERE id = $1
			AND deleted_at IS NULL
	`, id)
	if err != nil {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue clear temp unschedulable failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}

func (r *accountRepository) ClearRateLimit(ctx context.Context, id int64) error {
	_, err := r.client.Account.Update().
		Where(dbaccount.IDEQ(id)).
		ClearRateLimitedAt().
		ClearRateLimitResetAt().
		ClearOverloadUntil().
		Save(ctx)
	if err != nil {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue clear rate limit failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}

func (r *accountRepository) RevertProxyFallback(ctx context.Context, accountID int64) error {
	result, err := r.sql.ExecContext(ctx, `
		UPDATE accounts
		SET proxy_id = proxy_fallback_origin_id,
			proxy_fallback_origin_id = NULL,
			updated_at = NOW()
		WHERE id = $1
			AND deleted_at IS NULL
			AND proxy_fallback_origin_id IS NOT NULL
	`, accountID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return service.ErrAccountNotFound
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &accountID, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue proxy fallback revert failed: account=%d err=%v", accountID, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, accountID)
	return nil
}

func (r *accountRepository) ClearAntigravityQuotaScopes(ctx context.Context, id int64) error {
	client := clientFromContext(ctx, r.client)
	result, err := client.ExecContext(
		ctx,
		"UPDATE accounts SET extra = COALESCE(extra, '{}'::jsonb) - 'antigravity_quota_scopes', updated_at = NOW() WHERE id = $1 AND deleted_at IS NULL",
		id,
	)
	if err != nil {
		return err
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return service.ErrAccountNotFound
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue clear quota scopes failed: account=%d err=%v", id, err)
	}
	return nil
}

func (r *accountRepository) ClearModelRateLimits(ctx context.Context, id int64) error {
	client := clientFromContext(ctx, r.client)
	result, err := client.ExecContext(
		ctx,
		"UPDATE accounts SET extra = COALESCE(extra, '{}'::jsonb) - 'model_rate_limits', updated_at = NOW() WHERE id = $1 AND deleted_at IS NULL",
		id,
	)
	if err != nil {
		return err
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return service.ErrAccountNotFound
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue clear model rate limit failed: account=%d err=%v", id, err)
	}
	return nil
}

func (r *accountRepository) UpdateSessionWindow(ctx context.Context, id int64, start, end *time.Time, status string) error {
	builder := r.client.Account.Update().
		Where(dbaccount.IDEQ(id)).
		SetSessionWindowStatus(status)
	if start != nil {
		builder.SetSessionWindowStart(*start)
	}
	if end != nil {
		builder.SetSessionWindowEnd(*end)
	}
	_, err := builder.Save(ctx)
	if err != nil {
		return err
	}
	// 触发调度器缓存更新（仅当窗口时间有变化时）
	if start != nil || end != nil {
		if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
			logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue session window update failed: account=%d err=%v", id, err)
		}
	}
	return nil
}

func (r *accountRepository) UpdateSessionWindowEnd(ctx context.Context, id int64, end time.Time) error {
	_, err := r.client.Account.Update().
		Where(dbaccount.IDEQ(id)).
		SetSessionWindowStart(end.Add(-5 * time.Hour)).
		SetSessionWindowEnd(end).
		Save(ctx)
	if err != nil {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue session window end update failed: account=%d err=%v", id, err)
	}
	return nil
}

func (r *accountRepository) SetSchedulable(ctx context.Context, id int64, schedulable bool) error {
	_, err := r.client.Account.Update().
		Where(dbaccount.IDEQ(id)).
		SetSchedulable(schedulable).
		Save(ctx)
	if err != nil {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue schedulable change failed: account=%d err=%v", id, err)
	}
	if !schedulable {
		r.syncSchedulerAccountSnapshot(ctx, id)
	}
	return nil
}

func (r *accountRepository) AutoPauseExpiredAccounts(ctx context.Context, now time.Time) (int64, error) {
	rows, err := r.sql.QueryContext(ctx, `
		UPDATE accounts
		SET schedulable = FALSE,
			updated_at = NOW()
		WHERE deleted_at IS NULL
			AND schedulable = TRUE
			AND auto_pause_on_expired = TRUE
			AND expires_at IS NOT NULL
			AND expires_at <= $1
		RETURNING id
	`, now)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	accountIDs := make([]int64, 0)
	for rows.Next() {
		var accountID int64
		if err := rows.Scan(&accountID); err != nil {
			return 0, err
		}
		accountIDs = append(accountIDs, accountID)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(accountIDs) > 0 {
		payload := map[string]any{"account_ids": accountIDs}
		if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountBulkChanged, nil, nil, payload); err != nil {
			logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue auto pause account changes failed: err=%v", err)
		}
	}
	return int64(len(accountIDs)), nil
}

// SaveAnthropicModelContextWindows publishes discovery metadata for the account
// revision that issued the request. Discovery never advances that revision.
func (r *accountRepository) SaveAnthropicModelContextWindows(ctx context.Context, id int64, revision, started time.Time, windows map[string]int) (bool, error) {
	snapshot, err := json.Marshal(map[string]any{
		"account_revision": revision.UTC().Format(time.RFC3339Nano),
		"observed_at_ns":   started.UnixNano(),
		"windows":          windows,
	})
	if err != nil {
		return false, err
	}
	result, err := sqlExecutorFromContext(ctx, r.sql).ExecContext(ctx, `
		UPDATE accounts
		SET extra = COALESCE(extra, '{}'::jsonb) || jsonb_build_object($1::text, $2::jsonb)
		WHERE id = $3 AND deleted_at IS NULL AND platform = $4 AND updated_at = $5
			AND ((extra->$1::text->'observed_at_ns') IS NULL
				OR (extra->$1::text->'observed_at_ns') < to_jsonb($6::bigint))
	`, service.AnthropicModelContextWindowsExtraKey, string(snapshot), id, service.PlatformAnthropic, revision, started.UnixNano())
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

func (r *accountRepository) UpdateExtra(ctx context.Context, id int64, updates map[string]any) error {
	if len(updates) == 0 {
		return nil
	}
	probeDisableRequested := false
	if value, exists := updates[service.UpstreamBillingProbeEnabledExtraKey]; exists {
		enabled, ok := value.(bool)
		if !ok {
			return service.ErrInvalidUpstreamBillingProbeEnabled
		}
		probeDisableRequested = !enabled
	}

	// 使用 JSONB 合并操作实现原子更新，避免读-改-写的并发丢失更新问题
	payload, err := json.Marshal(updates)
	if err != nil {
		return err
	}

	client := clientFromContext(ctx, r.client)
	extraExpr := "COALESCE(extra, '{}'::jsonb) || $1::jsonb"
	if service.ShouldEnsureCodexFingerprintSeedForExtraUpdates(updates) {
		extraExpr = ensureCodexFingerprintSeedExpression(extraExpr)
	}
	query := "UPDATE accounts SET extra = " + extraExpr + ", updated_at = NOW() WHERE id = $2 AND deleted_at IS NULL"
	args := []any{string(payload), id}
	if probeDisableRequested {
		query += " AND NOT (platform IN ('openai', 'anthropic', 'gemini', 'grok', 'antigravity', 'kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go') AND type = $3 AND upstream_billing_guard_enabled = TRUE)"
		args = append(args, service.AccountTypeAPIKey)
	}
	result, err := client.ExecContext(ctx, query, args...)

	if err != nil {
		return err
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		if probeDisableRequested {
			account, loadErr := r.GetByID(ctx, id)
			if loadErr == nil && account.UpstreamBillingGuardEnabled {
				return service.ErrUpstreamBillingProbeRequiredByGuard
			}
		}
		return service.ErrAccountNotFound
	}
	if shouldEnqueueSchedulerOutboxForExtraUpdates(updates) {
		if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
			logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue extra update failed: account=%d err=%v", id, err)
		}
		if _, changed := updates[service.AdaptiveUpstreamMultiplierFactorExtraKey]; changed {
			r.syncSchedulerAccountSnapshot(ctx, id)
		} else if _, changed := updates[service.OpenAIIgnoreDefaultServiceTierDowngradeExtraKey]; changed {
			r.syncSchedulerAccountSnapshot(ctx, id)
		}
	} else {
		// 观测型 extra 字段不需要触发 bucket 重建，但仍同步单账号快照，
		// 让 sticky session / GetAccount 命中缓存时也能读到最新数据，
		// 同时避免缓存局部 patch 覆盖掉并发写入的其它账号字段。
		r.syncSchedulerAccountSnapshot(ctx, id)
	}
	return nil
}

// ReconcileUpstreamBillingRates recalculates only rate_multiplier from the
// latest locked Extra payload. Keeping this as a narrow repository operation
// prevents a concurrent status, credential, cooldown, or custom-field update
// from being overwritten by an older full Account value.
func (r *accountRepository) ReconcileUpstreamBillingRates(ctx context.Context, accountIDs []int64) error {
	uniqueIDs := make([]int64, 0, len(accountIDs))
	seen := make(map[int64]struct{}, len(accountIDs))
	for _, id := range accountIDs {
		if id <= 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		return nil
	}
	sort.Slice(uniqueIDs, func(i, j int) bool { return uniqueIDs[i] < uniqueIDs[j] })
	changedIDs := make([]int64, 0, len(uniqueIDs))

	apply := func(txCtx context.Context) error {
		exec := sqlExecutorFromContext(txCtx, r.sql)
		rows, err := exec.QueryContext(txCtx, `
			SELECT id, platform, type, COALESCE(extra, '{}'::jsonb)::text, rate_multiplier
			FROM accounts
			WHERE id = ANY($1) AND deleted_at IS NULL
			ORDER BY id
			FOR UPDATE
		`, pq.Array(uniqueIDs))
		if err != nil {
			return err
		}
		type managedRate struct {
			id   int64
			rate float64
		}
		managed := make([]managedRate, 0, len(uniqueIDs))
		for rows.Next() {
			var id int64
			var platform, accountType string
			var extraJSON string
			var currentRate float64
			if err := rows.Scan(&id, &platform, &accountType, &extraJSON, &currentRate); err != nil {
				_ = rows.Close()
				return err
			}
			extra := make(map[string]any)
			if err := json.Unmarshal([]byte(extraJSON), &extra); err != nil {
				_ = rows.Close()
				return err
			}
			account := &service.Account{ID: id, Platform: platform, Type: accountType, Extra: extra}
			syncEnabled, _ := extra[service.UpstreamBillingRateSyncEnabledExtraKey].(bool)
			if !service.IsUpstreamBillingProbeIdentity(platform, accountType) || !account.IsUpstreamBillingProbeEnabled() || !syncEnabled {
				continue
			}
			rate, ok := service.UpstreamBillingProbeSyncRateForAccount(account)
			if ok && (math.IsNaN(currentRate) || math.IsInf(currentRate, 0) ||
				math.Abs(rate-currentRate) > 1e-12*math.Max(1, math.Max(math.Abs(rate), math.Abs(currentRate)))) {
				managed = append(managed, managedRate{id: id, rate: rate})
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, item := range managed {
			if _, err := exec.ExecContext(txCtx, `
				UPDATE accounts
				SET rate_multiplier = $1, updated_at = NOW()
				WHERE id = $2 AND deleted_at IS NULL
			`, item.rate, item.id); err != nil {
				return err
			}
			changedIDs = append(changedIDs, item.id)
		}
		if len(changedIDs) > 0 {
			if err := enqueueSchedulerOutbox(txCtx, exec, service.SchedulerOutboxEventAccountBulkChanged, nil, nil, map[string]any{"account_ids": changedIDs}); err != nil {
				return err
			}
		}
		return nil
	}

	if dbent.TxFromContext(ctx) != nil {
		return apply(ctx)
	}
	if r.client == nil {
		return errors.New("account repository transaction client is unavailable")
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := apply(dbent.NewTxContext(ctx, tx)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(changedIDs) == 0 {
		return nil
	}
	r.syncSchedulerAccountSnapshots(context.WithoutCancel(ctx), changedIDs)
	return nil
}

// UpdateUpstreamBillingProbeSnapshot persists observation data only if the
// account identity and guard configuration still match the request snapshot.
// A nil observedMultiplier denotes a failed probe and deliberately leaves the
// guard state untouched.
func (r *accountRepository) UpdateUpstreamBillingProbeSnapshot(ctx context.Context, account *service.Account, snapshot *service.UpstreamBillingProbeSnapshot, observedMultiplier, syncRate *float64) (bool, error) {
	if account == nil || snapshot == nil {
		return false, service.ErrAccountNilInput
	}
	if snapshot.Status != "ok" {
		syncRate = nil
	}
	payload, err := json.Marshal(map[string]any{service.UpstreamBillingProbeExtraKey: snapshot})
	if err != nil {
		return false, err
	}
	credentials, err := json.Marshal(account.Credentials)
	if err != nil {
		return false, err
	}
	var previous, enabled, rateSyncEnabled any
	if account.Extra != nil {
		previous = account.Extra[service.UpstreamBillingProbeExtraKey]
		enabled = account.Extra[service.UpstreamBillingProbeEnabledExtraKey]
		rateSyncEnabled = account.Extra[service.UpstreamBillingRateSyncEnabledExtraKey]
	}
	previousJSON, err := json.Marshal(previous)
	if err != nil {
		return false, err
	}
	enabledJSON, err := json.Marshal(enabled)
	if err != nil {
		return false, err
	}
	rateSyncEnabledJSON, err := json.Marshal(rateSyncEnabled)
	if err != nil {
		return false, err
	}
	var proxyID any
	proxyProtocol, proxyHost, proxyUsername, proxyPassword, proxyStatus := "", "", "", "", ""
	proxyPort := 0
	if account.ProxyID != nil {
		proxyID = *account.ProxyID
		if account.Proxy == nil || account.Proxy.ID != *account.ProxyID {
			return false, service.ErrUpstreamBillingProbeIdentityChanged
		}
		proxyProtocol, proxyHost, proxyPort = account.Proxy.Protocol, account.Proxy.Host, account.Proxy.Port
		proxyUsername, proxyPassword, proxyStatus = account.Proxy.Username, account.Proxy.Password, account.Proxy.Status
	}
	guardEvaluatedAt := account.UpstreamBillingGuardEvaluatedAt
	if observedMultiplier != nil {
		guardEvaluatedAt = &snapshot.LastAttemptAt
	}
	// Blocking is now evaluated per account-group snapshot. Keep the legacy
	// account-global flag clear so account-wide status never masks healthy groups.
	desiredBlocked := false
	result, err := r.sql.ExecContext(ctx, `
		UPDATE accounts
		SET extra = COALESCE(extra, '{}'::jsonb) || $1::jsonb,
			rate_multiplier = CASE
				WHEN $24::double precision IS NOT NULL
					AND extra @> '{"upstream_billing_probe_enabled": true}'::jsonb
					AND extra @> '{"upstream_billing_rate_sync_enabled": true}'::jsonb
				THEN $24
				ELSE rate_multiplier
			END,
			upstream_billing_guard_observed_multiplier = CASE WHEN $15::double precision IS NULL THEN upstream_billing_guard_observed_multiplier ELSE $15 END,
			upstream_billing_guard_evaluated_at = CASE WHEN $15::double precision IS NULL THEN upstream_billing_guard_evaluated_at ELSE $16 END,
			upstream_billing_guard_blocked = CASE WHEN $15::double precision IS NULL THEN upstream_billing_guard_blocked ELSE $17 END,
			updated_at = NOW()
		WHERE id = $2
			AND platform = $3
			AND type = $4
			AND credentials = $5::jsonb
			AND proxy_id IS NOT DISTINCT FROM $6
			AND COALESCE(extra -> 'upstream_billing_probe', 'null'::jsonb) = $7::jsonb
			AND COALESCE(extra -> 'upstream_billing_probe_enabled', 'null'::jsonb) = $8::jsonb
			AND COALESCE(extra -> 'upstream_billing_rate_sync_enabled', 'null'::jsonb) = $23::jsonb
			AND upstream_billing_guard_enabled = $18
			AND upstream_billing_guard_max_multiplier = $19
			AND upstream_billing_guard_blocked = $20
			AND upstream_billing_guard_observed_multiplier IS NOT DISTINCT FROM $21
			AND upstream_billing_guard_evaluated_at IS NOT DISTINCT FROM $22
			AND ($6::bigint IS NULL OR EXISTS (
				SELECT 1 FROM proxies
				WHERE proxies.id = $6
					AND proxies.protocol = $9
					AND proxies.host = $10
					AND proxies.port = $11
					AND COALESCE(proxies.username, '') = $12
					AND COALESCE(proxies.password, '') = $13
					AND proxies.status = $14
					AND proxies.deleted_at IS NULL
			))
			AND deleted_at IS NULL
	`, string(payload), account.ID, account.Platform, account.Type, string(credentials), proxyID, string(previousJSON), string(enabledJSON),
		proxyProtocol, proxyHost, proxyPort, proxyUsername, proxyPassword, proxyStatus, observedMultiplier, guardEvaluatedAt, desiredBlocked,
		account.UpstreamBillingGuardEnabled, account.UpstreamBillingGuardMaxMultiplier, account.UpstreamBillingGuardBlocked,
		account.UpstreamBillingGuardObservedMultiplier, account.UpstreamBillingGuardEvaluatedAt, string(rateSyncEnabledJSON), syncRate)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if affected == 0 {
		return false, service.ErrUpstreamBillingProbeIdentityChanged
	}
	observationChanged := observedMultiplier != nil && (account.UpstreamBillingGuardObservedMultiplier == nil || *account.UpstreamBillingGuardObservedMultiplier != *observedMultiplier)
	rateChanged := syncRate != nil && account.BillingRateMultiplier() != *syncRate
	changed := desiredBlocked != account.UpstreamBillingGuardBlocked || observationChanged || rateChanged
	if changed {
		if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &account.ID, nil, nil); err != nil {
			logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue upstream billing observation transition failed: account=%d err=%v", account.ID, err)
		}
	}
	// Probe payload and freshness are scheduler inputs even when the numeric
	// multiplier did not change. Refresh only this account after each successful
	// observation; failures preserve the existing fresh snapshot in cache.
	if shouldSyncSchedulerSnapshotForUpstreamProbe(snapshot, changed) {
		r.syncSchedulerAccountSnapshot(ctx, account.ID)
	}
	return changed, nil
}

func shouldSyncSchedulerSnapshotForUpstreamProbe(snapshot *service.UpstreamBillingProbeSnapshot, changed bool) bool {
	return changed || snapshot != nil && snapshot.Status == service.UpstreamBillingProbeStatusOK
}

func (r *accountRepository) UpdateUpstreamBillingProbeEnabled(ctx context.Context, id int64, enabled bool) error {
	updates := map[string]any{service.UpstreamBillingProbeEnabledExtraKey: enabled}
	if !enabled {
		updates[service.UpstreamBillingRateSyncEnabledExtraKey] = false
	}
	payload, err := json.Marshal(updates)
	if err != nil {
		return err
	}
	result, err := r.sql.ExecContext(ctx, `
		UPDATE accounts
		SET extra = CASE
				WHEN $4 = TRUE THEN (COALESCE(extra, '{}'::jsonb) || $1::jsonb) #- '{upstream_billing_probe,next_probe_at}'
				ELSE COALESCE(extra, '{}'::jsonb) || $1::jsonb
			END,
			updated_at = NOW()
		WHERE id = $2
			AND platform IN ('openai', 'anthropic', 'gemini', 'grok', 'antigravity', 'kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go')
			AND type = $3
			AND ($4 = TRUE OR upstream_billing_guard_enabled = FALSE)
			AND deleted_at IS NULL
	`, string(payload), id, service.AccountTypeAPIKey, enabled)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		account, loadErr := r.GetByID(ctx, id)
		if loadErr != nil {
			return loadErr
		}
		if !service.IsUpstreamBillingProbeIdentity(account.Platform, account.Type) {
			return service.ErrUpstreamBillingProbeAccountInvalid
		}
		if !enabled && account.UpstreamBillingGuardEnabled {
			return service.ErrUpstreamBillingProbeRequiredByGuard
		}
		return service.ErrUpstreamBillingProbeIdentityChanged
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue upstream billing probe toggle failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}

func (r *accountRepository) UpdateUpstreamBillingGuard(ctx context.Context, id int64, enabled bool) (*service.Account, bool, error) {
	previous, err := r.GetByID(ctx, id)
	if err != nil {
		return nil, false, err
	}
	result, err := r.sql.ExecContext(ctx, `
		UPDATE accounts
		SET upstream_billing_guard_enabled = $1,
			upstream_billing_guard_blocked = FALSE,
			updated_at = NOW()
				WHERE id = $2
				AND platform IN ('openai', 'anthropic', 'gemini', 'grok', 'antigravity', 'kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go')
					AND type = $3
					AND ($1 = FALSE OR COALESCE(extra ->> 'upstream_billing_probe_enabled', 'false') = 'true' OR (`+upstreamBillingGuardManualMultiplierConfiguredNoAliasSQL+`))
					AND deleted_at IS NULL
			`, enabled, id, service.AccountTypeAPIKey)
	if err != nil {
		return nil, false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, false, err
	}
	if affected == 0 {
		account, loadErr := r.GetByID(ctx, id)
		if loadErr != nil {
			return nil, false, loadErr
		}
		autoProbeEnabled, _ := account.Extra[service.UpstreamBillingProbeEnabledExtraKey].(bool)
		if enabled && !autoProbeEnabled {
			return nil, false, service.ErrUpstreamBillingGuardRequiresAutoProbe
		}
		return nil, false, service.ErrUpstreamBillingProbeIdentityChanged
	}
	updated, err := r.GetByID(ctx, id)
	if err != nil {
		return nil, false, err
	}
	changed := previous.UpstreamBillingGuardEnabled != updated.UpstreamBillingGuardEnabled
	if changed {
		if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
			logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue billing guard config transition failed: account=%d err=%v", id, err)
		}
	}
	// This endpoint is an explicit administrator mutation, not a periodic probe.
	// Refresh unconditionally so a concurrent probe transition cannot leave the
	// scheduler cache behind the final database state even when the pre-update
	// read observed the same blocked value.
	r.syncSchedulerAccountSnapshot(ctx, id)
	return updated, changed, nil
}

func shouldEnqueueSchedulerOutboxForExtraUpdates(updates map[string]any) bool {
	if len(updates) == 0 {
		return false
	}
	for key := range updates {
		if isSchedulerNeutralExtraKey(key) {
			continue
		}
		return true
	}
	return false
}

func isSchedulerNeutralExtraKey(key string) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	if _, ok := schedulerNeutralExtraKeys[key]; ok {
		return true
	}
	for _, prefix := range schedulerNeutralExtraKeyPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func bulkUpdateDisablesUpstreamBillingProbe(updates service.AccountBulkUpdate) (bool, error) {
	if value, exists := updates.Extra[service.UpstreamBillingProbeEnabledExtraKey]; exists {
		enabled, ok := value.(bool)
		if !ok {
			return false, service.ErrInvalidUpstreamBillingProbeEnabled
		}
		if !enabled {
			return true, nil
		}
	}
	for _, key := range updates.ExtraRemoveKeys {
		if strings.TrimSpace(key) == service.UpstreamBillingProbeEnabledExtraKey {
			return true, nil
		}
	}
	return false, nil
}

func (r *accountRepository) BulkUpdate(ctx context.Context, ids []int64, updates service.AccountBulkUpdate) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	probeDisableRequested, err := bulkUpdateDisablesUpstreamBillingProbe(updates)
	if err != nil {
		return 0, err
	}

	setClauses := make([]string, 0, 8)
	args := make([]any, 0, 8)
	var providerIdentityChanges []string

	idx := 1
	if updates.Name != nil {
		setClauses = append(setClauses, "name = $"+itoa(idx))
		args = append(args, *updates.Name)
		idx++
	}
	if updates.ProxyID != nil {
		// 0 表示清除代理（前端发送 0 而不是 null 来表达清除意图）
		if *updates.ProxyID == 0 {
			setClauses = append(setClauses, "proxy_id = NULL")
			providerIdentityChanges = append(providerIdentityChanges, "proxy_id IS NOT NULL")
		} else {
			setClauses = append(setClauses, "proxy_id = $"+itoa(idx))
			providerIdentityChanges = append(providerIdentityChanges, "proxy_id IS DISTINCT FROM $"+itoa(idx))
			args = append(args, *updates.ProxyID)
			idx++
		}
	}
	if updates.Concurrency != nil {
		setClauses = append(setClauses, "concurrency = $"+itoa(idx))
		args = append(args, *updates.Concurrency)
		idx++
	}
	if updates.Priority != nil {
		setClauses = append(setClauses, "priority = $"+itoa(idx))
		args = append(args, *updates.Priority)
		idx++
	}
	if updates.RateMultiplier != nil {
		setClauses = append(setClauses, "rate_multiplier = $"+itoa(idx))
		args = append(args, *updates.RateMultiplier)
		idx++
	}
	if updates.LoadFactor != nil {
		if *updates.LoadFactor <= 0 {
			setClauses = append(setClauses, "load_factor = NULL")
		} else {
			setClauses = append(setClauses, "load_factor = $"+itoa(idx))
			args = append(args, *updates.LoadFactor)
			idx++
		}
	}
	if updates.Status != nil {
		setClauses = append(setClauses, "status = $"+itoa(idx))
		args = append(args, *updates.Status)
		idx++
	}
	if updates.Schedulable != nil {
		setClauses = append(setClauses, "schedulable = $"+itoa(idx))
		args = append(args, *updates.Schedulable)
		idx++
	}
	// JSONB 需要合并而非覆盖；删除和写入组合成一个原子表达式。
	var tierBaseURLChanged string
	if len(updates.CredentialsRemoveKeys) > 0 || len(updates.Credentials) > 0 {
		credentialsExpr := "COALESCE(credentials, '{}'::jsonb)"
		seen := make(map[string]struct{}, len(updates.CredentialsRemoveKeys))
		for _, key := range updates.CredentialsRemoveKeys {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			credentialsExpr = "(" + credentialsExpr + " - $" + itoa(idx) + ")"
			args = append(args, key)
			idx++
		}
		if len(updates.Credentials) > 0 {
			payload, err := json.Marshal(updates.Credentials)
			if err != nil {
				return 0, err
			}
			credentialsExpr += " || $" + itoa(idx) + "::jsonb"
			args = append(args, payload)
			idx++
		}
		setClauses = append(setClauses, "credentials = "+credentialsExpr)
		providerIdentityChanges = append(providerIdentityChanges, "credentials IS DISTINCT FROM ("+credentialsExpr+")")
		_, setsBaseURL := updates.Credentials["base_url"]
		removesBaseURL := slices.ContainsFunc(updates.CredentialsRemoveKeys, func(key string) bool {
			return strings.TrimSpace(key) == "base_url"
		})
		if _, setsTierOverride := updates.Extra[service.OpenAIIgnoreDefaultServiceTierDowngradeExtraKey]; !setsTierOverride && (setsBaseURL || removesBaseURL) {
			tierBaseURLChanged = "(btrim(COALESCE(credentials->>'base_url', '')) <> btrim(COALESCE((" + credentialsExpr + ")->>'base_url', '')))"
		}
	}
	if len(updates.ExtraRemoveKeys) > 0 || len(updates.Extra) > 0 || len(providerIdentityChanges) > 0 {
		extraExpr := "COALESCE(extra, '{}'::jsonb)"
		if len(providerIdentityChanges) > 0 {
			extraExpr = `(CASE WHEN platform IN ('command_code', 'cline') AND (` + strings.Join(providerIdentityChanges, " OR ") + `)
			THEN COALESCE((SELECT jsonb_object_agg(key, value) FROM jsonb_each(` + extraExpr + `)
				WHERE key <> 'model_rate_limits' AND left(key, length(platform) + 1) <> platform || '_'), '{}'::jsonb)
			ELSE extra END)`
			if len(updates.ExtraRemoveKeys) > 0 || len(updates.Extra) > 0 {
				extraExpr = "COALESCE(" + extraExpr + ", '{}'::jsonb)"
			}
		}
		if tierBaseURLChanged != "" {
			keyPlaceholder := "$" + itoa(idx)
			args = append(args, service.OpenAIIgnoreDefaultServiceTierDowngradeExtraKey)
			idx++
			extraExpr = "(CASE WHEN platform = 'openai' AND type = 'apikey' AND extra ? " + keyPlaceholder +
				" AND " + tierBaseURLChanged + " THEN extra - " + keyPlaceholder + " ELSE " + extraExpr + " END)"
		}
		if len(updates.ExtraRemoveKeys) > 0 {
			removeKeys := make([]string, 0, len(updates.ExtraRemoveKeys))
			seen := make(map[string]struct{}, len(updates.ExtraRemoveKeys))
			for _, key := range updates.ExtraRemoveKeys {
				key = strings.TrimSpace(key)
				if key == "" {
					continue
				}
				if _, ok := seen[key]; ok {
					continue
				}
				seen[key] = struct{}{}
				removeKeys = append(removeKeys, key)
			}
			if len(removeKeys) > 0 {
				for _, key := range removeKeys {
					extraExpr = "(" + extraExpr + " - $" + itoa(idx) + ")"
					args = append(args, key)
					idx++
				}
			}
		}
		if len(updates.Extra) == 0 {
			setClauses = append(setClauses, "extra = "+extraExpr)
		} else {
			payload, err := json.Marshal(updates.Extra)
			if err != nil {
				return 0, err
			}
			mergedExtraExpr := extraExpr + " || $" + itoa(idx) + "::jsonb"
			if service.ShouldEnsureCodexFingerprintSeedForExtraUpdates(updates.Extra) {
				mergedExtraExpr = ensureCodexFingerprintSeedExpression(mergedExtraExpr)
			}
			setClauses = append(setClauses, "extra = "+mergedExtraExpr)
			args = append(args, payload)
			idx++
		}
	}

	if len(setClauses) == 0 {
		return 0, nil
	}

	setClauses = append(setClauses, "updated_at = NOW()")

	query := "UPDATE accounts SET " + joinClauses(setClauses, ", ") + " WHERE id = ANY($" + itoa(idx) + ") AND deleted_at IS NULL"
	args = append(args, pq.Array(ids))
	idx++
	// Keep the probe/guard invariant atomic for bulk edits. The service does a
	// friendly preflight, but another admin request can enable the guard after
	// that read and before this UPDATE executes. In that race, leave guarded
	// accounts untouched rather than persisting probe=false. Other accounts in
	// the same batch may still be updated normally.
	if probeDisableRequested {
		query += " AND NOT (platform IN ('openai', 'anthropic', 'gemini', 'grok', 'antigravity', 'kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go') AND type = $" + itoa(idx) + " AND upstream_billing_guard_enabled = TRUE)"
		args = append(args, service.AccountTypeAPIKey)
	}

	result, err := r.sql.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if rows > 0 {
		payload := map[string]any{"account_ids": ids}
		if updates.Status != nil || updates.Schedulable != nil {
			payload["account_eligibility_changed"] = true
		}
		if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountBulkChanged, nil, nil, payload); err != nil {
			logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue bulk update failed: err=%v", err)
		}
		shouldSync := false
		if updates.Status != nil && (*updates.Status == service.StatusError || *updates.Status == service.StatusDisabled) {
			shouldSync = true
		}
		if updates.Schedulable != nil && !*updates.Schedulable {
			shouldSync = true
		}
		if updates.Priority != nil {
			shouldSync = true
		}
		if _, changed := updates.Extra[service.AdaptiveUpstreamMultiplierFactorExtraKey]; changed {
			shouldSync = true
		}
		if _, changed := updates.Extra[service.ManualUpstreamMultiplierExtraKey]; changed {
			shouldSync = true
		}
		if _, changed := updates.Extra[service.OpenAIIgnoreDefaultServiceTierDowngradeExtraKey]; changed || tierBaseURLChanged != "" ||
			slices.Contains(updates.ExtraRemoveKeys, service.OpenAIIgnoreDefaultServiceTierDowngradeExtraKey) {
			shouldSync = true
		}
		if shouldSync {
			r.syncSchedulerAccountSnapshots(ctx, ids)
		}
	}
	return rows, nil
}

type accountGroupQueryOptions struct {
	status      string
	schedulable bool
	platforms   []string // 允许的多个平台，空切片表示不进行平台过滤
}

func (r *accountRepository) queryAccountsByGroup(ctx context.Context, groupID int64, opts accountGroupQueryOptions) ([]service.Account, error) {
	q := r.client.AccountGroup.Query().
		Where(dbaccountgroup.GroupIDEQ(groupID))

	// 通过 account_groups 中间表查询账号，并按需叠加状态/平台/调度能力过滤。
	preds := make([]dbpredicate.Account, 0, 6)
	preds = append(preds, dbaccount.DeletedAtIsNil())
	if opts.status != "" {
		preds = append(preds, dbaccount.StatusEQ(opts.status))
	}
	if len(opts.platforms) > 0 {
		preds = append(preds, dbaccount.PlatformIn(opts.platforms...))
	}
	if opts.schedulable {
		now := time.Now()
		preds = append(preds,
			dbaccount.SchedulableEQ(true),
			tempUnschedulablePredicate(),
			notExpiredPredicate(now),
			dbaccount.Or(dbaccount.OverloadUntilIsNil(), dbaccount.OverloadUntilLTE(now)),
			dbaccount.Or(dbaccount.RateLimitResetAtIsNil(), dbaccount.RateLimitResetAtLTE(now)),
		)
	}

	if len(preds) > 0 {
		q = q.Where(dbaccountgroup.HasAccountWith(preds...))
	}

	groups, err := q.
		Order(
			dbaccountgroup.ByPriority(),
			dbaccountgroup.ByAccountField(dbaccount.FieldPriority),
		).
		WithAccount().
		All(ctx)
	if err != nil {
		return nil, err
	}

	orderedIDs := make([]int64, 0, len(groups))
	accountMap := make(map[int64]*dbent.Account, len(groups))
	for _, ag := range groups {
		if ag.Edges.Account == nil {
			continue
		}
		if _, exists := accountMap[ag.AccountID]; exists {
			continue
		}
		accountMap[ag.AccountID] = ag.Edges.Account
		orderedIDs = append(orderedIDs, ag.AccountID)
	}

	accounts := make([]*dbent.Account, 0, len(orderedIDs))
	for _, id := range orderedIDs {
		if acc, ok := accountMap[id]; ok {
			accounts = append(accounts, acc)
		}
	}

	out, err := r.accountsToService(ctx, accounts)
	if err != nil {
		return nil, err
	}
	groupIDCopy := groupID
	for i := range out {
		out[i].UpstreamBillingGuardGroupBlocked = out[i].IsUpstreamBillingGuardBlockedForGroup(&groupIDCopy)
	}
	return out, nil
}

func (r *accountRepository) accountsToService(ctx context.Context, accounts []*dbent.Account) ([]service.Account, error) {
	if len(accounts) == 0 {
		return []service.Account{}, nil
	}

	accountIDs := make([]int64, 0, len(accounts))
	proxyIDs := make([]int64, 0, len(accounts))
	for _, acc := range accounts {
		accountIDs = append(accountIDs, acc.ID)
		if acc.ProxyID != nil {
			proxyIDs = append(proxyIDs, *acc.ProxyID)
		}
		if acc.ProxyFallbackOriginID != nil {
			proxyIDs = append(proxyIDs, *acc.ProxyFallbackOriginID)
		}
	}

	proxyMap, err := r.loadProxies(ctx, proxyIDs)
	if err != nil {
		return nil, err
	}
	groupsByAccount, groupIDsByAccount, accountGroupsByAccount, err := r.loadAccountGroups(ctx, accountIDs)
	if err != nil {
		return nil, err
	}

	outAccounts := make([]service.Account, 0, len(accounts))
	for _, acc := range accounts {
		out := accountEntityToService(acc)
		if out == nil {
			continue
		}
		if acc.ProxyID != nil {
			if proxy, ok := proxyMap[*acc.ProxyID]; ok {
				out.Proxy = proxy
			}
		}
		out.ProxyFallbackOriginID = acc.ProxyFallbackOriginID
		if acc.ProxyFallbackOriginID != nil {
			if proxy, ok := proxyMap[*acc.ProxyFallbackOriginID]; ok && proxy != nil {
				name := proxy.Name
				out.ProxyFallbackOriginName = &name
			}
		}
		if groups, ok := groupsByAccount[acc.ID]; ok {
			out.Groups = groups
		}
		if groupIDs, ok := groupIDsByAccount[acc.ID]; ok {
			out.GroupIDs = groupIDs
		}
		if ags, ok := accountGroupsByAccount[acc.ID]; ok {
			out.AccountGroups = ags
		}
		outAccounts = append(outAccounts, *out)
	}

	return outAccounts, nil
}

func tempUnschedulablePredicate() dbpredicate.Account {
	return dbpredicate.Account(func(s *entsql.Selector) {
		col := s.C("temp_unschedulable_until")
		s.Where(entsql.Or(
			entsql.IsNull(col),
			entsql.LTE(col, entsql.Expr("NOW()")),
		))
	})
}

func notExpiredPredicate(now time.Time) dbpredicate.Account {
	return dbaccount.Or(
		dbaccount.ExpiresAtIsNil(),
		dbaccount.ExpiresAtGT(now),
		dbaccount.AutoPauseOnExpiredEQ(false),
	)
}

func (r *accountRepository) loadProxies(ctx context.Context, proxyIDs []int64) (map[int64]*service.Proxy, error) {
	proxyMap := make(map[int64]*service.Proxy)
	if len(proxyIDs) == 0 {
		return proxyMap, nil
	}

	proxies, err := r.client.Proxy.Query().Where(dbproxy.IDIn(proxyIDs...)).All(ctx)
	if err != nil {
		return nil, err
	}

	for _, p := range proxies {
		proxyMap[p.ID] = proxyEntityToService(p)
	}
	return proxyMap, nil
}

func (r *accountRepository) loadAccountGroups(ctx context.Context, accountIDs []int64) (map[int64][]*service.Group, map[int64][]int64, map[int64][]service.AccountGroup, error) {
	groupsByAccount := make(map[int64][]*service.Group)
	groupIDsByAccount := make(map[int64][]int64)
	accountGroupsByAccount := make(map[int64][]service.AccountGroup)

	if len(accountIDs) == 0 {
		return groupsByAccount, groupIDsByAccount, accountGroupsByAccount, nil
	}

	entries, err := r.client.AccountGroup.Query().
		Where(dbaccountgroup.AccountIDIn(accountIDs...)).
		WithGroup().
		Order(dbaccountgroup.ByAccountID(), dbaccountgroup.ByPriority()).
		All(ctx)
	if err != nil {
		return nil, nil, nil, err
	}

	for _, ag := range entries {
		groupSvc := groupEntityToService(ag.Edges.Group)
		var groupGuardLimit, groupGuardMin *float64
		if groupSvc != nil && service.IsUpstreamBillingProbeIdentity(groupSvc.Platform, service.AccountTypeAPIKey) {
			groupGuardLimit = cloneFloat64Ptr(groupSvc.UpstreamBillingGuardMaxMultiplier)
			groupGuardMin = cloneFloat64Ptr(groupSvc.UpstreamBillingGuardMinMultiplier)
		}
		agSvc := service.AccountGroup{
			AccountID: ag.AccountID,
			GroupID:   ag.GroupID,
			Priority:  ag.Priority,
			UpstreamBillingGuardOverrideMaxMultiplier: cloneFloat64Ptr(ag.UpstreamBillingGuardMaxMultiplier),
			UpstreamBillingGuardOverrideMinMultiplier: cloneFloat64Ptr(ag.UpstreamBillingGuardMinMultiplier),
			GroupUpstreamBillingGuardMaxMultiplier:    groupGuardLimit,
			GroupUpstreamBillingGuardMinMultiplier:    groupGuardMin,
			GroupPolicyLoaded:                         true,
			CreatedAt:                                 ag.CreatedAt,
			Group:                                     groupSvc,
		}
		if effective, configured := agSvc.EffectiveUpstreamBillingGuardMaxMultiplier(); configured {
			agSvc.UpstreamBillingGuardMaxMultiplier = cloneFloat64Ptr(effective)
		}
		if effectiveMin, _, configured := agSvc.EffectiveUpstreamBillingGuardBounds(); configured {
			agSvc.UpstreamBillingGuardMinMultiplier = cloneFloat64Ptr(effectiveMin)
		}
		accountGroupsByAccount[ag.AccountID] = append(accountGroupsByAccount[ag.AccountID], agSvc)
		groupIDsByAccount[ag.AccountID] = append(groupIDsByAccount[ag.AccountID], ag.GroupID)
		if groupSvc != nil {
			groupsByAccount[ag.AccountID] = append(groupsByAccount[ag.AccountID], groupSvc)
		}
	}

	return groupsByAccount, groupIDsByAccount, accountGroupsByAccount, nil
}

func (r *accountRepository) loadAccountGroupIDs(ctx context.Context, accountID int64) ([]int64, error) {
	entries, err := r.client.AccountGroup.
		Query().
		Where(dbaccountgroup.AccountIDEQ(accountID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.GroupID)
	}
	return ids, nil
}

func mergeGroupIDs(a []int64, b []int64) []int64 {
	seen := make(map[int64]struct{}, len(a)+len(b))
	out := make([]int64, 0, len(a)+len(b))
	for _, id := range a {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, id := range b {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func buildSchedulerGroupPayload(groupIDs []int64) map[string]any {
	if len(groupIDs) == 0 {
		return nil
	}
	return map[string]any{"group_ids": groupIDs}
}

func accountEntityToService(m *dbent.Account) *service.Account {
	if m == nil {
		return nil
	}

	rateMultiplier := m.RateMultiplier

	return &service.Account{
		ID:                                     m.ID,
		Name:                                   m.Name,
		Notes:                                  m.Notes,
		Platform:                               m.Platform,
		Type:                                   m.Type,
		Credentials:                            copyJSONMap(m.Credentials),
		Extra:                                  copyJSONMap(m.Extra),
		ProxyID:                                m.ProxyID,
		ProxyFallbackOriginID:                  m.ProxyFallbackOriginID,
		Concurrency:                            m.Concurrency,
		Priority:                               m.Priority,
		RateMultiplier:                         &rateMultiplier,
		LoadFactor:                             m.LoadFactor,
		Status:                                 m.Status,
		ErrorMessage:                           derefString(m.ErrorMessage),
		LastUsedAt:                             m.LastUsedAt,
		ExpiresAt:                              m.ExpiresAt,
		AutoPauseOnExpired:                     m.AutoPauseOnExpired,
		CreatedAt:                              m.CreatedAt,
		UpdatedAt:                              m.UpdatedAt,
		Schedulable:                            m.Schedulable,
		UpstreamBillingGuardEnabled:            m.UpstreamBillingGuardEnabled,
		UpstreamBillingGuardMaxMultiplier:      m.UpstreamBillingGuardMaxMultiplier,
		UpstreamBillingGuardBlocked:            m.UpstreamBillingGuardBlocked,
		UpstreamBillingGuardObservedMultiplier: m.UpstreamBillingGuardObservedMultiplier,
		UpstreamBillingGuardEvaluatedAt:        m.UpstreamBillingGuardEvaluatedAt,
		RateLimitedAt:                          m.RateLimitedAt,
		RateLimitResetAt:                       m.RateLimitResetAt,
		OverloadUntil:                          m.OverloadUntil,
		TempUnschedulableUntil:                 m.TempUnschedulableUntil,
		TempUnschedulableReason:                derefString(m.TempUnschedulableReason),
		SessionWindowStart:                     m.SessionWindowStart,
		SessionWindowEnd:                       m.SessionWindowEnd,
		SessionWindowStatus:                    derefString(m.SessionWindowStatus),
		ParentAccountID:                        m.ParentAccountID,
		QuotaDimension:                         string(m.QuotaDimension),
	}
}

func normalizeJSONMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	return in
}

func copyJSONMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func uniquePositiveInt64s(values []int64) []int64 {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[int64]struct{}, len(values))
	out := make([]int64, 0, len(values))
	for _, value := range values {
		if value <= 0 {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func joinClauses(clauses []string, sep string) string {
	if len(clauses) == 0 {
		return ""
	}
	out := clauses[0]
	for i := 1; i < len(clauses); i++ {
		out += sep + clauses[i]
	}
	return out
}

func itoa(v int) string {
	return strconv.Itoa(v)
}

// FindByExtraField 根据 extra 字段中的键值对查找账号。
// 使用 PostgreSQL JSONB @> 操作符进行高效查询（需要 GIN 索引支持）。
//
// FindByExtraField finds accounts by key-value pairs in the extra field.
// Uses PostgreSQL JSONB @> operator for efficient queries (requires GIN index).
func (r *accountRepository) FindByExtraField(ctx context.Context, key string, value any) ([]service.Account, error) {
	accounts, err := r.client.Account.Query().
		Where(
			dbaccount.DeletedAtIsNil(),
			func(s *entsql.Selector) {
				path := sqljson.Path(key)
				switch v := value.(type) {
				case string:
					preds := []*entsql.Predicate{sqljson.ValueEQ(dbaccount.FieldExtra, v, path)}
					if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
						preds = append(preds, sqljson.ValueEQ(dbaccount.FieldExtra, parsed, path))
					}
					if len(preds) == 1 {
						s.Where(preds[0])
					} else {
						s.Where(entsql.Or(preds...))
					}
				case int:
					s.Where(entsql.Or(
						sqljson.ValueEQ(dbaccount.FieldExtra, v, path),
						sqljson.ValueEQ(dbaccount.FieldExtra, strconv.Itoa(v), path),
					))
				case int64:
					s.Where(entsql.Or(
						sqljson.ValueEQ(dbaccount.FieldExtra, v, path),
						sqljson.ValueEQ(dbaccount.FieldExtra, strconv.FormatInt(v, 10), path),
					))
				case json.Number:
					if parsed, err := v.Int64(); err == nil {
						s.Where(entsql.Or(
							sqljson.ValueEQ(dbaccount.FieldExtra, parsed, path),
							sqljson.ValueEQ(dbaccount.FieldExtra, v.String(), path),
						))
					} else {
						s.Where(sqljson.ValueEQ(dbaccount.FieldExtra, v.String(), path))
					}
				default:
					s.Where(sqljson.ValueEQ(dbaccount.FieldExtra, value, path))
				}
			},
		).
		All(ctx)
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrAccountNotFound, nil)
	}

	return r.accountsToService(ctx, accounts)
}

// nowUTC is a SQL expression to generate a UTC RFC3339 timestamp string.
const nowUTC = `to_char(NOW() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`

// dailyExpiredExpr is a SQL expression that evaluates to TRUE when daily quota period has expired.
// Supports both rolling (24h from start) and fixed (pre-computed reset_at) modes.
const dailyExpiredExpr = `(
	CASE WHEN COALESCE(extra->>'quota_daily_reset_mode', 'rolling') = 'fixed'
	THEN NOW() >= COALESCE((extra->>'quota_daily_reset_at')::timestamptz, '1970-01-01'::timestamptz)
	ELSE COALESCE((extra->>'quota_daily_start')::timestamptz, '1970-01-01'::timestamptz)
		+ '24 hours'::interval <= NOW()
	END
)`

// weeklyExpiredExpr is a SQL expression that evaluates to TRUE when weekly quota period has expired.
const weeklyExpiredExpr = `(
	CASE WHEN COALESCE(extra->>'quota_weekly_reset_mode', 'rolling') = 'fixed'
	THEN NOW() >= COALESCE((extra->>'quota_weekly_reset_at')::timestamptz, '1970-01-01'::timestamptz)
	ELSE COALESCE((extra->>'quota_weekly_start')::timestamptz, '1970-01-01'::timestamptz)
		+ '168 hours'::interval <= NOW()
	END
)`

// nextDailyResetAtExpr is a SQL expression to compute the next daily reset_at when a reset occurs.
// For fixed mode: computes the next future reset time based on NOW(), timezone, and configured hour.
// This correctly handles long-inactive accounts by jumping directly to the next valid reset point.
const nextDailyResetAtExpr = `(
	CASE WHEN COALESCE(extra->>'quota_daily_reset_mode', 'rolling') = 'fixed'
	THEN to_char((
		-- Compute today's reset point in the configured timezone, then pick next future one
		CASE WHEN NOW() >= (
			date_trunc('day', NOW() AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC'))
			+ (COALESCE((extra->>'quota_daily_reset_hour')::int, 0) || ' hours')::interval
		) AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC')
		-- NOW() is at or past today's reset point → next reset is tomorrow
		THEN (
			date_trunc('day', NOW() AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC'))
			+ (COALESCE((extra->>'quota_daily_reset_hour')::int, 0) || ' hours')::interval
			+ '1 day'::interval
		) AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC')
		-- NOW() is before today's reset point → next reset is today
		ELSE (
			date_trunc('day', NOW() AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC'))
			+ (COALESCE((extra->>'quota_daily_reset_hour')::int, 0) || ' hours')::interval
		) AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC')
		END
	) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
	ELSE NULL END
)`

// nextWeeklyResetAtExpr is a SQL expression to compute the next weekly reset_at when a reset occurs.
// For fixed mode: computes the next future reset time based on NOW(), timezone, configured day and hour.
// This correctly handles long-inactive accounts by jumping directly to the next valid reset point.
const nextWeeklyResetAtExpr = `(
	CASE WHEN COALESCE(extra->>'quota_weekly_reset_mode', 'rolling') = 'fixed'
	THEN to_char((
		-- Compute this week's reset point in the configured timezone
		-- Step 1: get today's date at reset hour in configured tz
		-- Step 2: compute days forward to target weekday
		-- Step 3: if same day but past reset hour, advance 7 days
		CASE
		WHEN (
			-- days_forward = (target_day - current_day + 7) % 7
			(COALESCE((extra->>'quota_weekly_reset_day')::int, 1)
			 - EXTRACT(DOW FROM NOW() AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC'))::int
			 + 7) % 7
		) = 0 AND NOW() >= (
			date_trunc('day', NOW() AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC'))
			+ (COALESCE((extra->>'quota_weekly_reset_hour')::int, 0) || ' hours')::interval
		) AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC')
		-- Same weekday and past reset hour → next week
		THEN (
			date_trunc('day', NOW() AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC'))
			+ (COALESCE((extra->>'quota_weekly_reset_hour')::int, 0) || ' hours')::interval
			+ '7 days'::interval
		) AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC')
		ELSE (
			-- Advance to target weekday this week (or next if days_forward > 0)
			date_trunc('day', NOW() AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC'))
			+ (COALESCE((extra->>'quota_weekly_reset_hour')::int, 0) || ' hours')::interval
			+ ((
				(COALESCE((extra->>'quota_weekly_reset_day')::int, 1)
				 - EXTRACT(DOW FROM NOW() AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC'))::int
				 + 7) % 7
			) || ' days')::interval
		) AT TIME ZONE COALESCE(extra->>'quota_reset_timezone', 'UTC')
		END
	) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
	ELSE NULL END
)`

// IncrementQuotaUsed 原子递增账号的配额用量（总/日/周三个维度）
// 日/周额度在周期过期时自动重置为 0 再递增。
// 支持滚动窗口（rolling）和固定时间（fixed）两种重置模式。
func (r *accountRepository) IncrementQuotaUsed(ctx context.Context, id int64, amount float64) error {
	rows, err := r.sql.QueryContext(ctx,
		`UPDATE accounts SET extra = (
			COALESCE(extra, '{}'::jsonb)
			-- 总额度：始终递增
			|| jsonb_build_object('quota_used', COALESCE((extra->>'quota_used')::numeric, 0) + $1)
			-- 日额度：仅在 quota_daily_limit > 0 时处理
			|| CASE WHEN COALESCE((extra->>'quota_daily_limit')::numeric, 0) > 0 THEN
				jsonb_build_object(
					'quota_daily_used',
					CASE WHEN `+dailyExpiredExpr+`
					THEN $1
					ELSE COALESCE((extra->>'quota_daily_used')::numeric, 0) + $1 END,
					'quota_daily_start',
					CASE WHEN `+dailyExpiredExpr+`
					THEN `+nowUTC+`
					ELSE COALESCE(extra->>'quota_daily_start', `+nowUTC+`) END
				)
				-- 固定模式重置时更新下次重置时间
				|| CASE WHEN `+dailyExpiredExpr+` AND `+nextDailyResetAtExpr+` IS NOT NULL
				   THEN jsonb_build_object('quota_daily_reset_at', `+nextDailyResetAtExpr+`)
				   ELSE '{}'::jsonb END
			ELSE '{}'::jsonb END
			-- 周额度：仅在 quota_weekly_limit > 0 时处理
			|| CASE WHEN COALESCE((extra->>'quota_weekly_limit')::numeric, 0) > 0 THEN
				jsonb_build_object(
					'quota_weekly_used',
					CASE WHEN `+weeklyExpiredExpr+`
					THEN $1
					ELSE COALESCE((extra->>'quota_weekly_used')::numeric, 0) + $1 END,
					'quota_weekly_start',
					CASE WHEN `+weeklyExpiredExpr+`
					THEN `+nowUTC+`
					ELSE COALESCE(extra->>'quota_weekly_start', `+nowUTC+`) END
				)
				-- 固定模式重置时更新下次重置时间
				|| CASE WHEN `+weeklyExpiredExpr+` AND `+nextWeeklyResetAtExpr+` IS NOT NULL
				   THEN jsonb_build_object('quota_weekly_reset_at', `+nextWeeklyResetAtExpr+`)
				   ELSE '{}'::jsonb END
			ELSE '{}'::jsonb END
		), updated_at = NOW()
		WHERE id = $2 AND deleted_at IS NULL
		RETURNING
			COALESCE((extra->>'quota_used')::numeric, 0),
			COALESCE((extra->>'quota_limit')::numeric, 0)`,
		amount, id)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	var newUsed, limit float64
	if rows.Next() {
		if err := rows.Scan(&newUsed, &limit); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// 任一维度配额刚超限时触发调度快照刷新
	if limit > 0 && newUsed >= limit && (newUsed-amount) < limit {
		if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
			logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue quota exceeded failed: account=%d err=%v", id, err)
		}
	}
	return nil
}

// ResetQuotaUsed 重置账号所有维度的配额用量为 0
// 保留固定重置模式的配置字段（quota_daily_reset_mode 等），仅清零用量和窗口起始时间
func (r *accountRepository) ResetQuotaUsed(ctx context.Context, id int64) error {
	_, err := r.sql.ExecContext(ctx,
		`UPDATE accounts SET extra = (
			COALESCE(extra, '{}'::jsonb)
			|| '{"quota_used": 0, "quota_daily_used": 0, "quota_weekly_used": 0}'::jsonb
		) - 'quota_daily_start' - 'quota_weekly_start' - 'quota_daily_reset_at' - 'quota_weekly_reset_at', updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL`,
		id)
	if err != nil {
		return err
	}
	// 重置配额后触发调度快照刷新，使账号重新参与调度
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue quota reset failed: account=%d err=%v", id, err)
	}
	return nil
}

// ListShadowsByParent returns spark shadow accounts for the given parent account.
func (r *accountRepository) ListShadowsByParent(ctx context.Context, parentID int64) ([]*service.Account, error) {
	rows, err := clientFromContext(ctx, r.client).Account.Query().
		Where(dbaccount.ParentAccountIDEQ(parentID), dbaccount.QuotaDimensionEQ(dbaccount.QuotaDimensionSpark)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*service.Account, 0, len(rows))
	for _, m := range rows {
		out = append(out, accountEntityToService(m))
	}
	return out, nil
}

// ClearModelRateLimitIfOwned removes one exact observation and no other
// cooldown/health state. Newer writers always win over delayed recovery.
func (r *accountRepository) ClearModelRateLimitIfOwned(ctx context.Context, id int64, scope string, expected []byte) error {
	result, err := clientFromContext(ctx, r.client).ExecContext(ctx, `
 UPDATE accounts SET extra = extra #- ARRAY['model_rate_limits', $2]::text[], updated_at = NOW()
 WHERE id = $1 AND deleted_at IS NULL
 AND extra->'model_rate_limits'->$2 = $3::jsonb
 AND COALESCE(extra->'model_rate_limits'->$2->>'owner_token', '') <> ''`, id, scope, string(expected))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return err
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		return err
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}

// Match the same credential owner and version even if a refresh finished in flight.
func (r *accountRepository) MarkOpenAIWhamRevokedIfCurrent(ctx context.Context, id int64, credentials map[string]any, proxy *int64) (bool, error) {
	if r == nil || r.sql == nil || id <= 0 || len(credentials) == 0 {
		return false, errors.New("invalid OAuth state update")
	}
	expected, err := json.Marshal(normalizeJSONMap(credentials))
	if err != nil {
		return false, err
	}
	result, err := r.sql.ExecContext(ctx, `WITH updated AS (
 UPDATE accounts SET status='error', schedulable=false,error_message=$1,updated_at=NOW()
 WHERE id=$2 AND deleted_at IS NULL AND platform='openai' AND type='oauth'
 AND status='active' AND parent_account_id IS NULL AND credentials=$3::jsonb
 AND proxy_id IS NOT DISTINCT FROM $4 RETURNING id)
 INSERT INTO scheduler_outbox (event_type,account_id,group_id,payload)
 SELECT $5,id,NULL,NULL FROM updated`, service.OpenAIWhamRevoked, id, string(expected), proxy, service.SchedulerOutboxEventAccountChanged)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return false, err
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return true, nil
}
