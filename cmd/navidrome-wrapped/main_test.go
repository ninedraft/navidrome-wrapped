package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
)

func TestCheckConfig(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(dir, "token")
	const secret = "fixture-secret"
	if err := os.WriteFile(token, []byte(secret+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(state, "wrapped.db")
	socket := filepath.Join(state, "report.sock")
	t.Setenv("WRAPPED_DB_PATH", dbPath)
	t.Setenv("WRAPPED_INGEST_TOKEN_FILE", token)
	t.Setenv("WRAPPED_AUTH_MODE", "navidrome")
	t.Setenv("WRAPPED_NAVIDROME_URL", "https://navidrome.example/music")
	t.Setenv("WRAPPED_ADDR", "127.0.0.1:8080")
	t.Setenv("WRAPPED_PROBE_ADDR", "[::1]:8081")
	t.Setenv("WRAPPED_REPORT_SOCKET", socket)

	if status, err := run(true); status != 0 || err != nil {
		t.Fatalf("check-config with fresh state = (%d, %v)", status, err)
	}
	if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
		t.Fatalf("check-config changed fresh state: %v, %v", entries, err)
	}
	// A sentinel also catches any attempt to open or migrate an existing database.
	snapshot := []byte("existing state")
	if err := os.WriteFile(dbPath, snapshot, 0o600); err != nil {
		t.Fatal(err)
	}
	if status, err := run(true); status != 0 || err != nil {
		t.Fatalf("check-config with existing state = (%d, %v)", status, err)
	}
	if contents, err := os.ReadFile(dbPath); err != nil || !bytes.Equal(contents, snapshot) {
		t.Fatalf("check-config changed existing database: %q, %v", contents, err)
	}
	if entries, err := os.ReadDir(state); err != nil || len(entries) != 1 {
		t.Fatalf("check-config created a sidecar or socket: %v, %v", entries, err)
	}

	for _, tc := range []struct {
		key, value, message string
	}{
		{"WRAPPED_INGEST_TOKEN_FILE", filepath.Join(dir, "missing"), "WRAPPED_INGEST_TOKEN_FILE"},
		{"WRAPPED_AUTH_MODE", secret, "WRAPPED_AUTH_MODE"},
		{"WRAPPED_NAVIDROME_URL", "https://user:" + secret + "@navidrome.example", "WRAPPED_NAVIDROME_URL"},
		{"WRAPPED_ADDR", "0.0.0.0:8080", "WRAPPED_ADDR"},
		{"WRAPPED_PROBE_ADDR", "0.0.0.0:8081", "WRAPPED_PROBE_ADDR"},
		{"WRAPPED_REPORT_SOCKET", "relative.sock", "WRAPPED_REPORT_SOCKET"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			status, err := run(true)
			if status != statusBadConfiguration || err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("check-config = (%d, %v), want a %s configuration error", status, err, tc.message)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatal("check-config disclosed a secret")
			}
		})
	}
	t.Run("shared TCP listener", func(t *testing.T) {
		t.Setenv("WRAPPED_REPORT_SOCKET", "")
		t.Setenv("WRAPPED_ADDR", "localhost:99999")
		if status, err := run(true); status != statusBadConfiguration || err == nil || !strings.Contains(err.Error(), "WRAPPED_ADDR") {
			t.Fatalf("check-config = (%d, %v), want a TCP port configuration error", status, err)
		}
	})
	t.Run("private state", func(t *testing.T) {
		if runtime.GOOS == "windows" || runtime.GOOS == "plan9" {
			t.Skip("Unix state permissions")
		}
		t.Setenv("WRAPPED_DB_PATH", filepath.Join(dir, "missing", "wrapped.db"))
		if status, err := run(true); status != statusBadConfiguration || err == nil || !strings.Contains(err.Error(), "WRAPPED_DB_PATH") {
			t.Fatalf("check-config = (%d, %v), want a state directory configuration error", status, err)
		}
	})
}

type testListener struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	err     error
}

func (l *testListener) Accept() (net.Conn, error) {
	close(l.started)
	<-l.release
	return nil, l.err
}

func (l *testListener) Close() error {
	l.once.Do(func() { close(l.release) })
	return nil
}

func (l *testListener) Addr() net.Addr { return &net.TCPAddr{} }

type blockingCloseListener struct {
	*testListener
	closing chan<- struct{}
	unblock <-chan struct{}
}

func (l *blockingCloseListener) Close() error {
	l.closing <- struct{}{}
	<-l.unblock
	return l.testListener.Close()
}

func TestServeShutsDownListenersConcurrently(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		closing := make(chan struct{}, 2)
		unblock := make(chan struct{})
		listeners := make(map[net.Listener]http.Handler)
		for range 2 {
			listener := &blockingCloseListener{
				testListener: &testListener{started: make(chan struct{}), release: make(chan struct{}), err: net.ErrClosed},
				closing:      closing,
				unblock:      unblock,
			}
			listeners[listener] = http.NotFoundHandler()
		}
		done := make(chan error, 1)
		go func() { done <- serve(ctx, listeners) }()
		synctest.Wait()
		cancel()
		synctest.Wait()
		if got := len(closing); got != len(listeners) {
			t.Errorf("started %d shutdowns, want %d", got, len(listeners))
		}
		close(unblock)
		if err := <-done; err != nil {
			t.Fatalf("serve after cancellation: %v", err)
		}
	})
}

func TestServeStopsAllListenersOnCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := &testListener{started: make(chan struct{}), release: make(chan struct{}), err: net.ErrClosed}
	second := &testListener{started: make(chan struct{}), release: make(chan struct{}), err: net.ErrClosed}
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, map[net.Listener]http.Handler{first: http.NotFoundHandler(), second: http.NotFoundHandler()})
	}()
	<-first.started
	<-second.started
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve after cancellation: %v", err)
	}
	for _, listener := range []*testListener{first, second} {
		select {
		case <-listener.release:
		default:
			t.Error("listener was not closed")
		}
	}
}

func TestServeStopsOtherListenerAfterError(t *testing.T) {
	t.Parallel()
	firstErr := errors.New("first listener")
	first := &testListener{started: make(chan struct{}), release: make(chan struct{}), err: firstErr}
	second := &testListener{started: make(chan struct{}), release: make(chan struct{}), err: net.ErrClosed}
	done := make(chan error, 1)
	go func() {
		done <- serve(t.Context(), map[net.Listener]http.Handler{first: http.NotFoundHandler(), second: http.NotFoundHandler()})
	}()
	<-first.started
	<-second.started
	_ = first.Close()
	err := <-done
	if !errors.Is(err, firstErr) {
		t.Fatalf("serve error = %v, want listener error", err)
	}
	select {
	case <-second.release:
	default:
		t.Error("other listener was not closed")
	}
}

func TestRunRejectsInvalidIngestTokenFile(t *testing.T) {
	for _, tc := range []struct {
		name, contents string
	}{
		{"empty", ""},
		{"whitespace", " \r\n"},
		{"embedded LF", "first\nsecond\n"},
		{"embedded CRLF", "first\r\nsecond\r\n"},
		{"embedded CR", "first\rsecond"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tokenPath := filepath.Join(dir, "token")
			if err := os.WriteFile(tokenPath, []byte(tc.contents), 0o600); err != nil {
				t.Fatal(err)
			}
			dbPath := filepath.Join(dir, "wrapped.db")
			t.Setenv("WRAPPED_INGEST_TOKEN_FILE", tokenPath)
			t.Setenv("WRAPPED_DB_PATH", dbPath)
			t.Setenv("WRAPPED_ADDR", "127.0.0.1:invalid")

			status, err := run(false)
			if status != statusBadConfiguration || err == nil || err.Error() != "WRAPPED_INGEST_TOKEN_FILE must contain a nonempty single-line token" {
				t.Fatalf("run() = (%d, %v), want a single-line token configuration error", status, err)
			}
			if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("database should not exist after invalid configuration: %v", err)
			}
		})
	}
}

func TestRunRejectsUnsafeSplitListenerConfiguration(t *testing.T) {
	dir := t.TempDir()
	token := filepath.Join(dir, "token")
	if err := os.WriteFile(token, []byte("fixture-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	public := filepath.Join(dir, "public")
	if err := os.Mkdir(public, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(public, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WRAPPED_DB_PATH", filepath.Join(dir, "wrapped.db"))
	t.Setenv("WRAPPED_INGEST_TOKEN_FILE", token)
	t.Setenv("WRAPPED_AUTH_MODE", "proxy")
	for _, tt := range []struct {
		addr, socket, message string
	}{
		{"0.0.0.0:8080", filepath.Join(dir, "http.sock"), "literal loopback"},
		{"localhost:8080", filepath.Join(dir, "http.sock"), "literal loopback"},
		{"127.0.0.1:0", filepath.Join(dir, "http.sock"), "literal loopback"},
		{"127.0.0.1:8080", "http.sock", "absolute path"},
		{"127.0.0.1:8080", filepath.Join(public, "http.sock"), "deny group writes and all access"},
	} {
		t.Run(tt.addr+"/"+tt.message, func(t *testing.T) {
			t.Setenv("WRAPPED_ADDR", tt.addr)
			t.Setenv("WRAPPED_REPORT_SOCKET", tt.socket)
			if status, err := run(false); status != statusBadConfiguration || err == nil || !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("run() = (%d, %v), want a %q configuration error", status, err, tt.message)
			}
		})
	}
}

func TestRunRejectsInvalidAuthConfiguration(t *testing.T) {
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenPath, []byte("fixture-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "wrapped.db")
	t.Setenv("WRAPPED_INGEST_TOKEN_FILE", tokenPath)
	t.Setenv("WRAPPED_DB_PATH", dbPath)
	for _, tc := range []struct {
		mode, url string
	}{
		{"", ""},
		{"navidrome", "http://navidrome.example"},
		{"navidrome", "https://name:secret@navidrome.example"},
		{"navidrome", "https://navidrome.example?x=y"},
		{"other", "https://navidrome.example"},
	} {
		t.Setenv("WRAPPED_AUTH_MODE", tc.mode)
		t.Setenv("WRAPPED_NAVIDROME_URL", tc.url)
		if status, err := run(false); status != statusBadConfiguration || err == nil {
			t.Fatalf("run() with auth mode %q returned (%d, %v)", tc.mode, status, err)
		}
	}
	if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("database should not exist after invalid configuration: %v", err)
	}
}
