package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
)

const (
	UpstreamBillingProbeExtraKey           = "upstream_billing_probe"
	UpstreamBillingGroupSyncExtraKey       = "upstream_billing_group_sync_enabled"
	UpstreamBillingProbeEnabledExtraKey    = "upstream_billing_probe_enabled"
	UpstreamBillingRateSyncEnabledExtraKey = "upstream_billing_rate_sync_enabled"
	// ManualUpstreamMultiplierExtraKey is used only when the upstream probe has
	// explicitly reported that the account does not support billing discovery.
	// It is an effective scheduling/guard value, not a conversion factor.
	ManualUpstreamMultiplierExtraKey = "manual_upstream_multiplier"
	// AdaptiveUpstreamMultiplierFactorExtraKey converts a provider-specific
	// declared billing unit into this account's effective upstream multiplier.
	// The effective value is shared by adaptive scheduling, group guards, admin
	// display, and opt-in account-rate synchronization. The raw probe snapshot is
	// retained unchanged for diagnostics and audit.
	AdaptiveUpstreamMultiplierFactorExtraKey = "adaptive_upstream_multiplier_factor"
	UpstreamBillingProbeMaxBatchSize         = 20

	upstreamBillingProbeDefaultIntervalSeconds = 5
	upstreamBillingProbeMinIntervalSeconds     = 1
	upstreamBillingProbeMaxIntervalSeconds     = 36000
	upstreamBillingProbeRequestTimeout         = 10 * time.Second
	upstreamBillingProbeMaxBodyBytes           = 64 * 1024
	upstreamBillingProbeConcurrency            = 16
	upstreamBillingProbeMaxBackoff             = 24 * time.Hour
	upstreamBillingProbeMinFailureBackoff      = 5 * time.Second
	upstreamBillingProbeUnsupportedDelayFactor = 8
	upstreamBillingProbeAccountRateScale       = 10000.0
	upstreamBillingRateSyncMaxMultiplier       = 100.0
	upstreamBillingProbeSettingsPollInterval   = 5 * time.Second
	upstreamBillingProbeLeaderLockKey          = "upstream:billing:probe:leader"
	adaptiveUpstreamMultiplierFactorMin        = 0.001
	adaptiveUpstreamMultiplierFactorMax        = 100.0
)

const (
	UpstreamBillingProbeStatusOK          = "ok"
	UpstreamBillingProbeStatusFailed      = "failed"
	UpstreamBillingProbeStatusUnsupported = "unsupported"
)

var (
	ErrUpstreamBillingProbeUnavailable = infraerrors.ServiceUnavailable(
		"UPSTREAM_BILLING_PROBE_UNAVAILABLE", "upstream billing probe is unavailable",
	)
	ErrUpstreamBillingProbeAccountInvalid = infraerrors.BadRequest(
		"UPSTREAM_BILLING_PROBE_ACCOUNT_INVALID", "account is not a supported API key account",
	)
	ErrUpstreamBillingProbeIdentityChanged = infraerrors.Conflict(
		"UPSTREAM_BILLING_PROBE_IDENTITY_CHANGED", "account identity changed during upstream billing probe; retry the probe",
	)
	ErrUpstreamBillingGuardRequiresAutoProbe = infraerrors.BadRequest(
		"UPSTREAM_BILLING_GUARD_REQUIRES_AUTO_PROBE", "enable account automatic billing probe before enabling the rate guard",
	)
	ErrUpstreamBillingGuardRequiresGroupLimit = infraerrors.BadRequest(
		"UPSTREAM_BILLING_GUARD_REQUIRES_GROUP_LIMIT", "upstream billing guard requires at least one bound supported-platform group with a configured limit",
	)
	ErrInvalidUpstreamBillingGuardGroupLimits = infraerrors.BadRequest(
		"INVALID_UPSTREAM_BILLING_GUARD_GROUP_LIMITS", "billing guard overrides must target bound supported-platform groups, tighten configured bounds, and keep the effective minimum below the maximum",
	)
	ErrUpstreamBillingProbeRequiredByGuard = infraerrors.Conflict(
		"UPSTREAM_BILLING_PROBE_REQUIRED_BY_GUARD", "disable the upstream billing guard before disabling automatic probe",
	)
	ErrInvalidUpstreamBillingProbeEnabled = infraerrors.BadRequest(
		"INVALID_UPSTREAM_BILLING_PROBE_ENABLED", "upstream_billing_probe_enabled must be a boolean",
	)
	ErrInvalidManualUpstreamMultiplier = infraerrors.BadRequest(
		"INVALID_MANUAL_UPSTREAM_MULTIPLIER", "manual_upstream_multiplier must be a finite number between 0.001 and 100 and is only available when upstream billing discovery is unsupported",
	)
	ErrUpstreamBillingRateSyncConflict = infraerrors.Conflict(
		"UPSTREAM_BILLING_RATE_SYNC_CONFLICT", "account rate multiplier cannot be changed while upstream billing rate sync is enabled",
	)
	ErrUpstreamBillingRateSyncBulkConflict = infraerrors.Conflict(
		"UPSTREAM_BILLING_RATE_SYNC_BULK_CONFLICT", "account rate multiplier cannot be changed in bulk while upstream billing rate sync is enabled",
	)
)

type UpstreamBillingProbeSettings struct {
	Enabled         bool `json:"enabled"`
	IntervalSeconds int  `json:"interval_seconds"`
}

