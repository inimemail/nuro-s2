package oauth

import (
	"encoding/base64"
	"encoding/hex"
	"github.com/stretchr/testify/require"
	"net/url"
	"testing"
)

func TestOAuthExternalContract032(t *testing.T) {
	challenge := GenerateCodeChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk")
	require.Equal(t, "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", challenge)
	require.Equal(t, "https://platform.claude.com/v1/oauth/token", TokenURL)
	require.Equal(t, "user:profile user:inference user:sessions:claude_code user:mcp_servers user:file_upload", ScopeAPI)
	require.Equal(t, "org:create_api_key "+ScopeAPI, ScopeOAuth)
	require.Equal(t, "user:inference", ScopeInference)
	for _, scope := range []string{ScopeAPI, ScopeOAuth, ScopeInference} {
		u, err := url.Parse(BuildAuthorizationURL("test-state", challenge, scope))
		require.NoError(t, err)
		require.Equal(t, "https://claude.com/cai/oauth/authorize", u.Scheme+"://"+u.Host+u.Path)
		require.Equal(t, url.Values{"code": {"true"}, "client_id": {"9d1c250a-e61b-44d9-88ed-5944d1962f5e"}, "response_type": {"code"}, "redirect_uri": {"https://platform.claude.com/oauth/code/callback"}, "scope": {scope}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}, "state": {"test-state"}}, u.Query())
	}
	seen := map[string]bool{}
	for range 32 {
		for _, generate := range []func() (string, error){GenerateCodeVerifier, GenerateState} {
			s, err := generate()
			require.NoError(t, err)
			raw, err := base64.RawURLEncoding.DecodeString(s)
			require.NoError(t, err)
			require.Len(t, raw, 32)
			require.False(t, seen[s])
			seen[s] = true
		}
		id, err := GenerateSessionID()
		require.NoError(t, err)
		raw, err := hex.DecodeString(id)
		require.NoError(t, err)
		require.Len(t, raw, 16)
		require.False(t, seen[id])
		seen[id] = true
	}
}
