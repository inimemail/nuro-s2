package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type resetURLTestRepo struct {
	SettingRepository
	value string
	err   error
}

func (r resetURLTestRepo) GetValue(_ context.Context, key string) (string, error) {
	if key == SettingKeyFrontendURL {
		return "https://fixed.example.com", nil
	}
	return r.value, r.err
}

func TestPasswordResetAllowlistOverride(t *testing.T) {
	const origin = "https://app.example.com"
	cfg := &config.Config{Server: config.ServerConfig{FrontendURLAllowlist: []string{origin + "/config"}}}
	for _, tc := range []struct {
		name, raw string
		err       error
		want      string
	}{
		{"missing", "", ErrSettingNotFound, origin + "/config"},
		{"override", `["https://app.example.com/db"]`, nil, origin + "/db"},
		{"cleared", "[]", nil, "https://fixed.example.com"},
		{"malformed", "{", nil, "https://fixed.example.com"},
		{"unavailable", "", errors.New("unavailable"), "https://fixed.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &SettingService{cfg: cfg, settingRepo: resetURLTestRepo{value: tc.raw, err: tc.err}}
			require.Equal(t, tc.want, s.ResolvePasswordResetFrontendURL(context.Background(), origin))
		})
	}
}

func TestResolveFrontendBaseURLUsesExactNormalizedOrigin(t *testing.T) {
	allowed := []string{"https://APP.example.com:443/portal/", "https://other.example.com"}
	tests := []struct {
		name   string
		origin string
		want   string
	}{
		{name: "case and default port normalize", origin: "https://app.example.com", want: "https://APP.example.com:443/portal"},
		{name: "explicit origin path rejected", origin: "https://app.example.com/portal", want: "https://fixed.example.com"},
		{name: "different port falls back", origin: "https://app.example.com:444", want: "https://fixed.example.com"},
		{name: "untrusted origin never reflected", origin: "https://evil.example", want: "https://fixed.example.com"},
		{name: "null origin falls back", origin: "null", want: "https://fixed.example.com"},
		{name: "userinfo rejected", origin: "https://user@app.example.com", want: "https://fixed.example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, ResolveFrontendBaseURL(tt.origin, "https://fixed.example.com/", allowed))
		})
	}
}

func TestParseFrontendURLAllowlistSetting(t *testing.T) {
	got, err := parseFrontendURLAllowlistSetting(`[" https://app.example.com/ ","https://app.example.com"]`)
	require.NoError(t, err)
	require.Equal(t, []string{"https://app.example.com"}, got)
	_, err = parseFrontendURLAllowlistSetting(`{"unexpected":true}`)
	require.Error(t, err)
}

func TestResolveFrontendBaseURLRejectsUnsafeConfiguredFallback(t *testing.T) {
	for _, unsafe := range []string{
		"https://user@fixed.example.com",
		"https://fixed.example.com/?next=https://evil.example",
		"https://*.example.com",
		"javascript:alert(1)",
	} {
		t.Run(unsafe, func(t *testing.T) {
			require.Empty(t, ResolveFrontendBaseURL("https://unlisted.example.com", unsafe, nil))
		})
	}
}
