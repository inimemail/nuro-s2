package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tidwall/gjson"
)

const DefaultCodexCatalogVersion = openAICodexProbeVersion

type CatalogAccount struct {
	ID       int64             `json:"id"`
	Name     string            `json:"name"`
	State    string            `json:"state"`
	Status   int               `json:"status,omitempty"`
	Updated  int64             `json:"updated,omitempty"`
	Count    int               `json:"count"`
	Mappings map[string]string `json:"mappings,omitempty"`
}

type CatalogResult struct {
	Models     []string             `json:"models"`
	Sources    map[string][]int64   `json:"sources"`
	Accounts   []CatalogAccount     `json:"accounts"`
	Ready      int                  `json:"ready"`
	Fallback   bool                 `json:"fallback"`
	Refreshing bool                 `json:"refreshing"`
	Updated    int64                `json:"updated"`
	Manifest   *CodexModelsManifest `json:"-"`
	origin     *Account
	revisions  []*catalogRevision
	expires    time.Time
}

func (r *CatalogResult) current() bool {
	if r == nil || !time.Now().Before(r.expires) {
		return false
	}
	for _, v := range r.revisions {
		if !v.valid() {
			return false
		}
	}
	return true
}

func (r *CatalogResult) RecordClient(key *APIKey) {
	if r.origin != nil && r.Manifest != nil {
		RecordCodexClientETag(key, r.origin, r.Manifest)
	}
}

type catalogRun struct {
	// The current pass is immutable. Under c.mu, merge requests it does
	// not cover into one follow-up pass. ID zero means refresh all sources.
	refresh map[int64]time.Time
	pending map[int64]time.Time
	done    chan struct{}
	partial atomic.Pointer[CatalogResult]
	settled atomic.Pointer[CatalogResult]
	result  *CatalogResult
	err     error
}

// A preview may include cached rows from still-pending sources. A single
// completed refresh invalidates that preview, but not the settled rows.
func (run *catalogRun) preview() *CatalogResult {
	if r := run.partial.Load(); r.current() {
		return r
	}
	if r := run.settled.Load(); r.current() {
		return r
	}
	return nil
}

// Limit distinct cold Codex versions per group. Each new version can otherwise
// fan out to every account. Called under c.mu on a group cache miss only.
func (c *OpenAIModelCatalog) allowVersion(groupID int64, version string) bool {
	if version == "" {
		return true
	}
	key := strconv.FormatInt(groupID, 10)
	now := time.Now()
	versions := map[string]time.Time{}
	if saved := c.versions.get(key); saved != nil {
		for v, until := range *saved {
			if now.Before(until) {
				versions[v] = until
			}
		}
	}
	if _, exists := versions[version]; !exists && len(versions) >= 16 {
		return false
	}
	versions[version] = now.Add(5 * time.Minute)
	c.versions.put(key, &versions, 2048)
	return true
}

var errCatalogUnavailable = errors.New("model catalog temporarily unavailable")

