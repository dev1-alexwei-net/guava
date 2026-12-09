package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
)

func TestSettingsPageSaysSessionHistoryIsPreserved(t *testing.T) {
	app := newApp(t, testConfig(t, filepath.Join(t.TempDir(), "files.sqlite")), "")
	page := httptest.NewRecorder()
	app.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/settings", nil))
	assert.Contains(t, page.Body.String(), "saved session history is preserved")
}
