package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCodexAutoResetCreditClaimSurvivesUnknownOutcome(t *testing.T) {
	repo := newInMemoryIdempotencyRepo()
	expiry := time.Now().Add(time.Hour)
	require.True(t, claimOpenAICodexAutoResetCredit(context.Background(), repo, "same-credit", expiry))
	require.False(t, claimOpenAICodexAutoResetCredit(context.Background(), repo, "same-credit", expiry))
	row, err := repo.GetByScopeAndKeyHash(context.Background(), openAICodexAutoResetCreditScope, HashIdempotencyKey("same-credit"))
	require.NoError(t, err)
	require.Equal(t, expiry, *row.LockedUntil)
	require.True(t, row.ExpiresAt.After(expiry))
	require.True(t, claimOpenAICodexAutoResetCredit(context.Background(), repo, "different-credit", expiry))
}

func TestCodexAutoResetRequiresFreshSelectedWindowAndExactCount(t *testing.T) {
	staleHeaders := make(http.Header)
	staleHeaders.Set("x-codex-primary-window-minutes", "300")
	staleHeaders.Set("x-codex-primary-used-percent", "100")
	fresh := []byte(`{"rate_limit":{"primary_window":{"limit_window_seconds":604800,"used_percent":100},"secondary_window":{"limit_window_seconds":18000,"used_percent":20}},"rate_limit_reset_credits":{"available_count":2}}`)
	headers := openAICodexAutoResetUsageHeaders(fresh, staleHeaders)
	svc := &OpenAIGatewayService{}
	require.False(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeShort, headers))
	require.True(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeLong, headers))
	require.True(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeBoth, headers))
	require.False(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeBoth, staleHeaders, headers))
	require.True(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeBoth, headers, headers))
	invalid := staleHeaders.Clone()
	invalid.Set("x-codex-primary-used-percent", "+Inf")
	require.False(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeBoth, invalid))
	require.Equal(t, 2, openAICodexAutoResetAvailable(fresh))
	require.Equal(t, -1, openAICodexAutoResetAvailable([]byte(`{"rate_limit_reset_credits":{}}`)))
	require.Equal(t, -1, openAICodexAutoResetAvailable([]byte(`{"resetCreditsAvailable":"2"}`)))
}

func TestCodexAutoResetUsageAccountIdentity(t *testing.T) {
	require.True(t, openAICodexAutoResetUsageMatchesAccount([]byte(`{}`), "expected"))
	require.True(t, openAICodexAutoResetUsageMatchesAccount([]byte(`{"account_id":"expected"}`), "expected"))
	require.False(t, openAICodexAutoResetUsageMatchesAccount([]byte(`{"account_id":"other"}`), "expected"))
	require.False(t, openAICodexAutoResetUsageMatchesAccount([]byte(`{"account_id":123}`), "expected"))
}

func TestCodexAutoResetRequiresUnambiguousWindowDuration(t *testing.T) {
	svc := &OpenAIGatewayService{}
	for _, tc := range []struct {
		name      string
		primary   string
		secondary string
	}{
		{name: "missing duration"},
		{name: "unrelated windows", primary: "60", secondary: "1440"},
		{name: "duplicate duration", primary: "300", secondary: "300"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := make(http.Header)
			headers.Set("x-codex-primary-used-percent", "100")
			headers.Set("x-codex-secondary-used-percent", "100")
			headers.Set("x-codex-primary-window-minutes", tc.primary)
			headers.Set("x-codex-secondary-window-minutes", tc.secondary)
			require.False(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeBoth, headers))
		})
	}

	for _, body := range []string{
		`{"rate_limit":{"primary_window":{"limit_window_seconds":18001,"used_percent":100}}}`,
		`{"rate_limit":{"primary_window":{"limit_window_seconds":18000,"used_percent":100},"secondary_window":{"limit_window_seconds":18000}}}`,
	} {
		headers := openAICodexAutoResetUsageHeaders([]byte(body), nil)
		require.False(t, svc.isOpenAICodexAutoResetEligible(openAICodexAutoResetModeBoth, headers), body)
	}
}

func TestCodexAutoResetRejectsExpiredAccountWithAutoPause(t *testing.T) {
	expired := time.Now().Add(-time.Minute)
	account := &Account{
		ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive,
		Schedulable: true, Credentials: map[string]any{"chatgpt_account_id": "provider"},
	}
	fresh := *account
	fresh.ExpiresAt = &expired
	fresh.AutoPauseOnExpired = true
	require.False(t, openAICodexAutoResetAccountMatches(account, &fresh, "provider"))
	fresh.AutoPauseOnExpired = false
	require.True(t, openAICodexAutoResetAccountMatches(account, &fresh, "provider"))
	fresh.ID++
	require.False(t, openAICodexAutoResetAccountMatches(account, &fresh, "provider"))
}
