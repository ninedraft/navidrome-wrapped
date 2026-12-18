package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"time"
	_ "time/tzdata" // Minimal service images may lack system zoneinfo files.

	"github.com/ninedraft/navidrome-wrapped/internal/auth"
	"github.com/ninedraft/navidrome-wrapped/internal/ingest"
	"github.com/ninedraft/navidrome-wrapped/internal/migrator"
	"github.com/ninedraft/navidrome-wrapped/internal/reports"
	"github.com/ninedraft/navidrome-wrapped/internal/storage"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

const statusBadConfiguration = 2

// GoReleaser sets these at link time.
var (
	version = "dev"
	commit  string
)

func run(checkConfig bool) (int, error) {
	path := os.Getenv("WRAPPED_DB_PATH")
	if path == "" {
		return statusBadConfiguration, errors.New("WRAPPED_DB_PATH is required")
	}
	tokenPath := os.Getenv("WRAPPED_INGEST_TOKEN_FILE")
	if tokenPath == "" {
		return statusBadConfiguration, errors.New("WRAPPED_INGEST_TOKEN_FILE is required")
	}
	token, err := os.ReadFile(tokenPath)
	if err != nil {
		return statusBadConfiguration, fmt.Errorf("read WRAPPED_INGEST_TOKEN_FILE: %w", err)
	}
	token = bytes.TrimSpace(token)
	if len(token) == 0 || bytes.ContainsAny(token, "\r\n") {
		return statusBadConfiguration, errors.New("WRAPPED_INGEST_TOKEN_FILE must contain a nonempty single-line token")
	}
	identity, err := auth.New(os.Getenv("WRAPPED_AUTH_MODE"), os.Getenv("WRAPPED_NAVIDROME_URL"))
	if err != nil {
		return statusBadConfiguration, err
	}
	addr := cmp.Or(os.Getenv("WRAPPED_ADDR"), "127.0.0.1:8080")
	probeAddr := os.Getenv("WRAPPED_PROBE_ADDR")
	if probeAddr != "" {
		bind, err := netip.ParseAddrPort(probeAddr)
		if err != nil || !bind.Addr().IsLoopback() || bind.Addr().Zone() != "" || bind.Port() == 0 {
			return statusBadConfiguration, errors.New("WRAPPED_PROBE_ADDR must use a literal loopback IP and nonzero port")
		}
	}
	socket := os.Getenv("WRAPPED_REPORT_SOCKET")
	if socket != "" {
		bind, err := netip.ParseAddrPort(addr)
		if err != nil || !bind.Addr().IsLoopback() || bind.Addr().Zone() != "" || bind.Port() == 0 {
			return statusBadConfiguration, errors.New("WRAPPED_ADDR must use a literal loopback IP and port when WRAPPED_REPORT_SOCKET is set")
		}
		if !filepath.IsAbs(socket) {
			return statusBadConfiguration, errors.New("WRAPPED_REPORT_SOCKET must be an absolute path")
		}
		dir := filepath.Dir(socket)
		info, err := os.Lstat(dir)
		if err != nil {
			return statusBadConfiguration, fmt.Errorf("inspect report socket directory: %w", err)
		}
		if !info.IsDir() || info.Mode().Perm()&0o027 != 0 {
			return statusBadConfiguration, errors.New("report socket directory must deny group writes and all access to other users")
		}
	} else {
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			return statusBadConfiguration, errors.New("WRAPPED_ADDR must use host:port form with brackets around IPv6 addresses")
		}
		if _, err := net.LookupPort("tcp", port); err != nil {
			return statusBadConfiguration, errors.New("WRAPPED_ADDR must use a valid TCP port number or service name")
		}
	}

	if checkConfig {
		if err := storage.ValidatePrivateState(path); err != nil {
			return statusBadConfiguration, fmt.Errorf("WRAPPED_DB_PATH: %w", err)
		}
		return 0, nil
	}
	if err := storage.PreparePrivateState(path); err != nil {
		return statusBadConfiguration, fmt.Errorf("WRAPPED_DB_PATH: %w", err)
	}
	pool, err := storage.Open(path)
	if err != nil {
		return 1, err
	}
	defer func() {
		if err := pool.Close(); err != nil {
			slog.Error("close storage", "path", path, "error", err)
		}
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := migrator.Up(ctx, slog.Default(), pool); err != nil {
		return 1, fmt.Errorf("initialize storage at %q: %w", path, err)
	}
	queries, err := db.Prepare(ctx, pool)
	if err != nil {
		return 1, fmt.Errorf("prepare report queries: %w", err)
	}
	defer func() {
		if err := queries.Close(); err != nil {
			slog.Error("close report queries", "error", err)
		}
	}()

	ingestMux := http.NewServeMux()
	ingest.Register(ingestMux, pool, token, time.Now)
	reportMux := ingestMux
	if socket != "" {
		reportMux = http.NewServeMux()
	}
	identity.Register(reportMux)
	reports.Register(reportMux, pool, queries, identity)
	stopCleanup := identity.Start(ctx)
	defer stopCleanup()

	tcp, err := net.Listen("tcp", addr)
	if err != nil {
		return 1, fmt.Errorf("listen on %s: %w", addr, err)
	}
	defer func() { _ = tcp.Close() }()
	listeners := map[net.Listener]http.Handler{tcp: ingestMux}
	if socket != "" {
		unix, err := net.Listen("unix", socket)
		if err != nil {
			return 1, fmt.Errorf("listen on report socket: %w", err)
		}
		defer func() { _ = unix.Close() }()
		if err := os.Chmod(socket, 0o660); err != nil {
			return 1, fmt.Errorf("restrict report socket: %w", err)
		}
		listeners[unix] = reportMux
	}
	if probeAddr != "" {
		probe, err := net.Listen("tcp", probeAddr)
		if err != nil {
			return 1, fmt.Errorf("listen on probe address: %w", err)
		}
		defer func() { _ = probe.Close() }()
		listeners[probe] = probeHandler(pool)
	}
	if err := serve(ctx, listeners); err != nil {
		return 1, err
	}
	return 0, nil
}

