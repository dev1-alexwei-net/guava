package sessions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dev1-alexwei-net/guava/internal/launchsettings"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

func TestStorePersistsSessionConfigurationAndLifecycleAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.sqlite")
	startedAt := time.Date(2026, 11, 25, 12, 13, 14, 123, time.UTC)
	initial := Record{
		AgentID:       "writer",
		RootDirectory: "/srv/guava",
		Subdirectory:  "project/tasks-session-persistence",
		DatabaseFile:  "/data/fileexplorer.sqlite",
		Status:        StatusActive,
		StartedAt:     startedAt,
	}
	store, err := OpenStore(path)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	created, err := store.Create(context.Background(), initial)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create: %v", err)
	}
	if created.ID == "" {
		require.FailNow(t, fmt.Sprint("Create returned empty ID"))
	}
	assertUUIDv4(t, created.ID)
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		require.FailNowf(t, "test assertion failed", "Create returned unset timestamps: %+v", created)
	}
	if err := store.Close(); err != nil {
		require.FailNowf(t, "test assertion failed", "Close: %v", err)
	}

	store, err = OpenStore(path)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "reopen store: %v", err)
	}
	defer store.Close()

	loaded, err := store.Get(context.Background(), created.ID)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Get after reopen: %v", err)
	}
	if loaded.ID != created.ID || loaded.AgentID != initial.AgentID ||
		loaded.RootDirectory != initial.RootDirectory ||
		loaded.Subdirectory != initial.Subdirectory ||
		loaded.DatabaseFile != initial.DatabaseFile || loaded.Status != initial.Status ||
		!loaded.StartedAt.Equal(startedAt) ||
		!loaded.CreatedAt.Equal(created.CreatedAt) ||
		!loaded.UpdatedAt.Equal(created.UpdatedAt) {
		assert.Failf(t, "test assertion failed", "loaded record = %+v, want stored session identity, configuration, lifecycle, and timestamps", loaded)
	}
}

func TestStoreCreatePreservesCallerProvidedIDAcrossUpdateAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.sqlite")
	const suppliedID = "imported-session-id"
	store, err := OpenStore(path)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	created, err := store.Create(context.Background(), Record{
		ID: suppliedID, AgentID: "writer", RootDirectory: "/srv/guava",
		DatabaseFile: "/data/fileexplorer.sqlite", Status: StatusActive,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create with supplied ID: %v", err)
	}
	if created.ID != suppliedID {
		require.FailNowf(t, "test assertion failed", "Create ID = %q, want supplied ID %q", created.ID, suppliedID)
	}

	updated, err := store.Update(context.Background(), Record{
		ID: suppliedID, AgentID: "writer", RootDirectory: "/srv/guava",
		DatabaseFile: "/data/fileexplorer.sqlite", Status: StatusPaused,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Update supplied ID: %v", err)
	}
	if updated.ID != suppliedID {
		require.FailNowf(t, "test assertion failed", "Update ID = %q, want supplied ID %q", updated.ID, suppliedID)
	}
	if err := store.Close(); err != nil {
		require.FailNowf(t, "test assertion failed", "Close: %v", err)
	}

	store, err = OpenStore(path)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "reopen store: %v", err)
	}
	defer store.Close()
	loaded, err := store.Get(context.Background(), suppliedID)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Get supplied ID after reopen: %v", err)
	}
	if loaded.ID != suppliedID || loaded.Status != StatusPaused {
		assert.Failf(t, "test assertion failed", "loaded record = %+v, want supplied ID %q and paused status", loaded, suppliedID)
	}
}

func assertUUIDv4(t *testing.T, value string) {
	t.Helper()
	id, err := uuid.Parse(value)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "ID %q is not a UUID: %v", value, err)
	}
	if id.Version() != 4 || id.Variant() != uuid.RFC4122 {
		assert.Failf(t, "test assertion failed", "ID %q has version %d and variant %v, want UUIDv4/RFC4122", value, id.Version(), id.Variant())
	}
}

func TestStoreUpdatesLifecycleAndListsRecords(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	first, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusActive,
		StartedAt: time.Now().UTC(),
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create: %v", err)
	}

	finishedAt := time.Now().UTC().Add(time.Second)
	updated, err := store.Update(context.Background(), Record{
		ID: first.ID, AgentID: "agent", RootDirectory: "/files", Subdirectory: "docs",
		DatabaseFile: "/data/index.sqlite", Status: StatusFailed, StartedAt: first.StartedAt,
		FinishedAt: finishedAt, LastError: "gateway unavailable",
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Update: %v", err)
	}
	if updated.Status != StatusFailed || updated.Subdirectory != "docs" || updated.LastError != "gateway unavailable" {
		assert.Failf(t, "test assertion failed", "Update returned %+v, want the updated config and failure state", updated)
	}
	if updated.UpdatedAt.Before(first.CreatedAt) {
		assert.Failf(t, "test assertion failed", "UpdatedAt = %v, before CreatedAt %v", updated.UpdatedAt, first.CreatedAt)
	}

	loaded, err := store.Get(context.Background(), first.ID)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Get updated record: %v", err)
	}
	if loaded.Status != StatusFailed || !loaded.FinishedAt.Equal(finishedAt) || loaded.LastError != "gateway unavailable" {
		assert.Failf(t, "test assertion failed", "Get after update = %+v, want the latest lifecycle state", loaded)
	}

	records, err := store.List(context.Background())
	if err != nil {
		require.FailNowf(t, "test assertion failed", "List: %v", err)
	}
	if len(records) != 1 || records[0].ID != first.ID {
		assert.Failf(t, "test assertion failed", "List = %+v, want one updated record with ID %q", records, first.ID)
	}
}

