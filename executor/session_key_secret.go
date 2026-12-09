package executor

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const sessionKeySecretSize = 32

// loadOrCreateSessionKeySecret loads the persistent HMAC key used for Gateway
// session IDs. The sidecar is private and atomically published so parallel
// executor starts converge on the same secret.
func loadOrCreateSessionKeySecret(path string) ([]byte, error) {
	if secret, err := readSessionKeySecret(path); err == nil {
		return secret, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	secret := make([]byte, sessionKeySecretSize)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("generate session key secret: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".responses-session-key-*")
	if err != nil {
		return nil, fmt.Errorf("create session key secret: %w", err)
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return nil, fmt.Errorf("protect session key secret: %w", err)
	}
	if _, err := file.Write(secret); err != nil {
		file.Close()
		return nil, fmt.Errorf("write session key secret: %w", err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return nil, fmt.Errorf("sync session key secret: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("close session key secret: %w", err)
	}
	if err := os.Link(tempPath, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return readSessionKeySecret(path)
		}
		return nil, fmt.Errorf("publish session key secret: %w", err)
	}
	return secret, nil
}

func readSessionKeySecret(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("session key secret %q must be a private regular file", path)
	}
	secret, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read session key secret: %w", err)
	}
	if len(secret) != sessionKeySecretSize {
		return nil, fmt.Errorf("session key secret %q must contain exactly %d bytes", path, sessionKeySecretSize)
	}
	return secret, nil
}
