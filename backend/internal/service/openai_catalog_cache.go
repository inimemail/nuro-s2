package service

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
)

// Bound the caches by estimated retained bytes as well as entry count.
// Cache keys are opaque fingerprints. No Account credentials are retained.
type catalogLRU[T any] struct {
	mu           sync.Mutex
	entries      map[string]*list.Element
	order        list.List
	bytes, limit int
}
type catalogEntry[T any] struct {
	key   string
	value *T
	size  int
}

func (l *catalogLRU[T]) get(key string) *T {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.entries[key]; e != nil {
		l.order.MoveToFront(e)
		return e.Value.(catalogEntry[T]).value
	}
	return nil
}
func (l *catalogLRU[T]) put(key string, v *T, size int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.entries == nil {
		l.entries = make(map[string]*list.Element)
	}
	remove := func(e *list.Element) {
		item := l.order.Remove(e).(catalogEntry[T])
		l.bytes -= item.size
		delete(l.entries, item.key)
	}
	if prev := l.entries[key]; prev != nil {
		remove(prev)
	}
	size += len(key) + 256
	if size > l.limit {
		return
	}
	l.entries[key] = l.order.PushFront(catalogEntry[T]{key, v, size})
	l.bytes += size
	for l.bytes > l.limit || len(l.entries) > 8192 {
		remove(l.order.Back())
	}
}

type OpenAIModelCatalog struct {
	svc       *OpenAIGatewayService
	shared    *redis.Client
	raw       catalogLRU[catalogRaw]
	revisions catalogLRU[catalogRevision]
	sources   catalogLRU[catalogSource]
	results   catalogLRU[CatalogResult]
	fetches   singleflight.Group
	ctx       context.Context
	cancel    context.CancelFunc
	epoch     atomic.Uint64
	mu        sync.Mutex
	active    map[string]*catalogRun
	permits   chan struct{}
	hosts     map[string]*catalogGate
	accounts  map[int64]*catalogGate
	groups    map[int64]*catalogGate
	versions  catalogLRU[map[string]time.Time]
	wait      time.Duration
}

