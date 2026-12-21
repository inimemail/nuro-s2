package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	video "github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type videoStorage struct {
	db                                  *sql.DB
	redis                               *redis.Client
	objects                             BackupObjectStore
	secret                              []byte
	stop                                context.CancelFunc
	done                                chan struct{}
	lastSweep, latency, failures, quota atomic.Int64
	schemaChecked                       atomic.Bool
}

const videoPrefix = "private/codex-video/v1/"

// ConfigureVideoStore initializes storage once at startup, before serving requests.
func (s *OpenAIGatewayService) ConfigureVideoStore(db *sql.DB, r *redis.Client, f BackupObjectStoreFactory) {
	s.openaiVideoStore = video.NewSharedStore(nil)
	cfg := &BackupS3Config{Endpoint: os.Getenv("VIDEO_S3_ENDPOINT"), Bucket: os.Getenv("VIDEO_S3_BUCKET"), Region: os.Getenv("VIDEO_S3_REGION"), AccessKeyID: os.Getenv("VIDEO_S3_ACCESS_KEY_ID"), SecretAccessKey: os.Getenv("VIDEO_S3_SECRET_ACCESS_KEY"), ForcePathStyle: os.Getenv("VIDEO_S3_FORCE_PATH_STYLE") == "true"}
	secret := os.Getenv("VIDEO_OWNER_HMAC_KEY")
	if db == nil || r == nil || f == nil || len(secret) < 32 || cfg.Bucket == "" || cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" || (cfg.Endpoint != "" && !strings.HasPrefix(cfg.Endpoint, "https://") && os.Getenv("VIDEO_S3_ALLOW_HTTP") != "true") {
		return
	}
	setup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	objects, err := f(setup, cfg)
	if err != nil || objects == nil {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	v := &videoStorage{db: db, redis: r, objects: objects, secret: []byte(secret), stop: stop, done: make(chan struct{})}
	s.videoStorage = v
	s.openaiVideoStore = video.NewSharedStore(v)
	go func() {
		defer close(v.done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				clean, cancel := context.WithTimeout(ctx, 20*time.Second)
				if v.sweep(clean) != nil {
					v.failures.Add(1)
				} else {
					v.lastSweep.Store(time.Now().Unix())
				}
				cancel()
			}
		}
	}()
}

func (v *videoStorage) check(ctx context.Context) error {
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return v.redis.Ping(probe).Err()
}

// Only quota admission is serialized. Never keep a transaction open during object I/O.
func (v *videoStorage) reserve(ctx context.Context, id string, owner video.OwnerHash, n int64) error {
	tx, err := v.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(76210301)"); err != nil {
		return err
	}
	k, u := owner.MACs(v.secret)
	var count, total, ownCount, ownBytes, pending int64
	err = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(size_bytes),0),count(*) FILTER (WHERE user_mac=$1 OR owner_mac=$2),coalesce(sum(size_bytes) FILTER (WHERE user_mac=$1 OR owner_mac=$2),0),count(*) FILTER (WHERE state='pending') FROM openai_video_files`, u, k).Scan(&count, &total, &ownCount, &ownBytes, &pending)
	if err != nil {
		return err
	}
	if count >= video.DefaultMaxFiles || total+n > video.DefaultMaxTotalBytes || ownCount >= video.DefaultMaxOwnerFiles || ownBytes+n > video.DefaultMaxOwnerBytes || pending >= video.DefaultMaxActiveReads {
		v.quota.Add(1)
		return video.ErrQuota
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO openai_video_files(id,object_key,owner_mac,user_mac,size_bytes,state,expires_at) VALUES($1,$2,$3,$4,$5,'pending',now()+interval '3 minutes')`, id, videoPrefix+id, k, u, n)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (v *videoStorage) Put(parent context.Context, o video.OwnerHash, id string, data []byte) (created, expires time.Time, err error) {
	ctx, cancel := context.WithTimeout(parent, 60*time.Second)
	defer cancel()
	if err = v.check(ctx); err != nil {
		return
	}
	if err = v.reserve(ctx, id, o, int64(len(data))); err != nil {
		return
	}
	start := time.Now()
	n, e := v.objects.Upload(ctx, videoPrefix+id, bytes.NewReader(data), "video/mp4")
	v.latency.Store(time.Since(start).Milliseconds())
	if e != nil || n != int64(len(data)) {
		err = video.ErrUnavailable
	} else {
		err = v.db.QueryRowContext(ctx, `UPDATE openai_video_files SET state='ready',created_at=now(),expires_at=now()+$2*interval '1 second' WHERE id=$1 AND state='pending' RETURNING created_at,expires_at`, id, int(video.DefaultTTL.Seconds())).Scan(&created, &expires)
	}
	if err != nil {
		v.failures.Add(1)
		// An ambiguous commit may have succeeded. Only compensate a pending row.
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if res, e := v.db.ExecContext(cleanup, `UPDATE openai_video_files SET state='deleted',expires_at=now() WHERE id=$1 AND state='pending'`, id); e == nil {
			if changed, _ := res.RowsAffected(); changed > 0 {
				_ = v.purge(cleanup, id)
			}
		}
	}
	return
}

