package service

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type openAIWSMessageLimit struct {
	bytes   int64
	version time.Time
	until   time.Time
}

type openAIWSMessageLimits struct {
	mu      sync.RWMutex
	entries map[int64]openAIWSMessageLimit
}

func (m *openAIWSMessageLimits) record(account *Account, headers http.Header, now time.Time) {
	if account == nil || account.ID <= 0 || !account.IsOpenAIOAuthLike() {
		return
	}
	limit, err := strconv.ParseInt(strings.TrimSpace(headers.Get(OpenAIWSMaxMessageBytesHeader)), 10, 64)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil || limit <= 0 || limit > 1<<30 {
		delete(m.entries, account.ID)
		return
	}
	if m.entries == nil {
		m.entries = make(map[int64]openAIWSMessageLimit)
	}
	if _, found := m.entries[account.ID]; !found && len(m.entries) >= 1024 {
		var oldestID int64
		var earliest time.Time
		for id, entry := range m.entries {
			if oldestID == 0 || entry.until.Before(earliest) {
				oldestID, earliest = id, entry.until
			}
		}
		delete(m.entries, oldestID)
	}
	m.entries[account.ID] = openAIWSMessageLimit{bytes: limit, version: account.UpdatedAt, until: now.Add(time.Hour)}
}

func (m *openAIWSMessageLimits) get(account *Account, now time.Time) int64 {
	m.mu.RLock()
	entry := m.entries[account.ID]
	m.mu.RUnlock()
	if !entry.version.Equal(account.UpdatedAt) || !now.Before(entry.until) {
		return 0
	}
	return entry.bytes
}