func TestStoreDeleteRemovesSavedSessionHistory(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	record, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusPaused,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create: %v", err)
	}
	if err := store.Delete(context.Background(), record.ID); err != nil {
		require.FailNowf(t, "test assertion failed", "Delete: %v", err)
	}
	if _, err := store.Get(context.Background(), record.ID); !errors.Is(err, ErrNotFound) {
		assert.Failf(t, "test assertion failed", "Get deleted record error = %v, want ErrNotFound", err)
	}
	records, err := store.List(context.Background())
	if err != nil {
		require.FailNowf(t, "test assertion failed", "List: %v", err)
	}
	if len(records) != 0 {
		assert.Failf(t, "test assertion failed", "List after delete = %+v, want no saved history", records)
	}
	if err := store.Delete(context.Background(), record.ID); !errors.Is(err, ErrNotFound) {
		assert.Failf(t, "test assertion failed", "Delete missing record error = %v, want ErrNotFound", err)
	}
	if err := store.Delete(context.Background(), ""); err == nil {
		assert.Fail(t, fmt.Sprint("Delete empty ID succeeded, want validation error"))
	}
}

func TestRecoverInterruptedPausesOnlyActiveSessions(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	active, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusActive,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create active: %v", err)
	}
	failed, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusFailed, LastError: "gateway timeout",
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create failed: %v", err)
	}

	if err := store.RecoverInterrupted(context.Background()); err != nil {
		require.FailNowf(t, "test assertion failed", "RecoverInterrupted: %v", err)
	}
	gotActive, err := store.Get(context.Background(), active.ID)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Get recovered session: %v", err)
	}
	if gotActive.Status != StatusPaused || gotActive.LastError == "" || gotActive.FinishedAt.IsZero() {
		assert.Failf(t, "test assertion failed", "recovered active session = %+v, want paused with interruption details", gotActive)
	}
	gotFailed, err := store.Get(context.Background(), failed.ID)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Get failed session: %v", err)
	}
	if gotFailed.Status != StatusFailed || gotFailed.LastError != "gateway timeout" {
		assert.Failf(t, "test assertion failed", "failed session changed during recovery = %+v, want its prior failure preserved", gotFailed)
	}
}

func TestStoreRejectsInvalidRecordsAndReportsMissingIDs(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	if _, err := store.Create(context.Background(), Record{}); err == nil {
		require.FailNow(t, fmt.Sprint("Create(empty) succeeded, want required configuration validation"))
	}
	if _, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: "unknown",
	}); err == nil {
		require.FailNow(t, fmt.Sprint("Create(invalid status) succeeded"))
	}
	if _, err := store.Get(context.Background(), "missing"); !errors.Is(err, ErrNotFound) {
		assert.Failf(t, "test assertion failed", "Get(missing) error = %v, want ErrNotFound", err)
	}
	if _, err := store.Update(context.Background(), Record{
		ID: "missing", AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusPaused,
	}); !errors.Is(err, ErrNotFound) {
		assert.Failf(t, "test assertion failed", "Update(missing) error = %v, want ErrNotFound", err)
	}
	records, err := store.List(context.Background())
	if err != nil {
		require.FailNowf(t, "test assertion failed", "List: %v", err)
	}
	if len(records) != 0 {
		assert.Failf(t, "test assertion failed", "List after rejected creates = %d records, want 0", len(records))
	}
}

func TestStorePersistsFileProgressAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.sqlite")
	store, err := OpenStore(path)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}

	record, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusActive,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create: %v", err)
	}
	for _, entry := range []FileProgress{
		{SessionID: record.ID, Path: "a.txt", Status: ProgressCompleted},
		{SessionID: record.ID, Path: "b.txt", Status: ProgressPending},
		{SessionID: record.ID, Path: "c.txt", Status: ProgressCompleted},
	} {
		if _, err := store.SaveFileProgress(context.Background(), entry); err != nil {
			require.FailNowf(t, "test assertion failed", "SaveFileProgress(%s): %v", entry.Path, err)
		}
	}
	if err := store.Close(); err != nil {
		require.FailNowf(t, "test assertion failed", "Close: %v", err)
	}

	store, err = OpenStore(path)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "reopen store: %v", err)
	}
	defer store.Close()

	rows, err := store.ListFileProgress(context.Background(), record.ID)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "ListFileProgress: %v", err)
	}
	if len(rows) != 3 {
		require.FailNowf(t, "test assertion failed", "ListFileProgress = %+v, want 3 rows", rows)
	}
	statuses := make(map[string]ProgressStatus, len(rows))
	for _, row := range rows {
		if row.SessionID != record.ID {
			require.FailNowf(t, "test assertion failed", "row session = %q, want %q", row.SessionID, record.ID)
		}
		statuses[row.Path] = row.Status
	}
	if statuses["a.txt"] != ProgressCompleted || statuses["b.txt"] != ProgressPending || statuses["c.txt"] != ProgressCompleted {
		assert.Failf(t, "test assertion failed", "statuses = %#v, want a/c completed and b pending", statuses)
	}

	completed, err := store.CompletedPaths(context.Background(), record.ID)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "CompletedPaths: %v", err)
	}
	if len(completed) != 2 || (completed[0] != "a.txt" && completed[0] != "c.txt") || (completed[1] != "a.txt" && completed[1] != "c.txt") || completed[0] == completed[1] {
		assert.Failf(t, "test assertion failed", "CompletedPaths = %#v, want a.txt and c.txt in order", completed)
	}
	completed, err = store.CompletedPaths(context.Background(), "missing")
	if err != nil || len(completed) != 0 {
		assert.Failf(t, "test assertion failed", "CompletedPaths(missing) = %#v, %v, want empty with no error", completed, err)
	}
}