// A run belongs to a saved configuration, never to a particular downstream
// connection. Only the waiter is cancelled on disconnect. A mutation changes
// the epoch, so an earlier run cannot publish into the new configuration.
func (c *OpenAIModelCatalog) List(ctx context.Context, g *Group, version string, force bool, only int64) (*CatalogResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c == nil || c.svc == nil || c.svc.accountRepo == nil || g == nil || g.ID <= 0 || g.Platform != PlatformOpenAI || c.ctx.Err() != nil {
		return nil, errCatalogUnavailable
	}
	version = strings.TrimSpace(version)
	if len(version) > 64 || strings.ContainsAny(version, "\r\n") {
		return nil, errCatalogInvalid
	}
	epoch := c.epoch.Load()
	policy, err := c.svc.channelService.listingPolicy(ctx, g.ID)
	if err != nil {
		return nil, errCatalogUnavailable
	}
	var policyKey int64
	if policy != nil {
		policyKey = policy.cache.loadedAt.UnixNano()
	}
	key := catalogHash(g.ID, g.ModelsListConfig, g.CodexModelsManifestConfig, version, epoch, policyKey, c.svc.schedulerSnapshot.Generation())
	c.mu.Lock()
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	if c.epoch.Load() != epoch {
		c.mu.Unlock()
		return nil, errCatalogUnavailable
	}
	run := c.active[key]
	if run == nil {
		if cached := c.results.get(key); !force && cached.current() {
			c.mu.Unlock()
			return cached, nil
		}
		if len(c.active) >= 12 || !c.allowVersion(g.ID, version) {
			c.mu.Unlock()
			return nil, errCatalogUnavailable
		}
		run = &catalogRun{done: make(chan struct{})}
		if force {
			run.refresh = map[int64]time.Time{only: time.Now()}
		}
		c.active[key] = run
		group := *g
		go c.build(run, key, &group, policy, version, epoch)
	} else if force && run.refresh[0].IsZero() && run.refresh[only].IsZero() && run.pending[0].IsZero() && run.pending[only].IsZero() {
		if run.pending == nil {
			run.pending = make(map[int64]time.Time)
		}
		run.pending[only] = time.Now()
	}
	c.mu.Unlock()
	if p := run.preview(); !force && c.epoch.Load() == epoch && p != nil {
		return p, nil
	}
	timer := time.NewTimer(c.wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-run.done:
		if c.epoch.Load() != epoch || (run.err == nil && !run.result.current()) {
			return nil, errCatalogUnavailable
		}
		return run.result, run.err
	case <-timer.C:
		if c.epoch.Load() == epoch {
			if p := run.preview(); p != nil {
				return p, nil
			}
			return &CatalogResult{Models: []string{}, Accounts: []CatalogAccount{}, Sources: map[string][]int64{}, Refreshing: true}, nil
		}
		return nil, errCatalogUnavailable
	}
}

func (c *OpenAIModelCatalog) build(run *catalogRun, key string, g *Group, policy *channelLookup, version string, epoch uint64) {
	ctx, cancel := context.WithTimeout(c.ctx, 15*time.Minute)
	defer cancel()
	reprojected := false
	for {
		result, err := c.buildPass(ctx, run, g, policy, version, epoch)
		var cost int
		if err == nil {
			cost = result.cacheCost()
		}
		c.mu.Lock()
		if c.epoch.Load() != epoch || ctx.Err() != nil {
			err = errCatalogUnavailable
		}
		if err == nil {
			// A shared source may have changed while a slower account was
			// being fetched. Reproject once from current snapshots, without
			// replaying forced requests or looping under continuous churn.
			changed := !result.current()
			if len(run.pending) > 0 || (changed && !reprojected) {
				reprojected = reprojected || changed
				run.refresh, run.pending = run.pending, nil
				run.settled.Store(nil)
				if changed {
					run.partial.Store(nil)
				} else {
					result.Refreshing = true
					run.partial.Store(result)
				}
				c.mu.Unlock()
				continue
			}
			if changed {
				err = errCatalogUnavailable
			}
		}
		if err == nil {
			c.results.put(key, result, cost)
		}
		run.result, run.err = result, err
		delete(c.active, key)
		close(run.done)
		c.mu.Unlock()
		return
	}
}

