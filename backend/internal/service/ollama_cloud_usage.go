package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	OllamaCloudUsageSessionExtraKey           = "ollama_cloud_usage_session"
	OllamaCloudUsageAutoRefreshExtraKey       = "ollama_cloud_usage_auto_refresh"
	OllamaCloudUsageSnapshotExtraKey          = "ollama_cloud_usage_snapshot"
	OllamaCloudUsageRateLimitRecoveryExtraKey = "ollama_cloud_usage_rate_limit_recovery_enabled"
	SettingKeyOllamaCloudUsageSettings        = "ollama_cloud_usage_settings"
	ollamaCloudSettingsURL                    = "https://ollama.com/settings"
	ollamaCloudMaxBodyBytes                   = 512 * 1024
	ollamaCloudMaxRefreshEntries              = 4096
	ollamaCloudDefaultIntervalMinutes         = 60
	ollamaCloudDefaultDebounceMinutes         = 1
	ollamaCloudMinIntervalMinutes             = 15
	ollamaCloudMaxIntervalMinutes             = 1440
	ollamaCloudMinDebounceMinutes             = 1
	ollamaCloudMaxDebounceMinutes             = 60
	OllamaCloudUsageMinFetchInterval          = 15 * time.Minute
	ollamaCloudUsageMaxPerCycle               = 20
	ollamaCloudUsageWorkers                   = 4
)

var (
	ErrOllamaCloudUsageUnavailable        = infraerrors.ServiceUnavailable("OLLAMA_CLOUD_USAGE_UNAVAILABLE", "Ollama Cloud usage is unavailable")
	ErrOllamaCloudUsageAccountInvalid     = infraerrors.BadRequest("OLLAMA_CLOUD_USAGE_ACCOUNT_INVALID", "account must use an API key with an official Ollama Cloud endpoint")
	ErrOllamaCloudUsageSessionRequired    = infraerrors.BadRequest("OLLAMA_CLOUD_USAGE_SESSION_REQUIRED", "an Ollama web session must be configured first")
	ErrOllamaCloudUsageEncryptionKey      = infraerrors.BadRequest("OLLAMA_CLOUD_USAGE_ENCRYPTION_KEY_NOT_CONFIGURED", "a fixed TOTP_ENCRYPTION_KEY is required")
	ErrOllamaCloudUsageRefreshRateLimited = infraerrors.TooManyRequests("OLLAMA_CLOUD_USAGE_REFRESH_RATE_LIMITED", "manual Ollama Cloud refresh is limited to once every 30 seconds")
)

type OllamaCloudUsageSettings struct {
	Enabled         bool `json:"enabled"`
	IntervalMinutes int  `json:"interval_minutes"`
	DebounceMinutes int  `json:"debounce_minutes"`
}
type OllamaCloudUsageWindow struct {
	UsedPercent float64    `json:"used_percent"`
	ResetText   string     `json:"reset_text,omitempty"`
	ResetAt     *time.Time `json:"reset_at,omitempty"`
}
type OllamaCloudUsageModel struct {
	Model    string `json:"model"`
	Window   string `json:"window"`
	Requests int64  `json:"requests"`
}
type OllamaCloudUsageData struct {
	Mode             string                  `json:"mode,omitempty"`
	BalanceUSD       *float64                `json:"balance_usd,omitempty"`
	MonthlyCreditUSD *float64                `json:"monthly_credit_usd,omitempty"`
	Plan             string                  `json:"plan,omitempty"`
	FiveHour         *OllamaCloudUsageWindow `json:"five_hour,omitempty"`
	SevenDay         *OllamaCloudUsageWindow `json:"seven_day,omitempty"`
	Models           []OllamaCloudUsageModel `json:"models,omitempty"`
}
type OllamaCloudUsageSnapshot struct {
	Status        string                `json:"status"`
	Data          *OllamaCloudUsageData `json:"data,omitempty"`
	FetchedAt     *time.Time            `json:"fetched_at,omitempty"`
	LastAttemptAt time.Time             `json:"last_attempt_at"`
	NextRefreshAt time.Time             `json:"next_refresh_at"`
	FailureCount  int                   `json:"failure_count,omitempty"`
	HTTPStatus    int                   `json:"http_status,omitempty"`
	LastError     string                `json:"last_error,omitempty"`
}
type OllamaCloudUsageState struct {
	AccountID                int64                     `json:"account_id"`
	Eligible                 bool                      `json:"eligible"`
	Configured               bool                      `json:"configured"`
	AutoRefreshEnabled       bool                      `json:"auto_refresh_enabled"`
	RateLimitRecoveryEnabled bool                      `json:"rate_limit_recovery_enabled"`
	EncryptionKeyConfigured  bool                      `json:"encryption_key_configured"`
	Snapshot                 *OllamaCloudUsageSnapshot `json:"snapshot,omitempty"`
}

