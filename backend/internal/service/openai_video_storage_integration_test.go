package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	video "github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type videoFixtureObjects struct {
	BackupObjectStore
	objects sync.Map
	fail    bool
}

func (f *videoFixtureObjects) Upload(_ context.Context, k string, r io.Reader, _ string) (int64, error) {
	b, e := io.ReadAll(r)
	f.objects.Store(k, b)
	if f.fail {
		return 0, io.ErrUnexpectedEOF
	}
	return int64(len(b)), e
}
func (f *videoFixtureObjects) Delete(_ context.Context, k string) error {
	f.objects.Delete(k)
	return nil
}
func (f *videoFixtureObjects) Download(_ context.Context, k string) (io.ReadCloser, error) {
	b, ok := f.objects.Load(k)
	if !ok {
		return nil, io.EOF
	}
	return io.NopCloser(bytes.NewReader(b.([]byte))), nil
}
func TestVideoReadSharedReplicas(t *testing.T) {
	dsn, addr := os.Getenv("TEST_VIDEO_PG"), os.Getenv("TEST_VIDEO_REDIS")
	if dsn == "" || addr == "" {
		t.Skip("requires dedicated test database and Redis")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	r := redis.NewClient(&redis.Options{Addr: addr})
	defer r.Close()
	ctx := context.Background()
	migration, err := os.ReadFile("../../migrations/260_openai_video_staging.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(migration))
	require.NoError(t, err)
	f := new(videoFixtureObjects)
	makeReplica := func() *videoStorage {
		return &videoStorage{db: db, redis: r, objects: f, secret: bytes.Repeat([]byte("a"), 32)}
	}
	a, b := makeReplica(), makeReplica()
	owner, _ := video.DeriveOwnerHash(1, 10, "test")
	other, _ := video.DeriveOwnerHash(1, 11, "other")
	const id = "file-1234567890abcdef1234567890abcdef"
	data := []byte("sample payload")
	_, _, err = a.Put(ctx, owner, id, data)
	require.NoError(t, err)
	wrong, _, err := b.Read(ctx, other, id)
	require.NoError(t, err)
	require.Nil(t, wrong)
	ok, err := b.Remove(ctx, other, id)
	require.NoError(t, err)
	require.False(t, ok)
	// Competing replicas share the same eight slots. Hold all winners until
	// every admission attempt has finished, then check idempotent release.
	var readers sync.WaitGroup
	releases := make(chan func(), 16)
	for i := 0; i < 16; i++ {
		readers.Go(func() {
			replica := []*videoStorage{a, b}[i%2]
			content, release, err := replica.Read(ctx, owner, id)
			if errors.Is(err, video.ErrQuota) {
				return
			}
			if err != nil || release == nil || !bytes.Equal(content, data) {
				t.Errorf("read admission failed: %v", err)
				return
			}
			releases <- release
		})
	}
	readers.Wait()
	close(releases)
	count := len(releases)
	for release := range releases {
		release()
		release()
	}
	require.Equal(t, video.DefaultMaxActiveReads, count)
	got, release, err := b.Read(ctx, owner, id)
	require.NoError(t, err)
	require.Equal(t, data, got)
	ok, err = a.Remove(ctx, owner, id)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, b.sweep(ctx))
	_, exists := f.objects.Load(videoPrefix + id)
	require.True(t, exists)
	release()
	release()
	require.NoError(t, a.sweep(ctx))
	require.NoError(t, b.sweep(ctx))
	_, exists = f.objects.Load(videoPrefix + id)
	require.False(t, exists)
	// A completed object upload followed by a missing object must release its read lease.
	_, _, err = a.Put(ctx, owner, id, data)
	require.NoError(t, err)
	f.objects.Delete(videoPrefix + id)
	_, _, err = b.Read(ctx, owner, id)
	require.ErrorIs(t, err, video.ErrUnavailable)
	var leases int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM openai_video_leases WHERE file_id=$1", id).Scan(&leases))
	require.Zero(t, leases)
	_, err = db.Exec("UPDATE openai_video_files SET expires_at=now()-interval '1 second' WHERE id=$1", id)
	require.NoError(t, err)
	expired, _, err := a.Read(ctx, owner, id)
	require.NoError(t, err)
	require.Nil(t, expired)
	require.NoError(t, a.sweep(ctx))
	// Neither a metadata outage nor a Redis outage may fall back to in-memory staging.
	closed, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	require.NoError(t, closed.Close())
	unavailable := makeReplica()
	unavailable.db = closed
	_, _, err = unavailable.Put(ctx, owner, id, data)
	require.Error(t, err)
	svc := &OpenAIGatewayService{videoStorage: unavailable}
	_, err = svc.VideoAdmission(ctx, &APIKey{})
	require.Error(t, err)
	require.True(t, svc.VideoStatus(ctx).MetadataUnavailable)
	unavailable = makeReplica()
	unavailable.redis = redis.NewClient(&redis.Options{Addr: addr})
	require.NoError(t, unavailable.redis.Close())
	_, _, err = unavailable.Put(ctx, owner, id, data)
	require.Error(t, err)
	_, exists = f.objects.Load(videoPrefix + id)
	require.False(t, exists)
	f.fail = true
	_, _, err = a.Put(ctx, owner, id, data)
	require.Error(t, err)
	_, exists = f.objects.Load(videoPrefix + id)
	require.False(t, exists)
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Go(func() {
			id := "file-" + fmt.Sprintf("%032x", i)
			e := b.reserve(ctx, id, owner, video.DefaultMaxFileBytes)
			if e == nil {
				admitted.Add(1)
				defer func() { _, _ = db.Exec("UPDATE openai_video_files SET expires_at=now() WHERE id=$1", id) }()
			} else if !errors.Is(e, video.ErrQuota) {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	require.Equal(t, int32(2), admitted.Load())
	require.NoError(t, b.sweep(ctx))
}

func TestAnthropicDisconnectGrace(t *testing.T) {
	parent, disconnect := context.WithCancel(context.Background())
	guard, slots, cleanup := NewAnthropicSlotGuard(parent, 50*time.Millisecond)
	defer cleanup()
	ctx, finish := guard.ForwardContext(parent, &Account{Platform: PlatformAnthropic})
	defer finish()
	request, release := detachStreamUpstreamContext(ctx, false)
	release()
	disconnect()
	require.NoError(t, request.Err())
	require.NoError(t, slots.Err())
	retry, _ := detachStreamUpstreamContext(ctx, false)
	require.ErrorIs(t, retry.Err(), context.Canceled)
	select {
	case <-request.Done():
	case <-time.After(time.Second):
		t.Fatal("grace did not expire")
	}
}

func TestAnthropicDisconnectGraceSlotScope(t *testing.T) {
	for _, tc := range []struct {
		name, platform string
		started, hold  bool
	}{
		{"waiting", PlatformAnthropic, false, false},
		{"other", PlatformGemini, true, false},
		{"bufferedSSE", PlatformAnthropic, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent, disconnect := context.WithCancel(t.Context())
			guard, slots, cleanup := NewAnthropicSlotGuard(parent, 5*time.Second)
			defer cleanup()
			ctx, finish := guard.ForwardContext(parent, &Account{Platform: tc.platform})
			defer finish()
			var outbound context.Context
			if tc.started {
				outbound, _ = detachStreamUpstreamContext(ctx, true)
			}
			disconnect()
			if tc.hold {
				require.NoError(t, outbound.Err())
				require.NoError(t, slots.Err())
				retry, _ := detachStreamUpstreamContext(ctx, true)
				require.ErrorIs(t, retry.Err(), context.Canceled)
				finish()
			}
			select {
			case <-slots.Done():
			case <-time.After(time.Second):
				t.Fatal("slot retained outside active transfer")
			}
		})
	}
}