func (v *videoStorage) Remove(parent context.Context, o video.OwnerHash, id string) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	if err := v.check(ctx); err != nil {
		return false, err
	}
	k, u := o.MACs(v.secret)
	res, err := v.db.ExecContext(ctx, `UPDATE openai_video_files SET state='deleted',expires_at=now() WHERE id=$1 AND owner_mac=$2 AND user_mac=$3 AND state='ready' AND expires_at>now()`, id, k, u)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if n == 1 && v.purge(ctx, id) != nil {
		v.failures.Add(1)
	}
	return n == 1, err
}

func (v *videoStorage) purge(ctx context.Context, id string) error {
	// Lock before checking leases so a concurrent reader cannot be missed by an old snapshot.
	tx, err := v.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var key string
	err = tx.QueryRowContext(ctx, `SELECT object_key FROM openai_video_files WHERE id=$1 AND expires_at<=now() FOR UPDATE SKIP LOCKED`, id).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if key != videoPrefix+id || !video.IsStagedFileID(id) {
		return video.ErrUnavailable
	}
	res, err := tx.ExecContext(ctx, `UPDATE openai_video_files SET state='purging',expires_at=now()+interval '1 minute' WHERE id=$1 AND NOT EXISTS (SELECT 1 FROM openai_video_leases WHERE file_id=$1 AND expires_at>now())`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if err = v.objects.Delete(ctx, key); err != nil {
		return err
	}
	_, err = v.db.ExecContext(ctx, `DELETE FROM openai_video_files WHERE id=$1 AND state='purging'`, id)
	return err
}

func (v *videoStorage) sweep(ctx context.Context) error {
	if _, err := v.db.ExecContext(ctx, "DELETE FROM openai_video_leases WHERE expires_at<=now()"); err != nil {
		return err
	}
	rows, err := v.db.QueryContext(ctx, `SELECT id FROM openai_video_files f WHERE expires_at<=now() AND NOT EXISTS (SELECT 1 FROM openai_video_leases l WHERE l.file_id=f.id AND l.expires_at>now()) ORDER BY expires_at LIMIT 32`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var failed error
	for _, id := range ids {
		if err := v.purge(ctx, id); err != nil {
			failed = err
		}
	}
	return failed
}

func (v *videoStorage) lease(ctx context.Context, o video.OwnerHash, id, token string) (int64, error) {
	tx, err := v.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(76210302)"); err != nil {
		return 0, err
	}
	var size int64
	k, u := o.MACs(v.secret)
	err = tx.QueryRowContext(ctx, `SELECT size_bytes FROM openai_video_files WHERE id=$1 AND owner_mac=$2 AND user_mac=$3 AND state='ready' AND expires_at>now() FOR UPDATE`, id, k, u).Scan(&size)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO openai_video_leases(id,file_id,expires_at) SELECT $1,$2,now()+interval '2 minutes' WHERE (SELECT count(*) FROM openai_video_leases WHERE expires_at>now())<$3`, token, id, video.DefaultMaxActiveReads)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		v.quota.Add(1)
		return 0, video.ErrQuota
	}
	return size, tx.Commit()
}

func (v *videoStorage) Read(parent context.Context, o video.OwnerHash, id string) ([]byte, func(), error) {
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	if err := v.check(ctx); err != nil {
		return nil, nil, err
	}
	token := uuid.NewString()
	size, err := v.lease(ctx, o, id, token)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	done := make(chan struct{})
	release := sync.OnceFunc(func() {
		close(done)
		cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		_, _ = v.db.ExecContext(cleanup, `DELETE FROM openai_video_leases WHERE id=$1`, token)
	})
	start := time.Now()
	reader, e := v.objects.Download(ctx, videoPrefix+id)
	if e != nil {
		release()
		v.failures.Add(1)
		return nil, nil, video.ErrUnavailable
	}
	defer reader.Close()
	data := make([]byte, size)
	_, err = io.ReadFull(reader, data)
	var extra [1]byte
	n, end := io.ReadFull(reader, extra[:])
	v.latency.Store(time.Since(start).Milliseconds())
	if err != nil || n != 0 || end != io.EOF {
		release()
		v.failures.Add(1)
		return nil, nil, video.ErrUnavailable
	}
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				c, stop := context.WithTimeout(context.Background(), 5*time.Second)
				res, e := v.db.ExecContext(c, `UPDATE openai_video_leases SET expires_at=now()+interval '2 minutes' WHERE id=$1 AND expires_at>now()`, token)
				stop()
				if e != nil {
					v.failures.Add(1)
					continue
				}
				if n, err := res.RowsAffected(); err != nil || n != 1 {
					select {
					case <-done:
					default:
						v.failures.Add(1)
					}
					return
				}
			}
		}
	}()
	return data, release, nil
}

type VideoStatus struct {
	MetadataUnavailable bool  `json:"-"`
	Configured          bool  `json:"configured"`
	Ready               bool  `json:"ready"`
	Enabled             bool  `json:"enabled"`
	Stored              int64 `json:"stored"`
	Files               int   `json:"files"`
	Active              int   `json:"active"`
	Expired             int   `json:"expired"`
	LastSweep           int64 `json:"last_sweep"`
	Latency             int64 `json:"latency_ms"`
	Failures            int64 `json:"storage_errors"`
	Quota               int64 `json:"quota_rejections"`
}

func (s *OpenAIGatewayService) videoDefault(ctx context.Context) (bool, error) {
	fallback := s != nil && s.cfg != nil && s.cfg.Gateway.CodexVideoReadBridgeEnabled
	if s == nil || s.videoStorage == nil {
		return fallback, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var enabled bool
	err := s.videoStorage.db.QueryRowContext(ctx, "SELECT enabled FROM openai_video_policy WHERE singleton").Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	}
	return enabled, err
}
func (s *OpenAIGatewayService) VideoStatus(ctx context.Context) VideoStatus {
	var st VideoStatus
	if s == nil {
		return st
	}
	enabled, policyErr := s.videoDefault(ctx)
	st.Enabled = enabled
	if policyErr != nil {
		st.MetadataUnavailable = true
		return st
	}
	v := s.videoStorage
	if v == nil {
		return st
	}
	st.Configured = true
	st.LastSweep = v.lastSweep.Load()
	st.Latency = v.latency.Load()
	st.Failures = v.failures.Load()
	st.Quota = v.quota.Load()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	err := v.db.QueryRowContext(ctx, `SELECT coalesce(sum(size_bytes),0),count(*),count(*) FILTER (WHERE expires_at<=now()),(SELECT count(*) FROM openai_video_leases WHERE expires_at>now()) FROM openai_video_files`).Scan(&st.Stored, &st.Files, &st.Expired, &st.Active)
	st.MetadataUnavailable = err != nil
	st.Ready = err == nil && v.check(ctx) == nil && v.objects.HeadBucket(ctx) == nil
	return st
}
func (s *OpenAIGatewayService) SetVideoDefault(ctx context.Context, enabled bool) error {
	if s == nil || s.videoStorage == nil || (enabled && !s.VideoStatus(ctx).Ready) {
		return video.ErrUnavailable
	}
	_, err := s.videoStorage.db.ExecContext(ctx, `INSERT INTO openai_video_policy(singleton,enabled) VALUES(true,$1) ON CONFLICT(singleton) DO UPDATE SET enabled=EXCLUDED.enabled`, enabled)
	return err
}

// Schema checks run only on readiness probes for replicas with private storage configured.
func (s *OpenAIGatewayService) VideoSchemaReady() bool {
	if s == nil || s.videoStorage == nil || s.videoStorage.schemaChecked.Load() {
		return true
	}
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	var ok bool
	err := s.videoStorage.db.QueryRowContext(ctx, "SELECT to_regclass('openai_video_files') IS NOT NULL AND to_regclass('openai_video_leases') IS NOT NULL AND to_regclass('openai_video_policy') IS NOT NULL").Scan(&ok)
	if err != nil || !ok {
		return false
	}
	// Migrations are additive and run before serving. A later video dependency
	// outage must not take the entire Chat / Responses replica out of rotation.
	s.videoStorage.schemaChecked.Store(true)
	return true
}
func (s *OpenAIGatewayService) VideoMetrics() string {
	if s == nil || s.videoStorage == nil {
		return ""
	}
	v := s.videoStorage
	return fmt.Sprintf("sub2api_video_relay_cleanup_errors_total %d\nsub2api_video_probe_unknown_total %d\nsub2api_video_review_exclusions_total %d\nsub2api_video_active_reads %d\nsub2api_video_working_bytes %d\nsub2api_video_object_latency_ms %d\nsub2api_video_storage_errors_total %d\nsub2api_video_quota_rejections_total %d\nsub2api_video_cleanup_timestamp_seconds %d\n", videoRelayCleanupFailures.Load(), videoCapabilities.unknown.Load(), videoReviewExclusions.Load(), s.openaiVideoStore.ActiveReads(), s.openaiVideoStore.WorkingUsed(), v.latency.Load(), v.failures.Load(), v.quota.Load(), v.lastSweep.Load())
}

func (v *videoStorage) hasVideoAccount(ctx context.Context, groupID *int64, simple, fallback bool) (bool, error) {
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var exists bool
	// Explicit JSON null on the canonical key clears legacy aliases.
	err := v.db.QueryRowContext(probe, `SELECT EXISTS(
 SELECT 1 FROM accounts a WHERE a.deleted_at IS NULL AND a.status='active'
 AND a.platform='openai' AND a.type IN ('oauth','apikey') AND a.schedulable AND a.parent_account_id IS NULL
 AND (NOT a.auto_pause_on_expired OR a.expires_at IS NULL OR a.expires_at>now())
 AND lower(trim(coalesce(a.credentials->>'auth_mode',''))) <> 'agentidentity'

 AND lower(trim(coalesce(a.credentials->>'image_pool_mode',''))) NOT IN ('true','1','on','yes')
 AND ($1::boolean OR CASE WHEN $2::bigint IS NULL THEN NOT EXISTS (SELECT 1 FROM account_groups ag WHERE ag.account_id=a.id)
 ELSE EXISTS (SELECT 1 FROM account_groups ag WHERE ag.account_id=a.id AND ag.group_id=$2) END)
 AND ((a.type='apikey' AND a.extra->'codex_video_read_bridge'='true'::jsonb
 AND jsonb_typeof(a.credentials->'api_key')='string' AND a.credentials->>'api_key' ~ '[^[:space:]]'
 AND trim(a.credentials->>'base_url') ~* '^https?://[^/:?#[:space:]][^/?#[:space:]]*([/?#]|$)'
 AND lower(trim(a.credentials->>'image_pool_mode')) IS DISTINCT FROM 'y'
 AND (jsonb_typeof(a.credentials->'image_pool_mode') IS DISTINCT FROM 'number' OR a.credentials->'image_pool_mode'='0'::jsonb)
 AND CASE coalesce(jsonb_typeof(a.credentials->'openai_capabilities'),'null')
 WHEN 'null' THEN true
 WHEN 'array' THEN EXISTS (SELECT 1 FROM jsonb_array_elements_text(a.credentials->'openai_capabilities') AS cap(name)
   WHERE cap.name ~* '^[[:space:]]*chat_completions[[:space:]]*$')
 WHEN 'object' THEN EXISTS (SELECT 1 FROM jsonb_each(a.credentials->'openai_capabilities') AS cap(name,enabled)
   WHERE cap.enabled='true'::jsonb AND cap.name ~* '^[[:space:]]*chat_completions[[:space:]]*$')
 ELSE false END
 AND coalesce(a.extra->'openai_responses_supported','true'::jsonb)<>'false'::jsonb)
 OR (a.type='oauth' AND trim(coalesce(a.credentials->>'base_url',''))=''
 AND CASE coalesce(a.extra->'codex_video_read_bridge',a.extra->'codex_video_read_bridge_enabled',
 a.extra #> '{openai,codex_video_read_bridge}',a.extra #> '{openai,codex_video_read_bridge_enabled}')
 WHEN 'true'::jsonb THEN true WHEN 'false'::jsonb THEN false ELSE $3::boolean END)))`, simple, groupID, fallback).Scan(&exists)
	return exists, err
}