type ollamaCloudUsageRepository interface {
	UpdateExtra(context.Context, int64, map[string]any) error
	BulkUpdate(context.Context, []int64, AccountBulkUpdate) (int64, error)
}

type ollamaCloudUsageDueRepository interface {
	ListDueOllamaCloudUsageAccounts(context.Context, time.Time, time.Duration, time.Duration, int) ([]Account, error)
}

func isOllamaCloudUsagePlatform(platform string) bool {
	switch platform {
	case PlatformOpenAI, PlatformAnthropic, PlatformKimi, PlatformZhipu, PlatformDeepseek, PlatformMiniMax, PlatformOllamaCloud:
		return true
	default:
		return false
	}
}

// IsOllamaCloudUsageAccount is intentionally strict: it never changes gateway routing eligibility.
func IsOllamaCloudUsageAccount(a *Account) bool {
	if a == nil || a.Type != AccountTypeAPIKey || !isOllamaCloudUsagePlatform(a.Platform) {
		return false
	}
	base, _ := a.Credentials["base_url"].(string)
	if a.Platform == PlatformOllamaCloud {
		base = a.additionalProviderBaseURL(APIProtocolChatCompletions)
		if additionalProviderOfficialHost(a.Platform, base) == "" {
			return false
		}
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	return strings.EqualFold(base, "https://ollama.com") || strings.EqualFold(base, "https://ollama.com/v1")
}

type OllamaCloudUsageService struct {
	accountRepo             AccountRepository
	httpUpstream            HTTPUpstream
	settingService          *SettingService
	encryptor               SecretEncryptor
	encryptionKeyConfigured bool
	ctx                     context.Context
	cancel                  context.CancelFunc
	wg                      sync.WaitGroup
	refreshMu               sync.Mutex
	refreshAt               map[int64]time.Time
	stopped                 bool
	probeMu                 sync.Mutex
	probeQueue              []ollamaCloudUsageProbeRequest
	probeWake               chan struct{}
	probeInFlight           map[int64]bool
}

func NewOllamaCloudUsageService(repo AccountRepository, upstream HTTPUpstream, settings *SettingService, encryptor SecretEncryptor, keyConfigured bool) *OllamaCloudUsageService {
	ctx, cancel := context.WithCancel(context.Background())
	s := &OllamaCloudUsageService{accountRepo: repo, httpUpstream: upstream, settingService: settings, encryptor: encryptor, encryptionKeyConfigured: keyConfigured, ctx: ctx, cancel: cancel, refreshAt: make(map[int64]time.Time), probeWake: make(chan struct{}, 1)}
	s.wg.Add(1 + ollamaCloudUsageWorkers)
	go s.run()
	for range ollamaCloudUsageWorkers {
		go s.runProbeLoop()
	}
	return s
}

func ProvideOllamaCloudUsageService(repo AccountRepository, upstream HTTPUpstream, settings *SettingService, encryptor SecretEncryptor, cfg *config.Config, rateLimit *RateLimitService) *OllamaCloudUsageService {
	configured := cfg != nil && cfg.Totp.EncryptionKeyConfigured
	svc := NewOllamaCloudUsageService(repo, upstream, settings, encryptor, configured)
	rateLimit.SetOllamaCloudUsageProbeScheduler(svc)
	return svc
}

func (s *OllamaCloudUsageService) Stop() {
	if s == nil {
		return
	}
	s.refreshMu.Lock()
	if !s.stopped {
		s.stopped = true
		s.cancel()
	}
	s.refreshMu.Unlock()
	s.wg.Wait()
}

type ollamaCloudUsageProbeRequest struct {
	accountID   int64
	onExhausted func(context.Context, time.Time)
}

// ScheduleOllamaCloudUsageRateLimitProbe is intentionally asynchronous. A model
// 429 must never wait for the settings page or a database write.
func (s *OllamaCloudUsageService) ScheduleOllamaCloudUsageRateLimitProbe(accountID int64, cb func(context.Context, time.Time)) bool {
	if s == nil || accountID <= 0 || cb == nil {
		return false
	}
	s.refreshMu.Lock()
	stopped := s.stopped
	s.refreshMu.Unlock()
	if stopped {
		return false
	}
	s.probeMu.Lock()
	defer s.probeMu.Unlock()
	if s.probeInFlight[accountID] {
		return false
	}
	if len(s.probeQueue) >= 256 {
		return false
	}
	for i := range s.probeQueue {
		if s.probeQueue[i].accountID == accountID {
			s.probeQueue[i].onExhausted = cb
			return true
		}
	}
	s.probeQueue = append(s.probeQueue, ollamaCloudUsageProbeRequest{accountID: accountID, onExhausted: cb})
	select {
	case s.probeWake <- struct{}{}:
	default:
	}
	return true
}

func (s *OllamaCloudUsageService) runProbeLoop() {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.probeWake:
		}
		for {
			if s.ctx.Err() != nil {
				return
			}
			s.probeMu.Lock()
			if len(s.probeQueue) == 0 {
				s.probeMu.Unlock()
				break
			}
			req := s.probeQueue[0]
			s.probeQueue = s.probeQueue[1:]
			if s.probeInFlight == nil {
				s.probeInFlight = make(map[int64]bool)
			}
			s.probeInFlight[req.accountID] = true
			if len(s.probeQueue) > 0 {
				select {
				case s.probeWake <- struct{}{}:
				default:
				}
			}
			s.probeMu.Unlock()
			probeCtx, cancel := context.WithTimeout(s.ctx, 45*time.Second)
			account, err := s.accountRepo.GetByID(probeCtx, req.accountID)
			if err == nil && account != nil && ollamaCloudRateLimitRecoveryEnabled(account) && ollamaCloudConfigured(account) {
				// A recovery probe must not update Extra before its callback:
				// doing so invalidates the account-generation CAS it protects.
				snapshot, refreshErr := s.fetchAccountUsage(probeCtx, req.accountID, 1, false)
				if refreshErr == nil {
					now := time.Now().UTC()
					if resetAt, ok := ollamaCloudUsageExhaustionResetAt(snapshot, now, now.Add(-2*time.Minute)); ok {
						req.onExhausted(probeCtx, resetAt)
					}
				}
			}
			cancel()
			s.probeMu.Lock()
			delete(s.probeInFlight, req.accountID)
			s.probeMu.Unlock()
		}
	}
}

