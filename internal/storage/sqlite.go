package storage

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/uuid"
)

const servicePragmas = "&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)"

// Open returns a pool for the SQLite file at path.
func Open(path string) (*sql.DB, error) {
	return open(path, "mode=rwc"+servicePragmas)
}

// OpenExisting returns a pool that cannot create a missing database.
func OpenExisting(path string) (*sql.DB, error) {
	return open(path, "mode=rw"+servicePragmas)
}

// OpenSnapshot opens a standalone database read-only, without creating sidecars.
// The caller must ensure the database has no sidecars and cannot change while open.
func OpenSnapshot(path string) (*sql.DB, error) {
	return open(path, "mode=ro&immutable=1")
}

func open(path, options string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve SQLite path %q: %w", path, err)
	}
	dsn := url.URL{
		Scheme:   "file",
		OmitHost: true,
		Path:     filepath.ToSlash(absolute),
		RawQuery: options,
	}
	db, err := driver.Open(dsn.String(), uuid.Register)
	if err != nil {
		return nil, fmt.Errorf("open SQLite database %q: %w", path, err)
	}
	return db, nil
}
