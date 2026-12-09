package executor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestLoadOrCreateSessionKeySecretPersistsPrivateStableKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "database.sqlite.responses-session-key")
	first, err := loadOrCreateSessionKeySecret(path)
	require.NoError(t, err)
	require.Len(t, first, sessionKeySecretSize)

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	second, err := loadOrCreateSessionKeySecret(path)
	require.NoError(t, err)
	assert.Equal(t, first, second)

	other, err := loadOrCreateSessionKeySecret(filepath.Join(t.TempDir(), "other.sqlite.responses-session-key"))
	require.NoError(t, err)
	assert.NotEqual(t, first, other)
}

func TestLoadOrCreateSessionKeySecretRejectsInsecureKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session-key")
	require.NoError(t, os.WriteFile(path, make([]byte, sessionKeySecretSize), 0o644))
	_, err := loadOrCreateSessionKeySecret(path)
	assert.ErrorContains(t, err, "private regular file")
}

func TestNewKeepsOpaqueTaskKeyStableAcrossExecutorInstances(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("x-openclaw-session-key"))
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"id": "resp_done",
			"output": []map[string]any{{
				"type": "message", "role": "assistant",
				"content": []map[string]string{{"type": "output_text", "text": "<complete />"}},
			}},
		}))
	}))
	defer server.Close()

	config := validConfig()
	config.DatabasePath = filepath.Join(t.TempDir(), "files.sqlite")
	config.GatewayURL = server.URL
	config.HTTPClient = server.Client()
	first, err := New(config)
	require.NoError(t, err)
	second, err := New(config)
	require.NoError(t, err)

	taskID := "project/private-customer-name.md"
	require.NoError(t, first.conversationService.RunPrompt(context.Background(), taskID, "prompt"))
	require.NoError(t, second.conversationService.RunPrompt(context.Background(), taskID, "prompt"))
	require.Len(t, seen, 2)
	assert.NotEmpty(t, seen[0])
	assert.NotContains(t, seen[0], taskID)
	assert.Equal(t, seen[0], seen[1])
}