func (s *OllamaCloudUsageService) run() {
	defer s.wg.Done()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			_ = s.RunDue(s.ctx)
		}
	}
}

func (s *OllamaCloudUsageService) GetSettings(ctx context.Context) (*OllamaCloudUsageSettings, error) {
	defaults := &OllamaCloudUsageSettings{IntervalMinutes: ollamaCloudDefaultIntervalMinutes, DebounceMinutes: ollamaCloudDefaultDebounceMinutes}
	if s == nil || s.settingService == nil {
		return defaults, nil
	}
	raw, err := s.settingService.settingRepo.GetValue(ctx, SettingKeyOllamaCloudUsageSettings)
	if err != nil {
		if errors.Is(err, ErrSettingNotFound) {
			return defaults, nil
		}
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return defaults, nil
	}
	if err := json.Unmarshal([]byte(raw), defaults); err != nil {
		return nil, err
	}
	if defaults.IntervalMinutes < ollamaCloudMinIntervalMinutes {
		defaults.IntervalMinutes = ollamaCloudMinIntervalMinutes
	}
	if defaults.IntervalMinutes > ollamaCloudMaxIntervalMinutes {
		defaults.IntervalMinutes = ollamaCloudMaxIntervalMinutes
	}
	if defaults.DebounceMinutes < ollamaCloudMinDebounceMinutes {
		defaults.DebounceMinutes = ollamaCloudDefaultDebounceMinutes
	}
	if defaults.DebounceMinutes > ollamaCloudMaxDebounceMinutes {
		defaults.DebounceMinutes = ollamaCloudMaxDebounceMinutes
	}
	if defaults.DebounceMinutes >= defaults.IntervalMinutes {
		defaults.DebounceMinutes = ollamaCloudDefaultDebounceMinutes
	}
	return defaults, nil
}
func (s *OllamaCloudUsageService) UpdateSettings(ctx context.Context, v *OllamaCloudUsageSettings) error {
	if s == nil || s.settingService == nil || v == nil {
		return ErrOllamaCloudUsageUnavailable
	}
	if v.DebounceMinutes == 0 {
		v.DebounceMinutes = ollamaCloudDefaultDebounceMinutes
	}
	if v.IntervalMinutes < ollamaCloudMinIntervalMinutes || v.IntervalMinutes > ollamaCloudMaxIntervalMinutes {
		return infraerrors.BadRequest("INVALID_OLLAMA_CLOUD_USAGE_INTERVAL", "interval_minutes must be between 15 and 1440")
	}
	if v.DebounceMinutes < ollamaCloudMinDebounceMinutes || v.DebounceMinutes > ollamaCloudMaxDebounceMinutes {
		return infraerrors.BadRequest("INVALID_OLLAMA_CLOUD_USAGE_DEBOUNCE", "debounce_minutes must be between 1 and 60")
	}
	if v.DebounceMinutes >= v.IntervalMinutes {
		return infraerrors.BadRequest("INVALID_OLLAMA_CLOUD_USAGE_DEBOUNCE", "debounce_minutes must be less than interval_minutes")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.settingService.settingRepo.Set(ctx, SettingKeyOllamaCloudUsageSettings, string(b))
}

func (s *OllamaCloudUsageService) GetState(ctx context.Context, id int64) (*OllamaCloudUsageState, error) {
	a, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return ollamaCloudState(a, s.encryptionKeyConfigured), nil
}

func (s *OllamaCloudUsageService) SaveSession(ctx context.Context, id int64, raw string) (*OllamaCloudUsageState, error) {
	if !s.encryptionKeyConfigured || s.encryptor == nil {
		return nil, ErrOllamaCloudUsageEncryptionKey
	}
	a, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !IsOllamaCloudUsageAccount(a) {
		return nil, ErrOllamaCloudUsageAccountInvalid
	}
	cookie, err := normalizeOllamaCloudCookie(raw)
	if err != nil {
		return nil, infraerrors.BadRequest("INVALID_OLLAMA_CLOUD_USAGE_SESSION", err.Error())
	}
	ciphertext, err := s.encryptor.Encrypt(cookie)
	if err != nil {
		return nil, err
	}
	if err = s.accountRepo.UpdateExtra(ctx, id, map[string]any{OllamaCloudUsageSessionExtraKey: ciphertext, OllamaCloudUsageAutoRefreshExtraKey: true}); err != nil {
		return nil, err
	}
	return s.GetState(ctx, id)
}
func (s *OllamaCloudUsageService) DeleteSession(ctx context.Context, id int64) (*OllamaCloudUsageState, error) {
	a, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !IsOllamaCloudUsageAccount(a) {
		return nil, ErrOllamaCloudUsageAccountInvalid
	}
	_, err = s.accountRepo.BulkUpdate(ctx, []int64{id}, AccountBulkUpdate{ExtraRemoveKeys: []string{OllamaCloudUsageSessionExtraKey, OllamaCloudUsageAutoRefreshExtraKey, OllamaCloudUsageSnapshotExtraKey, OllamaCloudUsageRateLimitRecoveryExtraKey}})
	if err != nil {
		return nil, err
	}
	return s.GetState(ctx, id)
}
func (s *OllamaCloudUsageService) SetAutoRefresh(ctx context.Context, id int64, enabled bool, recovery ...*bool) (*OllamaCloudUsageState, error) {
	a, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !IsOllamaCloudUsageAccount(a) {
		return nil, ErrOllamaCloudUsageAccountInvalid
	}
	recoveryEnabled := len(recovery) > 0 && recovery[0] != nil && *recovery[0]
	if (enabled || recoveryEnabled) && !ollamaCloudConfigured(a) {
		return nil, ErrOllamaCloudUsageSessionRequired
	}
	updates := map[string]any{OllamaCloudUsageAutoRefreshExtraKey: enabled}
	if len(recovery) > 0 && recovery[0] != nil {
		updates[OllamaCloudUsageRateLimitRecoveryExtraKey] = *recovery[0]
	}
	if err = s.accountRepo.UpdateExtra(ctx, id, updates); err != nil {
		return nil, err
	}
	return s.GetState(ctx, id)
}

func (s *OllamaCloudUsageService) Refresh(ctx context.Context, id int64) (*OllamaCloudUsageState, error) {
	s.refreshMu.Lock()
	if id <= 0 {
		s.refreshMu.Unlock()
		return nil, ErrOllamaCloudUsageAccountInvalid
	}
	if at := s.refreshAt[id]; !at.IsZero() && time.Since(at) < 30*time.Second {
		s.refreshMu.Unlock()
		return nil, ErrOllamaCloudUsageRefreshRateLimited
	}
	if len(s.refreshAt) >= ollamaCloudMaxRefreshEntries {
		var oldestID int64
		var oldest time.Time
		for candidateID, candidateAt := range s.refreshAt {
			if oldestID == 0 || candidateAt.Before(oldest) {
				oldestID = candidateID
				oldest = candidateAt
			}
		}
		if oldestID != 0 {
			delete(s.refreshAt, oldestID)
		}
	}
	s.refreshAt[id] = time.Now()
	s.refreshMu.Unlock()
	if _, err := s.refreshAccount(ctx, id, 60); err != nil {
		return nil, err
	}
	return s.GetState(ctx, id)
}

func (s *OllamaCloudUsageService) RunDue(ctx context.Context) error {
	settings, err := s.GetSettings(ctx)
	if err != nil || !settings.Enabled {
		return err
	}
	dueRepo, ok := s.accountRepo.(ollamaCloudUsageDueRepository)
	if !ok {
		return errors.New("Ollama Cloud due-query repository is unavailable")
	}
	now := time.Now().UTC()
	debounce := time.Duration(settings.DebounceMinutes) * time.Minute
	maxWait := time.Duration(settings.IntervalMinutes) * time.Minute
	candidates, err := dueRepo.ListDueOllamaCloudUsageAccounts(ctx, now, debounce, maxWait, ollamaCloudUsageMaxPerCycle)
	if err != nil {
		return err
	}
	jobs := make(chan Account, len(candidates))
	for i := range candidates {
		candidate := candidates[i]
		if dueAt, due := ollamaCloudUsageAutoRefreshDueAt(now, &candidate, debounce, maxWait); due && !now.Before(dueAt) {
			jobs <- candidate
		}
	}
	close(jobs)
	workerCount := ollamaCloudUsageWorkers
	if workerCount > len(jobs) {
		workerCount = len(jobs)
	}
	var wg sync.WaitGroup
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for account := range jobs {
				if ctx.Err() != nil {
					return
				}
				_, _ = s.refreshAccount(ctx, account.ID, settings.IntervalMinutes)
			}
		}()
	}
	wg.Wait()
	return nil
}

