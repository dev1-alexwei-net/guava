package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "files.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, store.Close()) })
	return store
}

func makeTestHandler(t *testing.T, root string) http.Handler {
	t.Helper()
	app, err := newApplicationAt(root, openTestStore(t))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, app.Close()) })
	return app.Handler()
}

func get(t *testing.T, handler http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
	return response
}

func formRequest(t *testing.T, handler http.Handler, method, target string, values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestHandlerRejectsTraversalAndSymlinkEscape(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	require.NoError(t, os.WriteFile(outsideFile, []byte("secret"), 0o600))
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	handler := makeTestHandler(t, root)

	traversal := get(t, handler, "/d/%2e%2e%2foutside")
	assert.Equal(t, http.StatusBadRequest, traversal.Code)
	symlink := get(t, handler, "/edit/escape/secret.txt")
	assert.Equal(t, http.StatusForbidden, symlink.Code)

	response := formRequest(t, handler, http.MethodPost, "/delete",
		url.Values{"path": {"escape/secret.txt"}})
	assert.Equal(t, http.StatusSeeOther, response.Code)
	page := get(t, handler, response.Header().Get("Location"))
	assert.Contains(t, page.Body.String(), "outside the configured root")

	contents, err := os.ReadFile(outsideFile)
	require.NoError(t, err)
	assert.Equal(t, "secret", string(contents))
}

func TestDeleteMutationTargetsOnlyRequestedFile(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "remove.txt")
	other := filepath.Join(root, "keep.txt")
	require.NoError(t, os.WriteFile(target, []byte("remove"), 0o600))
	require.NoError(t, os.WriteFile(other, []byte("keep"), 0o600))
	handler := makeTestHandler(t, root)

	response := formRequest(t, handler, http.MethodPost, "/delete",
		url.Values{"path": {"remove.txt"}})
	assert.Equal(t, http.StatusSeeOther, response.Code)
	_, err := os.Stat(target)
	assert.ErrorIs(t, err, os.ErrNotExist)
	contents, err := os.ReadFile(other)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(contents))
}

func TestFileServingUsesSafeContentTypeAndDownloadMode(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "page.html"), []byte("<script>text</script>"), 0o600))
	handler := makeTestHandler(t, root)

	inline := get(t, handler, "/f/page.html")
	require.Equal(t, http.StatusOK, inline.Code)
	assert.Equal(t, "text/plain; charset=utf-8", inline.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", inline.Header().Get("X-Content-Type-Options"))

	download := get(t, handler, "/f/page.html?download=1")
	require.Equal(t, http.StatusOK, download.Code)
	assert.Equal(t, "application/octet-stream", download.Header().Get("Content-Type"))
	assert.Contains(t, download.Header().Get("Content-Disposition"), "attachment")
}
