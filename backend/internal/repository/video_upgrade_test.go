package repository

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestVideoMigrationUpgrade(t *testing.T) {
	dsn := os.Getenv("TEST_VIDEO_MIGRATION_PG")
	if dsn == "" {
		t.Skip("requires empty test database")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	previous := fstest.MapFS{}
	entries, err := fs.Glob(migrations.FS, "*.sql")
	require.NoError(t, err)
	for _, p := range entries {
		if p >= "260_" {
			continue
		}
		b, err := fs.ReadFile(migrations.FS, p)
		require.NoError(t, err)
		previous[p] = &fstest.MapFile{Data: b}
	}
	require.NotEmpty(t, previous)
	ctx := context.Background()
	require.NoError(t, applyMigrationsFS(ctx, db, previous))
	require.NoError(t, ApplyMigrations(ctx, db))
	require.NoError(t, ApplyMigrations(ctx, db))
	require.NoError(t, applyMigrationsFS(ctx, db, previous))
}

func TestVideoPrivateS3Transport(t *testing.T) {
	payload := bytes.Repeat([]byte("v"), 4096)
	key := "private/codex-video/v1/file-1234567890abcdef1234567890abcdef"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/temporary/"+key || r.Header.Get("X-Amz-Acl") != "" || !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") {
			http.Error(w, "unexpected private request", 400)
			return
		}
		switch r.Method {
		case "PUT":
			data, e := io.ReadAll(r.Body)
			if e != nil || !bytes.Equal(data, payload) {
				http.Error(w, "invalid body", 400)
			}
		case "GET":
			_, _ = w.Write(payload)
		case "DELETE":
			w.WriteHeader(204)
		default:
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	client, err := NewS3BackupStoreFactory()(ctx, &service.BackupS3Config{Endpoint: srv.URL, Region: "us-east-1", Bucket: "temporary", ForcePathStyle: true, AccessKeyID: "fixture", SecretAccessKey: "fixture"})
	require.NoError(t, err)
	n, err := client.Upload(ctx, key, bytes.NewReader(payload), "video/mp4")
	require.NoError(t, err)
	require.Equal(t, int64(len(payload)), n)
	r, err := client.Download(ctx, key)
	require.NoError(t, err)
	defer r.Close()
	got, err := io.ReadAll(r)
	require.NoError(t, err)
	require.Equal(t, payload, got)
	require.NoError(t, client.Delete(ctx, key))
}