func (s *OllamaCloudUsageService) refreshAccount(ctx context.Context, id int64, interval int) (*OllamaCloudUsageSnapshot, error) {
	return s.fetchAccountUsage(ctx, id, interval, true)
}

func (s *OllamaCloudUsageService) fetchAccountUsage(ctx context.Context, id int64, interval int, persist bool) (*OllamaCloudUsageSnapshot, error) {
	if s == nil || !s.encryptionKeyConfigured || s.encryptor == nil {
		return nil, ErrOllamaCloudUsageEncryptionKey
	}
	a, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !IsOllamaCloudUsageAccount(a) {
		return nil, ErrOllamaCloudUsageAccountInvalid
	}
	enc, _ := a.Extra[OllamaCloudUsageSessionExtraKey].(string)
	if enc == "" {
		return nil, ErrOllamaCloudUsageSessionRequired
	}
	cookie, err := s.encryptor.Decrypt(enc)
	if err != nil {
		return nil, ErrOllamaCloudUsageUnavailable
	}
	cookie, err = normalizeOllamaCloudCookie(cookie)
	if err != nil {
		return nil, ErrOllamaCloudUsageUnavailable
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	reqCtx = WithHTTPUpstreamRedirectsDisabled(reqCtx)
	req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, ollamaCloudSettingsURL, nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Cookie", cookie)
	req.Header.Set("User-Agent", "sub2api-ollama-usage/1")
	proxy := ""
	if a.Proxy != nil {
		proxy = a.Proxy.URL()
	}
	resp, err := s.httpUpstream.Do(req, proxy, a.ID, a.Concurrency)
	now := time.Now().UTC()
	snap := &OllamaCloudUsageSnapshot{LastAttemptAt: now, NextRefreshAt: now.Add(time.Duration(interval) * time.Minute)}
	if err != nil || resp == nil {
		if err == nil {
			err = ErrOllamaCloudUsageUnavailable
		}
		snap.Status = "failed"
		snap.LastError = "request_failed"
		if persist {
			_ = s.accountRepo.UpdateExtra(ctx, id, map[string]any{OllamaCloudUsageSnapshotExtraKey: snap})
		}
		return snap, err
	}
	defer resp.Body.Close()
	snap.HTTPStatus = resp.StatusCode
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, ollamaCloudMaxBodyBytes+1))
	if readErr != nil || len(body) > ollamaCloudMaxBodyBytes {
		snap.Status = "failed"
		snap.LastError = "response_too_large"
	} else if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		snap.Status = "unauthorized"
		snap.LastError = "unauthorized"
	} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snap.Status = "failed"
		snap.LastError = "http_error"
	} else {
		data := parseOllamaCloudUsageHTML(string(body))
		if a.GetCredential("account_mode") == "ollama_credits" && data.BalanceUSD == nil {
			snap.Status = "failed"
			snap.LastError = "balance_unavailable"
		} else {
			if a.GetCredential("account_mode") == "ollama_credits" {
				data.Mode = "ollama_credits"
				data.FiveHour, data.SevenDay = nil, nil
				if credit, ok := cnParseF64(a.Credentials["monthly_credit_usd"]); ok && credit > 0 && validOllamaAmount(credit) {
					data.MonthlyCreditUSD = &credit
				}
			} else {
				data.BalanceUSD = nil
			}
			snap.Status = "ok"
			snap.Data = data
			snap.FetchedAt = &now
		}
	}
	if persist {
		_ = s.accountRepo.UpdateExtra(ctx, id, map[string]any{OllamaCloudUsageSnapshotExtraKey: snap})
	}
	if snap.Status != "ok" {
		return snap, ErrOllamaCloudUsageUnavailable
	}
	return snap, nil
}

