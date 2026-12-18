package storage

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/uuid"
)

// Open returns a pool for the SQLite file at path.
func Open(path string) (*sql.DB, error) {
	return open(path, "rwc")
}

// OpenExisting returns a pool that cannot create a missing database.
func OpenExisting(path string) (*sql.DB, error) {
	return open(path, "rw")
}

func open(path, mode string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve SQLite path %q: %w", path, err)
	}
	dsn := url.URL{
		Scheme:   "file",
		OmitHost: true,
		Path:     filepath.ToSlash(absolute),
		RawQuery: "mode=" + mode + "&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)",
	}
	db, err := driver.Open(dsn.String(), uuid.Register)
	if err != nil {
		return nil, fmt.Errorf("open SQLite database %q: %w", path, err)
	}
	return db, nil
}
