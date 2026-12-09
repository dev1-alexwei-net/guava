package main

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev1-alexwei-net/guava/executor"
	"github.com/dev1-alexwei-net/guava/internal/launchsettings"
	sessions2 "github.com/dev1-alexwei-net/guava/internal/sessions"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func testConfig(t *testing.T, databasePath string) executor.Config {
	t.Helper()
	root := t.TempDir()
	return executor.Config{
		Settings: launchsettings.Settings{
			DatabasePath: databasePath, RootPath: root,
			GatewayURL: "http://127.0.0.1:18789", FileExplorerURL: "http://127.0.0.1:8080",
			AgentID: "fresh-agent",
		},
		InstructionsPath: filepath.Join(root, "instructions.md"),
	}
}

func createManifestFixture(t *testing.T, databasePath string) {
	t.Helper()
	db, err := sql.Open("sqlite", databasePath)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	_, err = db.Exec("CREATE TABLE files (path TEXT PRIMARY KEY, name TEXT NOT NULL, is_dir INTEGER NOT NULL DEFAULT 0, size INTEGER NOT NULL DEFAULT 0, mtime INTEGER NOT NULL DEFAULT 0)")
	require.NoError(t, err)
}

func newApp(t *testing.T, config executor.Config, storePath string) *dashboard {
	t.Helper()
	app, err := newDashboard(config, slog.LevelInfo, storePath)
	require.NoError(t, err)
	t.Cleanup(app.Close)
	return app
}

func newRefreshServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	return server
}

func postForm(t *testing.T, app *dashboard, path string, values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	app.ServeHTTP(response, request)
	return response
}

func waitForStatus(t *testing.T, controller *executorController, want string) executorSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var snapshot executorSnapshot
	for time.Now().Before(deadline) {
		snapshot = controller.Snapshot()
		if snapshot.Status == want {
			return snapshot
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.Equal(t, want, snapshot.Status, "last snapshot: %+v", snapshot)
	return snapshot
}

func TestDashboardStartProcessesAnEmptyManifest(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "files.sqlite")
	createManifestFixture(t, databasePath)
	server := newRefreshServer(t)
	config := testConfig(t, databasePath)
	config.FileExplorerURL, config.HTTPClient = server.URL, server.Client()
	app := newApp(t, config, "")

	response := postForm(t, app, "/start", url.Values{})
	require.Equal(t, http.StatusSeeOther, response.Code)
	assert.NotContains(t, response.Header().Get("Location"), "error=")
	snapshot := waitForStatus(t, app.controller, "completed")
	assert.Equal(t, "fresh-agent", snapshot.AgentID)
}

func TestResumeUsesSavedConfigurationAfterDashboardRestart(t *testing.T) {
	dir := t.TempDir()
	databasePath := filepath.Join(dir, "saved-files.sqlite")
	createManifestFixture(t, databasePath)
	savedRoot := filepath.Join(dir, "saved-root")
	require.NoError(t, os.MkdirAll(savedRoot, 0o755))
	storePath := filepath.Join(dir, "sessions.sqlite")
	store, err := sessions2.OpenStore(storePath)
	require.NoError(t, err)
	saved, err := store.Create(context.Background(), sessions2.Record{
		AgentID: "saved-agent", RootDirectory: savedRoot,
		Subdirectory: "docs", DatabaseFile: databasePath, Status: sessions2.StatusPaused,
	})
	require.NoError(t, err)
	require.NoError(t, store.Close())

	server := newRefreshServer(t)
	config := testConfig(t, filepath.Join(dir, "wrong-files.sqlite"))
	config.FileExplorerURL, config.HTTPClient = server.URL, server.Client()
	app := newApp(t, config, storePath)
	response := postForm(t, app, "/start", url.Values{"session_id": {saved.ID}})
	require.Equal(t, http.StatusSeeOther, response.Code)
	assert.NotContains(t, response.Header().Get("Location"), "error=")

	snapshot := waitForStatus(t, app.controller, "completed")
	assert.Equal(t, "saved-agent", snapshot.AgentID)
	assert.Equal(t, "docs", snapshot.Subdirectory)
	persisted, err := app.store.Get(context.Background(), saved.ID)
	require.NoError(t, err)
	assert.Equal(t, sessions2.StatusEnded, persisted.Status)
	assert.Equal(t, databasePath, persisted.DatabaseFile)
	assert.Equal(t, savedRoot, persisted.RootDirectory)
}

func TestDeleteRemovesOnlySelectedSessionAndPendingWork(t *testing.T) {
	app := newApp(t, testConfig(t, filepath.Join(t.TempDir(), "files.sqlite")), "")
	selected, err := app.store.Create(context.Background(), sessions2.Record{
		ID: "selected", AgentID: "agent-one", RootDirectory: "/one",
		DatabaseFile: "/one/index.sqlite", Status: sessions2.StatusPaused,
	})
	require.NoError(t, err)
	other, err := app.store.Create(context.Background(), sessions2.Record{
		ID: "other", AgentID: "agent-two", RootDirectory: "/two",
		DatabaseFile: "/two/index.sqlite", Status: sessions2.StatusPaused,
	})
	require.NoError(t, err)
	require.NoError(t, app.store.SetPendingSet(context.Background(), selected.ID,
		[]sessions2.PendingEntry{{Path: "remove.txt"}}))
	require.NoError(t, app.store.SetPendingSet(context.Background(), other.ID,
		[]sessions2.PendingEntry{{Path: "keep.txt"}}))

	response := postForm(t, app, "/sessions/delete", url.Values{
		"session_id": {selected.ID}, "confirm": {"yes"},
	})
	require.Equal(t, http.StatusSeeOther, response.Code)
	_, err = app.store.Get(context.Background(), selected.ID)
	assert.ErrorIs(t, err, sessions2.ErrNotFound)

	stillThere, err := app.store.Get(context.Background(), other.ID)
	require.NoError(t, err)
	assert.Equal(t, other.ID, stillThere.ID)
	pending, err := app.store.PendingPaths(context.Background(), other.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"keep.txt"}, pending)
}

func TestSettingsNavigationKeepsDashboardState(t *testing.T) {
	app, page := newApp(t, testConfig(t, filepath.Join(t.TempDir(), "files.sqlite")), ""), httptest.NewRecorder()
	app.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/settings?refresh=5&theme=dark", nil))
	assert.Contains(t, page.Body.String(), `href="/?refresh=5&amp;theme=dark"`)
	form := url.Values{"host": {app.account.Host}, "port": {app.account.Port}, "database_path": {app.account.DatabasePath}, "root_path": {app.account.RootPath}, "fileexplorer_url": {app.account.FileExplorerURL}, "gateway_url": {app.account.GatewayURL}, "agent_id": {"saved-agent"}}
	if saved := postForm(t, app, "/settings?refresh=5&theme=dark", form); saved.Header().Get("Location") != "/?notice=settings_saved&refresh=5&theme=dark" {
		t.Fatal(saved.Header().Get("Location"))
	}
}