func ollamaCloudState(a *Account, keyConfigured bool) *OllamaCloudUsageState {
	st := &OllamaCloudUsageState{EncryptionKeyConfigured: keyConfigured}
	if a == nil {
		return st
	}
	st.AccountID = a.ID
	st.Eligible = IsOllamaCloudUsageAccount(a)
	st.Configured = ollamaCloudConfigured(a)
	st.AutoRefreshEnabled = ollamaCloudAutoRefresh(a)
	st.RateLimitRecoveryEnabled = ollamaCloudRateLimitRecoveryEnabled(a)
	if raw, ok := a.Extra[OllamaCloudUsageSnapshotExtraKey]; ok {
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &st.Snapshot)
	}
	return st
}
func ollamaCloudConfigured(a *Account) bool {
	if a == nil || a.Extra == nil {
		return false
	}
	v, ok := a.Extra[OllamaCloudUsageSessionExtraKey].(string)
	return ok && v != ""
}
func ollamaCloudAutoRefresh(a *Account) bool {
	if a == nil || a.Extra == nil {
		return false
	}
	v, _ := a.Extra[OllamaCloudUsageAutoRefreshExtraKey].(bool)
	return v
}

func ollamaCloudRateLimitRecoveryEnabled(a *Account) bool {
	if a == nil || a.Extra == nil || a.GetCredential("account_mode") == "ollama_credits" {
		return false
	}
	v, _ := a.Extra[OllamaCloudUsageRateLimitRecoveryExtraKey].(bool)
	return v
}
func ollamaCloudDue(a *Account) bool {
	if a == nil || !ollamaCloudConfigured(a) || !ollamaCloudAutoRefresh(a) {
		return false
	}
	var snap OllamaCloudUsageSnapshot
	b, _ := json.Marshal(a.Extra[OllamaCloudUsageSnapshotExtraKey])
	if json.Unmarshal(b, &snap) != nil || snap.NextRefreshAt.IsZero() {
		return true
	}
	return !time.Now().Before(snap.NextRefreshAt)
}