func TestStoreFileProgressValidatesInputAndRespectsSessionScope(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	record, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusActive,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create: %v", err)
	}

	if _, err := store.SaveFileProgress(context.Background(), FileProgress{Path: "a.txt", Status: ProgressPending}); err == nil {
		assert.Fail(t, fmt.Sprint("SaveFileProgress(empty session) succeeded"))
	}
	if _, err := store.SaveFileProgress(context.Background(), FileProgress{SessionID: record.ID, Status: ProgressPending}); err == nil {
		assert.Fail(t, fmt.Sprint("SaveFileProgress(empty path) succeeded"))
	}
	if _, err := store.SaveFileProgress(context.Background(), FileProgress{SessionID: record.ID, Path: "a.txt", Status: "bogus"}); err == nil {
		assert.Fail(t, fmt.Sprint("SaveFileProgress(invalid status) succeeded"))
	}

	if _, err := store.SaveFileProgress(context.Background(), FileProgress{SessionID: record.ID, Path: "a.txt", Status: ProgressPending}); err != nil {
		require.FailNowf(t, "test assertion failed", "SaveFileProgress(valid): %v", err)
	}
	// The store is a scoped persistence layer: unknown sessions list empty and
	// never leak rows from other sessions.
	if rows, err := store.ListFileProgress(context.Background(), "missing"); err != nil || len(rows) != 0 {
		assert.Failf(t, "test assertion failed", "ListFileProgress(missing) = %+v, %v, want empty with no error", rows, err)
	}
	if rows, err := store.ListFileProgress(context.Background(), record.ID); err != nil || len(rows) != 1 || rows[0].Path != "a.txt" {
		assert.Failf(t, "test assertion failed", "ListFileProgress = %+v err=%v, want the single saved row", rows, err)
	}
}

func TestStoreMarkFileStatusTransitionsOnlyMatchingRows(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	record, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusActive,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create: %v", err)
	}
	for _, status := range []ProgressStatus{ProgressPending, ProgressCompleted} {
		if _, err := store.SaveFileProgress(context.Background(), FileProgress{
			SessionID: record.ID, Path: string(status) + ".txt", Status: status,
		}); err != nil {
			require.FailNowf(t, "test assertion failed", "SaveFileProgress(%s): %v", status, err)
		}
	}

	if err := store.MarkFileStatus(context.Background(), record.ID, ProgressPending, ProgressAborted); err != nil {
		require.FailNowf(t, "test assertion failed", "MarkFileStatus: %v", err)
	}
	// Re-running the transition on an already-aborted row must be a no-op.
	if err := store.MarkFileStatus(context.Background(), record.ID, ProgressPending, ProgressAborted); err != nil {
		require.FailNowf(t, "test assertion failed", "MarkFileStatus second pass: %v", err)
	}

	rows, err := store.ListFileProgress(context.Background(), record.ID)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "ListFileProgress: %v", err)
	}
	for _, row := range rows {
		switch row.Path {
		case "pending.txt":
			if row.Status != ProgressAborted {
				assert.Failf(t, "test assertion failed", "pending row = %s, want aborted after transition", row.Status)
			}
		case "completed.txt":
			if row.Status != ProgressCompleted {
				assert.Failf(t, "test assertion failed", "completed row = %s, want untouched completed status", row.Status)
			}
		}
	}
}

func TestStoreDeleteRemovesFileProgress(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	record, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusPaused,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create: %v", err)
	}
	if _, err := store.SaveFileProgress(context.Background(), FileProgress{SessionID: record.ID, Path: "a.txt", Status: ProgressAborted}); err != nil {
		require.FailNowf(t, "test assertion failed", "SaveFileProgress: %v", err)
	}
	if err := store.Delete(context.Background(), record.ID); err != nil {
		require.FailNowf(t, "test assertion failed", "Delete: %v", err)
	}
	rows, err := store.ListFileProgress(context.Background(), record.ID)
	if err != nil || len(rows) != 0 {
		assert.Failf(t, "test assertion failed", "ListFileProgress after delete = %+v, %v, want no saved progress", rows, err)
	}
	if completed, err := store.CompletedPaths(context.Background(), record.ID); err != nil || len(completed) != 0 {
		assert.Failf(t, "test assertion failed", "CompletedPaths after delete = %#v, %v, want empty with no error", completed, err)
	}
}

func TestRecoverInterruptedAbortsOnlyUnfinishedFileProgress(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	active, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusActive,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create active: %v", err)
	}
	paused, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusPaused,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create paused: %v", err)
	}
	for _, entry := range []FileProgress{
		{SessionID: active.ID, Path: "done.txt", Status: ProgressCompleted},
		{SessionID: active.ID, Path: "left-off.txt", Status: ProgressPending},
		{SessionID: paused.ID, Path: "stranded.txt", Status: ProgressPending},
	} {
		if _, err := store.SaveFileProgress(context.Background(), entry); err != nil {
			require.FailNowf(t, "test assertion failed", "SaveFileProgress(%s): %v", entry.Path, err)
		}
	}

	if err := store.RecoverInterrupted(context.Background()); err != nil {
		require.FailNowf(t, "test assertion failed", "RecoverInterrupted: %v", err)
	}

	wantStatus := map[string]ProgressStatus{
		"done.txt":     ProgressCompleted,
		"left-off.txt": ProgressAborted,
		"stranded.txt": ProgressAborted,
	}
	wantCount := map[string]int{active.ID: 2, paused.ID: 1}
	for _, id := range []string{active.ID, paused.ID} {
		rows, err := store.ListFileProgress(context.Background(), id)
		if err != nil {
			require.FailNowf(t, "test assertion failed", "ListFileProgress(%s): %v", id, err)
		}
		if len(rows) != wantCount[id] {
			require.FailNowf(t, "test assertion failed", "ListFileProgress(%s) = %+v, want %d rows", id, rows, wantCount[id])
		}
		for _, row := range rows {
			if want := wantStatus[row.Path]; row.Status != want {
				assert.Failf(t, "test assertion failed", "session %s file %s = %s, want %s", id, row.Path, row.Status, want)
			}
		}
	}
}

