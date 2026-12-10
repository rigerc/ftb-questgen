package modindex

import (
	"os"
	"path/filepath"
)

// Test helpers: the tests above construct layouts in temp directories so
// the committed fixtures stay clean and positive-only.

func writeFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// makeUnreadable denies read access; callers must skip the test when the OS
// does not support this (Windows ignores POSIX modes).
func makeUnreadable(path string) error {
	if err := os.Chmod(path, 0o000); err != nil {
		return err
	}
	// Sanity check: reading must actually fail here.
	if _, err := os.ReadFile(path); err == nil {
		_ = os.Chmod(path, 0o644)
		return os.ErrPermission
	}
	return nil
}
