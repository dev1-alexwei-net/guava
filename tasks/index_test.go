package tasks

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func createIndexFixture(t *testing.T, databasePath string, entries []indexedFile, directories []string) {
	t.Helper()
	db, err := sql.Open("sqlite", databasePath)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE files (path TEXT PRIMARY KEY, name TEXT NOT NULL, is_dir INTEGER NOT NULL DEFAULT 0, size INTEGER NOT NULL DEFAULT 0, mtime INTEGER NOT NULL DEFAULT 0)")
	require.NoError(t, err)
	for _, directory := range directories {
		_, err = db.Exec("INSERT INTO files (path, name, is_dir) VALUES (?, ?, 1)", directory, filepath.Base(directory))
		require.NoError(t, err)
	}
	for _, file := range entries {
		_, err = db.Exec("INSERT INTO files (path, name, is_dir, size, mtime) VALUES (?, ?, 0, ?, ?)",
			file.path, file.name, file.size, file.mtime)
		require.NoError(t, err)
	}
}

func TestFileIndexReturnsFilesInStablePathOrder(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "files.sqlite")
	createIndexFixture(t, databasePath, []indexedFile{
		{path: "zeta.txt", name: "zeta.txt", size: 9, mtime: 3},
		{path: "dir/beta.txt", name: "beta.txt", size: 4, mtime: 2},
		{path: "alpha.txt", name: "alpha.txt", size: 5, mtime: 1},
	}, []string{"dir"})

	index, err := openFileIndex(context.Background(), databasePath)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, index.close()) })
	got, err := index.regularFiles(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []indexedFile{
		{path: "alpha.txt", name: "alpha.txt", size: 5, mtime: 1},
		{path: "dir/beta.txt", name: "beta.txt", size: 4, mtime: 2},
		{path: "zeta.txt", name: "zeta.txt", size: 9, mtime: 3},
	}, got)
}

func TestOpenFileIndexDoesNotCreateMissingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.sqlite")
	_, err := openFileIndex(context.Background(), path)
	assert.Error(t, err)
	_, err = os.Stat(path)
	assert.ErrorIs(t, err, os.ErrNotExist)
}
