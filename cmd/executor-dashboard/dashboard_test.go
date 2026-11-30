package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev1-alexwei-net/guava/executor"
	"github.com/dev1-alexwei-net/guava/launchsettings"
	"github.com/dev1-alexwei-net/guava/sessions"
	"github.com/gin-gonic/gin"
)

// rawCLIArgs models the raw dump of a server command line, including an
// argument with spaces, to prove the page data carries it verbatim.
const rawCLIArgs = `executor-dashboard -database "/var/lib/fileexplorer.sqlite" -root /srv/files -agent-id executor-agent`

func testConfig(t *testing.T, databasePath string) executor.Config {
	t.Helper()
	rootPath := t.TempDir()
	return executor.Config{
		Settings: launchsettings.Settings{
			DatabasePath: databasePath, RootPath: rootPath, GatewayURL: "http://127.0.0.1:18789",
			FileExplorerURL: "http://127.0.0.1:8080", AgentID: "executor-agent",
		},
		InstructionsPath: filepath.Join(rootPath, "instructions.md"),
		CLIArgs:          rawCLIArgs,
	}
}

func newTestController(t *testing.T, databasePath string) *executorController {
	t.Helper()
	config := testConfig(t, databasePath)
	store, err := sessions.OpenStore(filepath.Join(t.TempDir(), "task-sessions.sqlite"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	controller, err := newExecutorController(config, slog.LevelInfo, store, "")
	if err != nil {
		t.Fatalf("newExecutorController: %v", err)
	}
	t.Cleanup(controller.Close)
	return controller
}

func TestIdleSnapshotCarriesSessionSummary(t *testing.T) {
	controller := newTestController(t, filepath.Join(t.TempDir(), "missing.sqlite"))
	snapshot := controller.Snapshot()

	if snapshot.Status != "idle" {
		t.Errorf("Status = %q, want %q", snapshot.Status, "idle")
	}
	if snapshot.Logs != "" || snapshot.LastErr != "" {
		t.Errorf("idle snapshot = %+v, want no logs and no last error", snapshot)
	}
	if snapshot.AgentID != "executor-agent" {
		t.Errorf("AgentID = %q, want %q", snapshot.AgentID, "executor-agent")
	}
	if snapshot.CLIArgs != rawCLIArgs {
		t.Errorf("CLIArgs = %q, want raw dump %q", snapshot.CLIArgs, rawCLIArgs)
	}
	if !snapshot.StartedAt.IsZero() {
		t.Errorf("StartedAt = %v, want zero before the first run", snapshot.StartedAt)
	}
}

func TestFailedRunSnapshotCarriesSessionSummary(t *testing.T) {
	// The database file does not exist, so the run fails while opening the
	// index, before any network traffic.
	controller := newTestController(t, filepath.Join(t.TempDir(), "missing.sqlite"))
	if err := controller.Start(""); err != nil {
		t.Fatalf("Start: %v", err)
	}
	snapshot := waitForControllerStatus(t, controller, "failed")

	if snapshot.LastErr == "" {
		t.Error("LastErr empty, want the run failure message")
	}
	if snapshot.AgentID != "executor-agent" {
		t.Errorf("AgentID = %q, want %q", snapshot.AgentID, "executor-agent")
	}
	if snapshot.CLIArgs != rawCLIArgs {
		t.Errorf("CLIArgs = %q, want raw dump %q", snapshot.CLIArgs, rawCLIArgs)
	}
	if snapshot.StartedAt.IsZero() {
		t.Error("StartedAt = zero, want the run start time")
	}
}

func TestSnapshotStaysSafeToCallConcurrently(t *testing.T) {
	controller := newTestController(t, filepath.Join(t.TempDir(), "missing.sqlite"))
	if err := controller.Start(""); err != nil {
		t.Fatalf("Start: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				snapshot := controller.Snapshot()
				if snapshot.AgentID != "executor-agent" || snapshot.CLIArgs != rawCLIArgs {
					t.Errorf("concurrent Snapshot = %+v, want agent-id and CLI-args unchanged", snapshot)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestPageDataCarriesSessionSummaryForEveryStatus(t *testing.T) {
	startedAt := time.Date(2026, 11, 24, 12, 30, 5, 0, time.UTC)
	statuses := []struct {
		status  string
		running bool
		busy    bool
	}{
		{status: "idle", running: false, busy: false},
		{status: "running", running: true, busy: true},
		{status: "stopping", running: false, busy: true},
		{status: "completed", running: false, busy: false},
		{status: "failed", running: false, busy: false},
	}
	query := url.Values{"refresh": {"5"}, "theme": {"dark"}, "error": {"boom"}}
	for _, tc := range statuses {
		t.Run(tc.status, func(t *testing.T) {
			snapshot := executorSnapshot{
				Status:    tc.status,
				Logs:      "log line",
				LastErr:   "last error",
				AgentID:   "executor-agent",
				CLIArgs:   rawCLIArgs,
				StartedAt: startedAt,
			}
			data := pageData(snapshot, query, []string{"docs", "docs/deep"}, nil)

			if data.Status != tc.status {
				t.Errorf("Status = %q, want %q", data.Status, tc.status)
			}
			if data.Logs != "log line" || data.LastErr != "last error" || data.Error != "boom" {
				t.Errorf("logs/last-error/error = %q/%q/%q, want the snapshot values", data.Logs, data.LastErr, data.Error)
			}
			if data.Refresh != 5 || data.Theme != "dark" || data.NextTheme != "light" {
				t.Errorf("refresh/theme/next-theme = %d/%q/%q, want 5/dark/light", data.Refresh, data.Theme, data.NextTheme)
			}
			if data.Running != tc.running || data.Busy != tc.busy {
				t.Errorf("running/busy = %v/%v, want %v/%v for status %q", data.Running, data.Busy, tc.running, tc.busy, tc.status)
			}
			if data.AgentID != "executor-agent" {
				t.Errorf("AgentID = %q, want %q", data.AgentID, "executor-agent")
			}
			if data.CLIArgs != rawCLIArgs {
				t.Errorf("CLIArgs = %q, want raw dump %q", data.CLIArgs, rawCLIArgs)
			}
			if !data.StartedAt.Equal(startedAt) {
				t.Errorf("StartedAt = %v, want %v", data.StartedAt, startedAt)
			}
			if !data.HasSession {
				t.Error("HasSession = false, want true")
			}
			if want := "2026-11-24 12:30:05"; data.StartedFormatted != want {
				t.Errorf("StartedFormatted = %q, want %q", data.StartedFormatted, want)
			}
			if data.Duration == "" {
				t.Error("Duration empty, want the live elapsed time")
			}
			if want := []string{"docs", "docs/deep"}; !reflect.DeepEqual(data.Subdirectories, want) {
				t.Errorf("Subdirectories = %#v, want %#v", data.Subdirectories, want)
			}
			if data.SubdirectoryHint != "" {
				t.Errorf("SubdirectoryHint = %q, want none", data.SubdirectoryHint)
			}
		})
	}
}

func TestPageDataWithoutSessionShowsEmptyState(t *testing.T) {
	snapshot := executorSnapshot{
		Status:  "idle",
		AgentID: "executor-agent",
		CLIArgs: rawCLIArgs,
	}
	data := pageData(snapshot, url.Values{}, nil, nil)

	if data.HasSession {
		t.Error("HasSession = true, want false before the first run")
	}
	if data.Duration != "" {
		t.Errorf("Duration = %q, want empty before the first run", data.Duration)
	}
	if data.StartedFormatted != "" {
		t.Errorf("StartedFormatted = %q, want empty before the first run", data.StartedFormatted)
	}
	if !data.FinishedAt.IsZero() {
		t.Errorf("FinishedAt = %v, want zero before the first run", data.FinishedAt)
	}
}

func TestPageDataShowsAcceptedSessionBeforeRunStarts(t *testing.T) {
	snapshot := executorSnapshot{
		Status:       "running",
		AgentID:      "executor-agent",
		CLIArgs:      rawCLIArgs,
		Subdirectory: "docs/deep",
	}
	data := pageData(snapshot, url.Values{}, nil, nil)

	if !data.HasSession {
		t.Fatal("HasSession = false, want true once a run is accepted")
	}
	if data.Subdirectory != "docs/deep" || data.CLIArgs != rawCLIArgs {
		t.Errorf("session details = subdirectory %q, CLI args %q; want selected subdirectory and configured args", data.Subdirectory, data.CLIArgs)
	}
	if data.StartedFormatted != "" || data.Duration != "" {
		t.Errorf("start time/duration = %q/%q, want blank until the executor records StartedAt", data.StartedFormatted, data.Duration)
	}
}

func TestSessionDuration(t *testing.T) {
	startedAt := time.Date(2026, 11, 24, 12, 30, 0, 0, time.UTC)
	cases := []struct {
		name     string
		snapshot executorSnapshot
		want     string
	}{
		{name: "before first run", snapshot: executorSnapshot{}, want: ""},
		{
			name:     "finished run",
			snapshot: executorSnapshot{StartedAt: startedAt, FinishedAt: startedAt.Add(3*time.Minute + 24*time.Second)},
			want:     "3m24s",
		},
		{
			name:     "clamps negative elapsed to zero",
			snapshot: executorSnapshot{StartedAt: startedAt, FinishedAt: startedAt.Add(-time.Minute)},
			want:     "0s",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sessionDuration(tc.snapshot); got != tc.want {
				t.Errorf("sessionDuration = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDashboardRouterPreservesRouteMethods(t *testing.T) {
	app, err := newDashboard(testConfig(t, filepath.Join(t.TempDir(), "missing.sqlite")), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	for _, tc := range []struct {
		method string
		path   string
		status int
		allow  string
	}{
		{method: http.MethodGet, path: "/settings", status: http.StatusOK},
		{method: http.MethodHead, path: "/settings", status: http.StatusOK},
		{method: http.MethodGet, path: "/settings/", status: http.StatusNotFound},
		{method: http.MethodGet, path: "/start", status: http.StatusMethodNotAllowed, allow: http.MethodPost},
		{method: http.MethodGet, path: "/missing", status: http.StatusNotFound},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, tc.status, rec.Body.String())
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
			}
			if tc.path == "/settings" && rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
			}
			if tc.allow != "" && rec.Header().Get("Allow") != tc.allow {
				t.Errorf("Allow = %q, want %q", rec.Header().Get("Allow"), tc.allow)
			}
		})
	}
}

func TestDashboardServesOnlyEmbeddedBootstrapAsset(t *testing.T) {
	app, err := newDashboard(testConfig(t, filepath.Join(t.TempDir(), "missing.sqlite")), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	css := httptest.NewRecorder()
	app.ServeHTTP(css, httptest.NewRequest(http.MethodGet, "/static/bootstrap.min.css", nil))
	if css.Code != http.StatusOK || css.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Fatalf("stylesheet status=%d content-type=%q", css.Code, css.Header().Get("Content-Type"))
	}
	if got := css.Header().Get("Cache-Control"); got != "public, max-age=3600" {
		t.Fatalf("stylesheet cache policy=%q", got)
	}

	head := httptest.NewRecorder()
	app.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/static/bootstrap.min.css", nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("stylesheet HEAD status=%d body=%d bytes", head.Code, head.Body.Len())
	}
	for _, target := range []string{"/static/", "/static/BOOTSTRAP-LICENSE.txt", "/static/bootstrap.min.css/", "/static/../templates/index.html"} {
		response := httptest.NewRecorder()
		app.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
		if response.Code != http.StatusNotFound {
			t.Errorf("GET %s status=%d, want 404", target, response.Code)
		}
	}
	post := httptest.NewRecorder()
	app.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/static/bootstrap.min.css", nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("stylesheet POST status=%d, want 405", post.Code)
	}
}

func TestShowRendersDashboardPage(t *testing.T) {
	app, err := newDashboard(testConfig(t, filepath.Join(t.TempDir(), "missing.sqlite")), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	req := httptest.NewRequest("GET", "/?refresh=5&theme=dark", nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if contentType := rec.Header().Get("Content-Type"); contentType != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q, want text/html; charset=utf-8", contentType)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	body, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Executor dashboard", "idle", "refresh", "dark", "Session summary", "Pending files", "No session yet", `id="executor-logs"`, "logs.scrollTop = logs.scrollHeight"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("rendered page missing %q", want)
		}
	}
}

func TestShowRendersSessionSummaryCard(t *testing.T) {
	app, err := newDashboard(testConfig(t, filepath.Join(t.TempDir(), "missing.sqlite")), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	if err := app.controller.Start(""); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitForControllerStatus(t, app.controller, "failed")

	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Session summary",
		"Agent ID",
		"executor-agent",
		"CLI args",
		"fileexplorer.sqlite",
		"-root /srv/files",
		"Status",
		"failed",
		"Started",
		"Duration",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered page missing %q", want)
		}
	}
	if strings.Contains(body, "No session yet") {
		t.Error("rendered page shows the idle empty state, want the session values")
	}
}

func waitForControllerStatus(t *testing.T, controller *executorController, want string) executorSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snapshot := controller.Snapshot()
		if snapshot.Status == want {
			return snapshot
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for status %q; last = %+v", want, controller.Snapshot())
	return executorSnapshot{}
}

func TestShowRendersPendingFilesView(t *testing.T) {
	cases := []struct {
		name    string
		entries []sessions.PendingEntry
		want    []string
		unwant  []string
	}{
		{
			name:   "empty pending set",
			want:   []string{"Pending files", "No pending files"},
			unwant: []string{"Carried over", "Newly discovered"},
		},
		{
			name: "partial pending set",
			entries: []sessions.PendingEntry{
				{Path: "carried/report.txt", Carried: true},
				{Path: "fresh/data.txt"},
			},
			want: []string{
				"Pending files", "2 unfinished",
				"carried/report.txt", "Carried over",
				"fresh/data.txt", "Newly discovered",
			},
			unwant: []string{"No pending files"},
		},
		{
			name: "full pending set",
			entries: []sessions.PendingEntry{
				{Path: "carried/report.txt", Carried: true},
				{Path: "fresh/data.txt"},
				{Path: "fresh/notes.txt"},
			},
			want: []string{
				"Pending files", "3 unfinished",
				"carried/report.txt", "Carried over",
				"fresh/data.txt", "Newly discovered",
				"fresh/notes.txt", "Newly discovered",
			},
			unwant: []string{"No pending files"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, err := newDashboard(testConfig(t, filepath.Join(t.TempDir(), "missing.sqlite")), slog.LevelInfo, "")
			if err != nil {
				t.Fatalf("newDashboard: %v", err)
			}
			t.Cleanup(app.Close)

			if err := app.controller.Start(""); err != nil {
				t.Fatalf("Start: %v", err)
			}
			snapshot := waitForControllerStatus(t, app.controller, "failed")
			if snapshot.SessionID == "" {
				t.Fatal("Start: session ID is empty")
			}
			if err := app.store.SetPendingSet(context.Background(), snapshot.SessionID, tc.entries); err != nil {
				t.Fatalf("SetPendingSet: %v", err)
			}

			req := httptest.NewRequest("GET", "/", nil)
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
			}
			body := rec.Body.String()
			for _, want := range tc.want {
				if !strings.Contains(body, want) {
					t.Errorf("rendered page missing %q", want)
				}
			}
			for _, absent := range tc.unwant {
				if strings.Contains(body, absent) {
					t.Errorf("rendered page unexpectedly contains %q", absent)
				}
			}
		})
	}
}

func TestResumeFailedSessionAfterDashboardRestartUsesSavedConfiguration(t *testing.T) {
	dir := t.TempDir()
	savedDatabase := filepath.Join(dir, "saved-fileexplorer.sqlite")
	createManifestFixture(t, savedDatabase, nil, nil)
	savedRoot := filepath.Join(dir, "saved-root")
	if err := os.MkdirAll(savedRoot, 0o755); err != nil {
		t.Fatalf("create saved root: %v", err)
	}
	storePath := filepath.Join(dir, "task-sessions.sqlite")
	store, err := sessions.OpenStore(storePath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	saved, err := store.Create(context.Background(), sessions.Record{
		AgentID: "saved-agent", RootDirectory: savedRoot, Subdirectory: "docs",
		DatabaseFile: savedDatabase, Status: sessions.StatusFailed,
		LastError: "gateway unavailable", FinishedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Create saved session: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close initial store: %v", err)
	}

	refreshServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer refreshServer.Close()
	base := testConfig(t, filepath.Join(dir, "wrong-fileexplorer.sqlite"))
	base.FileExplorerURL = refreshServer.URL
	base.AgentID = "fresh-agent"
	app, err := newDashboard(base, slog.LevelInfo, storePath)
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)
	if snapshot := app.controller.Snapshot(); snapshot.Status != "idle" || snapshot.AgentID != "fresh-agent" {
		t.Fatalf("dashboard implicitly resumed saved session: %+v", snapshot)
	}

	form := url.Values{"session_id": {saved.ID}}
	req := httptest.NewRequest("POST", "/start", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "error=") {
		t.Fatalf("selected-session response = %d %q, want a successful redirect", rec.Code, rec.Header().Get("Location"))
	}

	snapshot := waitForControllerStatus(t, app.controller, "completed")
	if snapshot.AgentID != "saved-agent" || snapshot.Subdirectory != "docs" {
		t.Errorf("resumed session summary = %+v, want saved agent and subdirectory", snapshot)
	}
	persisted, err := app.store.Get(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("Get resumed record: %v", err)
	}
	if persisted.Status != sessions.StatusEnded || persisted.AgentID != "saved-agent" ||
		persisted.RootDirectory != savedRoot || persisted.Subdirectory != "docs" || persisted.DatabaseFile != savedDatabase {
		t.Errorf("persisted resumed session = %+v, want ended record with original configuration", persisted)
	}
}

func TestResumeIgnoresFormSubdirectory(t *testing.T) {
	dir := t.TempDir()
	savedDatabase := filepath.Join(dir, "saved-fileexplorer.sqlite")
	createManifestFixture(t, savedDatabase, nil, nil)
	savedRoot := filepath.Join(dir, "saved-root")
	if err := os.MkdirAll(savedRoot, 0o755); err != nil {
		t.Fatalf("create saved root: %v", err)
	}
	storePath := filepath.Join(dir, "task-sessions.sqlite")
	store, err := sessions.OpenStore(storePath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	saved, err := store.Create(context.Background(), sessions.Record{
		AgentID: "saved-agent", RootDirectory: savedRoot, Subdirectory: "docs",
		DatabaseFile: savedDatabase, Status: sessions.StatusFailed,
		LastError: "gateway unavailable", FinishedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Create saved session: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close initial store: %v", err)
	}

	refreshServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer refreshServer.Close()
	base := testConfig(t, filepath.Join(dir, "wrong-fileexplorer.sqlite"))
	base.FileExplorerURL = refreshServer.URL
	base.AgentID = "fresh-agent"
	app, err := newDashboard(base, slog.LevelInfo, storePath)
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	// A resume request must use the saved configuration even when the form
	// carries a subdirectory selection. An unknown value would reject a fresh
	// start, so this pins the resume path to the saved record.
	form := url.Values{"session_id": {saved.ID}, "subdirectory": {"stale-subdirectory"}}
	req := httptest.NewRequest("POST", "/start", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "error=") {
		t.Fatalf("resume response = %d %q, want a successful redirect without subdirectory validation", rec.Code, rec.Header().Get("Location"))
	}

	snapshot := waitForControllerStatus(t, app.controller, "completed")
	if snapshot.AgentID != "saved-agent" || snapshot.Subdirectory != "docs" {
		t.Errorf("resumed session summary = %+v, want saved agent and subdirectory", snapshot)
	}
}

func createIndexedFile(t *testing.T, root, databasePath, relativePath, content string) {
	t.Helper()
	filePath := filepath.Join(root, filepath.FromSlash(relativePath))
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		t.Fatalf("create file directory: %v", err)
	}
	if err := os.WriteFile(filePath, []byte(content), 0o600); err != nil {
		t.Fatalf("write indexed file: %v", err)
	}
	createManifestFixture(t, databasePath, []string{filepath.ToSlash(relativePath)}, nil)
}

func postStart(t *testing.T, app *dashboard, subdirectory string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{}
	if subdirectory != "" {
		form.Set("subdirectory", subdirectory)
	}
	req := httptest.NewRequest("POST", "/start", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	return rec
}

func redirectLocation(t *testing.T, rec *httptest.ResponseRecorder) url.Values {
	t.Helper()
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	location := rec.Header().Get("Location")
	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatalf("Location %q is not a URL: %v", location, err)
	}
	return parsed.Query()
}

func TestStartRejectsUnknownSubdirectory(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "fileexplorer.sqlite")
	createManifestFixture(t, databasePath,
		[]string{"root.txt", "docs/notes.md"},
		[]string{"docs"},
	)
	app, err := newDashboard(testConfig(t, databasePath), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	query := redirectLocation(t, postStart(t, app, "does-not-exist"))
	if got := query.Get("error"); !strings.Contains(got, "not in the file list") {
		t.Errorf("redirect error = %q, want it to say the subdirectory is not in the file list", got)
	}
	if snapshot := app.controller.Snapshot(); snapshot.Status != "idle" {
		t.Errorf("status = %q, want idle: a rejected selection must not start a run", snapshot.Status)
	}
}

func TestStartRejectsSubdirectoryWhenManifestUnavailable(t *testing.T) {
	app, err := newDashboard(testConfig(t, filepath.Join(t.TempDir(), "missing.sqlite")), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	query := redirectLocation(t, postStart(t, app, "docs"))
	if got := query.Get("error"); !strings.Contains(got, "file list is unavailable") {
		t.Errorf("redirect error = %q, want the unavailable-file-list message", got)
	}
	if snapshot := app.controller.Snapshot(); snapshot.Status != "idle" {
		t.Errorf("status = %q, want idle: an unverifiable selection must not start a run", snapshot.Status)
	}
}

func TestStartAppliesSelectedSubdirectory(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "fileexplorer.sqlite")
	createManifestFixture(t, databasePath,
		[]string{"root.txt", "docs/notes.md", "docs/deep/page.md"},
		[]string{"docs", "docs/deep"},
	)
	requestStarted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestStarted <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	config := testConfig(t, databasePath)
	config.FileExplorerURL = server.URL
	config.HTTPClient = server.Client()
	app, err := newDashboard(config, slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	query := redirectLocation(t, postStart(t, app, "docs/deep"))
	if got := query.Get("error"); got != "" {
		t.Fatalf("redirect error = %q, want none for a manifest-listed subdirectory", got)
	}
	select {
	case <-requestStarted:
		// Keep the asynchronous executor run blocked in fileexplorer refresh
		// while inspecting the accepted session state below.
	case <-time.After(5 * time.Second):
		t.Fatal("executor did not reach the fileexplorer refresh request")
	}

	snapshot := app.controller.Snapshot()
	if snapshot.Status != "running" {
		t.Fatalf("status = %q, want running after a valid start", snapshot.Status)
	}
	if snapshot.Subdirectory != "docs/deep" {
		t.Errorf("snapshot Subdirectory = %q, want the selection %q", snapshot.Subdirectory, "docs/deep")
	}
	if !strings.HasSuffix(snapshot.CLIArgs, " -subdirectory docs/deep") {
		t.Errorf("snapshot CLIArgs = %q, want it to carry the -subdirectory flag for the run", snapshot.CLIArgs)
	}

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `aria-label="Subdirectory: docs/deep"`) {
		t.Error("rendered session summary missing the applied subdirectory")
	}
	if !strings.Contains(body, " -subdirectory docs/deep") {
		t.Error("rendered CLI args missing the applied -subdirectory flag")
	}

	if err := app.controller.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	waitForControllerStatus(t, app.controller, "stopped")
}

func TestStartEmptySelectionKeepsWholeRoot(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "fileexplorer.sqlite")
	createManifestFixture(t, databasePath,
		[]string{"root.txt", "docs/notes.md"},
		[]string{"docs"},
	)
	app, err := newDashboard(testConfig(t, databasePath), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	query := redirectLocation(t, postStart(t, app, ""))
	if got := query.Get("error"); got != "" {
		t.Fatalf("redirect error = %q, want none for the root selection", got)
	}

	snapshot := app.controller.Snapshot()
	if snapshot.Status != "running" {
		t.Fatalf("status = %q, want running after a valid start", snapshot.Status)
	}
	if snapshot.Subdirectory != "" {
		t.Errorf("snapshot Subdirectory = %q, want empty for the whole-root behavior", snapshot.Subdirectory)
	}
	if strings.Contains(snapshot.CLIArgs, "-subdirectory") {
		t.Errorf("snapshot CLIArgs = %q, must not gain a -subdirectory flag for the whole root", snapshot.CLIArgs)
	}
}

func createManifestFixture(t *testing.T, databasePath string, files []string, directories []string) {
	t.Helper()

	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.Exec("CREATE TABLE files (path TEXT PRIMARY KEY, name TEXT NOT NULL, is_dir INTEGER NOT NULL DEFAULT 0, size INTEGER NOT NULL DEFAULT 0, mtime INTEGER NOT NULL DEFAULT 0)"); err != nil {
		t.Fatal(err)
	}
	for _, directory := range directories {
		if _, err := db.Exec("INSERT INTO files (path, name, is_dir, size, mtime) VALUES (?, ?, 1, 0, 0)", directory, filepath.Base(directory)); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range files {
		if _, err := db.Exec("INSERT INTO files (path, name, is_dir, size, mtime) VALUES (?, ?, 0, 1, 1)", file, filepath.Base(file)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestShowRendersSubdirectoryControlOnlyForFreshSession(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "fileexplorer.sqlite")
	createManifestFixture(t, databasePath, nil, nil)
	app, err := newDashboard(testConfig(t, databasePath), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	for _, record := range []sessions.Record{
		{ID: "paused-session", AgentID: "agent-paused", RootDirectory: "/saved/files", Subdirectory: "docs", DatabaseFile: "/saved/index.sqlite", Status: sessions.StatusPaused},
		{ID: "active-session", AgentID: "agent-active", RootDirectory: "/active/files", DatabaseFile: "/active/index.sqlite", Status: sessions.StatusActive},
	} {
		if _, err := app.store.Create(context.Background(), record); err != nil {
			t.Fatalf("Create saved session %q: %v", record.ID, err)
		}
	}

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("show status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<link href="/static/bootstrap.min.css" rel="stylesheet">`,
		`data-bs-theme="light"`, `id="run-heading"`, `>Run<`,
		`id="fresh-session-heading"`, `>Start a fresh session<`, `>Start fresh session<`,
		`id="resume-heading"`, `>Resume a saved session<`,
		`name="subdirectory"`, `id="subdirectory"`,
		`name="session_id" value="paused-session"`, `agent-paused`, `>paused<`, `/docs`, `>Resume<`,
		`name="session_id" value="active-session"`, `agent-active`, `>active<`,
		`type="submit" disabled>Resume<`, `type="submit" disabled>Stop executor<`,
		`d-flex flex-column flex-md-row align-items-md-end gap-3`,
		`col-12 col-md-6`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered page missing %q", want)
		}
	}
	if got := strings.Count(body, `name="subdirectory"`); got != 1 {
		t.Errorf("rendered page has %d subdirectory controls, want exactly one", got)
	}
	for _, gone := range []string{`Choose a task session`, `Continue with selection`, `id="session-fresh"`, `type="radio"`} {
		if strings.Contains(body, gone) {
			t.Errorf("rendered page still contains %q", gone)
		}
	}

	// Run controls are grouped in visual and keyboard order. Start and Stop
	// appear together before Resume, while the fresh form has no session_id.
	runHeading := strings.Index(body, `id="run-heading"`)
	freshHeading := strings.Index(body, `id="fresh-session-heading"`)
	startButton := strings.Index(body, `>Start fresh session<`)
	stopButton := strings.Index(body, `>Stop executor<`)
	resumeHeading := strings.Index(body, `id="resume-heading"`)
	subdirectoryControl := strings.Index(body, `id="subdirectory"`)
	if runHeading == -1 || freshHeading == -1 || startButton == -1 || stopButton == -1 || resumeHeading == -1 || subdirectoryControl == -1 {
		t.Fatalf("rendered page is missing Run controls: run=%d fresh=%d subdirectory=%d start=%d stop=%d resume=%d", runHeading, freshHeading, subdirectoryControl, startButton, stopButton, resumeHeading)
	}
	if !(runHeading < freshHeading && freshHeading < subdirectoryControl && subdirectoryControl < startButton && startButton < stopButton && stopButton < resumeHeading) {
		t.Errorf("Run controls must appear in Run / fresh session / Stop / Resume order; got run=%d fresh=%d subdirectory=%d start=%d stop=%d resume=%d", runHeading, freshHeading, subdirectoryControl, startButton, stopButton, resumeHeading)
	}
	runSection := body[runHeading:resumeHeading]
	if got := strings.Count(runSection, `btn-primary`); got != 1 {
		t.Errorf("Run area has %d primary-styled buttons, want exactly one", got)
	}
	if !strings.Contains(runSection, `class="btn btn-outline-danger"`) {
		t.Error("Stop executor should use a non-primary danger style")
	}
	if strings.Contains(runSection, `name="session_id"`) {
		t.Error("fresh-session section must not include a session_id control")
	}
	resumeSection := body[resumeHeading:]
	for _, want := range []string{`name="session_id" value="paused-session"`, `name="session_id" value="active-session"`} {
		if !strings.Contains(resumeSection, want) {
			t.Errorf("resume section missing %q", want)
		}
	}

	if strings.Contains(strings.ToLower(runSection), "<script") {
		t.Error("rendered selector must not include client-side JavaScript")
	}
}

// TestShowArmsTwoStepDeleteForSavedSession covers the two-step delete for a
// saved session: a first click (GET with arming=<id>) arms a clearly labeled
// "Confirm permanent deletion" action, and only that armed action performs the
// POST. Active sessions stay undeletable, and nothing is deleted in a single
// click.
func TestShowArmsTwoStepDeleteForSavedSession(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "fileexplorer.sqlite")
	createManifestFixture(t, databasePath, nil, nil)
	app, err := newDashboard(testConfig(t, databasePath), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	for _, record := range []sessions.Record{
		{ID: "paused-session", AgentID: "agent-paused", RootDirectory: "/saved/files", DatabaseFile: "/saved/index.sqlite", Status: sessions.StatusPaused},
		{ID: "active-session", AgentID: "agent-active", RootDirectory: "/active/files", DatabaseFile: "/active/index.sqlite", Status: sessions.StatusActive},
	} {
		if _, err := app.store.Create(context.Background(), record); err != nil {
			t.Fatalf("Create saved session %q: %v", record.ID, err)
		}
	}

	// Unarmed: the saved session offers a first-click delete control, but no
	// confirm button, no hidden confirmation form, and no checkbox/`form=`
	// association. The active session offers no delete control at all.
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("show status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `arming=paused-session`) {
		t.Error("unarmed page missing the first-click delete control for the saved session")
	}
	for _, gone := range []string{
		`>Confirm permanent deletion<`,
		`form="delete-session-`,
		`name="confirm" value="yes"`,
		`confirm-delete-`,
		`arming=active-session`,
		"I confirm permanent deletion",
	} {
		if strings.Contains(body, gone) {
			t.Errorf("unarmed page must not contain %q", gone)
		}
	}
	if !strings.Contains(body, "Active sessions cannot be deleted.") {
		t.Error("active session must remain undeletable")
	}
	controlsStart := strings.Index(body, `aria-labelledby="controls-heading"`)
	logsStart := strings.Index(body, `id="logs-heading"`)
	if controlsStart < 0 || logsStart <= controlsStart {
		t.Fatal("rendered page is missing the controls or logs section")
	}
	if strings.Contains(strings.ToLower(body[controlsStart:logsStart]), "<script") {
		t.Error("two-step delete controls must not use client-side JavaScript")
	}

	// Armed: the saved session's card now offers the clearly labeled confirm
	// action that POSTs to /sessions/delete with the server-side confirmation,
	// while the active session offers none. Exactly one confirm action renders.
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "/?arming=paused-session&refresh=5&theme=dark", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("armed show status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	armed := rec.Body.String()
	if got := strings.Count(armed, `>Confirm permanent deletion<`); got != 1 {
		t.Errorf("armed page has %d confirm actions, want exactly one (the saved session)", got)
	}
	if !strings.Contains(armed, `/sessions/delete?refresh=5&amp;theme=dark`) {
		t.Error("armed confirm form must POST to /sessions/delete, carrying refresh and theme")
	}
	if !strings.Contains(armed, `name="confirm" value="yes"`) {
		t.Error("armed confirm form must carry the server-side confirmation")
	}
	if !strings.Contains(armed, `name="session_id" value="paused-session"`) {
		t.Error("armed confirm form must target the saved session")
	}
	if !strings.Contains(armed, "Active sessions cannot be deleted.") {
		t.Error("active session must remain undeletable in the armed state")
	}
}

func TestDeleteSessionRequiresConfirmationAndRemovesHistory(t *testing.T) {
	app, err := newDashboard(testConfig(t, filepath.Join(t.TempDir(), "fileexplorer.sqlite")), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	saved, err := app.store.Create(context.Background(), sessions.Record{
		ID: "delete-me", AgentID: "saved-agent", RootDirectory: "/saved/root",
		DatabaseFile: "/saved/index.sqlite", Status: sessions.StatusPaused,
	})
	if err != nil {
		t.Fatalf("Create saved session: %v", err)
	}

	unconfirmed := url.Values{"session_id": {saved.ID}}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/sessions/delete", strings.NewReader(unconfirmed.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	app.ServeHTTP(response, request)
	if response.Code != http.StatusSeeOther || !strings.Contains(response.Header().Get("Location"), "confirm+permanent+deletion") {
		t.Fatalf("unconfirmed delete response = %d %q, want confirmation error redirect", response.Code, response.Header().Get("Location"))
	}
	if _, err := app.store.Get(context.Background(), saved.ID); err != nil {
		t.Fatalf("unconfirmed deletion removed the record: %v", err)
	}

	missingID := url.Values{"confirm": {"yes"}}
	response = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/sessions/delete", strings.NewReader(missingID.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	app.ServeHTTP(response, request)
	if got := redirectLocation(t, response).Get("error"); !strings.Contains(got, "session ID is required") {
		t.Errorf("missing-ID delete error = %q, want ID validation", got)
	}

	active, err := app.store.Create(context.Background(), sessions.Record{
		ID: "active-session", AgentID: "active-agent", RootDirectory: "/active/root",
		DatabaseFile: "/active/index.sqlite", Status: sessions.StatusActive,
	})
	if err != nil {
		t.Fatalf("Create active session: %v", err)
	}
	activeForm := url.Values{"session_id": {active.ID}, "confirm": {"yes"}}
	response = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/sessions/delete", strings.NewReader(activeForm.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	app.ServeHTTP(response, request)
	if got := redirectLocation(t, response).Get("error"); !strings.Contains(got, "still active") {
		t.Errorf("active-session delete error = %q, want active-session validation", got)
	}
	if _, err := app.store.Get(context.Background(), active.ID); err != nil {
		t.Errorf("active session was deleted: %v", err)
	}

	confirmed := url.Values{"session_id": {saved.ID}, "confirm": {"yes"}}
	response = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/sessions/delete?refresh=5&theme=dark", strings.NewReader(confirmed.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	app.ServeHTTP(response, request)
	if response.Code != http.StatusSeeOther || !strings.Contains(response.Header().Get("Location"), "notice=session_deleted") {
		t.Fatalf("confirmed delete response = %d %q, want successful redirect", response.Code, response.Header().Get("Location"))
	}
	if _, err := app.store.Get(context.Background(), saved.ID); !errors.Is(err, sessions.ErrNotFound) {
		t.Errorf("Get deleted session error = %v, want sessions.ErrNotFound", err)
	}
	page := httptest.NewRecorder()
	app.ServeHTTP(page, httptest.NewRequest(http.MethodGet, response.Header().Get("Location"), nil))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Saved session history deleted.") {
		t.Errorf("dashboard after deletion = %d; body missing deletion notice", page.Code)
	}
	if strings.Contains(page.Body.String(), "delete-me") {
		t.Error("deleted session remains available in dashboard history")
	}
	resumeForm := url.Values{"session_id": {saved.ID}}
	resumeResponse := httptest.NewRecorder()
	resumeRequest := httptest.NewRequest(http.MethodPost, "/start", strings.NewReader(resumeForm.Encode()))
	resumeRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	app.ServeHTTP(resumeResponse, resumeRequest)
	if got := redirectLocation(t, resumeResponse).Get("error"); !strings.Contains(got, "task session not found") {
		t.Errorf("resume deleted session error = %q, want missing-session rejection", got)
	}
}

func TestShowRendersSubdirectorySelectFromManifest(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "fileexplorer.sqlite")
	createManifestFixture(t, databasePath,
		[]string{"root.txt", "docs/notes.md", "docs/deep/page.md", "misc/file.txt"},
		[]string{"docs", "docs/deep"},
	)
	app, err := newDashboard(testConfig(t, databasePath), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}

	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()

	for _, want := range []string{
		`<select class="form-select" id="subdirectory" name="subdirectory">`,
		`<option value="" selected>All files (root)</option>`,
		`<option value="docs">docs</option>`,
		`<option value="docs/deep">docs/deep</option>`,
		`<option value="misc">misc</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered page missing %q", want)
		}
	}
	if strings.Contains(body, "The subdirectory list is unavailable") {
		t.Error("degradation hint rendered, want none")
	}

	startForm := strings.Index(body, `action="/start`)
	if startForm == -1 {
		t.Fatal("start form missing from the page")
	}
	rest := body[startForm:]
	selectIdx := strings.Index(rest, `name="subdirectory"`)
	formClose := strings.Index(rest, "</form>")
	if selectIdx == -1 || formClose == -1 || selectIdx > formClose {
		t.Fatalf("select not inside the /start form (select=%d close=%d)", selectIdx, formClose)
	}

	if want := `<option value="" selected>All files (root)</option>`; strings.Index(body, want) != strings.Index(body, "<option value=") {
		t.Error("first option is not the selected root option")
	}
}

func TestShowRefreshesSubdirectorySelectFromManifestOnEveryRequest(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "fileexplorer.sqlite")
	createManifestFixture(t, databasePath,
		[]string{"docs/notes.md"},
		[]string{"docs"},
	)
	app, err := newDashboard(testConfig(t, databasePath), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	render := func() string {
		t.Helper()
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest("GET", "/?refresh=2", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("show status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
		}
		return rec.Body.String()
	}

	first := render()
	if !strings.Contains(first, `name="subdirectory"`) || !strings.Contains(first, `<option value="docs">docs</option>`) {
		t.Fatalf("first refreshed page did not populate the subdirectory control: %s", first)
	}
	if strings.Contains(first, `<option value="archive">archive</option>`) {
		t.Fatal("first page unexpectedly contains a directory not yet in the manifest")
	}

	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO files (path, name, is_dir, size, mtime) VALUES (?, ?, 1, 0, 0)", "archive", "archive"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO files (path, name, is_dir, size, mtime) VALUES (?, ?, 0, 1, 1)", "archive/readme.md", "readme.md"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	second := render()
	if !strings.Contains(second, `name="subdirectory"`) || !strings.Contains(second, `<option value="docs">docs</option>`) || !strings.Contains(second, `<option value="archive">archive</option>`) {
		t.Fatalf("subdirectory control was not refreshed from the changed manifest: %s", second)
	}
}

func TestShowRendersRootOnlyWhenManifestCannotBeRead(t *testing.T) {
	app, err := newDashboard(testConfig(t, filepath.Join(t.TempDir(), "missing.sqlite")), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}

	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()

	if !strings.Contains(body, `name="subdirectory"`) {
		t.Error("subdirectory select missing")
	}
	if !strings.Contains(body, `<option value="" selected>All files (root)</option>`) {
		t.Error("root option missing")
	}
	if strings.Contains(body, `<option value="docs"`) {
		t.Error("extra option rendered without a readable manifest")
	}
	if !strings.Contains(body, "The subdirectory list is unavailable") {
		t.Error("degradation hint missing")
	}
}

func TestShowRendersOneClickRefreshIntervals(t *testing.T) {
	app, err := newDashboard(testConfig(t, filepath.Join(t.TempDir(), "missing.sqlite")), slog.LevelInfo, "")
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	t.Cleanup(app.Close)

	// A deletable saved session exercises the action URLs that only render
	// when saved history exists.
	if _, err := app.store.Create(context.Background(), sessions.Record{
		ID: "paused-session", AgentID: "agent-paused", RootDirectory: "/saved/files", DatabaseFile: "/saved/index.sqlite", Status: sessions.StatusPaused,
	}); err != nil {
		t.Fatalf("Create saved session: %v", err)
	}

	intervals := []int{0, 2, 5, 10, 30}
	for _, active := range intervals {
		t.Run(strconv.Itoa(active), func(t *testing.T) {
			req := httptest.NewRequest("GET", "/?refresh="+strconv.Itoa(active)+"&theme=dark", nil)
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
			}
			body := rec.Body.String()
			if !strings.Contains(body, `data-bs-theme="dark"`) {
				t.Error("rendered page should preserve the requested dark theme")
			}
			for _, interval := range intervals {
				button := refreshButton(body, interval)
				if button == "" {
					t.Fatalf("rendered page has no refresh button for interval %d", interval)
				}
				wantActive := interval == active
				if active := strings.Contains(button, " btn-primary"); active != wantActive {
					t.Errorf("interval %d marked active = %v, want %v (button: %s)", interval, active, wantActive, button)
				}
			}
			if strings.Contains(body, ">Apply<") {
				t.Error("the Apply button is still rendered; every interval must apply on a single click")
			}
			if active == 5 {
				for _, want := range []string{`/start?refresh=5&amp;theme=dark`, `/stop?refresh=5&amp;theme=dark`, `arming=paused-session&amp;refresh=5&amp;theme=dark`} {
					if !strings.Contains(body, want) {
						t.Errorf("rendered action URL missing %q", want)
					}
				}
			}
		})
	}
}

// refreshButton returns the <button> element that submits the given refresh
// interval, or "" when the rendered page has no such control.
func refreshButton(body string, interval int) string {
	rest := body
	for {
		start := strings.Index(rest, "<button")
		if start == -1 {
			return ""
		}
		end := strings.Index(rest[start:], "</button>")
		if end == -1 {
			return ""
		}
		button := rest[start : start+end+len("</button>")]
		if strings.Contains(button, `name="refresh"`) && strings.Contains(button, fmt.Sprintf(`value="%d"`, interval)) {
			return button
		}
		rest = rest[start+1:]
	}
}

func TestPendingReporterRefreshesDashboardQueueAndOrigins(t *testing.T) {
	store, err := sessions.OpenStore(filepath.Join(t.TempDir(), "task-sessions.sqlite"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	record, err := store.Create(context.Background(), sessions.Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: sessions.StatusActive,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	manager := newTaskSessionManager(executor.Config{}, store, nil, "")
	report := manager.pendingReporter(record.ID, []string{"b.txt"})
	if err := report([]string{"b.txt", "c.txt"}); err != nil {
		t.Fatalf("persist initial refresh: %v", err)
	}
	if err := report([]string{"aa.txt", "b.txt", "c.txt"}); err != nil {
		t.Fatalf("persist next refresh: %v", err)
	}

	got, err := store.PendingProgress(context.Background(), record.ID)
	if err != nil {
		t.Fatalf("PendingProgress: %v", err)
	}
	if len(got) != 3 || got[0].Path != "aa.txt" || got[1].Path != "b.txt" || got[2].Path != "c.txt" {
		t.Fatalf("PendingProgress = %+v, want refreshed aa.txt, b.txt, c.txt queue", got)
	}
	if got[0].Origin != sessions.OriginNew || got[1].Origin != sessions.OriginCarried || got[2].Origin != sessions.OriginNew {
		t.Errorf("refreshed origins = %s, %s, %s, want new, carried, new", got[0].Origin, got[1].Origin, got[2].Origin)
	}
}

func TestAccountSettingsEqualityIgnoresIdentityAndIncludesEditableFields(t *testing.T) {
	base := sessions.DefaultAccountSettings()
	base.ID = "account-one"
	if !accountSettingsEqual(base, sessions.AccountSettings{ID: "account-two", Host: base.Host, Port: base.Port,
		Settings: base.Settings, Instructions: base.Instructions, AppendNearestInstructions: base.AppendNearestInstructions}) {
		t.Fatal("account identity alone must not count as a settings change")
	}

	mutations := []struct {
		name   string
		change func(*sessions.AccountSettings)
	}{
		{"host", func(a *sessions.AccountSettings) { a.Host += "-changed" }},
		{"port", func(a *sessions.AccountSettings) { a.Port = "8082" }},
		{"database path", func(a *sessions.AccountSettings) { a.DatabasePath += ".new" }},
		{"root path", func(a *sessions.AccountSettings) { a.RootPath += "/new" }},
		{"fileexplorer URL", func(a *sessions.AccountSettings) { a.FileExplorerURL += "/new" }},
		{"Gateway URL", func(a *sessions.AccountSettings) { a.GatewayURL += "/new" }},
		{"agent ID", func(a *sessions.AccountSettings) { a.AgentID += "-new" }},
		{"subdirectory", func(a *sessions.AccountSettings) { a.Subdirectory = "docs" }},
		{"instructions", func(a *sessions.AccountSettings) { a.Instructions += " changed" }},
		{"append-nearest", func(a *sessions.AccountSettings) { a.AppendNearestInstructions = !a.AppendNearestInstructions }},
	}
	for _, mutation := range mutations {
		t.Run(mutation.name, func(t *testing.T) {
			changed := base
			mutation.change(&changed)
			if accountSettingsEqual(base, changed) {
				t.Fatal("changed editable setting was treated as unchanged")
			}
		})
	}
}

func TestSharedSettingsAssignmentPreservesAccountOnlyValues(t *testing.T) {
	account := sessions.AccountSettings{
		ID: "account-id", Host: "127.0.0.1", Port: "8081", Instructions: "account prompt",
		AppendNearestInstructions: true,
	}
	want := launchsettings.Settings{
		DatabasePath: "/data/index.sqlite", RootPath: "/data/files", Subdirectory: "docs",
		FileExplorerURL: "https://files.example", GatewayURL: "https://gateway.example", AgentID: "writer",
	}
	account.Settings = want
	config := testConfig(t, "/old/index.sqlite")
	config.Settings = account.Settings
	if config.Settings != want {
		t.Fatalf("runtime settings = %+v, want %+v", config.Settings, want)
	}
	if account.ID != "account-id" || account.Host != "127.0.0.1" || account.Port != "8081" ||
		account.Instructions != "account prompt" || !account.AppendNearestInstructions {
		t.Fatalf("launch settings changed account-only values: %+v", account)
	}
}

func TestSaveSettingsPreservesIdentityOnNoopAndRollsBackInvalidRuntimeConfig(t *testing.T) {
	dir := t.TempDir()
	databasePath := filepath.Join(dir, "fileexplorer.sqlite")
	createManifestFixture(t, databasePath, nil, nil)
	config := testConfig(t, databasePath)
	config.AuthToken = "runtime-secret"
	app, err := newDashboard(config, slog.LevelInfo, filepath.Join(dir, "sessions.sqlite"))
	if err != nil {
		t.Fatalf("newDashboard: %v", err)
	}
	defer app.Close()

	post := func(account sessions.AccountSettings, gatewayURL string) *httptest.ResponseRecorder {
		t.Helper()
		form := url.Values{
			"host": {account.Host}, "port": {account.Port}, "database_path": {account.DatabasePath},
			"root_path": {account.RootPath}, "fileexplorer_url": {account.FileExplorerURL},
			"gateway_url": {gatewayURL}, "agent_id": {account.AgentID},
			"subdirectory": {account.Subdirectory}, "instructions": {account.Instructions},
		}
		if account.AppendNearestInstructions {
			form.Set("append_nearest_instructions", "on")
		}
		req := httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		app.ServeHTTP(response, req)
		return response
	}

	original := app.account
	response := post(original, original.GatewayURL)
	if !strings.Contains(response.Header().Get("Location"), "notice=settings_unchanged") || app.account.ID != original.ID {
		t.Fatalf("unchanged settings response/account = %d %q / %q; account identity should remain", response.Code, response.Header().Get("Location"), app.account.ID)
	}

	changed := original
	changed.AgentID = "writer"
	response = post(changed, changed.GatewayURL)
	if !strings.Contains(response.Header().Get("Location"), "notice=settings_saved") || app.account.ID == original.ID ||
		app.account.AgentID != changed.AgentID || app.config.AgentID != changed.AgentID {
		t.Fatalf("changed settings were not replaced: %d %q, account=%+v runtime agent=%q", response.Code, response.Header().Get("Location"), app.account, app.config.AgentID)
	}

	// The form accepts this URL, while executor validation rejects credentials
	// embedded in the URL. Rejection must happen before account replacement.
	updated := app.account
	response = post(updated, "https://user:pass@gateway.example")
	if !strings.Contains(response.Header().Get("Location"), "error=") || app.account.ID != updated.ID || app.config.GatewayURL != updated.GatewayURL {
		t.Fatalf("invalid runtime config changed account/controller: %d %q, account ID=%q runtime URL=%q", response.Code, response.Header().Get("Location"), app.account.ID, app.config.GatewayURL)
	}
	if app.config.AuthToken != "runtime-secret" {
		t.Fatal("account projection changed the runtime authentication token")
	}
}

func TestAccountSettingsFromFormReadsInstructionsPreferences(t *testing.T) {
	form := url.Values{
		"host": {"127.0.0.1"}, "port": {"8081"}, "database_path": {"index.sqlite"},
		"root_path": {"."}, "fileexplorer_url": {"http://127.0.0.1:8080"},
		"gateway_url": {"http://127.0.0.1:18789"}, "agent_id": {"main"},
		"instructions": {"First line\nSecond line"}, "append_nearest_instructions": {"on"},
	}
	request := httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = request
	settingsForm, err := accountSettingsFromForm(context)
	settings := settingsForm.accountSettings()
	if err != nil {
		t.Fatalf("accountSettingsFromForm() error = %v", err)
	}
	if settings.Instructions != "First line\nSecond line" || !settings.AppendNearestInstructions {
		t.Errorf("parsed instruction settings = %q/%t", settings.Instructions, settings.AppendNearestInstructions)
	}
	form.Del("append_nearest_instructions")
	request = httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	context, _ = gin.CreateTestContext(httptest.NewRecorder())
	context.Request = request
	settingsForm, err = accountSettingsFromForm(context)
	settings = settingsForm.accountSettings()
	if err != nil {
		t.Fatalf("accountSettingsFromForm() without checkbox error = %v", err)
	}
	if settings.AppendNearestInstructions {
		t.Error("unchecked append-nearest-instructions setting should be false")
	}
}

func TestSettingsShowsAndResetsInstructionsFromConstantsTable(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "fileexplorer.sqlite")
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE constants_fields (field_name TEXT PRIMARY KEY NOT NULL)`,
		`CREATE TABLE constants_values (field_name TEXT PRIMARY KEY NOT NULL, value TEXT NOT NULL)`,
		`INSERT INTO constants_fields (field_name) VALUES ('instructions')`,
		`INSERT INTO constants_values (field_name, value) VALUES ('instructions', 'Suggested from constants table')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("initialize constants: %v", err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	config := testConfig(t, databasePath)
	initial := sessions.DefaultAccountSettings()
	initial.DatabasePath = databasePath
	initial.RootPath = config.RootPath
	initial.Instructions = "Current account instructions"
	app, err := newDashboardWithAccountSettings(config, slog.LevelInfo, filepath.Join(t.TempDir(), "sessions.sqlite"), initial)
	if err != nil {
		t.Fatalf("newDashboardWithAccountSettings: %v", err)
	}
	defer app.Close()

	get := httptest.NewRecorder()
	app.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/settings", nil))
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), "Current account instructions") || !strings.Contains(get.Body.String(), "Suggested from constants table") {
		t.Fatalf("GET /settings = %d, body %q; want current and suggested instructions", get.Code, get.Body.String())
	}

	postSettings := func(instructions string, reset bool) {
		t.Helper()
		account := app.account
		form := url.Values{
			"host": {account.Host}, "port": {account.Port}, "database_path": {account.DatabasePath},
			"root_path": {account.RootPath}, "fileexplorer_url": {account.FileExplorerURL},
			"gateway_url": {account.GatewayURL}, "agent_id": {account.AgentID},
			"subdirectory": {account.Subdirectory}, "instructions": {instructions},
		}
		if account.AppendNearestInstructions {
			form.Set("append_nearest_instructions", "on")
		}
		if reset {
			form.Set("reset_instructions", "1")
		}
		request := httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		app.ServeHTTP(response, request)
		if response.Code != http.StatusSeeOther {
			t.Fatalf("POST /settings = %d, body %q; want redirect", response.Code, response.Body.String())
		}
	}

	postSettings("Edited account instructions", false)
	if app.account.Instructions != "Edited account instructions" {
		t.Fatalf("saved instructions = %q, want edited account instructions", app.account.Instructions)
	}
	postSettings("ignored submitted text", true)
	if app.account.Instructions != "Suggested from constants table" {
		t.Fatalf("reset instructions = %q, want value read from constants table", app.account.Instructions)
	}
}
