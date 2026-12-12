package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const openAICodexAutoResetCreditScope = "openai_codex_auto_reset_credit"

func (s *OpenAIGatewayService) tryAutoConsumeOpenAICodexResetCredit(ctx context.Context, account *Account, headers http.Header, _ []byte) bool {
	if s == nil || s.accountRepo == nil || !account.IsOpenAIOAuthLike() || account.IsShadow() || IsOpenAIHealthProbeRequestContext(ctx) {
		return false
	}
	if !s.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeFromExtra(account.Extra), headers) {
		return false
	}
	coordinator := DefaultIdempotencyCoordinator()
	if coordinator == nil || coordinator.repo == nil {
		return false
	}
	providerAccountID, err := openAIWhamChatGPTAccountID(account)
	if err != nil {
		return false
	}
	if _, loaded := s.openaiCodexAutoResetInFlight.LoadOrStore(account.ID, struct{}{}); loaded {
		return false
	}
	defer s.openaiCodexAutoResetInFlight.Delete(account.ID)
	if until, ok := s.openaiCodexAutoResetCooldownUntil.Load(account.ID); ok && time.Now().Before(until.(time.Time)) {
		return false
	}

	resetCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	fresh, err := s.accountRepo.GetByID(resetCtx, account.ID)
	if err != nil || !openAICodexAutoResetAccountMatches(account, fresh, providerAccountID) ||
		!s.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeFromExtra(fresh.Extra), headers) {
		return false
	}
	account = fresh
	s.openaiCodexAutoResetCooldownUntil.Store(account.ID, time.Now().Add(30*time.Second))
	usage, usageHeaders, err := s.readOpenAICodexResetResource(resetCtx, account, openAIWhamUsageURL)
	if err != nil {
		return false
	}
	if !openAICodexAutoResetUsageMatchesAccount(usage, providerAccountID) {
		return false
	}
	count := openAICodexAutoResetAvailable(usage)
	if count <= 0 || !s.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeFromExtra(account.Extra), usageHeaders) {
		return false
	}
	details, _, err := s.readOpenAICodexResetResource(resetCtx, account, openAIWhamResetCreditDetailsURL)
	if err != nil {
		return false
	}
	credits, err := parseOpenAIRateLimitResetCreditDetails(details)
	if err != nil {
		return false
	}
	now := time.Now()
	creditID := earliestOpenAIManualResetCredit(credits, count, now)
	if creditID == "" {
		return false
	}
	fresh, err = s.accountRepo.GetByID(resetCtx, account.ID)
	if err != nil || !openAICodexAutoResetAccountMatches(account, fresh, providerAccountID) {
		return false
	}
	mode := openAICodexAutoResetModeFromExtra(fresh.Extra)
	if !s.isOpenAICodexAutoResetEligible(mode, headers, usageHeaders) {
		return false
	}
	var expiresAt time.Time
	for _, credit := range credits {
		if credit.id == creditID {
			expiresAt, _ = time.Parse(time.RFC3339, credit.ExpiresAt)
			break
		}
	}
	if !expiresAt.After(time.Now()) {
		return false
	}

	// A durable claim is acquired before the POST and cannot be reclaimed by
	// another replica. A timeout or crash leaves the exact credit fenced.
	redeemID := uuid.NewSHA1(uuid.NameSpaceURL, []byte(openAIWhamConsumeURL+"\x00"+providerAccountID+"\x00"+creditID)).String()
	if !claimOpenAICodexAutoResetCredit(resetCtx, coordinator.repo, redeemID, expiresAt) {
		return false
	}
	payload, _ := json.Marshal(map[string]string{"redeem_request_id": redeemID, "credit_id": creditID})
	resp, err := s.doOpenAIWhamRequest(resetCtx, fresh, http.MethodPost, openAIWhamConsumeURL, bytes.NewReader(payload))
	if err != nil {
		slog.Warn("openai_codex_auto_reset_consume_unconfirmed", "account_id", account.ID)
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		slog.Warn("openai_codex_auto_reset_consume_status_failed", "account_id", account.ID, "status", resp.StatusCode)
		return false
	}

	s.openaiCodexAutoResetCooldownUntil.Store(account.ID, time.Now().Add(time.Minute))
	if body, _, err := s.readOpenAICodexResetResource(resetCtx, fresh, openAIWhamUsageURL); err == nil &&
		openAICodexAutoResetAvailable(body) >= 0 && openAICodexAutoResetUsageMatchesAccount(body, providerAccountID) {
		updates, _, _ := extractOpenAICodexResetCreditUpdates(body, time.Now())
		// The admin setting can change while the claim is in progress.
		delete(updates, "codex_auto_reset_mode")
		if err := s.accountRepo.UpdateExtra(resetCtx, account.ID, updates); err != nil {
			slog.Warn("openai_codex_auto_reset_update_extra_failed", "account_id", account.ID)
		}
	}
	return true
}

