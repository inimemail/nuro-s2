package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Run with an isolated database, Redis, a private test bucket and a valid MP4.
// The uploader process exits before the reader starts. Neither side can use
// process-local metadata, byte buffers, session affinity or credentials.
func TestVideoIndependentProcesses(t *testing.T) {
	file := os.Getenv("TEST_VIDEO_MP4")
	if file == "" || os.Getenv("TEST_VIDEO_PG") == "" || os.Getenv("TEST_VIDEO_REDIS") == "" || os.Getenv("TEST_VIDEO_BUCKET") == "" {
		t.Skip("requires isolated integration fixtures")
	}
	stage := os.Getenv("TEST_VIDEO_STAGE")
	if stage == "" {
		path := filepath.Join(t.TempDir(), "receipt.json")
		for _, phase := range []string{"upload", "read", "delete", "verify"} {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestVideoIndependentProcesses$")
			cmd.Env = append(os.Environ(), "TEST_VIDEO_STAGE="+phase, "TEST_VIDEO_RECEIPT="+path)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s %s", phase, out)
		}
		return
	}
	for _, key := range []string{"BUCKET", "ENDPOINT", "REGION", "ACCESS_KEY_ID", "SECRET_ACCESS_KEY", "FORCE_PATH_STYLE", "ALLOW_HTTP"} {
		t.Setenv("VIDEO_S3_"+key, os.Getenv("TEST_VIDEO_"+key))
	}
	t.Setenv("VIDEO_OWNER_HMAC_KEY", "fixture-only-independent-process-test")
	db, err := sql.Open("postgres", os.Getenv("TEST_VIDEO_PG"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	r := redis.NewClient(&redis.Options{Addr: os.Getenv("TEST_VIDEO_REDIS")})
	t.Cleanup(func() { _ = r.Close() })
	if stage == "upload" {
		require.NoError(t, ApplyMigrations(t.Context(), db))
	}
	svc := &service.OpenAIGatewayService{}
	svc.ConfigureVideoStore(db, r, NewS3BackupStoreFactory())
	t.Cleanup(svc.StopBillingNotifications)
	require.True(t, svc.VideoSchemaReady())
	require.True(t, svc.VideoStatus(t.Context()).Ready)
	if stage == "upload" {
		var accountID int64
		require.NoError(t, db.QueryRow(`INSERT INTO accounts (name,platform,type,status,schedulable,extra) VALUES ('video-integration-fixture','openai','oauth','active',true,'{"codex_video_read_bridge":true}') RETURNING id`).Scan(&accountID))
		defer func() { _, _ = db.Exec("DELETE FROM accounts WHERE id=$1", accountID) }()
		ok, err := svc.VideoAdmission(t.Context(), &service.APIKey{})
		require.NoError(t, err)
		require.True(t, ok)
		_, err = db.Exec(`UPDATE accounts SET extra='{"codex_video_read_bridge":false}' WHERE id=$1`, accountID)
		require.NoError(t, err)
		ok, err = svc.VideoAdmission(t.Context(), &service.APIKey{})
		require.NoError(t, err)
		require.False(t, ok)
	}
	store := svc.VideoStore()
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	owner, ok := openaivideo.DeriveOwnerHash(42, 9, "fixture-key")
	require.True(t, ok)
	path := os.Getenv("TEST_VIDEO_RECEIPT")
	if stage == "upload" {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		require.NoError(t, w.WriteField("purpose", "user_data"))
		part, err := w.CreateFormFile("file", "movie.mp4")
		require.NoError(t, err)
		_, err = part.Write(data)
		require.NoError(t, err)
		require.NoError(t, w.Close())
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/files", &b)
		c.Request.Header.Set("Content-Type", w.FormDataContentType())
		store.Upload(c, owner, true)
		require.Equal(t, 200, rec.Code, rec.Body.String())
		require.NoError(t, os.WriteFile(path, rec.Body.Bytes(), 0600))
		return
	}
	var receipt struct {
		ID string `json:"id"`
	}
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &receipt))
	require.True(t, openaivideo.IsStagedFileID(receipt.ID))
	switch stage {
	case "read":
		other, _ := openaivideo.DeriveOwnerHash(43, 9, "fixture-key")
		v, _, e := store.ReadShared(t.Context(), other, receipt.ID)
		require.NoError(t, e)
		require.Nil(t, v)
		for i := 0; i < 3; i++ {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				got, release, e := store.ReadShared(context.Background(), owner, receipt.ID)
				require.NoError(t, e)
				require.NotNil(t, release)
				defer release()
				require.Equal(t, data, got)
			})
		}
	case "delete":
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/v1/files/"+receipt.ID, nil)
		c.Params = gin.Params{{Key: "file_id", Value: receipt.ID}}
		store.Delete(c, owner, true)
		require.Equal(t, 200, rec.Code, rec.Body.String())
	case "verify":
		got, _, e := store.ReadShared(t.Context(), owner, receipt.ID)
		require.NoError(t, e)
		require.Nil(t, got)
		var n int
		require.NoError(t, db.QueryRow("SELECT count(*) FROM openai_video_files WHERE id=$1", receipt.ID).Scan(&n))
		require.Zero(t, n)
	default:
		t.Fatal("unexpected stage")
	}
}
