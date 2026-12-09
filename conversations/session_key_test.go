package conversations

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestConversationSessionKeyIsOpaqueStableAndScoped(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	source := "project/private-customer-name.md"
	first := conversationSessionKey("writer", source, secret)

	require.NotEmpty(t, first)
	assert.NotContains(t, first, source)
	assert.NotContains(t, first, base64.StdEncoding.EncodeToString([]byte(source)))
	assert.NotContains(t, first, hex.EncodeToString([]byte(source)))
	assert.Equal(t, first, conversationSessionKey("writer", source, secret))
	assert.NotEqual(t, first, conversationSessionKey("writer", source, []byte("abcdef0123456789abcdef0123456789")))
	assert.NotEqual(t, first, conversationSessionKey("writer", "project/another-private-file.md", secret))
	assert.NotEqual(t, first, conversationSessionKey("reader", source, secret))
	assert.Empty(t, conversationSessionKey("writer", "", secret))
	assert.Empty(t, conversationSessionKey("", source, secret))
}

func TestRunPromptSendsOpaqueStableSessionKey(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("x-openclaw-session-key"))
		assert.NoError(t, json.NewEncoder(w).Encode(responsesAPIResponse{
			ID: "resp_done", Output: assistantText(completionMarker),
		}))
	}))
	defer server.Close()

	config := testConversationConfig(server)
	config.SessionKeySecret = []byte("0123456789abcdef0123456789abcdef")
	svc, err := New(config)
	require.NoError(t, err)
	source := "project/private-customer-name.md"
	require.NoError(t, svc.RunPrompt(context.Background(), source, "prompt"))
	require.NoError(t, svc.RunPrompt(context.Background(), source, "prompt"))
	otherSource := "project/another-private-file.md"
	require.NoError(t, svc.RunPrompt(context.Background(), otherSource, "prompt"))
	require.Len(t, seen, 3)
	assert.NotEmpty(t, seen[0])
	assert.NotContains(t, seen[0], source)
	assert.Equal(t, seen[0], seen[1])
	assert.NotEqual(t, seen[0], seen[2])
	assert.NotContains(t, seen[2], otherSource)
	assert.True(t, strings.HasPrefix(seen[0], "agent:default:guava:"))
}
