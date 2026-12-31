package routes

import "testing"

func TestModelCatalogMutationRoutes(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		changes      bool
	}{
		{"POST", "openai/create-from-oauth", true},
		{"POST", "openai/accounts/:id/refresh", true},
		{"POST", "openai/accounts/:id/reset-quota", true},
		{"POST", "accounts/:id/codex/reset-credit", true},
		{"POST", "accounts/:id/models/sync-upstream", true},
		{"PUT", "groups/:id", true},
		{"DELETE", "accounts/:id", true},
		{"POST", "proxies/batch", true},
		{"PATCH", "channels/:id", true},
		{"GET", "accounts/:id", false},
		{"POST", "groups/:id/model-catalog", false},
		{"POST", "accounts/today-stats/batch", false},
		{"POST", "accounts/models/sync-upstream-preview", false},
		{"POST", "openai/generate-auth-url", false},
		{"POST", "proxies/:id/test", false},
	} {
		if changesCatalogSource(tc.method, "/api/v1/admin/"+tc.path) != tc.changes {
			t.Errorf("unexpected catalog invalidation for %s %s", tc.method, tc.path)
		}
	}
}