type upstreamBillingProbeSettingsStorage struct {
	Enabled         bool `json:"enabled"`
	IntervalSeconds int  `json:"interval_seconds,omitempty"`
	IntervalMinutes int  `json:"interval_minutes,omitempty"`
}

type UpstreamBillingGuardSettings struct {
	Enabled bool `json:"enabled"`
}

type UpstreamBillingGuardResult struct {
	AccountID int64                         `json:"account_id"`
	Account   *Account                      `json:"account,omitempty"`
	Snapshot  *UpstreamBillingProbeSnapshot `json:"snapshot,omitempty"`
}

type UpstreamBillingProbeSnapshot struct {
	Status               string         `json:"status"`
	Data                 map[string]any `json:"data,omitempty"`
	ReceivedAt           *time.Time     `json:"received_at,omitempty"`
	FreshUntil           *time.Time     `json:"fresh_until,omitempty"`
	LastAttemptAt        time.Time      `json:"last_attempt_at"`
	NextProbeAt          time.Time      `json:"next_probe_at"`
	FailureCount         int            `json:"failure_count,omitempty"`
	HTTPStatus           int            `json:"http_status,omitempty"`
	LastError            string         `json:"last_error,omitempty"`
	SyncedRateMultiplier *float64       `json:"synced_rate_multiplier,omitempty"`
}

type UpstreamBillingProbeResult struct {
	AccountID int64                         `json:"account_id"`
	Snapshot  *UpstreamBillingProbeSnapshot `json:"snapshot,omitempty"`
	Error     string                        `json:"error,omitempty"`
}

type upstreamBillingProbeResponse struct {
	Object                  string   `json:"object"`
	SchemaVersion           int      `json:"schema_version"`
	BillingScope            string   `json:"billing_scope"`
	GroupRateMultiplier     *float64 `json:"group_rate_multiplier"`
	UserRateMultiplier      *float64 `json:"user_rate_multiplier"`
	ResolvedRateMultiplier  *float64 `json:"resolved_rate_multiplier"`
	PeakRateEnabled         *bool    `json:"peak_rate_enabled"`
	PeakStart               *string  `json:"peak_start"`
	PeakEnd                 *string  `json:"peak_end"`
	PeakRateMultiplier      *float64 `json:"peak_rate_multiplier"`
	AppliedPeakMultiplier   *float64 `json:"applied_peak_multiplier"`
	EffectiveRateMultiplier *float64 `json:"effective_rate_multiplier"`
	Timezone                *string  `json:"timezone"`
	ObservedAt              string   `json:"observed_at"`
}

type upstreamBillingProbeSnapshotWriter interface {
	UpdateUpstreamBillingProbeSnapshot(context.Context, *Account, *UpstreamBillingProbeSnapshot, *float64, *float64) (bool, error)
}

type upstreamBillingProbeEnabledWriter interface {
	UpdateUpstreamBillingProbeEnabled(context.Context, int64, bool) error
}

type upstreamBillingGuardWriter interface {
	UpdateUpstreamBillingGuard(context.Context, int64, bool) (*Account, bool, error)
}

type UpstreamBillingProbeService struct {
	accountRepo        AccountRepository
	accountTestService *AccountTestService
	settingService     *SettingService
	db                 *sql.DB
	parentCtx          context.Context
	parentCancel       context.CancelFunc
	wg                 sync.WaitGroup
	wakeCh             chan struct{}
	startMu            sync.Mutex
	started            bool
	stopped            bool
	cycleMu            sync.Mutex
	probeGroup         singleflight.Group
	probeSlots         chan struct{}
	groupPreviewSlots  chan struct{}
	now                func() time.Time
}

func NewUpstreamBillingProbeService(repo AccountRepository, tests *AccountTestService, settings *SettingService) *UpstreamBillingProbeService {
	ctx, cancel := context.WithCancel(context.Background())
	return &UpstreamBillingProbeService{
		accountRepo: repo, accountTestService: tests, settingService: settings,
		parentCtx: ctx, parentCancel: cancel, wakeCh: make(chan struct{}, 1),
		probeSlots:        make(chan struct{}, upstreamBillingProbeConcurrency),
		groupPreviewSlots: make(chan struct{}, upstreamBillingGroupPreviewConcurrency),
		now:               time.Now,
	}
}

func ProvideUpstreamBillingProbeService(repo AccountRepository, tests *AccountTestService, settings *SettingService, db *sql.DB) *UpstreamBillingProbeService {
	svc := NewUpstreamBillingProbeService(repo, tests, settings)
	svc.db = db
	svc.Start()
	return svc
}

func defaultUpstreamBillingProbeSettings() *UpstreamBillingProbeSettings {
	return &UpstreamBillingProbeSettings{Enabled: false, IntervalSeconds: upstreamBillingProbeDefaultIntervalSeconds}
}