func ollamaCloudUsageAutoRefreshDueAt(now time.Time, account *Account, debounce, maxWait time.Duration) (time.Time, bool) {
	if account == nil || !account.IsActive() || !IsOllamaCloudUsageAccount(account) || !ollamaCloudConfigured(account) || !ollamaCloudAutoRefresh(account) {
		return time.Time{}, false
	}
	if debounce <= 0 {
		debounce = time.Minute
	}
	if maxWait <= 0 {
		maxWait = time.Hour
	}
	var snapshot OllamaCloudUsageSnapshot
	raw, exists := account.Extra[OllamaCloudUsageSnapshotExtraKey]
	encoded, err := json.Marshal(raw)
	if !exists || err != nil || json.Unmarshal(encoded, &snapshot) != nil || snapshot.Status == "" {
		return time.Time{}, true
	}
	minTime := func(left, right time.Time) time.Time {
		if left.Before(right) {
			return left
		}
		return right
	}
	switch snapshot.Status {
	case "ok":
		if snapshot.FetchedAt == nil || snapshot.FetchedAt.IsZero() {
			return time.Time{}, true
		}
		fetchedAt := snapshot.FetchedAt.UTC()
		if account.LastUsedAt == nil || !account.LastUsedAt.After(fetchedAt) {
			return time.Time{}, false
		}
		dueAt := minTime(account.LastUsedAt.UTC().Add(debounce), fetchedAt.Add(maxWait))
		if floor := fetchedAt.Add(OllamaCloudUsageMinFetchInterval); dueAt.Before(floor) {
			dueAt = floor
		}
		return dueAt, true
	case "failed", "unauthorized":
		if snapshot.LastAttemptAt.IsZero() {
			return time.Time{}, true
		}
		lastAttempt := snapshot.LastAttemptAt.UTC()
		if account.LastUsedAt == nil || !account.LastUsedAt.After(lastAttempt) {
			return time.Time{}, false
		}
		dueAt := minTime(account.LastUsedAt.UTC().Add(debounce), lastAttempt.Add(maxWait))
		if !snapshot.NextRefreshAt.IsZero() && snapshot.NextRefreshAt.UTC().After(dueAt) {
			dueAt = snapshot.NextRefreshAt.UTC()
		}
		return dueAt, true
	default:
		return time.Time{}, true
	}
}

