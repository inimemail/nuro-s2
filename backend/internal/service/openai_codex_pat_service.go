package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
)

const OpenAICodexPATAuthMode = "personalAccessToken"

var openAICodexPATWhoamiURL = "https://auth.openai.com/api/accounts/v1/user-auth-credential/whoami"

func (s *OpenAIOAuthService) VerifyCodexPAT(ctx context.Context, token string, proxyID *int64) (*OpenAITokenInfo, error) {
	proxyURL, err := resolveOpenAIStoredAccountProxy(ctx, s.proxyRepo, proxyID)
	if err != nil {
		return nil, err
	}
	return verifyOpenAICodexPAT(ctx, token, proxyURL)
}

func verifyOpenAICodexPAT(ctx context.Context, token, proxyURL string) (*OpenAITokenInfo, error) {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, "at-") || len(token) <= 3 || len(token) > 4096 || strings.ContainsAny(token, " \t\r\n") {
		return nil, infraerrors.BadRequest("OPENAI_CODEX_PAT_INVALID", "Enter a valid Codex personal access token")
	}
	validationFailed := infraerrors.New(http.StatusBadGateway, "OPENAI_CODEX_PAT_VERIFY_FAILED", "Could not verify the Codex personal access token")
	client, err := httpclient.GetClient(httpclient.Options{ProxyURL: proxyURL, Timeout: 15 * time.Second, ResponseHeaderTimeout: 10 * time.Second})
	if err != nil {
		return nil, validationFailed
	}
	isolatedClient := *client
	isolatedClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, openAICodexPATWhoamiURL, nil)
	if err != nil {
		return nil, validationFailed
	}
	userAgent, originator := CodexCanonicalAuthIdentity()
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("originator", originator)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := isolatedClient.Do(req)
	if err != nil {
		return nil, validationFailed
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, infraerrors.BadRequest("OPENAI_CODEX_PAT_REJECTED", "The Codex personal access token was rejected")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, validationFailed
	}

	var identity struct {
		Email     string `json:"email"`
		AccountID string `json:"chatgpt_account_id"`
		UserID    string `json:"chatgpt_user_id"`
		PlanType  string `json:"chatgpt_plan_type"`
	}
	const maxResponseBytes = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes || json.Unmarshal(body, &identity) != nil {
		return nil, validationFailed
	}
	info := &OpenAITokenInfo{
		AccessToken:      token,
		Email:            strings.TrimSpace(identity.Email),
		ChatGPTAccountID: strings.TrimSpace(identity.AccountID),
		ChatGPTUserID:    strings.TrimSpace(identity.UserID),
		PlanType:         strings.TrimSpace(identity.PlanType),
	}
	if info.ChatGPTAccountID == "" || info.ChatGPTUserID == "" || info.Email == "" || info.PlanType == "" {
		return nil, validationFailed
	}
	return info, nil
}