func (s *SettingService) GetUpstreamBillingProbeSettings(ctx context.Context) (*UpstreamBillingProbeSettings, error) {
	defaults := defaultUpstreamBillingProbeSettings()
	if s == nil || s.settingRepo == nil {
		return defaults, nil
	}
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyUpstreamBillingProbeSettings)
	if err != nil {
		if errors.Is(err, ErrSettingNotFound) {
			return defaults, nil
		}
		return nil, fmt.Errorf("get upstream billing probe settings: %w", err)
	}
	if strings.TrimSpace(raw) == "" {
		return defaults, nil
	}
	var stored upstreamBillingProbeSettingsStorage
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return nil, fmt.Errorf("parse upstream billing probe settings: %w", err)
	}
	intervalSeconds := stored.IntervalSeconds
	if intervalSeconds == 0 && stored.IntervalMinutes > 0 {
		intervalSeconds = stored.IntervalMinutes * 60
	}
	if intervalSeconds == 0 {
		intervalSeconds = defaults.IntervalSeconds
	}
	if intervalSeconds < upstreamBillingProbeMinIntervalSeconds {
		intervalSeconds = upstreamBillingProbeMinIntervalSeconds
	}
	if intervalSeconds > upstreamBillingProbeMaxIntervalSeconds {
		intervalSeconds = upstreamBillingProbeMaxIntervalSeconds
	}
	return &UpstreamBillingProbeSettings{Enabled: stored.Enabled, IntervalSeconds: intervalSeconds}, nil
}

func (s *SettingService) SetUpstreamBillingProbeSettings(ctx context.Context, settings *UpstreamBillingProbeSettings) error {
	if s == nil || s.settingRepo == nil {
		return ErrUpstreamBillingProbeUnavailable
	}
	if settings == nil || settings.IntervalSeconds < upstreamBillingProbeMinIntervalSeconds || settings.IntervalSeconds > upstreamBillingProbeMaxIntervalSeconds {
		return infraerrors.BadRequest("INVALID_UPSTREAM_BILLING_PROBE_INTERVAL", "interval_seconds must be between 1 and 36000")
	}
	raw, err := json.Marshal(upstreamBillingProbeSettingsStorage{Enabled: settings.Enabled, IntervalSeconds: settings.IntervalSeconds})
	if err != nil {
		return err
	}
	return s.settingRepo.Set(ctx, SettingKeyUpstreamBillingProbeSettings, string(raw))
}

func (s *UpstreamBillingProbeService) Start() {
	if s == nil {
		return
	}
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.started || s.stopped {
		return
	}
	s.started = true
	s.wg.Add(1)
	go s.runLoop()
}

func (s *UpstreamBillingProbeService) Stop() {
	if s == nil {
		return
	}
	s.startMu.Lock()
	if s.stopped {
		s.startMu.Unlock()
		return
	}
	s.stopped = true
	s.parentCancel()
	s.startMu.Unlock()
	s.wg.Wait()
}