func NewOpenAIModelCatalog(s *OpenAIGatewayService, r *redis.Client) *OpenAIModelCatalog {
	if os.Getenv("OPENAI_LEGACY_MODEL_LIST") == "1" {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &OpenAIModelCatalog{svc: s, shared: r, ctx: ctx, cancel: cancel,
		raw:       catalogLRU[catalogRaw]{limit: 40 << 20},
		revisions: catalogLRU[catalogRevision]{limit: 3 << 20},
		results:   catalogLRU[CatalogResult]{limit: 16 << 20},
		sources:   catalogLRU[catalogSource]{limit: 4 << 20},
		active:    make(map[string]*catalogRun),
		permits:   make(chan struct{}, 8),
		hosts:     make(map[string]*catalogGate),
		accounts:  make(map[int64]*catalogGate),
		groups:    make(map[int64]*catalogGate),
		versions:  catalogLRU[map[string]time.Time]{limit: 1 << 20},
		wait:      2 * time.Second,
	}
}
func (s *OpenAIGatewayService) ModelCatalog() *OpenAIModelCatalog {
	if s == nil {
		return nil
	}
	return s.modelCatalog
}
func (c *OpenAIModelCatalog) Invalidate() {
	if c != nil {
		c.epoch.Add(1)
	}
}

// Only lightweight revisions are retained by group results. Keeping the raw
// body here would defeat the independent LRU budgets for large Codex lists.
type catalogSource struct {
	revoked      atomic.Int64
	limitedUntil time.Time // serialized by the credential permit
}

type catalogRevision struct {
	source   *catalogSource
	checked  int64
	snapshot int64
	replaced atomic.Bool
}

func (v *catalogRevision) valid() bool {
	return v == nil || (!v.replaced.Load() && v.snapshot >= v.source.revoked.Load())
}

type catalogRaw struct {
	revision         *catalogRevision
	Checked          time.Time
	Body             []byte
	Tag              string
	At, Next         time.Time
	Failures, Status int
	Declared         bool
}

// A failed refresh advances Checked, but does not renew the authorization
// of a reused body. A negative entry without a body only carries backoff.
func (r *catalogRaw) snapshotStamp() int64 {
	if !r.At.IsZero() && r.At.Before(r.Checked) {
		return r.At.UnixNano()
	}
	return r.Checked.UnixNano()
}

func (r *catalogRaw) clearSnapshot() {
	r.At = time.Time{}
	r.Body = nil
	r.Tag = ""
	r.Declared = false
}

func (r *catalogRaw) usable() bool {
	return r != nil && r.revision.valid() && !r.At.IsZero() && time.Since(r.At) < 15*time.Minute
}
func (r *catalogRaw) fresh(force bool) bool {
	return r != nil && r.revision.valid() && time.Now().Before(r.Next) && (!force || r.Status == 429)
}

func catalogHash(parts ...any) string {
	data, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
func catalogSourceKey(a, cred *Account) string {
	return catalogHash(cred.ID, cred.Type, cred.GetOpenAIBaseURL(),
		cred.GetCredential("auth_mode"), cred.GetCredential("agent_runtime_id"), cred.GetCredential("agent_private_key"),
		cred.GetOpenAIAccessToken(), cred.GetOpenAIApiKey(), cred.GetChatGPTAccountID(), cred.GetCredential("task_id"),
		cred.GetHeaderOverrides(), cred.Extra["image_input_models"], a.IsTLSFingerprintEnabled(), a.GetTLSFingerprintProfileID(), a.ProxyID, resolveAccountProxyURL(a))
}

type catalogGate struct {
	slots chan struct{}
	refs  int
}

// Reference counts include waiters so a host or account cannot acquire two
// different semaphores during cleanup.
func catalogPermit[K comparable](ctx context.Context, mu *sync.Mutex, m map[K]*catalogGate, key K, n int) (func(), bool) {
	mu.Lock()
	gate := m[key]
	if gate == nil {
		gate = &catalogGate{slots: make(chan struct{}, n)}
		m[key] = gate
	}
	gate.refs++
	mu.Unlock()
	drop := func() {
		mu.Lock()
		gate.refs--
		if gate.refs == 0 {
			delete(m, key)
		}
		mu.Unlock()
	}
	select {
	case gate.slots <- struct{}{}:
		return func() { <-gate.slots; drop() }, true
	case <-ctx.Done():
		drop()
		return nil, false
	}
}

func catalogMaxDelay(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

func (c *OpenAIModelCatalog) refresh(ctx context.Context, groupID int64, a, cred *Account, version, key, sourceKey string, force bool) *catalogRaw {
	v, _, _ := c.fetches.Do(key, func() (any, error) {
		old := c.raw.get(key)
		if old.fresh(force) {
			return old, nil
		}
		u, _ := url.Parse(cred.GetOpenAIBaseURL())
		host := "chatgpt.com"
		if cred.IsOpenAIApiKey() && u != nil {
			host = strings.ToLower(u.Hostname())
		}
		releaseGroup, ok := catalogPermit(ctx, &c.mu, c.groups, groupID, 4)
		if !ok {
			return old, nil
		}
		defer releaseGroup()
		release, ok := catalogPermit(ctx, &c.mu, c.accounts, cred.ID, 1)
		if !ok {
			return old, nil
		}
		defer release()
		source := c.sources.get(sourceKey)
		if source == nil {
			source = &catalogSource{}
			c.sources.put(sourceKey, source, 64)
		}
		if old != nil && !old.revision.valid() {
			old = nil
		}
		if time.Now().Before(source.limitedUntil) {
			blocked := &catalogRaw{}
			if old != nil {
				*blocked = *old
			}
			blocked.Next, blocked.Status = source.limitedUntil, http.StatusTooManyRequests
			blocked.Failures++
			return blocked, nil
		}
		releaseHost, ok := catalogPermit(ctx, &c.mu, c.hosts, host, 2)
		if !ok {
			return old, nil
		}
		defer releaseHost()
		select {
		case c.permits <- struct{}{}:
			defer func() { <-c.permits }()
		case <-ctx.Done():
			return old, nil
		}
		reqCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
		defer cancel()
		load := func(previous *catalogRaw) *catalogRaw {
			fetchCtx, finish := context.WithTimeout(reqCtx, 15*time.Second)
			defer finish()
			next, err := c.svc.discoverCatalog(fetchCtx, a, cred, version)
			if err == nil {
				next.At = time.Now()
				next.Next = next.At.Add(time.Duration(240+rand.IntN(121)) * time.Second)
				return next
			}
			return catalogFailure(previous, err)
		}
		next := c.sharedFetch(reqCtx, key, sourceKey, source, old, force, load)
		// An interrupted batch is not an upstream failure. Its cancelled
		// worker must not install a negative result for the next batch.
		if ctx.Err() != nil && next != nil && next.Status == 0 && next.Failures > 0 {
			return old, nil
		}
		if next != nil && next != old {
			if next.Status == 401 || next.Status == 403 {
				source.revoke(next.Checked.UnixNano())
			} else if next.Status == 429 {
				source.limitedUntil = next.Next
			}
			// A group may still reference this key after the much larger raw
			// body has been evicted. Keep the revision independently, and
			// preserve its identity when Redis returns the same snapshot.
			prev := c.revisions.get(key)
			if prev == nil && old != nil {
				prev = old.revision
			}
			if next.snapshotStamp() < source.revoked.Load() {
				next.clearSnapshot()
			}
			stamp := next.snapshotStamp()
			if prev != nil && prev.source == source && prev.checked == next.Checked.UnixNano() && prev.snapshot == stamp {
				next.revision = prev
			} else {
				next.revision = &catalogRevision{source: source, checked: next.Checked.UnixNano(), snapshot: stamp}
				if prev != nil {
					prev.replaced.Store(true)
				}
			}
			c.revisions.put(key, next.revision, 40)
			c.raw.put(key, next, len(next.Body)+len(next.Tag)+224)
		}
		return next, nil
	})
	return v.(*catalogRaw)
}

func catalogFailure(old *catalogRaw, err error) *catalogRaw {
	r := &catalogRaw{}
	if old != nil {
		*r = *old
	}
	r.Failures++
	delay := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}[min(r.Failures-1, 3)]
	r.Status = 0
	var upstream *codexModelsManifestUpstreamError
	if errors.As(err, &upstream) {
		r.Status = upstream.statusCode
		if r.Status >= 400 && r.Status < 500 && r.Status != 408 && r.Status != 429 {
			r.clearSnapshot()
		}
		if r.Status == 429 {
			header := upstream.headers.Get("Retry-After")
			if seconds, e := strconv.Atoi(header); e == nil && seconds > 0 {
				delay = catalogMaxDelay(delay, time.Duration(min(seconds, 86400))*time.Second)
			} else if until, e := http.ParseTime(header); e == nil {
				delay = catalogMaxDelay(delay, time.Until(until))
			}
		}
	}
	r.Next = time.Now().Add(delay)
	return r
}

func (s *catalogSource) revoke(stamp int64) {
	for prev := s.revoked.Load(); stamp > prev; prev = s.revoked.Load() {
		if s.revoked.CompareAndSwap(prev, stamp) {
			return
		}
	}
}

func catalogReplicaPrefix(sourceKey string) string {
	return "openai:catalog:v3:{" + sourceKey + "}"
}

func catalogRawKey(sourceKey string, accountID int64, version string) string {
	return catalogReplicaPrefix(sourceKey) + ":" + catalogHash(accountID, version)
}

func catalogStamp(value any) int64 {
	text, _ := value.(string)
	n, _ := strconv.ParseInt(text, 10, 64)
	return n
}

type catalogWarmEntry struct {
	key, sourceKey string
	revision       *catalogRevision
}

// Only on a group rebuild, check compact timestamps in bounded batches. No
// extra Redis work on a group hit or transfer of unchanged manifest bodies.
func (c *OpenAIModelCatalog) checkReplicaUpdates(ctx context.Context, warm []catalogWarmEntry) {
	if len(warm) == 0 {
		return
	}
	short, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	for len(warm) > 0 {
		n := min(len(warm), 256)
		cmds := make([]*redis.SliceCmd, n)
		_, err := c.shared.Pipelined(short, func(pipe redis.Pipeliner) error {
			for i, entry := range warm[:n] {
				cmds[i] = pipe.MGet(short, entry.key+":checked", catalogReplicaPrefix(entry.sourceKey)+":revoked")
			}
			return nil
		})
		if err != nil {
			return
		}
		for i, cmd := range cmds {
			values := cmd.Val()
			rev := warm[i].revision
			rev.source.revoke(catalogStamp(values[1]))
			if catalogStamp(values[0]) > rev.checked {
				rev.replaced.Store(true)
			}
		}
		warm = warm[n:]
	}
}

// Publish the version-specific result and its metadata under the same lease.
// Authorization failures and cooldowns also apply to other client versions.
// A denial on a different lease may arrive during the upstream request.
// Compare decimal nanoseconds as strings to avoid losing precision in Lua.
var publishCatalogRaw = redis.NewScript(`
 if redis.call("get",KEYS[1])~=ARGV[1] then return -1 end
 local cutoff=redis.call("get",KEYS[4])
 local data=ARGV[2]
 if cutoff and cutoff>ARGV[7] then data=ARGV[8] end
 if data~="" then redis.call("set",KEYS[2],data,"PX",ARGV[3]) else redis.call("del",KEYS[2]) end
 redis.call("set",KEYS[3],ARGV[4],"PX",ARGV[3])
 if ARGV[5]=="401" or ARGV[5]=="403" then
   if not cutoff or cutoff<ARGV[4] then redis.call("set",KEYS[4],ARGV[4],"PX",ARGV[3]) end
 elseif ARGV[5]=="429" then
   local previous=redis.call("get",KEYS[5])
   if not previous or previous<ARGV[6] then redis.call("set",KEYS[5],ARGV[6],"PX",ARGV[3]) end
 end
 redis.call("del",KEYS[1])
 return cutoff or "0"`)

var releaseCatalogLease = redis.NewScript(`
 if redis.call("get",KEYS[1])==ARGV[1] then return redis.call("del",KEYS[1]) end
 return 0`)

func (c *OpenAIModelCatalog) sharedFetch(ctx context.Context, key, sourceKey string, source *catalogSource, old *catalogRaw, force bool, fetch func(*catalogRaw) *catalogRaw) *catalogRaw {
	load := func() *catalogRaw {
		next := fetch(old)
		next.Checked = time.Now()
		if next.snapshotStamp() < source.revoked.Load() {
			next.clearSnapshot()
		}
		return next
	}
	if c.shared == nil {
		return load()
	}
	prefix := catalogReplicaPrefix(sourceKey)
	revoked, limited := prefix+":revoked", prefix+":limited"
	lock, token := key+":refresh", uuid.NewString()
	started := time.Now()
	// Read again after winning the lease in case the previous owner
	// published between the first read and SET NX.
	read := func() (*catalogRaw, error) {
		short, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
		defer cancel()
		values, err := c.shared.MGet(short, key, revoked, limited).Result()
		if err != nil {
			return nil, err
		}
		source.revoke(catalogStamp(values[1]))
		cutoff := source.revoked.Load()
		allowed := func(r *catalogRaw) bool {
			return r != nil && r.snapshotStamp() >= cutoff
		}
		if !allowed(old) {
			old = nil
		}
		var shared catalogRaw
		if data, ok := values[0].(string); ok && json.Unmarshal([]byte(data), &shared) == nil && allowed(&shared) &&
			(old == nil || !shared.Checked.Before(old.Checked)) {
			old = &shared
		}
		if until := time.Unix(0, catalogStamp(values[2])); until.After(time.Now()) {
			source.limitedUntil = until
			if old == nil || old.Status != 429 || old.Next.Before(until) {
				blocked := &catalogRaw{Checked: time.Now()}
				if old != nil {
					*blocked = *old
				}
				blocked.Next, blocked.Status = until, http.StatusTooManyRequests
				blocked.Failures++
				return blocked, nil
			}
		}
		if old != nil && old.fresh(force && !old.Checked.After(started)) {
			return old, nil
		}
		return nil, nil
	}
	for {
		if result, err := read(); err != nil {
			return load()
		} else if result != nil {
			return result
		}
		short, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
		won, err := c.shared.SetNX(short, lock, token, 20*time.Second).Result()
		cancel()
		if err != nil {
			return load()
		}
		if won {
			break
		}
		select {
		case <-ctx.Done():
			return old
		case <-time.After(250 * time.Millisecond):
		}
	}
	published := false
	defer func() {
		if !published {
			short, cancel := context.WithTimeout(context.WithoutCancel(ctx), 350*time.Millisecond)
			defer cancel()
			_ = releaseCatalogLease.Run(short, c.shared, []string{lock}, token).Err()
		}
	}()
	if result, _ := read(); result != nil {
		return result
	}
	if ctx.Err() != nil {
		return old
	}
	next := load()
	if ctx.Err() != nil {
		return next
	}
	data, _ := json.Marshal(next)
	if len(data) > 2<<20 {
		data = nil
	}
	var backoff []byte
	if next.Failures > 0 && !next.At.IsZero() {
		negative := *next
		negative.clearSnapshot()
		backoff, _ = json.Marshal(negative)
	}
	short, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	keys := []string{lock, key, key + ":checked", revoked, limited}
	ttl := catalogMaxDelay(15*time.Minute, time.Until(next.Next)).Milliseconds()
	cutoff, err := publishCatalogRaw.Run(short, c.shared, keys, token, string(data), ttl,
		next.Checked.UnixNano(), next.Status, next.Next.UnixNano(), next.snapshotStamp(), string(backoff)).Int64()
	published = err == nil && cutoff >= 0
	if published {
		source.revoke(cutoff)
	}
	return next
}
