package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"golang.org/x/net/http/httpguts"
)

func parseFrontendURLAllowlistSetting(raw string) ([]string, error) {
	var entries []string
	if strings.TrimSpace(raw) == "" {
		return []string{}, nil
	}
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, err
	}
	return config.NormalizeFrontendURLAllowlist(entries)
}

func parseFrontendURLAllowlistOrConfig(raw string, cfg *config.Config) []string {
	if strings.TrimSpace(raw) != "" {
		parsed, err := parseFrontendURLAllowlistSetting(raw)
		if err != nil {
			return []string{}
		}
		return parsed
	}
	if cfg != nil {
		parsed, err := config.NormalizeFrontendURLAllowlist(cfg.Server.FrontendURLAllowlist)
		if err == nil {
			return parsed
		}
	}
	return []string{}
}

func (s *SettingService) ResolvePasswordResetFrontendURL(ctx context.Context, origin string) string {
	if s == nil {
		return ""
	}
	defaultURL := s.GetFrontendURL(ctx)
	if normalizeFrontendOrigin(origin, true) == "" {
		return ResolveFrontendBaseURL("", defaultURL, nil)
	}
	return ResolveFrontendBaseURL(origin, defaultURL, s.GetFrontendURLAllowlist(ctx))
}

// ResolveFrontendBaseURL only selects an explicitly configured URL on an exact
// normalized origin match. The untrusted Origin itself is never returned.
func ResolveFrontendBaseURL(origin, defaultURL string, allowed []string) string {
	fallback := ""
	if validated, err := config.ValidateFrontendBaseURL(defaultURL); err == nil {
		fallback = validated
	}
	requestOrigin := normalizeFrontendOrigin(origin, true)
	if requestOrigin == "" {
		return fallback
	}
	for _, entry := range allowed {
		cleaned, err := config.ValidateFrontendBaseURL(entry)
		if err == nil && normalizeFrontendOrigin(cleaned, false) == requestOrigin {
			return cleaned
		}
	}
	return fallback
}

func normalizeFrontendOrigin(raw string, requireEmptyPath bool) string {
	value := strings.TrimSpace(raw)
	if value == "" || strings.EqualFold(value, "null") || strings.ContainsAny(value, " \t\r\n#") {
		return ""
	}
	u, err := url.Parse(value)
	if err != nil || !u.IsAbs() {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (requireEmptyPath && u.Path != "") {
		return ""
	}
	if u.Host == "" || strings.HasSuffix(u.Host, ":") || strings.ContainsAny(u.Host, "*%") || !httpguts.ValidHostHeader(u.Host) {
		return ""
	}
	hostname := strings.ToLower(u.Hostname())
	if hostname == "" {
		return ""
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return ""
		}
		if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
			port = ""
		}
	}
	var hostPort string
	if port != "" {
		hostPort = net.JoinHostPort(hostname, port)
	} else if strings.Contains(hostname, ":") {
		hostPort = "[" + hostname + "]"
	} else {
		hostPort = hostname
	}
	return fmt.Sprintf("%s://%s", scheme, hostPort)
}
