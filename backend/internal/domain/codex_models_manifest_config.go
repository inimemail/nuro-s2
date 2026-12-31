package domain

// GroupCodexModelsManifestConfig controls the optional fixed-account source
// used by an OpenAI group's standard and Codex model lists.
type GroupCodexModelsManifestConfig struct {
	Enabled             bool    `json:"enabled"`
	AccountIDs          []int64 `json:"account_ids,omitempty"`
	KeepHiddenAutoModes bool    `json:"keep_hidden_auto_modes,omitempty"`
	FallbackToScheduler bool    `json:"fallback_to_scheduler,omitempty"`
}
