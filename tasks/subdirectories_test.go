package tasks

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestListSubdirectoriesDerivesOnlyFileBackedFolders(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "files.sqlite")
	createIndexFixture(t, databasePath, []indexedFile{
		{path: "zeta/a.txt", name: "a.txt"},
		{path: "alpha/beta/deep.txt", name: "deep.txt"},
		{path: "sibling/file.txt", name: "file.txt"},
		{path: "root-file.txt", name: "root-file.txt"},
	}, []string{"zeta", "alpha", "alpha/beta", "empty"})

	got, err := ListSubdirectories(context.Background(), databasePath)
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "alpha/beta", "sibling", "zeta"}, got)
}