func openAICodexAutoResetUsageMatchesAccount(body []byte, providerAccountID string) bool {
	id := gjson.GetBytes(body, "account_id")
	return !id.Exists() || id.Type == gjson.String && (id.String() == "" || id.String() == providerAccountID)
}

func openAICodexAutoResetAccountMatches(previous, current *Account, providerAccountID string) bool {
	if current == nil || current.ID != previous.ID || current.Type != previous.Type || current.IsShadow() || !current.IsActive() || !current.Schedulable {
		return false
	}
	// A quota cooldown can be the reason for redemption. Honor credential
	// expiration independently of the runtime scheduling cooldowns.
	if current.AutoPauseOnExpired && current.ExpiresAt != nil && !time.Now().Before(*current.ExpiresAt) {
		return false
	}
	currentProviderID, err := openAIWhamChatGPTAccountID(current)
	return err == nil && currentProviderID == providerAccountID &&
		current.GetChatGPTUserID() == previous.GetChatGPTUserID()
}

func claimOpenAICodexAutoResetCredit(ctx context.Context, repo IdempotencyRepository, redeemID string, expiresAt time.Time) bool {
	key := HashIdempotencyKey(redeemID)
	owner, err := repo.CreateProcessing(ctx, &IdempotencyRecord{
		Scope: openAICodexAutoResetCreditScope, IdempotencyKeyHash: key, RequestFingerprint: key,
		Status: IdempotencyStatusProcessing, LockedUntil: &expiresAt, ExpiresAt: expiresAt.Add(24 * time.Hour),
	})
	return err == nil && owner
}

// Missing or invalid counts cannot authorize an automatic redemption.
func openAICodexAutoResetAvailable(body []byte) int {
	for _, path := range []string{"rate_limit_reset_credits.available_count", "resetCreditsAvailable", "reset_credits_available"} {
		value := gjson.GetBytes(body, path)
		if value.Exists() {
			if value.Type == gjson.Number && value.Num >= 0 && value.Num <= math.MaxInt32 && math.Trunc(value.Num) == value.Num {
				return int(value.Num)
			}
			return -1
		}
	}
	return -1
}

func (s *OpenAIGatewayService) readOpenAICodexResetResource(ctx context.Context, account *Account, endpoint string) ([]byte, http.Header, error) {
	resp, err := s.doOpenAIWhamRequest(ctx, account, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readOpenAIWhamJSON(resp)
	if err != nil {
		return nil, nil, err
	}
	if endpoint != openAIWhamUsageURL {
		return body, nil, nil
	}
	return body, openAICodexAutoResetUsageHeaders(body, resp.Header), nil
}

func readOpenAIWhamJSON(resp *http.Response) ([]byte, error) {
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, errInvalidOpenAIWhamResponse
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(body) > 1<<20 || !gjson.ValidBytes(body) {
		return nil, errInvalidOpenAIWhamResponse
	}
	return body, nil
}

var errInvalidOpenAIWhamResponse = errors.New("invalid OpenAI quota response")

func openAICodexAutoResetUsageHeaders(body []byte, headers http.Header) http.Header {
	if !gjson.GetBytes(body, "rate_limit").IsObject() {
		return headers
	}
	normalized := make(http.Header)
	for _, name := range []string{"primary", "secondary"} {
		window := gjson.GetBytes(body, "rate_limit."+name+"_window")
		used, seconds := window.Get("used_percent"), window.Get("limit_window_seconds")
		if seconds.Type != gjson.Number || (seconds.Num != 5*60*60 && seconds.Num != 7*24*60*60) {
			continue
		}
		normalized.Set("x-codex-"+name+"-window-minutes", strconv.FormatInt(seconds.Int()/60, 10))
		if used.Type == gjson.Number {
			normalized.Set("x-codex-"+name+"-used-percent", used.Raw)
		}
	}
	return normalized
}
