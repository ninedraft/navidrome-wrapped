package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/storage"
)

func diagnose(ctx context.Context) int {
	printVersion()
	// Avoid opening a pipe or device as a token file.
	token, err := os.Stat(os.Getenv("WRAPPED_INGEST_TOKEN_FILE"))
	if err != nil || !token.Mode().IsRegular() {
		fmt.Println("Configuration invalid: WRAPPED_INGEST_TOKEN_FILE must name a readable regular file")
		return statusBadConfiguration
	}
	if status, _ := run(true); status != 0 {
		fmt.Println("Configuration or state permissions invalid; run check-config privately for details")
		return status
	}

	var upstream string
	if os.Getenv("WRAPPED_AUTH_MODE") != "proxy" {
		u, err := url.Parse(os.Getenv("WRAPPED_NAVIDROME_URL"))
		if err != nil {
			fmt.Println("Configuration invalid: WRAPPED_NAVIDROME_URL could not be parsed")
			return statusBadConfiguration
		}
		port := cmp.Or(u.Port(), "443")
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			fmt.Println("Configuration invalid: WRAPPED_NAVIDROME_URL must use a valid TCP port")
			return statusBadConfiguration
		}
		upstream = net.JoinHostPort(u.Hostname(), port)
	}
	fmt.Println("Configuration and state permissions: passed")

	status := 0
	if err := checkDatabase(ctx, os.Getenv("WRAPPED_DB_PATH")); err != nil {
		fmt.Println(err)
		status = 1
	} else {
		fmt.Println("SQLite: reports table readable and integrity check passed")
	}

	if upstream == "" {
		fmt.Println("Upstream TLS: skipped in proxy auth mode")
		return status
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := (&tls.Dialer{}).DialContext(ctx, "tcp", upstream)
	if err != nil {
		if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
			fmt.Println("Upstream TLS: certificate verification failed")
		} else {
			fmt.Println("Upstream TLS: unreachable or handshake failed")
		}
		return 1
	}
	_ = conn.Close()
	fmt.Println("Upstream TLS: handshake and certificate verification passed")
	return status
}

func checkDatabase(ctx context.Context, path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return errors.New("SQLite: database is missing")
	} else if err != nil {
		return errors.New("SQLite: database is unavailable")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			return errors.New("SQLite: sidecars present or inaccessible; use a standalone backup or a cleanly stopped database")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool, err := storage.OpenSnapshot(path)
	if err != nil {
		return errors.New("SQLite: database is unavailable")
	}
	defer func() { _ = pool.Close() }()

	var integrity string
	if err := pool.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&integrity); err != nil || integrity != "ok" {
		if ctx.Err() != nil {
			return errors.New("SQLite: integrity check timed out or was canceled")
		}
		return errors.New("SQLite: integrity check failed or database is unreadable")
	}
	var hasReports bool
	if err := pool.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM reports)").Scan(&hasReports); err != nil {
		return errors.New("SQLite: reports table is unavailable")
	}
	return nil
}
