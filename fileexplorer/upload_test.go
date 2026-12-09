package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

type interruptedReader struct{}

func (interruptedReader) Read(p []byte) (int, error) {
	return copy(p, []byte("partial replacement")), errors.New("read failed")
}

func TestUploadFailurePreservesExistingFile(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "existing.txt")
	require.NoError(t, os.WriteFile(target, []byte("original contents"), 0o600))
	require.Error(t, interruptedUpload(t, root))
	assert.Equal(t, "original contents", readUploadTarget(t, target))
}

func interruptedUpload(t *testing.T, root string) error {
	fs, err := openRootedFS(root)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, fs.Close()) })
	_, err = newMutations(fs).Upload("", "existing.txt", interruptedReader{})
	return err
}

func readUploadTarget(t *testing.T, target string) string {
	contents, err := os.ReadFile(target)
	require.NoError(t, err)
	return string(contents)
}