func TestStorePendingPathsListsOnlyUnfinishedFilesInPathOrder(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	record, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusPaused,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create: %v", err)
	}
	for _, entry := range []FileProgress{
		{SessionID: record.ID, Path: "a.txt", Status: ProgressCompleted},
		{SessionID: record.ID, Path: "c.txt", Status: ProgressAborted},
		{SessionID: record.ID, Path: "b.txt", Status: ProgressPending},
	} {
		if _, err := store.SaveFileProgress(context.Background(), entry); err != nil {
			require.FailNowf(t, "test assertion failed", "SaveFileProgress(%s): %v", entry.Path, err)
		}
	}

	got, err := store.PendingPaths(context.Background(), record.ID)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "PendingPaths: %v", err)
	}
	if want := []string{"b.txt", "c.txt"}; !reflect.DeepEqual(got, want) {
		require.FailNowf(t, "test assertion failed", "PendingPaths = %#v, want the pending and aborted files in path order %#v", got, want)
	}

	if got, err := store.PendingPaths(context.Background(), "unknown"); err != nil || len(got) != 0 {
		assert.Failf(t, "test assertion failed", "PendingPaths(unknown) = %#v, %v, want empty with no error", got, err)
	}
	if _, err := store.PendingPaths(context.Background(), ""); err == nil {
		assert.Fail(t, fmt.Sprint("PendingPaths(\"\") succeeded, want error"))
	}
}

func TestStoreSetPendingSetReplacesUnfinishedSet(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	record, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusPaused,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create: %v", err)
	}
	for _, entry := range []FileProgress{
		{SessionID: record.ID, Path: "a.txt", Status: ProgressCompleted},
		{SessionID: record.ID, Path: "b.txt", Status: ProgressPending},
		{SessionID: record.ID, Path: "c.txt", Status: ProgressAborted},
	} {
		if _, err := store.SaveFileProgress(context.Background(), entry); err != nil {
			require.FailNowf(t, "test assertion failed", "SaveFileProgress(%s): %v", entry.Path, err)
		}
	}

	// Surviving unfinished files keep their place and are classified as
	// carried over, new files join the set as newly discovered, and
	// unfinished files left out of the set are dropped while completed
	// files stay completed.
	if err := store.SetPendingSet(context.Background(), record.ID, []PendingEntry{
		{Path: "d.txt"},
		{Path: "b.txt", Carried: true},
	}); err != nil {
		require.FailNowf(t, "test assertion failed", "SetPendingSet: %v", err)
	}
	if got, err := store.PendingPaths(context.Background(), record.ID); err != nil {
		require.FailNowf(t, "test assertion failed", "PendingPaths after replace: %v", err)
	} else if want := []string{"b.txt", "d.txt"}; !reflect.DeepEqual(got, want) {
		assert.Failf(t, "test assertion failed", "PendingPaths = %#v, want %#v", got, want)
	}
	rows, err := store.ListFileProgress(context.Background(), record.ID)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "ListFileProgress: %v", err)
	}
	wantStatus := map[string]ProgressStatus{"a.txt": ProgressCompleted, "b.txt": ProgressPending, "d.txt": ProgressPending}
	wantOrigin := map[string]Origin{"a.txt": OriginNew, "b.txt": OriginCarried, "d.txt": OriginNew}
	if len(rows) != len(wantStatus) {
		require.FailNowf(t, "test assertion failed", "ListFileProgress = %+v, want exactly %v", rows, wantStatus)
	}
	for _, row := range rows {
		if want, ok := wantStatus[row.Path]; !ok {
			assert.Failf(t, "test assertion failed", "ListFileProgress kept file %s = %+v, want it dropped", row.Path, row)
		} else if row.Status != want {
			assert.Failf(t, "test assertion failed", "file %s = %s, want %s", row.Path, row.Status, want)
		}
		if want := wantOrigin[row.Path]; row.Origin != want {
			assert.Failf(t, "test assertion failed", "file %s origin = %s, want %s", row.Path, row.Origin, want)
		}
	}

	// A rejected update leaves the persisted set untouched.
	if err := store.SetPendingSet(context.Background(), record.ID, []PendingEntry{{Path: "e.txt"}, {Path: ""}}); err == nil {
		assert.Fail(t, fmt.Sprint("SetPendingSet with an empty path succeeded, want error"))
	}
	if got, err := store.PendingPaths(context.Background(), record.ID); err != nil {
		require.FailNowf(t, "test assertion failed", "PendingPaths after rejected update: %v", err)
	} else if want := []string{"b.txt", "d.txt"}; !reflect.DeepEqual(got, want) {
		assert.Failf(t, "test assertion failed", "PendingPaths after rejected update = %#v, want %#v", got, want)
	}

	// Replacing with an empty set clears the unfinished files and keeps the
	// completed ones.
	if err := store.SetPendingSet(context.Background(), record.ID, nil); err != nil {
		require.FailNowf(t, "test assertion failed", "SetPendingSet(nil): %v", err)
	}
	if got, err := store.PendingPaths(context.Background(), record.ID); err != nil || len(got) != 0 {
		assert.Failf(t, "test assertion failed", "PendingPaths after clear = %#v, %v, want empty", got, err)
	}
	if completed, err := store.CompletedPaths(context.Background(), record.ID); err != nil {
		require.FailNowf(t, "test assertion failed", "CompletedPaths after clear: %v", err)
	} else if want := []string{"a.txt"}; !reflect.DeepEqual(completed, want) {
		assert.Failf(t, "test assertion failed", "CompletedPaths after clear = %#v, want %#v", completed, want)
	}

	if err := store.SetPendingSet(context.Background(), "", []PendingEntry{{Path: "a.txt"}}); err == nil {
		assert.Fail(t, fmt.Sprint(`SetPendingSet("", ...) succeeded, want error`))
	}
}

