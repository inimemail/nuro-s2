package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/tidwall/gjson"
)

const (
	clinePassRateLimitKey     = "cline:pass"
	clineCreditsRateLimitKey  = "cline:credits"
	commandCodeWalletLimitKey = "command_code:wallet"
)

func additionalProviderProbeFlightKey(key string, account *Account) string {
	if !IsAdditionalAPIKeyProvider(account.Platform) {
		return key
	}
	identity, err := json.Marshal([]any{account.Platform, account.Credentials, account.ProxyID})
	if err != nil {
		return fmt.Sprintf("%s:%p", key, account)
	}
	return fmt.Sprintf("%s:%x", key, sha256.Sum256(identity))
}

func clineWalletKey(model string) string {
	model = strings.ToLower(strings.TrimSpace(model))
	switch {
	case model == "", strings.HasPrefix(model, "cline-free/"):
		return ""
	case strings.HasPrefix(model, "cline-pass/"):
		return clinePassRateLimitKey
	default:
		return clineCreditsRateLimitKey
	}
}

func (a *Account) additionalProviderOfficialHost() string {
	if a.Platform == PlatformCommandCode {
		if mode := strings.TrimSpace(a.GetCredential("api_protocol")); isNativeProviderProtocol(mode) {
			return additionalProviderOfficialHost(a.Platform, a.additionalProviderBaseURL(mode))
		}
		for _, protocol := range []string{APIProtocolChatCompletions, APIProtocolAnthropic, APIProtocolResponses} {
			if additionalProviderOfficialHost(a.Platform, a.additionalProviderBaseURL(protocol)) == "" {
				return ""
			}
		}
	}
	return additionalProviderOfficialHost(a.Platform, a.GetOpenAIBaseURL())
}

func additionalProviderOfficialHost(platform, baseURL string) string {
	host := "api.commandcode.ai"
	if platform == PlatformCline {
		host = "api.cline.bot"
	} else if platform == PlatformOllamaCloud {
		host = "ollama.com"
	}
	target, err := url.Parse(baseURL)
	if err != nil || target.Scheme != "https" || target.User != nil ||
		!strings.EqualFold(target.Hostname(), host) || (target.Port() != "" && target.Port() != "443") {
		return ""
	}
	return host
}

type additionalProviderHTTPError struct {
	status int
}

func (e additionalProviderHTTPError) Error() string {
	return fmt.Sprintf("Provider probe returned HTTP %d", e.status)
}

type additionalProviderProbe struct {
	cfg      *config.Config
	upstream HTTPUpstream
	account  *Account
	proxy    string
}