func (c *OpenAIModelCatalog) buildPass(ctx context.Context, run *catalogRun, g *Group, policy *channelLookup, version string, epoch uint64) (*CatalogResult, error) {
	accounts, err := c.svc.accountRepo.ListSchedulableByGroupID(ctx, g.ID)
	if err != nil {
		return nil, errCatalogUnavailable
	}
	ctx = c.svc.withOpenAIQuotaAutoPauseContext(ctx)
	cfg := g.CodexModelsManifestConfig
	byID := make(map[int64]*Account, len(accounts))
	for i := range accounts {
		a := &accounts[i]
		if a.ID > 0 && a.Platform == PlatformOpenAI && a.IsSchedulable() && !c.svc.isOpenAIAccountRuntimeBlocked(a) && !c.svc.isOpenAIProxyStreamQuarantined(a) {
			if paused, _ := shouldAutoPauseOpenAIAccountByQuota(ctx, a); !paused {
				byID[a.ID] = a
			}
		}
	}
	var first, others []*Account
	if cfg.Enabled {
		for _, id := range cfg.AccountIDs {
			if a := byID[id]; a != nil {
				first = append(first, a)
				delete(byID, id)
			}
		}
	}
	for _, a := range byID {
		others = append(others, a)
	}
	slices.SortFunc(others, func(a, b *Account) int { return cmp.Compare(a.ID, b.ID) })
	if !cfg.Enabled {
		first = others
		others = nil
	}
	agg := newCatalogAggregate(g, version)
	err = c.collect(ctx, run, agg, policy, first, epoch)
	if err == nil && cfg.Enabled && cfg.FallbackToScheduler && agg.ready == 0 && len(others) > 0 {
		agg.fallback = true
		err = c.collect(ctx, run, agg, policy, others, epoch)
	}
	if err != nil || c.epoch.Load() != epoch {
		return nil, errCatalogUnavailable
	}
	return agg.result(false)
}

func (r *CatalogResult) cacheCost() int {
	cost := len(r.Accounts)*128 + cap(r.revisions)*40
	for _, a := range r.Accounts {
		cost += len(a.Name)
		for name, target := range a.Mappings {
			cost += len(name) + len(target) + 64
		}
	}
	for _, id := range r.Models {
		cost += len(id) + 128 + cap(r.Sources[id])*8
	}
	if r.Manifest != nil {
		cost += len(r.Manifest.Body)
	}
	return cost
}

type catalogItem struct {
	idx int
	raw *catalogRaw
}

