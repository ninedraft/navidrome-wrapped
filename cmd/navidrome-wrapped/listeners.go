package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/ninedraft/navidrome-wrapped/internal/storage"
	"github.com/ninedraft/navidrome-wrapped/internal/storage/db"
)

func runListeners(ctx context.Context, path string, args []string, out io.Writer) error {
	const usage = "usage: listeners --offline list | listeners --offline rename UUID USERNAME | listeners --offline detach UUID"
	if len(args) < 2 || args[0] != "--offline" {
		return errors.New("stop Wrapped and pause and drain plugin refreshes before maintenance; " + usage)
	}
	action := args[1]
	var id, username string
	switch {
	case action == "list" && len(args) == 2:
	case action == "rename" && len(args) == 4:
		id, username = args[2], args[3]
		if strings.TrimSpace(username) == "" || !utf8.ValidString(username) || strings.ContainsFunc(username, unicode.IsControl) {
			return errors.New("username must be nonblank UTF-8 without control characters")
		}
	case action == "detach" && len(args) == 3:
		id = args[2]
	default:
		return errors.New(usage)
	}
	if action != "list" {
		parsed, err := uuid.Parse(id)
		if err != nil || parsed.String() != id {
			return errors.New("listener UUID must be in canonical lowercase form")
		}
	}
	if path == "" {
		return errors.New("WRAPPED_DB_PATH is required")
	}
	if err := storage.PreparePrivateState(path); err != nil {
		return fmt.Errorf("WRAPPED_DB_PATH: %w", err)
	}
	pool, err := storage.OpenExisting(path)
	if err != nil {
		return err
	}
	defer func() { _ = pool.Close() }()

	if action == "list" {
		listeners, err := db.New(pool).ListListeners(ctx)
		if err != nil {
			return fmt.Errorf("list listeners: %w", err)
		}
		if _, err := fmt.Fprintln(out, "UUID\tUSERNAME\tREPORTS"); err != nil {
			return fmt.Errorf("write listener list: %w", err)
		}
		for _, listener := range listeners {
			name := "(detached)"
			if listener.NavidromeUsername.Valid {
				name = fmt.Sprintf("%q", listener.NavidromeUsername.String)
			}
			if _, err := fmt.Fprintf(out, "%s\t%s\t%d\n", listener.ListenerUUID, name, listener.ReportCount); err != nil {
				return fmt.Errorf("write listener list: %w", err)
			}
		}
		return nil
	}

	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin listener maintenance: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	queries := db.New(tx)
	var updated int64
	if action == "rename" {
		updated, err = queries.RenameListener(ctx, db.RenameListenerParams{NavidromeUsername: username, ListenerUUID: id})
		if err != nil {
			return fmt.Errorf("rename listener (the target username must be unique, ignoring ASCII case): %w", err)
		}
	} else {
		updated, err = queries.DetachListener(ctx, id)
		if err != nil {
			return fmt.Errorf("detach listener: %w", err)
		}
	}
	if updated != 1 {
		return fmt.Errorf("no attached listener with UUID %s", id)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit listener maintenance: %w", err)
	}
	return nil
}