func (s *UpstreamBillingProbeService) runLoop() {
	defer s.wg.Done()
	nextProbeAt := time.Time{}
	for {
		settings, settingsErr := s.GetSettings(s.parentCtx)
		if settingsErr == nil && settings != nil && settings.Enabled {
			now := s.currentTime()
			if nextProbeAt.IsZero() || !now.Before(nextProbeAt) {
				_ = s.RunDue(s.parentCtx)
				nextProbeAt = s.currentTime().Add(time.Duration(settings.IntervalSeconds) * time.Second)
			}
		}

		wait := upstreamBillingProbeSettingsPollInterval
		if settingsErr == nil && settings != nil && settings.Enabled && !nextProbeAt.IsZero() {
			until := nextProbeAt.Sub(s.currentTime())
			if until <= 0 {
				continue
			}
			if until < wait {
				wait = until
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-s.parentCtx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return
		case <-timer.C:
		case <-s.wakeCh:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			nextProbeAt = time.Time{}
		}
	}
}

func (s *UpstreamBillingProbeService) signalWake() {
	if s == nil || s.wakeCh == nil {
		return
	}
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func (s *UpstreamBillingProbeService) RunDue(ctx context.Context) error {
	if s == nil || s.accountRepo == nil {
		return nil
	}
	s.cycleMu.Lock()
	defer s.cycleMu.Unlock()
	settings, err := s.GetSettings(ctx)
	if err != nil || !settings.Enabled {
		return err
	}
	release, acquired := tryAcquireDBAdvisoryLock(ctx, s.db, hashAdvisoryLockID(upstreamBillingProbeLeaderLockKey))
	if !acquired {
		return nil
	}
	defer release()
	accounts, err := s.accountRepo.FindByExtraField(ctx, UpstreamBillingProbeEnabledExtraKey, true)
	if err != nil {
		return err
	}
	now := s.currentTime()
	type dueProbe struct {
		accountID int64
		nextAt    time.Time
	}
	due := make([]dueProbe, 0, len(accounts))
	for i := range accounts {
		account := &accounts[i]
		if !isUpstreamBillingProbeAccount(account) || !account.IsActive() {
			continue
		}
		snapshot := decodeUpstreamBillingProbeSnapshot(account.Extra)
		nextProbeAt := normalizedUpstreamBillingProbeNextAt(snapshot, settings.IntervalSeconds)
		if snapshot == nil || nextProbeAt.IsZero() || !now.Before(nextProbeAt) {
			nextAt := time.Time{}
			if !nextProbeAt.IsZero() {
				nextAt = nextProbeAt
			}
			due = append(due, dueProbe{accountID: account.ID, nextAt: nextAt})
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if due[i].nextAt.Equal(due[j].nextAt) {
			return due[i].accountID < due[j].accountID
		}
		return due[i].nextAt.Before(due[j].nextAt)
	})
	jobs := make(chan int64)
	var group errgroup.Group
	workerCount := upstreamBillingProbeConcurrency
	if len(due) < workerCount {
		workerCount = len(due)
	}
	for i := 0; i < workerCount; i++ {
		group.Go(func() error {
			for id := range jobs {
				_, _ = s.probeScheduledAccount(ctx, id, settings.IntervalSeconds)
			}
			return nil
		})
	}
	group.Go(func() error {
		defer close(jobs)
		for _, item := range due {
			select {
			case jobs <- item.accountID:
			case <-ctx.Done():
				return nil
			}
		}
		return nil
	})
	return group.Wait()
}

func (s *UpstreamBillingProbeService) GetSettings(ctx context.Context) (*UpstreamBillingProbeSettings, error) {
	if s == nil || s.settingService == nil {
		return defaultUpstreamBillingProbeSettings(), nil
	}
	return s.settingService.GetUpstreamBillingProbeSettings(ctx)
}

func (s *UpstreamBillingProbeService) UpdateSettings(ctx context.Context, settings *UpstreamBillingProbeSettings) error {
	if s == nil || s.settingService == nil {
		return ErrUpstreamBillingProbeUnavailable
	}
	if err := s.settingService.SetUpstreamBillingProbeSettings(ctx, settings); err != nil {
		return err
	}
	s.signalWake()
	return nil
}

func (s *UpstreamBillingProbeService) SetAccountEnabled(ctx context.Context, id int64, enabled bool) error {
	if s == nil || s.accountRepo == nil {
		return ErrUpstreamBillingProbeUnavailable
	}
	account, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if !isUpstreamBillingProbeAccount(account) {
		return ErrUpstreamBillingProbeAccountInvalid
	}
	writer, ok := s.accountRepo.(upstreamBillingProbeEnabledWriter)
	if !ok {
		return ErrUpstreamBillingProbeUnavailable
	}
	if err := writer.UpdateUpstreamBillingProbeEnabled(ctx, id, enabled); err != nil {
		return err
	}
	s.signalWake()
	return nil
}

func (s *UpstreamBillingProbeService) UpdateGuard(ctx context.Context, id int64, settings UpstreamBillingGuardSettings) (*UpstreamBillingGuardResult, error) {
	if s == nil || s.accountRepo == nil {
		return nil, ErrUpstreamBillingProbeUnavailable
	}
	account, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !isUpstreamBillingProbeAccount(account) {
		return nil, ErrUpstreamBillingProbeAccountInvalid
	}
	if settings.Enabled && !account.HasUpstreamBillingGuardGroupLimit() {
		return nil, ErrUpstreamBillingGuardRequiresGroupLimit
	}
	autoProbeEnabled, _ := account.Extra[UpstreamBillingProbeEnabledExtraKey].(bool)
	if settings.Enabled && !autoProbeEnabled {
		enabledWriter, ok := s.accountRepo.(upstreamBillingProbeEnabledWriter)
		if !ok {
			return nil, ErrUpstreamBillingProbeUnavailable
		}
		if err := enabledWriter.UpdateUpstreamBillingProbeEnabled(ctx, id, true); err != nil {
			return nil, err
		}
		account, err = s.accountRepo.GetByID(ctx, id)
		if err != nil {
			return nil, err
		}
	}
	writer, ok := s.accountRepo.(upstreamBillingGuardWriter)
	if !ok {
		return nil, ErrUpstreamBillingProbeUnavailable
	}
	updated, _, err := writer.UpdateUpstreamBillingGuard(ctx, id, settings.Enabled)
	if err != nil {
		return nil, err
	}
	result := &UpstreamBillingGuardResult{AccountID: id, Account: updated}
	if settings.Enabled && updated.UpstreamBillingGuardObservedMultiplier == nil {
		snapshot, probeErr := s.ProbeAccount(ctx, id)
		if probeErr == nil {
			result.Snapshot = snapshot
			result.Account, _ = s.accountRepo.GetByID(ctx, id)
		}
	}
	return result, nil
}

func (s *UpstreamBillingProbeService) ProbeAccount(ctx context.Context, id int64) (*UpstreamBillingProbeSnapshot, error) {
	if s == nil || s.accountRepo == nil {
		return nil, ErrUpstreamBillingProbeUnavailable
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	value, err, _ := s.probeGroup.Do(strconv.FormatInt(id, 10), func() (any, error) {
		select {
		case s.probeSlots <- struct{}{}:
			defer func() { <-s.probeSlots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		account, loadErr := s.accountRepo.GetByID(ctx, id)
		if loadErr != nil {
			return nil, loadErr
		}
		if !isUpstreamBillingProbeAccount(account) {
			return nil, ErrUpstreamBillingProbeAccountInvalid
		}
		return s.probe(ctx, account, settings.IntervalSeconds)
	})
	if err != nil {
		return nil, err
	}
	snapshot, _ := value.(*UpstreamBillingProbeSnapshot)
	return snapshot, nil
}

func (s *UpstreamBillingProbeService) probeScheduledAccount(ctx context.Context, id int64, intervalSeconds int) (*UpstreamBillingProbeSnapshot, error) {
	value, err, _ := s.probeGroup.Do(strconv.FormatInt(id, 10), func() (any, error) {
		select {
		case s.probeSlots <- struct{}{}:
			defer func() { <-s.probeSlots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		account, loadErr := s.accountRepo.GetByID(ctx, id)
		if loadErr != nil {
			return nil, loadErr
		}
		enabled, _ := account.Extra[UpstreamBillingProbeEnabledExtraKey].(bool)
		if !enabled || !account.IsActive() || !isUpstreamBillingProbeAccount(account) {
			return nil, nil
		}
		if snapshot := decodeUpstreamBillingProbeSnapshot(account.Extra); snapshot != nil {
			if nextProbeAt := normalizedUpstreamBillingProbeNextAt(snapshot, intervalSeconds); !nextProbeAt.IsZero() && s.currentTime().Before(nextProbeAt) {
				return nil, nil
			}
		}
		return s.probe(ctx, account, intervalSeconds)
	})
	if err != nil || value == nil {
		return nil, err
	}
	snapshot, _ := value.(*UpstreamBillingProbeSnapshot)
	return snapshot, nil
}

func (s *UpstreamBillingProbeService) ProbeAccounts(ctx context.Context, ids []int64) []UpstreamBillingProbeResult {
	if len(ids) > UpstreamBillingProbeMaxBatchSize {
		ids = ids[:UpstreamBillingProbeMaxBatchSize]
	}
	out := make([]UpstreamBillingProbeResult, len(ids))
	var group errgroup.Group
	for i, id := range ids {
		i, id := i, id
		out[i].AccountID = id
		group.Go(func() error {
			snapshot, err := s.ProbeAccount(ctx, id)
			if err != nil {
				out[i].Error = safeProbeError(err)
			} else {
				out[i].Snapshot = snapshot
			}
			return nil
		})
	}
	_ = group.Wait()
	return out
}

type upstreamBillingReply struct {
	body   []byte
	status int
}

func (s *UpstreamBillingProbeService) fetchBilling(ctx context.Context, account *Account, includeGroup bool) (upstreamBillingReply, error) {
	var reply upstreamBillingReply
	if s.accountTestService == nil || s.accountTestService.httpUpstream == nil {
		return reply, errors.New("transport_unavailable")
	}
	apiKey := account.GetCredential("api_key")
	if apiKey == "" {
		return reply, errors.New("missing_api_key")
	}
	baseURL := account.GetCredential("base_url")
	if account.Platform == PlatformOpenAI {
		if baseURL == "" {
			baseURL = "https://api.openai.com"
		}
	} else if upstreamBillingProbeTargetIsOfficialAPI(baseURL) {
		// Official provider APIs do not expose the sub2api billing convention.
		// Avoid periodically sending a real API key to a guaranteed 404 path.
		return reply, errUpstreamBillingUnsupported
	}
	normalized, err := s.accountTestService.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return reply, errors.New("invalid_base_url")
	}
	proxyURL := ""
	if account.ProxyID != nil {
		if account.Proxy == nil || account.Proxy.ID != *account.ProxyID {
			return reply, ErrUpstreamBillingProbeIdentityChanged
		}
		proxyURL = account.Proxy.URL()
	}
	probeCtx, cancel := context.WithTimeout(ctx, upstreamBillingProbeRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, buildOpenAIEndpointURL(normalized, "/v1/sub2api/billing"), bytes.NewReader(nil))
	if err != nil {
		return reply, errors.New("request_build_failed")
	}
	if includeGroup {
		query := req.URL.Query()
		query.Set("include", "group")
		req.URL.RawQuery = query.Encode()
	}
	profile := HTTPUpstreamProfileDefault
	if includeGroup || account.Platform == PlatformOpenAI {
		profile = HTTPUpstreamProfileBillingProbe
	}
	reqCtx := WithHTTPUpstreamProfile(req.Context(), profile)
	req = req.WithContext(WithHTTPUpstreamRedirectsDisabled(reqCtx))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	account.ApplyHeaderOverrides(req.Header)
	var tlsProfile *tlsfingerprint.Profile
	if resolver := s.accountTestService.tlsFPProfileService; resolver != nil {
		tlsProfile = resolver.ResolveTLSProfile(account)
	}
	if includeGroup {
		if err := req.Context().Err(); err != nil {
			return reply, err
		}
	}
	resp, err := s.accountTestService.httpUpstream.DoWithTLS(req, proxyURL, account.ID, account.Concurrency, tlsProfile)
	if err != nil {
		return reply, errors.New("request_failed")
	}
	if resp == nil || resp.Body == nil {
		return reply, errors.New("empty_response")
	}
	defer func() { _ = resp.Body.Close() }()
	if includeGroup {
		if err := req.Context().Err(); err != nil {
			return reply, err
		}
	}
	reply.status = resp.StatusCode
	unsupported := resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed
	httpError := resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices
	var body []byte
	// Preview needs only the status for failures. Avoid waiting for error
	// bodies while preserving how periodic probes classify read failures.
	if !includeGroup || !httpError {
		var readErr error
		body, readErr = io.ReadAll(io.LimitReader(resp.Body, upstreamBillingProbeMaxBodyBytes+1))
		if readErr != nil || len(body) > upstreamBillingProbeMaxBodyBytes {
			return reply, errors.New("response_read_failed")
		}
	}
	if unsupported {
		return reply, errUpstreamBillingUnsupported
	}
	if httpError {
		return reply, errors.New("http_error")
	}
	reply.body = body
	return reply, nil
}

func (s *UpstreamBillingProbeService) probe(ctx context.Context, account *Account, intervalSeconds int) (*UpstreamBillingProbeSnapshot, error) {
	now := s.currentTime().UTC()
	reply, err := s.fetchBilling(ctx, account, false)
	if errors.Is(err, ErrUpstreamBillingProbeIdentityChanged) {
		return nil, err
	}
	if err != nil {
		return s.persistFailure(ctx, account, intervalSeconds, now, reply.status, err.Error())
	}
	data, err := parseUpstreamBillingProbeResponse(reply.body)
	if err != nil {
		return s.persistFailure(ctx, account, intervalSeconds, now, reply.status, "invalid_response")
	}
	observedMultiplier, ok := billingMultiplierFromProbeData(data)
	if !ok {
		return s.persistFailure(ctx, account, intervalSeconds, now, reply.status, "invalid_response")
	}
	receivedAt := now
	freshWindow := 3 * time.Duration(intervalSeconds) * time.Second
	if freshWindow < time.Minute {
		freshWindow = time.Minute
	}
	freshUntil := now.Add(freshWindow)
	snapshot := &UpstreamBillingProbeSnapshot{
		Status: "ok", Data: data, ReceivedAt: &receivedAt, FreshUntil: &freshUntil,
		LastAttemptAt: now, NextProbeAt: now.Add(time.Duration(intervalSeconds) * time.Second), HTTPStatus: reply.status,
	}
	var syncRate *float64
	previousRate := account.BillingRateMultiplier()
	if upstreamBillingRateSyncEnabled(account) {
		if value, valid := upstreamBillingProbeSyncRate(data, accountAdaptiveUpstreamMultiplierFactor(account)); valid {
			syncRate = &value
			snapshot.SyncedRateMultiplier = &value
		} else {
			declared, _ := resolveAccountExtraNumber(data, "resolved_rate_multiplier")
			slog.Warn("upstream_billing_rate_sync_rejected",
				"source", "upstream_billing_probe",
				"account_id", account.ID,
				"declared_resolved_rate_multiplier", declared,
				"max_rate_multiplier", upstreamBillingRateSyncMaxMultiplier,
				"current_rate_multiplier", previousRate,
			)
		}
	}
	if err := s.updateSnapshot(ctx, account, snapshot, &observedMultiplier, syncRate); err != nil {
		return nil, err
	}
	if syncRate != nil {
		slog.Info("upstream_billing_rate_sync_applied",
			"source", "upstream_billing_probe",
			"account_id", account.ID,
			"old_rate_multiplier", previousRate,
			"new_rate_multiplier", *syncRate,
		)
	}
	s.syncUpstreamBillingGroup(ctx, account, snapshot)
	return snapshot, nil
}

func (s *UpstreamBillingProbeService) persistFailure(ctx context.Context, account *Account, intervalSeconds int, now time.Time, statusCode int, reason string) (*UpstreamBillingProbeSnapshot, error) {
	previous := decodeUpstreamBillingProbeSnapshot(account.Extra)
	failureCount := 1
	if previous != nil {
		failureCount = previous.FailureCount + 1
	}
	status := "failed"
	if reason == "unsupported" {
		status = "unsupported"
	}
	snapshot := &UpstreamBillingProbeSnapshot{
		Status: status, LastAttemptAt: now, NextProbeAt: now.Add(nextUpstreamBillingProbeDelayForStatus(intervalSeconds, failureCount, status)),
		FailureCount: failureCount, HTTPStatus: statusCode, LastError: reason,
	}
	if previous != nil {
		snapshot.Data, snapshot.ReceivedAt, snapshot.FreshUntil = previous.Data, previous.ReceivedAt, previous.FreshUntil
	}
	if err := s.updateSnapshot(ctx, account, snapshot, nil, nil); err != nil {
		return nil, err
	}
	return snapshot, nil
}

func (s *UpstreamBillingProbeService) updateSnapshot(ctx context.Context, account *Account, snapshot *UpstreamBillingProbeSnapshot, observedMultiplier, syncRate *float64) error {
	writer, ok := s.accountRepo.(upstreamBillingProbeSnapshotWriter)
	if !ok {
		return ErrUpstreamBillingProbeUnavailable
	}
	_, err := writer.UpdateUpstreamBillingProbeSnapshot(ctx, account, snapshot, observedMultiplier, syncRate)
	return err
}

func billingMultiplierFromProbeData(data map[string]any) (float64, bool) {
	if data == nil {
		return 0, false
	}
	value, ok := data["effective_rate_multiplier"].(float64)
	return value, ok && value >= 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}

func accountUpstreamBillingProbeUnsupported(account *Account) bool {
	if account == nil {
		return false
	}
	snapshot := decodeUpstreamBillingProbeSnapshot(account.Extra)
	return snapshot != nil && snapshot.Status == UpstreamBillingProbeStatusUnsupported
}

// accountManualUpstreamMultiplier returns a manually supplied effective value
// only for accounts whose upstream has explicitly reported unsupported billing
// discovery. Supported accounts must remain on the automatic probe path.
func accountManualUpstreamMultiplier(account *Account) (float64, bool) {
	if !accountUpstreamBillingProbeUnsupported(account) {
		return 0, false
	}
	value, ok := resolveAccountExtraNumber(account.Extra, ManualUpstreamMultiplierExtraKey)
	if !ok || value < 0 || value > adaptiveUpstreamMultiplierFactorMax || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	return value, true
}

// ManualUpstreamMultiplier returns the active manual value for API/UI
// consumers without exposing the internal source-status check.
func ManualUpstreamMultiplier(account *Account) (float64, bool) {
	return accountManualUpstreamMultiplier(account)
}

func accountAdaptiveUpstreamMultiplierFactor(account *Account) float64 {
	if account == nil {
		return 1
	}
	factor, ok := resolveAccountExtraNumber(account.Extra, AdaptiveUpstreamMultiplierFactorExtraKey)
	if !ok || factor < adaptiveUpstreamMultiplierFactorMin || factor > adaptiveUpstreamMultiplierFactorMax || math.IsNaN(factor) || math.IsInf(factor, 0) {
		return 1
	}
	return factor
}

func upstreamBillingProbeSyncRate(data map[string]any, factor float64) (float64, bool) {
	value, ok := resolveAccountExtraNumber(data, "resolved_rate_multiplier")
	if !ok || math.IsNaN(value) || math.IsInf(value, 0) ||
		factor < adaptiveUpstreamMultiplierFactorMin || factor > adaptiveUpstreamMultiplierFactorMax || math.IsNaN(factor) || math.IsInf(factor, 0) {
		return 0, false
	}
	// Always derive the synchronized rate from the raw probe payload. The
	// account's existing RateMultiplier may already contain a previously
	// synchronized value and must never be multiplied again.
	rounded := math.Round(value*factor*upstreamBillingProbeAccountRateScale) / upstreamBillingProbeAccountRateScale
	if rounded <= 0 || rounded > upstreamBillingRateSyncMaxMultiplier {
		return 0, false
	}
	return rounded, true
}

// UpstreamBillingProbeSyncRateForAccount resolves the system-managed account
// rate from the retained raw probe snapshot and the account's current
// conversion factor. Keeping this derivation in one place prevents admin edits
// from applying the factor to an already-synchronized RateMultiplier.
func UpstreamBillingProbeSyncRateForAccount(account *Account) (float64, bool) {
	if account == nil {
		return 0, false
	}
	snapshot := decodeUpstreamBillingProbeSnapshot(account.Extra)
	if snapshot == nil {
		return 0, false
	}
	return upstreamBillingProbeSyncRate(snapshot.Data, accountAdaptiveUpstreamMultiplierFactor(account))
}

func parseUpstreamBillingProbeResponse(body []byte) (map[string]any, error) {
	var response upstreamBillingProbeResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	if response.Object != "sub2api.key_billing" || response.SchemaVersion != 1 || response.BillingScope != "token" ||
		response.GroupRateMultiplier == nil || response.ResolvedRateMultiplier == nil || response.PeakRateEnabled == nil || response.EffectiveRateMultiplier == nil {
		return nil, errors.New("unexpected billing response schema")
	}
	for _, value := range []*float64{response.GroupRateMultiplier, response.ResolvedRateMultiplier, response.UserRateMultiplier, response.EffectiveRateMultiplier} {
		if value != nil && (*value < 0 || math.IsNaN(*value) || math.IsInf(*value, 0)) {
			return nil, errors.New("invalid billing multiplier")
		}
	}
	expectedResolved := *response.GroupRateMultiplier
	if response.UserRateMultiplier != nil {
		expectedResolved = *response.UserRateMultiplier
	}
	if !equalBillingMultiplier(*response.ResolvedRateMultiplier, expectedResolved) {
		return nil, errors.New("inconsistent resolved billing multiplier")
	}
	observedAt, err := time.Parse(time.RFC3339Nano, response.ObservedAt)
	if err != nil || observedAt.IsZero() {
		return nil, errors.New("invalid observed_at")
	}
	data := map[string]any{
		"object": response.Object, "schema_version": response.SchemaVersion, "billing_scope": response.BillingScope,
		"group_rate_multiplier": *response.GroupRateMultiplier, "resolved_rate_multiplier": *response.ResolvedRateMultiplier,
		"peak_rate_enabled": *response.PeakRateEnabled, "effective_rate_multiplier": *response.EffectiveRateMultiplier,
		"observed_at": observedAt.UTC().Format(time.RFC3339Nano),
	}
	if response.UserRateMultiplier != nil {
		data["user_rate_multiplier"] = *response.UserRateMultiplier
	}
	appliedPeak := 1.0
	if *response.PeakRateEnabled {
		if response.PeakStart == nil || response.PeakEnd == nil || response.PeakRateMultiplier == nil || response.AppliedPeakMultiplier == nil || response.Timezone == nil ||
			strings.TrimSpace(*response.PeakStart) == "" || strings.TrimSpace(*response.PeakEnd) == "" || strings.TrimSpace(*response.Timezone) == "" ||
			*response.PeakRateMultiplier < 0 || *response.AppliedPeakMultiplier < 0 ||
			math.IsNaN(*response.PeakRateMultiplier) || math.IsInf(*response.PeakRateMultiplier, 0) ||
			math.IsNaN(*response.AppliedPeakMultiplier) || math.IsInf(*response.AppliedPeakMultiplier, 0) {
			return nil, errors.New("incomplete peak billing response")
		}
		appliedPeak = *response.AppliedPeakMultiplier
		startMinute, startOK := parseMinutes(*response.PeakStart)
		endMinute, endOK := parseMinutes(*response.PeakEnd)
		location, locationErr := time.LoadLocation(*response.Timezone)
		if !startOK || !endOK || startMinute >= endMinute || locationErr != nil {
			return nil, errors.New("invalid peak billing response")
		}
		local := observedAt.In(location)
		expectedPeak := 1.0
		minute := local.Hour()*60 + local.Minute()
		if minute >= startMinute && minute < endMinute {
			expectedPeak = *response.PeakRateMultiplier
		}
		if !equalBillingMultiplier(appliedPeak, expectedPeak) {
			return nil, errors.New("inconsistent applied peak multiplier")
		}
		data["peak_start"], data["peak_end"], data["peak_rate_multiplier"] = *response.PeakStart, *response.PeakEnd, *response.PeakRateMultiplier
		data["applied_peak_multiplier"], data["timezone"] = appliedPeak, *response.Timezone
	}
	if !equalBillingMultiplier(*response.EffectiveRateMultiplier, *response.ResolvedRateMultiplier*appliedPeak) {
		return nil, errors.New("inconsistent effective billing multiplier")
	}
	return data, nil
}

func equalBillingMultiplier(left, right float64) bool {
	scale := math.Max(1, math.Max(math.Abs(left), math.Abs(right)))
	return !math.IsNaN(left) && !math.IsNaN(right) && !math.IsInf(left, 0) && !math.IsInf(right, 0) && math.Abs(left-right) <= 1e-9*scale
}

func decodeUpstreamBillingProbeSnapshot(extra map[string]any) *UpstreamBillingProbeSnapshot {
	if extra == nil {
		return nil
	}
	raw, err := json.Marshal(extra[UpstreamBillingProbeExtraKey])
	if err != nil || string(raw) == "null" {
		return nil
	}
	var snapshot UpstreamBillingProbeSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil || snapshot.Status == "" {
		return nil
	}
	return &snapshot
}

func nextUpstreamBillingProbeDelay(intervalSeconds, _ int) time.Duration {
	delay := time.Duration(intervalSeconds) * time.Second
	if delay < upstreamBillingProbeMinFailureBackoff {
		delay = upstreamBillingProbeMinFailureBackoff
	}
	// Failure count is diagnostic only. Automatic probing always follows the
	// configured interval so transient upstream errors recover without manual
	// intervention.
	if delay > upstreamBillingProbeMaxBackoff {
		return upstreamBillingProbeMaxBackoff
	}
	return delay
}

func nextUpstreamBillingProbeDelayForStatus(intervalSeconds, failureCount int, status string) time.Duration {
	delay := nextUpstreamBillingProbeDelay(intervalSeconds, failureCount)
	if status == "unsupported" && delay < upstreamBillingProbeMaxBackoff {
		delay *= upstreamBillingProbeUnsupportedDelayFactor
		if delay > upstreamBillingProbeMaxBackoff {
			return upstreamBillingProbeMaxBackoff
		}
	}
	return delay
}

func normalizedUpstreamBillingProbeNextAt(snapshot *UpstreamBillingProbeSnapshot, intervalSeconds int) time.Time {
	if snapshot == nil {
		return time.Time{}
	}
	nextProbeAt := snapshot.NextProbeAt
	if snapshot.Status != "ok" && !snapshot.LastAttemptAt.IsZero() {
		nextProbeAt = snapshot.LastAttemptAt.Add(nextUpstreamBillingProbeDelayForStatus(intervalSeconds, snapshot.FailureCount, snapshot.Status))
	}
	return nextProbeAt
}

// IsUpstreamBillingProbeIdentity is the single eligibility predicate for the
// key-scoped /v1/sub2api/billing convention. OAuth and service credentials do
// not expose a static API key and must never enter this path.
func IsUpstreamBillingProbeIdentity(platform, accountType string) bool {
	switch platform {
	case PlatformOpenAI, PlatformAnthropic, PlatformGemini, PlatformGrok, PlatformAntigravity, PlatformKimi, PlatformZhipu, PlatformDeepSeek, PlatformMiniMax, PlatformOpenCodeGo, PlatformTypeSafe:
		return accountType == AccountTypeAPIKey
	default:
		return false
	}
}

func isUpstreamBillingProbeAccount(account *Account) bool {
	return account != nil && IsUpstreamBillingProbeIdentity(account.Platform, account.Type)
}

var upstreamBillingProbeOfficialAPIDomains = []string{
	"anthropic.com",
	"googleapis.com",
	"x.ai",
	"grok.com",
	"minimaxi.com",
	"minimax.io",
	"openai.com",
	"ollama.com",
	"bigmodel.cn",
	"deepseek.com",
	"opencode.ai",
	"typesafe.ai",
}

func upstreamBillingRateSyncEnabled(account *Account) bool {
	if account == nil || account.Extra == nil || !account.IsUpstreamBillingProbeEnabled() {
		return false
	}
	enabled, ok := account.Extra[UpstreamBillingRateSyncEnabledExtraKey].(bool)
	return ok && enabled
}

func upstreamBillingProbeTargetIsOfficialAPI(baseURL string) bool {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return true
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if host == "" {
		return true
	}
	for _, domain := range upstreamBillingProbeOfficialAPIDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func (s *UpstreamBillingProbeService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func safeProbeError(err error) string {
	if errors.Is(err, ErrUpstreamBillingProbeAccountInvalid) {
		return ErrUpstreamBillingProbeAccountInvalid.Error()
	}
	if errors.Is(err, ErrUpstreamBillingProbeUnavailable) {
		return ErrUpstreamBillingProbeUnavailable.Error()
	}
	if errors.Is(err, ErrUpstreamBillingProbeIdentityChanged) {
		return ErrUpstreamBillingProbeIdentityChanged.Error()
	}
	return "probe_failed"
}