func (p additionalProviderProbe) get(ctx context.Context, path string) (gjson.Result, int, error) {
	host := p.account.additionalProviderOfficialHost()
	key := p.account.additionalProviderAPIKey()
	if host == "" || key == "" {
		return gjson.Result{}, 0, fmt.Errorf("provider probes require an API key configured for the official HTTPS endpoint")
	}
	target, err := cnValidateProbeURL(p.cfg, "https://"+host+path)
	if err != nil {
		return gjson.Result{}, 0, err
	}
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), http.MethodGet, target, nil)
	if err != nil {
		return gjson.Result{}, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	resp, err := p.upstream.Do(req, p.proxy, p.account.ID, max(p.account.Concurrency, 1))
	if err != nil {
		return gjson.Result{}, 0, fmt.Errorf("provider probe request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, cnQuotaMaxBodyBytes+1))
	if err != nil || len(body) > cnQuotaMaxBodyBytes {
		return gjson.Result{}, resp.StatusCode, fmt.Errorf("invalid provider probe response body")
	}
	result := gjson.ParseBytes(body)
	if resp.StatusCode != http.StatusOK {
		return result, resp.StatusCode, additionalProviderHTTPError{status: resp.StatusCode}
	}
	if !gjson.ValidBytes(body) || !result.IsObject() {
		return gjson.Result{}, resp.StatusCode, fmt.Errorf("invalid provider probe response")
	}
	if p.account.Platform == PlatformCline {
		if result.Get("success").Type != gjson.True || !result.Get("data").IsObject() {
			return gjson.Result{}, resp.StatusCode, fmt.Errorf("invalid Cline response envelope")
		}
		result = result.Get("data")
	}
	return result, resp.StatusCode, nil
}

func additionalProviderNonnegative(value gjson.Result) (float64, bool) {
	number, ok := cnParseF64(value.Value())
	return number, value.Exists() && ok && number >= 0 && !math.IsNaN(number) && !math.IsInf(number, 0)
}

func (p additionalProviderProbe) clineBalance(ctx context.Context) (float64, error) {
	me, _, err := p.get(ctx, "/api/v1/users/me")
	if err != nil {
		return 0, err
	}
	userID := strings.TrimSpace(me.Get("id").String())
	if userID == "" || userID == "." || userID == ".." {
		return 0, fmt.Errorf("Cline response did not contain a valid user ID")
	}
	data, _, err := p.get(ctx, "/api/v1/users/"+url.PathEscape(userID)+"/balance")
	if err != nil {
		return 0, err
	}
	balance, ok := additionalProviderNonnegative(data.Get("balance"))
	if !ok {
		return 0, fmt.Errorf("Cline returned an invalid balance")
	}
	return balance / 1e6, nil
}

func (p additionalProviderProbe) clineWindows(ctx context.Context) ([]CNQuotaTier, bool, error) {
	data, status, err := p.get(ctx, "/api/v1/users/me/plan/usage-limits")
	if err != nil {
		if status == http.StatusNotFound && strings.Contains(strings.ToLower(data.Raw), "no plan history found") {
			return nil, false, nil
		}
		return nil, false, err
	}
	limits := data.Get("limits")
	if !limits.IsArray() {
		return nil, false, fmt.Errorf("Cline returned invalid usage limits")
	}
	windows := map[string]string{"five_hour": "5h", "weekly": "weekly", "monthly": "monthly"}
	var tiers []CNQuotaTier
	for _, item := range limits.Array() {
		window := windows[item.Get("type").String()]
		if window == "" {
			continue
		}
		used, ok := additionalProviderNonnegative(item.Get("percentUsed"))
		if !ok {
			return nil, false, fmt.Errorf("Cline returned an invalid %s window", window)
		}
		resetValue := item.Get("resetsAt")
		resetAt := cnNormalizeResetTime(resetValue.Value())
		if resetValue.Exists() && resetValue.Type != gjson.Null && resetValue.String() != "" && resetAt == "" {
			return nil, false, fmt.Errorf("Cline returned an invalid %s reset", window)
		}
		tiers = append(tiers, CNQuotaTier{Window: window, UsedPercent: used, ResetAt: resetAt})
	}
	if len(tiers) == 0 && len(limits.Array()) != 0 {
		return nil, false, fmt.Errorf("Cline returned unrecognized usage windows")
	}
	return tiers, len(tiers) != 0, nil
}

func (p additionalProviderProbe) commandCodeUsage(ctx context.Context, withWindows bool) (balance, purchased float64, tiers []CNQuotaTier, plan string, err error) {
	me, _, err := p.get(ctx, "/alpha/whoami")
	if err != nil {
		return 0, 0, nil, "", err
	}
	query := make(url.Values)
	if org := me.Get("org"); org.IsObject() {
		id := strings.TrimSpace(org.Get("id").String())
		if id == "" {
			return 0, 0, nil, "", fmt.Errorf("Command Code returned an invalid organization")
		}
		query.Set("orgId", id)
	}
	querySuffix := func() string {
		if len(query) == 0 {
			return ""
		}
		return "?" + query.Encode()
	}
	data, _, err := p.get(ctx, "/alpha/billing/credits"+querySuffix())
	if err != nil {
		return 0, 0, nil, "", err
	}
	var total float64
	var anyCredit bool
	for _, field := range []string{"monthlyCredits", "purchasedCredits", "freeCredits"} {
		value := data.Get("credits." + field)
		if value.Type == gjson.Null {
			continue
		}
		credit, ok := additionalProviderNonnegative(value)
		if !ok {
			return 0, 0, nil, "", fmt.Errorf("Command Code returned invalid credits")
		}
		if field == "purchasedCredits" {
			purchased = credit
		}
		total += credit
		anyCredit = true
	}
	if !anyCredit || math.IsInf(total, 0) {
		return 0, 0, nil, "", fmt.Errorf("Command Code returned no valid credits")
	}
	if !withWindows {
		return total, purchased, nil, "", nil
	}
	if data.Get("windowLimits.limited").Bool() {
		for _, window := range []struct{ upstream, name string }{{"fiveHour", "5h"}, {"weekly", "weekly"}} {
			entry := data.Get("windowLimits." + window.upstream)
			used, usedOK := additionalProviderNonnegative(entry.Get("used"))
			cap, capOK := additionalProviderNonnegative(entry.Get("cap"))
			if usedOK && capOK && cap > 0 {
				tiers = append(tiers, CNQuotaTier{Window: window.name, UsedPercent: used / cap * 100, ResetAt: cnNormalizeResetTime(entry.Get("resetAt").Value())})
			}
		}
	}
	subscription, _, err := p.get(ctx, "/alpha/billing/subscriptions"+querySuffix())
	if err != nil {
		return total, purchased, tiers, "", nil
	}
	plan = subscription.Get("data.planId").String()
	start := subscription.Get("data.currentPeriodStart").String()
	if _, err := time.Parse(time.RFC3339, start); err == nil {
		query.Set("since", start)
		if summary, _, err := p.get(ctx, "/alpha/usage/summary"+querySuffix()); err == nil {
			monthlyCost := summary.Get("totalMonthlyCredits")
			if !monthlyCost.Exists() {
				monthlyCost = summary.Get("totalCost")
			}
			used, usedOK := additionalProviderNonnegative(monthlyCost)
			remaining, remainingOK := additionalProviderNonnegative(data.Get("credits.monthlyCredits"))
			if usedOK && remainingOK && used+remaining > 0 {
				tiers = append(tiers, CNQuotaTier{Window: "monthly", UsedPercent: used / (used + remaining) * 100, ResetAt: cnNormalizeResetTime(subscription.Get("data.currentPeriodEnd").Value())})
			}
		}
	}
	return total, purchased, tiers, plan, nil
}

func additionalProbeBalance(platform string, balance float64, now time.Time) *CNProviderBalanceResult {
	return &CNProviderBalanceResult{
		Provider: platform, Balance: balance, Currency: "USD", Available: true,
		Success: true, StatusCode: http.StatusOK, FetchedAt: now.Unix(),
	}
}

func additionalProbeBalanceUpdates(balance *CNProviderBalanceResult, now time.Time) map[string]any {
	return map[string]any{
		cnExtraKey(balance.Provider, cnBalanceExtraSuffixBalance):   balance.Balance,
		cnExtraKey(balance.Provider, cnBalanceExtraSuffixCurrency):  balance.Currency,
		cnExtraKey(balance.Provider, cnBalanceExtraSuffixAvailable): balance.Available,
		cnExtraKey(balance.Provider, cnBalanceExtraSuffixUpdated):   now.Format(time.RFC3339Nano),
	}
}

func (s *CNProviderBalanceService) queryAdditionalProviderBalance(ctx context.Context, account *Account) (*CNProviderBalanceResult, error) {
	now := time.Now().UTC()
	probeAccount := *account
	proxyURL := s.resolveProxyURL(ctx, &probeAccount)
	if account.ProxyID != nil && proxyURL == "" {
		return nil, infraerrors.New(http.StatusBadGateway, "PROVIDER_BALANCE_FAILED", "Account proxy is unavailable")
	}
	p := additionalProviderProbe{s.cfg, s.httpUpstream, account, proxyURL}
	var balance float64
	var err error
	if account.Platform == PlatformCline {
		balance, err = p.clineBalance(ctx)
	} else {
		balance, _, _, _, err = p.commandCodeUsage(ctx, false)
	}
	if err != nil {
		var upstreamErr additionalProviderHTTPError
		if errors.As(err, &upstreamErr) {
			return &CNProviderBalanceResult{Provider: account.Platform, StatusCode: upstreamErr.status,
				FetchedAt: time.Now().Unix(), Error: upstreamErr.Error()}, nil
		}
		return nil, infraerrors.New(http.StatusBadGateway, "PROVIDER_BALANCE_FAILED", err.Error())
	}
	result := additionalProbeBalance(account.Platform, balance, now)
	result.Persisted = persistAdditionalProviderUsage(ctx, s.accountRepo, account, additionalProbeBalanceUpdates(result, now))
	return result, nil
}

func (s *CNProviderQuotaService) queryAdditionalProviderUsage(ctx context.Context, account *Account) (*CNProviderQuotaProbeResult, error) {
	now := time.Now().UTC()
	probeAccount := *account
	proxyURL := s.resolveProxyURL(ctx, &probeAccount)
	if account.ProxyID != nil && proxyURL == "" {
		return nil, infraerrors.New(http.StatusBadGateway, "PROVIDER_USAGE_FAILED", "Account proxy is unavailable")
	}
	p := additionalProviderProbe{s.cfg, s.httpUpstream, account, proxyURL}
	result := &CNProviderQuotaProbeResult{Provider: account.Platform, Source: account.Platform + "_usage", FetchedAt: now.Unix()}
	var err error
	var purchased float64
	if account.Platform == PlatformCline {
		var subscribed bool
		result.Tiers, subscribed, err = p.clineWindows(ctx)
		if subscribed {
			result.PlanLevel = "ClinePass"
		}
		if err == nil {
			if balance, balanceErr := p.clineBalance(ctx); balanceErr == nil {
				result.Balance = additionalProbeBalance(account.Platform, balance, now)
			}
		}
	} else {
		var balance float64
		balance, purchased, result.Tiers, result.PlanLevel, err = p.commandCodeUsage(ctx, true)
		if err == nil {
			result.Balance = additionalProbeBalance(account.Platform, balance, now)
		}
	}
	if err != nil {
		var upstreamErr additionalProviderHTTPError
		if errors.As(err, &upstreamErr) {
			result.StatusCode = upstreamErr.status
			result.Error = upstreamErr.Error()
			return result, nil
		}
		return nil, infraerrors.New(http.StatusBadGateway, "PROVIDER_USAGE_FAILED", err.Error())
	}
	updates := cnQuotaExtraUpdates(account.Platform, result.Tiers, now)
	for _, tier := range result.Tiers {
		if tier.ResetAt == "" {
			updates[account.Platform+"_"+tier.Window+"_reset_at"] = nil
		}
	}
	if account.Platform == PlatformCommandCode {
		updates["command_code_purchased_credits"] = purchased
		catalogCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if catalog := p.commandCodeCatalog(catalogCtx); catalog != nil {
			updates["command_code_model_protocols"] = catalog
			updates["command_code_catalog_updated_at"] = now.Format(time.RFC3339Nano)
		}
		cancel()
	}
	if result.Balance != nil {
		for key, value := range additionalProbeBalanceUpdates(result.Balance, now) {
			updates[key] = value
		}
	}
	if result.PlanLevel != "" || account.Platform == PlatformCline {
		updates[cnExtraKey(account.Platform, "plan")] = result.PlanLevel
	}
	if account.Platform == PlatformCline && result.PlanLevel == "" {
		for _, window := range []string{"5h", "weekly", "monthly"} {
			updates["cline_"+window+"_used_percent"] = nil
			updates["cline_"+window+"_reset_at"] = nil
		}
	}
	updates[cnExtraKey(account.Platform, cnExtraSuffixUsageUpdated)] = now.Format(time.RFC3339Nano)
	result.Persisted = persistAdditionalProviderUsage(ctx, s.accountRepo, account, updates)
	if result.Persisted {
		updateAdditionalProviderWallets(ctx, s.accountRepo, account, result, purchased, now)
	}
	if result.Balance != nil {
		result.Balance.Persisted = result.Persisted
	}
	result.Success, result.CredentialValid, result.StatusCode = true, true, http.StatusOK
	return result, nil
}

// Refresh the protocol catalog on the administrative probe path. The request
// path uses the account snapshot and can safely fall back to the built-in rules.
func (p additionalProviderProbe) commandCodeCatalog(ctx context.Context) map[string]any {
	body, _, err := p.get(ctx, "/provider/v1/models")
	if err != nil {
		return nil
	}
	return commandCodeModelProtocols(body)
}

func commandCodeModelProtocols(body gjson.Result) map[string]any {
	if !body.Get("data").IsArray() {
		return nil
	}
	models := make(map[string]any)
	for _, entry := range body.Get("data").Array() {
		id := strings.TrimSpace(entry.Get("id").String())
		if id == "" || len(id) > 160 || len(models) >= 256 {
			continue
		}
		var protocols []string
		for _, endpoint := range entry.Get("supported_endpoints").Array() {
			switch strings.TrimRight(endpoint.String(), "/") {
			case "/chat/completions", "/v1/chat/completions":
				protocols = append(protocols, APIProtocolChatCompletions)
			case "/responses", "/v1/responses":
				protocols = append(protocols, APIProtocolResponses)
			case "/messages", "/v1/messages":
				protocols = append(protocols, APIProtocolAnthropic)
			}
			if len(protocols) == 3 {
				break
			}
		}
		if len(protocols) != 0 {
			models[id] = strings.Join(protocols, ",")
		}
	}
	if len(models) == 0 {
		return nil
	}
	return models
}

// Wallet observations are scoped separately and only clear the exact limit
// observed before the probe. A late successful probe cannot clear a new limit.
func updateAdditionalProviderWallets(ctx context.Context, repo AccountRepository, account *Account, result *CNProviderQuotaProbeResult, purchased float64, now time.Time) {
	limits, _ := account.Extra[modelRateLimitsKey].(map[string]any)
	set := func(scope, reason string, until time.Time) {
		if previous := account.modelRateLimitResetAt(scope); previous != nil && previous.After(until) {
			return
		}
		if observed, err := json.Marshal(limits[scope]); err == nil {
			setAdditionalProviderModelRateLimit(ctx, repo, account, scope, until, reason, observed)
		}
	}
	clear := func(scope string, reasons ...string) {
		observed, _ := limits[scope].(map[string]any)
		reason, _ := observed["reason"].(string)
		for _, expected := range reasons {
			if reason != expected {
				continue
			}
			clearer, ok := repo.(ownedModelRateLimitClearer)
			if data, err := json.Marshal(observed); ok && err == nil {
				_ = clearer.ClearModelRateLimitIfOwned(ctx, account.ID, scope, data)
			}
			return
		}
	}
	fallback := now.Add(5 * time.Minute)
	var exhaustedUntil time.Time
	for _, tier := range result.Tiers {
		if tier.UsedPercent < 100 {
			continue
		}
		reset, err := parseSchedulingTime(tier.ResetAt)
		if err != nil || !reset.After(now) || reset.Sub(now) > 31*24*time.Hour {
			reset = fallback
		}
		if reset.After(exhaustedUntil) {
			exhaustedUntil = reset
		}
	}
	if account.Platform == PlatformCline {
		if !exhaustedUntil.IsZero() {
			set(clinePassRateLimitKey, "cline_pass_limit", exhaustedUntil)
		} else if result.PlanLevel == "" {
			set(clinePassRateLimitKey, "cline_pass_not_subscribed", fallback)
		} else {
			clear(clinePassRateLimitKey, "cline_pass_not_subscribed", "cline_pass_limit")
		}
		if result.Balance != nil {
			if result.Balance.Balance <= 0 {
				set(clineCreditsRateLimitKey, "cline_credits_exhausted", fallback)
			} else {
				clear(clineCreditsRateLimitKey, "cline_credits_exhausted")
			}
		}
		return
	}
	if result.Balance != nil && result.Balance.Balance <= 0 {
		set(commandCodeWalletLimitKey, "command_code_credits_exhausted", fallback)
	} else if purchased == 0 && !exhaustedUntil.IsZero() {
		set(commandCodeWalletLimitKey, "command_code_window_limit", exhaustedUntil)
	} else if purchased > 0 {
		clear(commandCodeWalletLimitKey, "command_code_credits_exhausted", "command_code_window_limit")
	} else if result.Balance != nil && result.Balance.Balance > 0 {
		clear(commandCodeWalletLimitKey, "command_code_credits_exhausted")
	}
}

type additionalProviderUsageRepository interface {
	UpdateAdditionalProviderUsage(context.Context, *Account, map[string]any) (bool, error)
}

func persistAdditionalProviderUsage(ctx context.Context, repo AccountRepository, account *Account, updates map[string]any) bool {
	writer, ok := repo.(additionalProviderUsageRepository)
	if !ok {
		return false
	}
	persisted, err := writer.UpdateAdditionalProviderUsage(ctx, account, updates)
	return err == nil && persisted
}
