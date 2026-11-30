package executor

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/dev1-alexwei-net/guava/conversations"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestInitializeConstantsPreservesExistingFileIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "executor.sqlite")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.Exec("CREATE TABLE files (path TEXT PRIMARY KEY)")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO files (path) VALUES ('keep.txt')")
	require.NoError(t, err)
	require.NoError(t, db.Close())

	require.NoError(t, initializeConstants(context.Background(), path))
	db, err = sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()

	var instructions string
	err = db.QueryRow("SELECT value FROM constants_values WHERE field_name = ?", conversations.InstructionsKey).Scan(&instructions)
	require.NoError(t, err)
	assert.NotEmpty(t, instructions)
	var files int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM files WHERE path = 'keep.txt'").Scan(&files))
	assert.Equal(t, 1, files)
}
