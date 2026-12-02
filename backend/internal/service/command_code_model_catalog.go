package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/tidwall/gjson"
)

const commandCodeCatalogTTL = 30 * time.Minute

var commandCodeCatalogRefresh = struct {
	sync.Mutex
	next  map[[32]byte]time.Time
	slots chan struct{}
}{next: make(map[[32]byte]time.Time), slots: make(chan struct{}, 4)}

// The live request uses the installed catalog or the built-in rules. Only
// official adaptive accounts refresh, with credentials and proxy pinned to
// the observation. A slow model listing cannot delay text generation.
func (s *OpenAIGatewayService) refreshCommandCodeModelCatalog(account *Account) {
	if account == nil || account.Platform != PlatformCommandCode || account.ID <= 0 || s.accountRepo == nil ||
		s.httpUpstream == nil || isNativeProviderProtocol(account.GetCredential("api_protocol")) ||
		account.additionalProviderOfficialHost() == "" || account.additionalProviderAPIKey() == "" ||
		(account.ProxyID != nil && (account.Proxy == nil || account.Proxy.ID != *account.ProxyID)) {
		return
	}
	now := time.Now().UTC()
	if last, err := time.Parse(time.RFC3339Nano, account.getExtraString("command_code_catalog_updated_at")); err == nil &&
		!last.After(now) && now.Sub(last) < commandCodeCatalogTTL {
		return
	}
	identity, err := json.Marshal([]any{account.ID, account.Credentials, account.ProxyID})
	if err != nil {
		return
	}
	key := sha256.Sum256(identity)
	commandCodeCatalogRefresh.Lock()
	if now.Before(commandCodeCatalogRefresh.next[key]) {
		commandCodeCatalogRefresh.Unlock()
		return
	}
	if len(commandCodeCatalogRefresh.next) >= 2048 {
		for id, until := range commandCodeCatalogRefresh.next {
			if !now.Before(until) {
				delete(commandCodeCatalogRefresh.next, id)
			}
		}
	}
	select {
	case commandCodeCatalogRefresh.slots <- struct{}{}:
	default:
		commandCodeCatalogRefresh.Unlock()
		return
	}
	if len(commandCodeCatalogRefresh.next) >= 2048 {
		<-commandCodeCatalogRefresh.slots
		commandCodeCatalogRefresh.Unlock()
		return
	}
	commandCodeCatalogRefresh.next[key] = now.Add(5 * time.Minute)
	commandCodeCatalogRefresh.Unlock()
	observed := *account
	target := buildOpenAIModelsURL(account.GetOpenAIBaseURL())
	headers := make(http.Header)
	headers.Set("Accept", "application/json")
	headers.Set("Authorization", "Bearer "+account.additionalProviderAPIKey())
	account.ApplyHeaderOverrides(headers)
	proxy := upstreamModelsProxyURL(account)
	go func() {
		defer func() { <-commandCodeCatalogRefresh.slots }()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		validated, err := s.validateUpstreamBaseURL(target)
		if err != nil {
			return
		}
		req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), http.MethodGet, validated, nil)
		if err != nil {
			return
		}
		req.Header = headers
		resp, err := s.doOpenAIUpstream(req, proxy, &observed)
		if err != nil || resp == nil || resp.Body == nil {
			return
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return
		}
		const limit = 2 << 20
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil || len(body) > limit || !gjson.ValidBytes(body) {
			return
		}
		if protocols := commandCodeModelProtocols(gjson.ParseBytes(body)); len(protocols) != 0 {
			persistAdditionalProviderUsage(ctx, s.accountRepo, &observed, map[string]any{
				"command_code_model_protocols":    protocols,
				"command_code_catalog_updated_at": now.Format(time.RFC3339Nano),
			})
		}
	}()
}