func (c *OpenAIModelCatalog) collect(ctx context.Context, run *catalogRun, agg *catalogAggregate, policy *channelLookup, accounts []*Account, epoch uint64) error {
	if len(accounts) == 0 {
		return nil
	}
	offset := len(agg.rows)
	for _, a := range accounts {
		agg.rows = append(agg.rows, CatalogAccount{ID: a.ID, Name: a.Name, State: "pending"})
	}
	// Resolve shadow parents once per batch, without assuming that their
	// independent scheduling status controls the child's quota dimension.
	var parentIDs []int64
	for _, a := range accounts {
		if a.IsShadow() {
			parentIDs = append(parentIDs, *a.ParentAccountID)
		}
	}
	parents := map[int64]*Account{}
	if len(parentIDs) > 0 {
		rows, err := c.svc.accountRepo.GetByIDs(ctx, parentIDs)
		if err == nil {
			for _, parent := range rows {
				if parent != nil && !parent.IsShadow() && parent.IsOpenAIOAuth() && parent.IsCredentialUsableForShadow() {
					parents[parent.ID] = parent
				}
			}
		}
	}
	type job struct {
		index          int
		cred           *Account
		key, sourceKey string
		refresh        bool
	}
	jobs := make([]job, 0, len(accounts))
	var warm []catalogWarmEntry
	for i, a := range accounts {
		cred := a
		if a.IsShadow() {
			cred = parents[*a.ParentAccountID]
			// A parent's expiry bounds the child snapshot even during a long
			// refresh. Do not copy the parent's independent quota limits.
			if cred != nil && cred.AutoPauseOnExpired && cred.ExpiresAt != nil &&
				(!a.AutoPauseOnExpired || a.ExpiresAt == nil || cred.ExpiresAt.Before(*a.ExpiresAt)) {
				child := *a
				child.AutoPauseOnExpired, child.ExpiresAt = true, cred.ExpiresAt
				a, accounts[i] = &child, &child
			}
		}
		if cred == nil {
			agg.rows[offset+i].State = "error"
			continue
		}
		sourceKey := catalogSourceKey(a, cred)
		key := catalogRawKey(sourceKey, a.ID, agg.version)
		jobs = append(jobs, job{index: i, cred: cred, key: key, sourceKey: sourceKey})
		if c.shared != nil {
			if raw := c.raw.get(key); raw != nil && raw.revision.valid() {
				warm = append(warm, catalogWarmEntry{key, sourceKey, raw.revision})
			}
		}
	}
	c.checkReplicaUpdates(ctx, warm)
	pending := jobs[:0]
	for _, j := range jobs {
		i := j.index
		a := accounts[i]
		requested := run.refresh[0]
		if requested.IsZero() {
			requested = run.refresh[a.ID]
		}
		raw := c.raw.get(j.key)
		// An overlapping cold load may already have satisfied the request.
		refresh := !requested.IsZero() && (raw == nil || raw.Checked.Before(requested))
		if raw.fresh(refresh) {
			if err := agg.add(ctx, c.svc, policy, offset+i, a, raw); err != nil {
				return err
			}
		} else {
			j.refresh = refresh
			pending = append(pending, j)
		}
	}
	jobs = pending
	if len(jobs) == 0 {
		return nil
	}
	tasks, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan catalogItem, 4)
	var cursor atomic.Int64
	for range min(4, len(jobs)) {
		go func() {
			for tasks.Err() == nil && c.epoch.Load() == epoch {
				i := int(cursor.Add(1) - 1)
				if i >= len(jobs) {
					return
				}
				j := jobs[i]
				raw := c.refresh(tasks, agg.group.ID, accounts[j.index], j.cred, agg.version, j.key, j.sourceKey, j.refresh)
				select {
				case results <- catalogItem{j.index, raw}:
				case <-tasks.Done():
					return
				}
			}
		}()
	}
	// On a slow refresh, keep only still-eligible account snapshots. Never
	// copy an old group list across a permission change or a completed failure.
	snapshot := func() (*CatalogResult, error) {
		var preview *catalogAggregate
		for _, j := range jobs {
			idx := offset + j.index
			if agg.rows[idx].State != "pending" {
				continue
			}
			old := c.raw.get(j.key)
			if !old.usable() {
				continue
			}
			if preview == nil {
				preview = agg.clone()
			}
			fallback := *old
			fallback.Failures++
			if err := preview.add(ctx, c.svc, policy, idx, accounts[j.index], &fallback); err != nil {
				return nil, err
			}
		}
		settled, err := agg.result(true)
		if err != nil {
			return nil, err
		}
		if preview != nil {
			run.settled.Store(settled)
			return preview.result(true)
		}
		run.settled.Store(nil)
		return settled, nil
	}
	ticker := time.NewTicker(catalogMaxDelay(10*time.Millisecond, c.wait*3/4))
	defer ticker.Stop()
	dirty := true
	for n := 0; n < len(jobs); {
		if c.epoch.Load() != epoch {
			return errCatalogUnavailable
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if previous := run.partial.Load(); dirty || !previous.current() {
				partial, e := snapshot()
				if e != nil {
					return e
				}
				run.partial.Store(partial)
				dirty = false
			}
		case item := <-results:
			a := accounts[item.idx]
			if err := agg.add(ctx, c.svc, policy, offset+item.idx, a, item.raw); err != nil {
				return err
			}
			n++
			dirty = true
		}
	}
	return nil
}

// Keep one descriptor per model even for thousands of accounts. Account order
// determines precedence independently of network completion order.
type catalogAggregate struct {
	group          *Group
	version        string
	rows           []CatalogAccount
	sources        map[string][]int64
	order          map[string]int64
	descriptors    map[string]json.RawMessage
	first, ready   int
	fallback       bool
	expires, retry time.Time
	revisions      []*catalogRevision
	tag            string
	origin         *Account
	bytes          int
}

