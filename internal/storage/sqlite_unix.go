//go:build unix

package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// PreparePrivateState validates the service's SQLite paths and sets the process umask.
// Call it during startup, before opening SQLite or starting workers.
func PreparePrivateState(path string) error {
	if err := ValidatePrivateState(path); err != nil {
		return err
	}
	syscall.Umask(0o077)
	return nil
}

// ValidatePrivateState checks SQLite state paths without changing process or file permissions.
func ValidatePrivateState(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve SQLite path: %w", err)
	}

	uid := uint32(os.Geteuid())
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect SQLite state directory %q (create it with mode 0700): %w", dir, err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 || info.Sys().(*syscall.Stat_t).Uid != uid {
		return fmt.Errorf("SQLite state directory %q must be a directory owned by the service user with mode 0700", dir)
	}

	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		file := path + suffix
		info, err := os.Lstat(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect SQLite state file %q: %w", file, err)
		}
		stat := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || stat.Uid != uid || stat.Nlink != 1 {
			return fmt.Errorf("SQLite state file %q must be a regular file owned by the service user with mode 0600 and no additional hard links", file)
		}
	}

	return nil
}
