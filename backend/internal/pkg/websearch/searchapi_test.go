package websearch

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type searchAPITestTransport func(*http.Request) (*http.Response, error)

func (f searchAPITestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestSearchAPI031(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: searchAPITestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		require.Equal(t, "Bearer private", r.Header.Get("Authorization"))
		require.NotContains(t, r.URL.String(), "private")
		body := `{"organic_results":[{"title":"one"},{"title":"two"}]}`
		status := 200
		switch r.URL.Query().Get("q") {
		case "empty":
			body = `{"error":"Google didn't return any results."}`
		case "redirect":
			status = 302
		case "reject":
			body = `{"error":"private"}`
		case "big":
			body = strings.Repeat("a", maxResponseSize+1)
		}
		return &http.Response{Header: http.Header{"Location": {"https://other.example"}}, StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	provider := NewSearchAPIProvider("private", client)
	require.Nil(t, client.CheckRedirect)
	for _, q := range []string{"test", "empty", "reject", "redirect", "big"} {
		res, err := provider.Search(context.Background(), SearchRequest{Query: q, MaxResults: 1})
		switch q {
		case "empty":
			require.NoError(t, err)
			require.Empty(t, res.Results)
		case "test":
			require.NoError(t, err)
			require.Len(t, res.Results, 1)
		default:
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private")
		}
	}
	require.Equal(t, 5, calls)
}

func TestSearchAPIClientBound(t *testing.T) {
	m := NewManager(nil, nil)
	for i := range maxCachedClients + 1 {
		_, err := m.getOrCreateHTTPClient(fmt.Sprintf("http://localhost:%d", 8000+i))
		require.NoError(t, err)
	}
	require.Len(t, m.clientCache, maxCachedClients)
	require.NotContains(t, m.clientCache, "http://localhost:8000")
}