func newCatalogAggregate(group *Group, version string) *catalogAggregate {
	return &catalogAggregate{
		group: group, version: version, first: -1,
		sources: make(map[string][]int64), order: make(map[string]int64),
		descriptors: make(map[string]json.RawMessage),
	}
}
func (b *catalogAggregate) clone() *catalogAggregate {
	out := *b
	out.rows = slices.Clone(b.rows)
	out.revisions = slices.Clone(b.revisions)
	out.order = maps.Clone(b.order)
	out.descriptors = maps.Clone(b.descriptors)
	out.sources = make(map[string][]int64, len(b.sources))
	for name, ids := range b.sources {
		out.sources[name] = slices.Clip(ids)
	}
	return &out
}
func (b *catalogAggregate) add(ctx context.Context, s *OpenAIGatewayService, policy *channelLookup, idx int, a *Account, r *catalogRaw) error {
	row := &b.rows[idx]
	row.State = "error"
	if r != nil {
		row.Status = r.Status
		if r.revision != nil {
			b.revisions = append(b.revisions, r.revision)
		}
		if r.Next.After(time.Now()) && (b.retry.IsZero() || r.Next.Before(b.retry)) {
			b.retry = r.Next
		}
		if !r.At.IsZero() {
			row.Updated = r.At.Unix()
		}
	}
	if !r.usable() || !a.IsSchedulable() || s.isOpenAIAccountRuntimeBlocked(a) || s.isOpenAIProxyStreamQuarantined(a) {
		return nil
	}
	if a.AutoPauseOnExpired && a.ExpiresAt != nil && (b.expires.IsZero() || a.ExpiresAt.Before(b.expires)) {
		b.expires = *a.ExpiresAt
	}
	if until := r.At.Add(15 * time.Minute); b.expires.IsZero() || until.Before(b.expires) {
		b.expires = until
	}
	var ids []string
	var items []json.RawMessage
	if b.version == "" {
		var err error
		ids, err = publicCatalogIDs(ctx, a, r, b.group, policy)
		if err != nil {
			return nil
		}
	} else {
		body := r.Body
		if r.Declared {
			if a.IsOpenAIPassthroughEnabled() && !a.IsOpenAIPassthroughModelFilterEnabled() {
				return nil
			}
			targets := declaredCatalogIDs(a)
			if len(targets) == 0 {
				return nil
			}
			var err error
			body, err = buildCatalogManifest(targets)
			if err != nil {
				return nil
			}
		}
		projected := catalogProjectionAccount(a, b.group, body)
		m, err := s.projectCatalogManifest(ctx, projected, b.group, &CodexModelsManifest{Body: body, upstreamETag: r.Tag}, "", false)
		if err != nil {
			return nil
		}
		var env struct {
			Models []json.RawMessage `json:"models"`
		}
		if json.Unmarshal(m.Body, &env) != nil || env.Models == nil {
			return nil
		}
		items = env.Models
		if b.first < 0 || idx < b.first {
			b.first = idx
			b.origin = &Account{ID: a.ID, UpdatedAt: a.UpdatedAt}
			b.tag = r.Tag
		}
		// Use the same channel snapshot as the group cache key throughout
		// the run. A large batch may outlive the channel service's own TTL.
		kept := items[:0]
		for _, item := range items {
			id := gjson.GetBytes(item, "slug").String()
			if a.IsOpenAIPassthroughModelFilterEnabled() && !a.IsModelSupported(id) {
				continue
			}
			if projected.IsOpenAIOAuthLike() && !projected.IsOpenAIPassthroughEnabled() && !projected.IsModelSupported(id) {
				continue
			}
			if policy != nil && !policy.allowsListing(b.group.ID, PlatformOpenAI, id, []Account{*projected}) {
				continue
			}
			ids = append(ids, id)
			kept = append(kept, item)
		}
		items = kept
	}
	b.ready++
	row.State = "ok"
	if r.Declared {
		row.State = "declared"
	}
	if r.Failures > 0 {
		row.State = "stale"
	}
	row.Count = 0
	for j, id := range ids {
		if b.version != "" && (strings.ContainsAny(id, "*?") || !a.IsSchedulableForModelWithContext(ctx, id) || !a.MatchesOpenAIImagePoolRequest(ctx, id, "")) {
			continue
		}
		row.Count++
		rank := int64(idx)<<32 | int64(j)
		old, exists := b.order[id]
		if !exists || rank < old {
			b.order[id] = rank
		}
		if !exists {
			b.bytes += len(id) + 128
		}
		b.bytes += 8
		b.sources[id] = append(b.sources[id], a.ID)
		if b.version == "" && !a.IsOpenAIPassthroughEnabled() {
			if target, matched := a.ResolveMappedModel(id); matched && target != id && !strings.Contains(target, "*") {
				if row.Mappings == nil {
					row.Mappings = map[string]string{}
				}
				row.Mappings[id] = target
				b.bytes += len(id) + len(target) + 64
			}
		}
		if b.version != "" {
			prev, next := b.descriptors[id], items[j]
			b.bytes -= len(prev)
			if exists {
				if rank < old {
					prev, next = next, prev
				}
				merged, err := intersectCatalogDescriptors(prev, next)
				if err != nil {
					return err
				}
				next = merged
			}
			b.descriptors[id] = next
			b.bytes += len(next)
		}
		if b.bytes > 16<<20 {
			return errCatalogUnavailable
		}
	}
	return nil
}
func (b *catalogAggregate) result(partial bool) (*CatalogResult, error) {
	r := &CatalogResult{
		Models: make([]string, 0, len(b.sources)), Sources: make(map[string][]int64, len(b.sources)),
		Accounts: append([]CatalogAccount{}, b.rows...), Updated: time.Now().Unix(),
		Ready: b.ready, Fallback: b.fallback, Refreshing: partial, expires: time.Now().Add(time.Minute), revisions: slices.Clone(b.revisions),
	}
	if !b.retry.IsZero() && b.retry.Before(r.expires) {
		r.expires = b.retry
		if !r.expires.After(time.Now()) {
			r.expires = time.Now().Add(2 * time.Second)
		}
	}
	// A delayed build may briefly debounce a retry, never an account expiry
	// or the absolute 15-minute bound for stale snapshots.
	if !b.expires.IsZero() && b.expires.Before(r.expires) {
		r.expires = b.expires
	}
	if r.Ready == 0 && r.expires.After(time.Now().Add(10*time.Second)) {
		r.expires = time.Now().Add(10 * time.Second)
	}
	for id, sources := range b.sources {
		r.Models = append(r.Models, id)
		r.Sources[id] = slices.Clone(sources)
		slices.Sort(r.Sources[id])
	}
	slices.SortFunc(r.Models, func(x, y string) int { return cmp.Compare(b.order[x], b.order[y]) })
	if b.group.CustomModelsListEnabled() {
		ordered := make([]string, 0, len(r.Models))
		seen := map[string]bool{}
		for _, pattern := range b.group.ModelsListConfig.Models {
			for _, id := range r.Models {
				if !seen[id] && matchModelPattern(pattern, id) {
					ordered = append(ordered, id)
					seen[id] = true
				}
			}
		}
		for _, id := range r.Models {
			if !seen[id] {
				ordered = append(ordered, id)
			}
		}
		r.Models = ordered
	}
	if b.version != "" && b.ready > 0 {
		items := make([]json.RawMessage, 0, len(r.Models))
		for _, id := range r.Models {
			items = append(items, b.descriptors[id])
		}
		// The aggregate has no single upstream owner. Do not forward any
		// account-specific top-level diagnostics or alternate unfiltered lists.
		body, err := json.Marshal(map[string][]json.RawMessage{"models": items})
		if err != nil {
			return nil, err
		}
		r.Manifest = &CodexModelsManifest{Body: body, ETag: CodexModelsManifestETag(body)}
		if b.ready == 1 {
			r.Manifest.upstreamETag = b.tag
			r.origin = b.origin
		}
	}
	return r, nil
}
