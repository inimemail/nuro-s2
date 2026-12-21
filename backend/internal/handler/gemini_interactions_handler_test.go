package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUpgrade031InteractionsIdentity(t *testing.T) {
	model, stream, prev, err := decodeInteractionRequest([]byte(`{"model":"gemini-test","stream":true,"previous_interaction_id":"ix"}`))
	require.NoError(t, err)
	require.Equal(t, "gemini-test", model)
	require.True(t, stream)
	require.Equal(t, "ix", prev)
	for _, input := range []string{`{"model":"gemini-test","model":"other"}`, `{"model":"gemini-test","stream":"yes"}`, `{"model":"gemini-test","previous_interaction_id":"ix","previousInteractionId":"ix"}`} {
		_, _, _, err = decodeInteractionRequest([]byte(input))
		require.Error(t, err)
	}
	a := &service.APIKey{ID: 4, Group: &service.Group{ID: 5}}
	k := interactionSessionKey(a, model, model, "ix")
	a.ID++
	require.NotEqual(t, k, interactionSessionKey(a, model, model, "ix"))
	a.ID--
	a.Group.ID++
	require.NotEqual(t, k, interactionSessionKey(a, model, model, "ix"))
}
