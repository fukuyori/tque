//go:build !windows

package fsutil

import "os"

// MakePrivate creates dir if needed with owner-only permissions.
func MakePrivate(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}
