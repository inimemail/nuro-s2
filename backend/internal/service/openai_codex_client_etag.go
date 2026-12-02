package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type codexClientETagKey struct {
	group, apiKey, account int64
}

type codexClientETagScope struct {
	key            codexClientETagKey
	group          *Group
	accountVersion int64
}

func newCodexClientETagScope(apiKey *APIKey, account *Account) (codexClientETagScope, bool) {
	if apiKey == nil || apiKey.ID <= 0 || apiKey.Group == nil || apiKey.Group.ID <= 0 || account == nil || account.ID <= 0 {
		return codexClientETagScope{}, false
	}
	return codexClientETagScope{
		key:            codexClientETagKey{apiKey.Group.ID, apiKey.ID, account.ID},
		group:          apiKey.Group,
		accountVersion: account.UpdatedAt.UnixNano(),
	}, true
}

func (s codexClientETagScope) projection() [32]byte {
	// Auth cache snapshots carry these settings, including when UpdatedAt is
	// absent. The account revision comes from the selected executable account.
	settings, _ := json.Marshal(struct {
		Models   GroupModelsListConfig
		Manifest GroupCodexModelsManifestConfig
	}{s.group.ModelsListConfig, s.group.CodexModelsManifestConfig})
	return sha256.Sum256(settings)
}

type codexClientETagEntry struct {
	upstream, served string
	expires          time.Time
	accountVersion   int64
	projection       [32]byte
}

var codexClientETags = struct {
	sync.Mutex
	entries map[codexClientETagKey]codexClientETagEntry
}{entries: make(map[codexClientETagKey]codexClientETagEntry)}

func RecordCodexClientETag(apiKey *APIKey, account *Account, manifest *CodexModelsManifest) {
	scope, ok := newCodexClientETagScope(apiKey, account)
	if !ok || manifest == nil {
		return
	}
	key := scope.key
	projection := scope.projection()
	now := time.Now()
	codexClientETags.Lock()
	defer codexClientETags.Unlock()
	if manifest.upstreamETag == "" || manifest.ETag == "" || len(manifest.upstreamETag) > 256 || len(manifest.ETag) > 256 {
		delete(codexClientETags.entries, key)
		return
	}
	if len(codexClientETags.entries) >= 2048 {
		for k, entry := range codexClientETags.entries {
			if !now.Before(entry.expires) {
				delete(codexClientETags.entries, k)
			}
		}
		if _, exists := codexClientETags.entries[key]; !exists && len(codexClientETags.entries) >= 2048 {
			return
		}
	}
	codexClientETags.entries[key] = codexClientETagEntry{
		upstream: manifest.upstreamETag, served: manifest.ETag, expires: now.Add(10 * time.Minute),
		accountVersion: scope.accountVersion, projection: projection,
	}
}

type codexClientETagContextKey struct{}

func rewriteCodexClientMetadata(ctx context.Context, payload []byte) []byte {
	if gjson.GetBytes(payload, "type").String() != "codex.response.metadata" {
		return payload
	}
	scope, ok := ctx.Value(codexClientETagContextKey{}).(codexClientETagScope)
	if !ok {
		return payload
	}
	codexClientETags.Lock()
	entry := codexClientETags.entries[scope.key]
	codexClientETags.Unlock()
	if !time.Now().Before(entry.expires) || entry.accountVersion != scope.accountVersion || entry.projection != scope.projection() {
		return payload
	}
	normalize := func(value string) string {
		return strings.Trim(strings.TrimPrefix(strings.TrimSpace(value), "W/"), "\"")
	}
	headers := gjson.GetBytes(payload, "headers")
	headers.ForEach(func(name, value gjson.Result) bool {
		if !strings.EqualFold(name.String(), "x-models-etag") {
			return true
		}
		path := "headers." + name.String()
		if value.IsArray() {
			if value.Get("#").Int() != 1 {
				return false
			}
			value = value.Get("0")
			path += ".0"
		}
		if value.Type != gjson.String || normalize(value.String()) != normalize(entry.upstream) || value.String() == entry.served {
			return false
		}
		if updated, err := sjson.SetBytes(payload, path, entry.served); err == nil {
			payload = updated
		}
		return false
	})
	return payload
}