// TestStorePendingProgressReportsOrigins checks that the dashboard's pending
// view reads only unfinished rows and reports each file's origin.
func TestStorePendingProgressReportsOrigins(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	record, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusPaused,
	})
	if err != nil {
		require.FailNowf(t, "test assertion failed", "Create: %v", err)
	}
	if err := store.SetPendingSet(context.Background(), record.ID, []PendingEntry{
		{Path: "carried.txt", Carried: true},
		{Path: "new.txt"},
	}); err != nil {
		require.FailNowf(t, "test assertion failed", "SetPendingSet: %v", err)
	}
	if _, err := store.SaveFileProgress(context.Background(), FileProgress{
		SessionID: record.ID, Path: "done.txt", Status: ProgressCompleted,
	}); err != nil {
		require.FailNowf(t, "test assertion failed", "SaveFileProgress: %v", err)
	}

	got, err := store.PendingProgress(context.Background(), record.ID)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "PendingProgress: %v", err)
	}
	if len(got) != 2 || got[0].Path != "carried.txt" || got[1].Path != "new.txt" {
		require.FailNowf(t, "test assertion failed", "PendingProgress = %+v, want carried.txt then new.txt in path order", got)
	}
	if got[0].Origin != OriginCarried {
		assert.Failf(t, "test assertion failed", "carried.txt origin = %s, want %s", got[0].Origin, OriginCarried)
	}
	if got[1].Origin != OriginNew {
		assert.Failf(t, "test assertion failed", "new.txt origin = %s, want %s", got[1].Origin, OriginNew)
	}

	if rows, err := store.PendingProgress(context.Background(), "unknown"); err != nil || len(rows) != 0 {
		assert.Failf(t, "test assertion failed", "PendingProgress(unknown) = %+v, %v, want empty with no error", rows, err)
	}
	if _, err := store.PendingProgress(context.Background(), ""); err == nil {
		assert.Fail(t, fmt.Sprint(`PendingProgress("") succeeded, want error`))
	}
}

// TestStoreOpenStoreMigratesOriginColumn checks that a store opened over a
// database created before the origin column existed gains the column, with
// existing rows defaulting to newly discovered.
func TestStoreOpenStoreMigratesOriginColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.sqlite")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "open legacy store: %v", err)
	}
	if _, err := legacy.Exec(`
		CREATE TABLE IF NOT EXISTS task_sessions (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			root_directory TEXT NOT NULL,
			subdirectory TEXT NOT NULL,
			database_file TEXT NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('active', 'paused', 'ended', 'failed')),
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			started_at INTEGER,
			finished_at INTEGER,
			last_error TEXT NOT NULL DEFAULT ''
		);
		INSERT INTO task_sessions
			(id, agent_id, root_directory, subdirectory, database_file, status, created_at, updated_at)
		VALUES ('legacy', 'agent', '/files', '', '/index.sqlite', 'paused', 1, 1);
		CREATE TABLE IF NOT EXISTS session_file_progress (
			session_id TEXT NOT NULL,
			file_path TEXT NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('pending', 'completed', 'aborted')),
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (session_id, file_path)
		);
		INSERT INTO session_file_progress (session_id, file_path, status, updated_at)
		VALUES ('legacy', 'old.txt', 'pending', 1)
	`); err != nil {
		legacy.Close()
		require.FailNowf(t, "test assertion failed", "seed legacy schema: %v", err)
	}
	if err := legacy.Close(); err != nil {
		require.FailNowf(t, "test assertion failed", "close legacy store: %v", err)
	}

	store, err := OpenStore(path)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "OpenStore: %v", err)
	}
	defer store.Close()

	rows, err := store.db.Query(`SELECT file_path, status, origin FROM session_file_progress WHERE session_id = 'legacy'`)
	if err != nil {
		require.FailNowf(t, "test assertion failed", "query legacy rows: %v", err)
	}
	defer rows.Close()
	if !rows.Next() {
		require.FailNow(t, fmt.Sprint("legacy row missing after migration"))
	}
	var filePath, status, origin string
	if err := rows.Scan(&filePath, &status, &origin); err != nil {
		require.FailNowf(t, "test assertion failed", "scan legacy row: %v", err)
	}
	if filePath != "old.txt" || status != "pending" {
		assert.Failf(t, "test assertion failed", "legacy row = %s/%s, want old.txt/pending", filePath, status)
	}
	if origin != string(OriginNew) {
		assert.Failf(t, "test assertion failed", "legacy row origin = %q, want %q", origin, OriginNew)
	}
	if err := rows.Err(); err != nil {
		require.FailNowf(t, "test assertion failed", "iterate legacy rows: %v", err)
	}
}

func TestEnsureAccountInitializesOnceAndPreservesExistingRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metadata.sqlite")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if _, err := legacy.Exec(`CREATE TABLE legacy_data (value TEXT); INSERT INTO legacy_data VALUES ('keep')`); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	_ = legacy.Close()

	store, err := OpenStore(path)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	initial := AccountSettings{Host: "127.0.0.2", Port: "8090", Settings: launchsettings.Settings{DatabasePath: "/data/index.sqlite", RootPath: "/data/files", GatewayURL: "http://gateway:18789", AgentID: "writer"}}
	first, err := store.EnsureAccount(context.Background(), initial)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if len(first.ID) != 36 || first.ID[8] != '-' || first.ID[13] != '-' || first.ID[18] != '-' || first.ID[23] != '-' {
		assert.Failf(t, "test assertion failed", "account ID %q is not a UUID", first.ID)
	}
	assertUUIDv4(t, first.ID)
	if first.Host != initial.Host || first.Port != initial.Port || first.DatabasePath != initial.DatabasePath || first.RootPath != initial.RootPath || first.GatewayURL != initial.GatewayURL || first.AgentID != initial.AgentID || first.FileExplorerURL != DefaultAccountSettings().FileExplorerURL || first.Instructions != DefaultAccountSettings().Instructions || !first.AppendNearestInstructions {
		assert.Failf(t, "test assertion failed", "initialized settings = %+v, want supplied values and missing-field defaults", first)
	}
	if err := store.Close(); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}

	store, err = OpenStore(path)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	defer store.Close()
	changed := AccountSettings{Host: "0.0.0.0", Port: "80", Settings: launchsettings.Settings{DatabasePath: "/changed.sqlite", RootPath: "/changed"}}
	second, err := store.EnsureAccount(context.Background(), changed)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if second != first {
		assert.Failf(t, "test assertion failed", "reopened account = %+v, want persisted account %+v", second, first)
	}
	var value string
	if err := store.db.QueryRow(`SELECT value FROM legacy_data`).Scan(&value); err != nil || value != "keep" {
		assert.Failf(t, "test assertion failed", "existing data = %q, error %v; want preserved row", value, err)
	}
}

func TestOpenStoreMigratesAccountInstructionPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-account.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	_, err = db.Exec(`CREATE TABLE executor_accounts (
		id TEXT PRIMARY KEY, singleton INTEGER NOT NULL UNIQUE CHECK (singleton = 1),
		host TEXT NOT NULL, port TEXT NOT NULL, database_path TEXT NOT NULL, root_path TEXT NOT NULL,
		fileexplorer_url TEXT NOT NULL, gateway_url TEXT NOT NULL, agent_id TEXT NOT NULL,
		subdirectory TEXT NOT NULL, created_at INTEGER NOT NULL
	);
	INSERT INTO executor_accounts VALUES ('legacy', 1, '127.0.0.1', '8081', 'index.sqlite', '.',
		'http://127.0.0.1:8080', 'http://127.0.0.1:18789', 'main', '', 1);`)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if err := db.Close(); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}

	store, err := OpenStore(path)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	defer store.Close()
	account, err := store.EnsureAccount(context.Background(), AccountSettings{})
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	defaults := DefaultAccountSettings()
	if account.Instructions != defaults.Instructions || !account.AppendNearestInstructions {
		assert.Failf(t, "test assertion failed", "migrated instruction settings = %q/%t, want %q/true", account.Instructions, account.AppendNearestInstructions, defaults.Instructions)
	}
}

func TestOpenStoreMigratesPartiallyUpgradedSchemaIdempotently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "partially-upgraded.sqlite")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	_, err = legacy.Exec(`
		CREATE TABLE task_sessions (
			id TEXT PRIMARY KEY, agent_id TEXT NOT NULL, root_directory TEXT NOT NULL,
			subdirectory TEXT NOT NULL, database_file TEXT NOT NULL,
			status TEXT NOT NULL, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
			started_at INTEGER, finished_at INTEGER, last_error TEXT NOT NULL DEFAULT ''
		);
		INSERT INTO task_sessions
			(id, agent_id, root_directory, subdirectory, database_file, status, created_at, updated_at)
		VALUES ('legacy-session', 'agent', '/files', 'docs', '/index.sqlite', 'paused', 11, 12);
		CREATE TABLE session_file_progress (
			session_id TEXT NOT NULL, file_path TEXT NOT NULL, status TEXT NOT NULL,
			updated_at INTEGER NOT NULL, PRIMARY KEY (session_id, file_path)
		);
		INSERT INTO session_file_progress (session_id, file_path, status, updated_at)
		VALUES ('legacy-session', 'keep.txt', 'pending', 13);
		CREATE TABLE executor_accounts (
			id TEXT PRIMARY KEY, singleton INTEGER NOT NULL UNIQUE,
			host TEXT NOT NULL, port TEXT NOT NULL, database_path TEXT NOT NULL,
			root_path TEXT NOT NULL, fileexplorer_url TEXT NOT NULL, gateway_url TEXT NOT NULL,
			agent_id TEXT NOT NULL, subdirectory TEXT NOT NULL, instructions TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);
		INSERT INTO executor_accounts VALUES
			('legacy-account', 1, '127.0.0.1', '8081', 'index.sqlite', '.',
			 'http://127.0.0.1:8080', 'http://127.0.0.1:18789', 'main', '',
			 'Keep these ''quoted'' instructions', 14);
	`)
	if err != nil {
		_ = legacy.Close()
		require.FailNowf(t, "test assertion failed", "seed partial legacy schema: %v", err)
	}
	if err := legacy.Close(); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}

	for attempt := 0; attempt < 2; attempt++ {
		store, err := OpenStore(path)
		if err != nil {
			require.FailNowf(t, "test assertion failed", "OpenStore attempt %d: %v", attempt+1, err)
		}
		record, err := store.Get(context.Background(), "legacy-session")
		if err != nil {
			require.FailNowf(t, "test assertion failed", "load preserved session: %v", err)
		}
		wantAccountID := ""
		if attempt > 0 {
			wantAccountID = "legacy-account"
		}
		if record.AgentID != "agent" || record.RootDirectory != "/files" || record.Subdirectory != "docs" ||
			record.DatabaseFile != "/index.sqlite" || record.Status != StatusPaused ||
			record.CreatedAt.UnixNano() != 11 || record.UpdatedAt.UnixNano() != 12 || record.AccountID != wantAccountID {
			assert.Failf(t, "test assertion failed", "migrated session = %+v, want original data with account ID %q", record, wantAccountID)
		}
		account, err := store.EnsureAccount(context.Background(), AccountSettings{})
		if err != nil {
			require.FailNowf(t, "test assertion failed", "load preserved account: %v", err)
		}
		if account.ID != "legacy-account" || account.Instructions != "Keep these 'quoted' instructions" || !account.AppendNearestInstructions {
			assert.Failf(t, "test assertion failed", "migrated account = %+v, want original instructions and default true preference", account)
		}
		var path, status, origin string
		if err := store.db.QueryRow(`SELECT file_path, status, origin FROM session_file_progress WHERE session_id = 'legacy-session'`).Scan(&path, &status, &origin); err != nil {
			require.FailNowf(t, "test assertion failed", "load preserved file progress: %v", err)
		}
		if path != "keep.txt" || status != "pending" || origin != string(OriginNew) {
			assert.Failf(t, "test assertion failed", "migrated file progress = %s/%s/%s, want keep.txt/pending/new", path, status, origin)
		}
		if err := store.Close(); err != nil {
			require.FailNow(t, fmt.Sprint(err))
		}
	}
}