var ollamaCookiePair = regexp.MustCompile(`^[^=;\s]+=[^;\r\n]+(?:;\s*[^=;\s]+=[^;\r\n]+)*$`)

func normalizeOllamaCloudCookie(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 16*1024 || strings.ContainsAny(raw, "\r\n") || !ollamaCookiePair.MatchString(raw) {
		return "", fmt.Errorf("session must be a Cookie header containing name=value pairs")
	}
	if strings.Contains(strings.ToLower(raw), "expires=") || strings.Contains(strings.ToLower(raw), "path=") {
		return "", fmt.Errorf("paste a Cookie header, not Set-Cookie")
	}
	return raw, nil
}

// Match the first percentage after the usage label. The lazy prefix is
// important for decimal values such as 12.5%; a greedy prefix would backtrack
// to the final digit and report 5 instead.
var ollamaPercentRE = regexp.MustCompile(`(?i)(?:usage|used|utilization)[^%]{0,80}?(\d{1,3}(?:\.\d+)?)%`)
var ollamaResetRE = regexp.MustCompile(`(?i)resets?\s+in\s+([0-9]+(?:\.[0-9]+)?)\s*(minutes?|mins?|hours?|hrs?|days?)`)

func parseOllamaCloudUsageHTML(raw string) *OllamaCloudUsageData {
	d := &OllamaCloudUsageData{}
	lower := strings.ToLower(raw)
	if i := strings.Index(lower, "plan"); i >= 0 {
		d.Plan = strings.TrimSpace(strings.Split(strings.TrimSpace(raw[i+4:]), "<")[0])
	}
	matches := ollamaPercentRE.FindAllStringSubmatch(raw, -1)
	// Only a labeled window may supply a recovery time. Independently matching
	// percentage/reset lists can attach the weekly reset to the session window.
	d.FiveHour, d.SevenDay, d.BalanceUSD = parseOllamaUsageFields(raw)
	if d.FiveHour != nil || d.SevenDay != nil {
		return d
	}
	// Keep legacy display support, but never use unlabeled values for recovery.
	for _, m := range matches {
		p, _ := strconv.ParseFloat(m[1], 64)
		if d.FiveHour == nil {
			window := &OllamaCloudUsageWindow{UsedPercent: p}
			d.FiveHour = window
		} else if d.SevenDay == nil {
			window := &OllamaCloudUsageWindow{UsedPercent: p}
			d.SevenDay = window
		}
	}
	return d
}
