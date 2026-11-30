package tasks

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestRootedFileReaderReadsOnlyFilesInsideRoot(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "docs"), 0o755))
	want := []byte("current file contents\n")
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "readme.md"), want, 0o600))
	reader, err := openRootedFileReader(root)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, reader.close()) })

	got, err := reader.read(indexedFile{path: "docs/readme.md", name: "readme.md"})
	require.NoError(t, err)
	assert.Equal(t, want, got)

	outside := filepath.Join(t.TempDir(), "outside.txt")
	require.NoError(t, os.WriteFile(outside, []byte("outside"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(root, "directory"), 0o755))
	if err := os.Symlink(outside, filepath.Join(root, "escape.txt")); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	for _, path := range []string{"../outside.txt", "/etc/passwd", ".", "escape.txt", "directory"} {
		t.Run(path, func(t *testing.T) {
			_, err := reader.read(indexedFile{path: path})
			assert.Error(t, err)
		})
	}
}