func TestMigrationsPropagateSchemaQueryErrors(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if err := store.Close(); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}

	for _, test := range []struct {
		name string
		fn   func() error
	}{
		{name: "session account", fn: store.migrateSessionAccount},
		{name: "file progress origin", fn: store.migrateFileProgressOrigin},
		{name: "account instructions", fn: store.migrateAccountInstructions},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := test.fn()
			if err == nil || !strings.Contains(err.Error(), "inspect ") {
				require.FailNowf(t, "test assertion failed", "migration error = %v, want schema inspection query failure", err)
			}
		})
	}
}

func TestDeleteSessionCascadesOnlyItsProgressAcrossConnections(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	defer store.Close()
	ctx := context.Background()
	first, err := store.Create(ctx, Record{AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/index.sqlite", Status: StatusPaused})
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	second, err := store.Create(ctx, Record{AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/index.sqlite", Status: StatusPaused})
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	for _, session := range []Record{first, second} {
		if _, err := store.SaveFileProgress(ctx, FileProgress{SessionID: session.ID, Path: "task.md", Status: ProgressPending}); err != nil {
			require.FailNow(t, fmt.Sprint(err))
		}
	}

	// With no idle connections, each operation opens a fresh SQLite connection.
	store.db.SetMaxIdleConns(0)
	var enabled int
	if err := store.db.QueryRow(`PRAGMA foreign_keys`).Scan(&enabled); err != nil || enabled != 1 {
		require.FailNowf(t, "test assertion failed", "foreign_keys on a newly opened connection = %d, error %v; want 1", enabled, err)
	}
	if err := store.Delete(ctx, first.ID); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	progress, err := store.ListFileProgress(ctx, second.ID)
	if err != nil || len(progress) != 1 || progress[0].Path != "task.md" {
		assert.Failf(t, "test assertion failed", "unrelated session progress after delete = %+v, %v; want preserved", progress, err)
	}
	var remaining int
	if err := store.db.QueryRow(`SELECT count(*) FROM session_file_progress WHERE session_id = ?`, first.ID).Scan(&remaining); err != nil || remaining != 0 {
		assert.Failf(t, "test assertion failed", "deleted session progress count = %d, error %v; want 0", remaining, err)
	}
	if err := checkForeignKeys(store.db); err != nil {
		assert.Failf(t, "test assertion failed", "foreign_key_check: %v", err)
	}
	if err := store.Delete(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		assert.Failf(t, "test assertion failed", "Delete(missing) = %v, want ErrNotFound", err)
	}
}

func TestOpenStorePreservesOrphanProgressWhenMigrationCannotAddForeignKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orphaned-progress.sqlite")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	_, err = legacy.Exec(`
		CREATE TABLE task_sessions (
			id TEXT PRIMARY KEY, agent_id TEXT NOT NULL, root_directory TEXT NOT NULL,
			subdirectory TEXT NOT NULL, database_file TEXT NOT NULL, status TEXT NOT NULL,
			created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, started_at INTEGER,
			finished_at INTEGER, last_error TEXT NOT NULL DEFAULT ''
		);
		CREATE TABLE session_file_progress (
			session_id TEXT NOT NULL, file_path TEXT NOT NULL, status TEXT NOT NULL,
			updated_at INTEGER NOT NULL, PRIMARY KEY (session_id, file_path)
		);
		INSERT INTO session_file_progress VALUES ('missing-session', 'preserve.md', 'pending', 1);
	`)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if err := legacy.Close(); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if store, err := OpenStore(path); err == nil {
		store.Close()
		require.FailNow(t, fmt.Sprint("OpenStore succeeded with orphaned progress, want migration error"))
	} else if !strings.Contains(err.Error(), "orphaned progress") {
		require.FailNowf(t, "test assertion failed", "OpenStore error = %v, want orphaned progress diagnostic", err)
	}

	check, err := sql.Open("sqlite", path)
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	defer check.Close()
	var pathValue string
	if err := check.QueryRow(`SELECT file_path FROM session_file_progress WHERE session_id = 'missing-session'`).Scan(&pathValue); err != nil || pathValue != "preserve.md" {
		assert.Failf(t, "test assertion failed", "orphan row after failed migration = %q, error %v; want preserved", pathValue, err)
	}
	var hasCascade int
	if err := check.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_list('session_file_progress') WHERE "table" = 'task_sessions' AND "from" = 'session_id' AND "on_delete" = 'CASCADE')`).Scan(&hasCascade); err != nil || hasCascade != 0 {
		assert.Failf(t, "test assertion failed", "foreign key after failed migration = %d, error %v; want unchanged schema", hasCascade, err)
	}
}

func TestDeleteAccountRemovesOwnedSessionAndProgress(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	defer store.Close()
	legacy, err := store.Create(context.Background(), Record{AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusPaused})
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	account, err := store.EnsureAccount(context.Background(), AccountSettings{})
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	legacy, err = store.Get(context.Background(), legacy.ID)
	if err != nil || legacy.AccountID != account.ID {
		require.FailNowf(t, "test assertion failed", "legacy session after account initialization = %+v, error %v", legacy, err)
	}
	record, err := store.Create(context.Background(), Record{AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusPaused})
	if err != nil || record.AccountID != account.ID {
		require.FailNowf(t, "test assertion failed", "Create account-scoped session = %+v, error %v", record, err)
	}
	if _, err := store.SaveFileProgress(context.Background(), FileProgress{SessionID: record.ID, Path: "task.md", Status: ProgressCompleted}); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	const unownedID = "unowned-session"
	if _, err := store.db.Exec(`
		INSERT INTO task_sessions
			(id, agent_id, root_directory, subdirectory, database_file, status, created_at, updated_at)
		VALUES (?, 'agent', '/files', '', '/data/index.sqlite', 'paused', 1, 1)
	`, unownedID); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if _, err := store.SaveFileProgress(context.Background(), FileProgress{SessionID: unownedID, Path: "unowned.md", Status: ProgressPending}); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if err := store.DeleteAccount(context.Background(), account.ID); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	for _, id := range []string{legacy.ID, record.ID} {
		if _, err := store.Get(context.Background(), id); !errors.Is(err, ErrNotFound) {
			assert.Failf(t, "test assertion failed", "Get session %q after account deletion = %v, want ErrNotFound", id, err)
		}
	}
	if _, err := store.Get(context.Background(), unownedID); err != nil {
		assert.Failf(t, "test assertion failed", "unowned session after account deletion = %v, want preserved", err)
	}
	var progress int
	if err := store.db.QueryRow(`SELECT count(*) FROM session_file_progress`).Scan(&progress); err != nil || progress != 1 {
		assert.Failf(t, "test assertion failed", "session progress after account deletion = %d, error %v; want the unowned row preserved", progress, err)
	}
	var filePath string
	if err := store.db.QueryRow(`SELECT file_path FROM session_file_progress WHERE session_id = ?`, unownedID).Scan(&filePath); err != nil || filePath != "unowned.md" {
		assert.Failf(t, "test assertion failed", "unowned session progress = %q, error %v; want unowned.md", filePath, err)
	}
}

func TestDefaultAccountSettingsUseLoopbackAndLocalPaths(t *testing.T) {
	settings := DefaultAccountSettings()
	if settings.Host != "127.0.0.1" || settings.Port != "8081" || settings.DatabasePath != "fileexplorer.sqlite" || settings.RootPath != "." || settings.FileExplorerURL != "http://127.0.0.1:8080" || settings.GatewayURL != "http://127.0.0.1:18789" || settings.AgentID != "main" || settings.Subdirectory != "" || settings.Instructions != "Output <complete /> only when finished." || !settings.AppendNearestInstructions {
		assert.Failf(t, "test assertion failed", "DefaultAccountSettings() = %+v", settings)
	}
}

func TestReplaceAccountPreservesSessionsAndProgress(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	defer store.Close()
	ctx := context.Background()
	old, err := store.EnsureAccount(ctx, AccountSettings{})
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	session, err := store.Create(ctx, Record{AgentID: old.AgentID, RootDirectory: old.RootPath, DatabaseFile: old.DatabasePath, Status: StatusPaused})
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if _, err := store.SaveFileProgress(ctx, FileProgress{SessionID: session.ID, Path: "keep.md", Status: ProgressPending}); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	updated, err := store.ReplaceAccount(ctx, old.ID, AccountSettings{Host: "0.0.0.0", Port: "8082", Settings: launchsettings.Settings{AgentID: "writer"}, Instructions: "Review each file carefully.", AppendNearestInstructions: false})
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if updated.ID != old.ID || updated.Host != "0.0.0.0" || updated.Port != "8082" || updated.AgentID != "writer" || updated.Instructions != "Review each file carefully." || updated.AppendNearestInstructions {
		assert.Failf(t, "test assertion failed", "updated account = %+v, want same identity and submitted settings", updated)
	}
	loaded, err := store.Get(ctx, session.ID)
	if err != nil || loaded.AccountID != updated.ID {
		assert.Failf(t, "test assertion failed", "saved session after account update = %+v, %v; want preserved and linked to %q", loaded, err, updated.ID)
	}
	progress, err := store.ListFileProgress(ctx, session.ID)
	if err != nil || len(progress) != 1 || progress[0].Path != "keep.md" {
		assert.Failf(t, "test assertion failed", "file progress after account update = %+v, %v; want keep.md preserved", progress, err)
	}
	current, err := store.EnsureAccount(ctx, AccountSettings{})
	if err != nil || current.ID != updated.ID {
		assert.Failf(t, "test assertion failed", "current account = %+v, %v; want replacement %q", current, err, updated.ID)
	}
}

func TestStoreMappedReadsPropagateCancellation(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	defer store.Close()
	if _, err := store.Create(context.Background(), Record{
		AgentID: "agent", RootDirectory: "/files", DatabaseFile: "/data/index.sqlite", Status: StatusPaused,
	}); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.List(ctx); !errors.Is(err, context.Canceled) {
		assert.Failf(t, "test assertion failed", "List(canceled) error = %v, want context.Canceled", err)
	}
}

func TestReplaceAccountRollsBackWhenUpdateFails(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	defer store.Close()
	ctx := context.Background()
	account, err := store.EnsureAccount(ctx, AccountSettings{})
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	session, err := store.Create(ctx, Record{
		AgentID: account.AgentID, RootDirectory: account.RootPath, DatabaseFile: account.DatabasePath, Status: StatusPaused,
	})
	if err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if _, err := store.SaveFileProgress(ctx, FileProgress{SessionID: session.ID, Path: "keep.md", Status: ProgressPending}); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if _, err := store.db.Exec(`CREATE TRIGGER reject_account_update BEFORE UPDATE ON executor_accounts
		BEGIN SELECT RAISE(ABORT, 'test update failure'); END`); err != nil {
		require.FailNow(t, fmt.Sprint(err))
	}
	if _, err := store.ReplaceAccount(ctx, account.ID, AccountSettings{Host: "127.0.0.2"}); err == nil {
		require.FailNow(t, fmt.Sprint("ReplaceAccount succeeded despite the rejecting trigger"))
	}
	loadedAccount, err := store.EnsureAccount(ctx, AccountSettings{})
	if err != nil || loadedAccount.ID != account.ID {
		require.FailNowf(t, "test assertion failed", "account after failed replacement = %+v, %v; want original %q", loadedAccount, err, account.ID)
	}
	if _, err := store.Get(ctx, session.ID); err != nil {
		assert.Failf(t, "test assertion failed", "session after failed replacement = %v, want preserved", err)
	}
	progress, err := store.ListFileProgress(ctx, session.ID)
	if err != nil || len(progress) != 1 || progress[0].Path != "keep.md" {
		assert.Failf(t, "test assertion failed", "progress after failed replacement = %+v, %v; want preserved row", progress, err)
	}
}