func serve(ctx context.Context, listeners map[net.Listener]http.Handler) error {
	servers := make([]*http.Server, 0, len(listeners))
	done := make(chan error, len(listeners))
	for listener, handler := range listeners {
		server := &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       20 * time.Second,
		}
		servers = append(servers, server)
		go func() {
			err := server.Serve(listener)
			if errors.Is(err, http.ErrServerClosed) {
				done <- nil
			} else {
				done <- fmt.Errorf("serve HTTP on %s: %w", listener.Addr(), err)
			}
		}()
	}

	var result error
	remaining := len(servers)
	select {
	case <-ctx.Done():
	case result = <-done:
		remaining--
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	stopped := make(chan error, len(servers))
	for _, server := range servers {
		go func() {
			err := server.Shutdown(shutdownCtx)
			if err != nil {
				_ = server.Close()
				err = fmt.Errorf("shut down HTTP server: %w", err)
			}
			stopped <- err
		}()
	}
	for range servers {
		result = errors.Join(result, <-stopped)
	}
	for range remaining {
		result = errors.Join(result, <-done)
	}
	return result
}

func printVersion() {
	revision := commit
	if info, ok := debug.ReadBuildInfo(); ok && revision == "" {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				revision = setting.Value
				break
			}
		}
	}
	fmt.Printf("navidrome-wrapped %s (commit %s)\n", version, cmp.Or(revision, "unknown"))
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		printVersion()
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "diagnose" {
		os.Exit(diagnose(context.Background()))
	}
	checkConfig := len(os.Args) == 2 && os.Args[1] == "check-config"
	if len(os.Args) > 1 && !checkConfig {
		if os.Args[1] != "listeners" {
			slog.Error("unknown command", "command", os.Args[1])
			os.Exit(statusBadConfiguration)
		}
		if err := runListeners(context.Background(), os.Getenv("WRAPPED_DB_PATH"), os.Args[2:], os.Stdout); err != nil {
			slog.Error("listener maintenance", "error", err)
			os.Exit(1)
		}
		return
	}
	status, err := run(checkConfig)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\nERROR: %v\n", err)
		status = cmp.Or(status, 1)
	}

	if status != 0 {
		os.Exit(status)
	}
	if checkConfig {
		fmt.Println("Configuration is valid.")
	}
}
