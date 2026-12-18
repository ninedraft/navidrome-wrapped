//go:build unix

package storage_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/ninedraft/navidrome-wrapped/internal/storage"
)

func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPrivateSQLiteStateAcrossRestart(t *testing.T) {
	// Umask is process-wide. Keep this test sequential and restore it before returning.
	oldMask := syscall.Umask(0)
	defer syscall.Umask(oldMask)
	path := filepath.Join(privateDir(t), "wrapped.sqlite")

	for _, step := range []string{"create", "reopen"} {
		t.Run(step, func(t *testing.T) {
			syscall.Umask(0)
			if err := storage.PreparePrivateState(path); err != nil {
				t.Fatal(err)
			}
			pool, err := storage.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := pool.Close(); err != nil {
					t.Error(err)
				}
			})

			if step == "create" {
				_, err := pool.ExecContext(t.Context(), "CREATE TABLE fixture (value INTEGER); INSERT INTO fixture VALUES (42)")
				if err != nil {
					t.Fatal(err)
				}
			}
			var value int
			if err := pool.QueryRowContext(t.Context(), "SELECT value FROM fixture").Scan(&value); err != nil || value != 42 {
				t.Fatalf("read fixture = %d, %v; want 42", value, err)
			}
			for _, suffix := range []string{"", "-wal", "-shm"} {
				file := path + suffix
				info, err := os.Stat(file)
				if err != nil {
					t.Fatal(err)
				}
				if info.Mode().Perm() != 0o600 {
					t.Errorf("%s has mode %04o; want 0600", file, info.Mode().Perm())
				}
			}
		})
	}
}

func TestRejectInsecureSQLiteState(t *testing.T) {
	t.Parallel()
	t.Run("directory", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := storage.PreparePrivateState(filepath.Join(dir, "wrapped.sqlite")); err == nil || !strings.Contains(err.Error(), "0700") {
			t.Fatalf("PreparePrivateState() = %v; want a directory mode error", err)
		}
	})
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		t.Run("public file "+suffix, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(privateDir(t), "wrapped.sqlite")
			file := path + suffix
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(file, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := storage.PreparePrivateState(path); err == nil || !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), "0600") {
				t.Fatalf("PreparePrivateState() = %v; want a file mode error for %s", err, file)
			}
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o644 {
				t.Errorf("file mode changed to %04o", info.Mode().Perm())
			}
		})
	}
	for _, link := range []struct {
		name string
		make func(string, string) error
	}{
		{"symlink", os.Symlink},
		{"hard link", os.Link},
	} {
		t.Run(link.name, func(t *testing.T) {
			t.Parallel()
			dir := privateDir(t)
			path := filepath.Join(dir, "wrapped.sqlite")
			target := filepath.Join(dir, "other")
			if err := os.WriteFile(target, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := link.make(target, path); err != nil {
				t.Fatal(err)
			}
			if err := storage.PreparePrivateState(path); err == nil || !strings.Contains(err.Error(), path) {
				t.Fatalf("PreparePrivateState() = %v; want an error for %s", err, path)
			}
		})
	}
}
