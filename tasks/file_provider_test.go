package tasks

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dev1-alexwei-net/guava/conversations"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestFileProviderPersistsPendingWorkBeforeSelectingNextFile(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "files.sqlite")
	createIndexFixture(t, databasePath, []indexedFile{
		{path: "a.txt", name: "a.txt"}, {path: "b.txt", name: "b.txt"},
	}, nil)

	refreshes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		refreshes++
		if refreshes == 2 {
			db, err := sql.Open("sqlite", databasePath)
			if !assert.NoError(t, err) {
				return
			}
			defer db.Close()
			_, err = db.Exec("INSERT INTO files (path, name, is_dir, size, mtime) VALUES (?, ?, 0, 0, 0)", "aa.txt", "aa.txt")
			assert.NoError(t, err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	var snapshots [][]string
	provider, err := NewFileProvider(context.Background(), FileProviderConfig{
		DatabasePath: databasePath, RootPath: t.TempDir(), FileExplorerURL: server.URL,
		OnPendingFiles: func(paths []string) error {
			snapshots = append(snapshots, append([]string(nil), paths...))
			return nil
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, provider.Close()) })

	var processed []string
	err = provider.Tasks(func(task conversations.Task) error {
		processed = append(processed, task.ID())
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"a.txt", "aa.txt", "b.txt"}, processed)
	assert.Equal(t, [][]string{{"a.txt", "b.txt"}, {"aa.txt", "b.txt"}, {"b.txt"}, nil}, snapshots)
}
