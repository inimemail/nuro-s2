package admin

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestManualOpenAIModelList(t *testing.T) {
	a := &service.Account{Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI, Credentials: map[string]any{"model_mapping": map[string]any{"photo": "gpt-image-2", "alias": "photo", "hidden-*": "private"}}, Extra: map[string]any{}}
	models := manualOpenAITestModels(a)
	require.Len(t, models, 2)
	require.Equal(t, "alias", models[0].ID)
	require.Equal(t, "photo", models[0].UpstreamModel)
	require.Equal(t, "gpt-image-2", models[1].UpstreamModel)
	a.Extra["openai_passthrough"] = true
	a.Extra["openai_passthrough_model_filter"] = true
	models = manualOpenAITestModels(a)
	require.Len(t, models, 2)
	require.Empty(t, models[1].UpstreamModel)
}
