# Back up and restore Wrapped reports

The database at `WRAPPED_DB_PATH` contains listener identities, listening
reports and cover art. Store backups on encrypted storage with access limited
to the backup and restore operators. Keep the ingest token, deployment
configuration and any proxy keys in protected backups of their own. Retain the
service version and snapshot time with the database backup. A restore can bring
back reports or listener mappings removed after the snapshot, so review
offboarding and deletion records before reopening access.

## Back up

Use the SQLite command-line tool on the host or in a trusted maintenance
environment that can access the database and its directory. Run it as the
Wrapped service account where possible. With the provided Compose deployment,
the database is `/state/wrapped.sqlite` in the `wrapped-state` volume. Mount
that volume in a maintenance container with `sqlite3` and use the service's
UID/GID `10001:10001`. The systemd example uses
`/var/lib/navidrome-wrapped/wrapped.db` and the `navidrome-wrapped` account.
For DSM, use the database in the package's private state directory.

SQLite's `.backup` takes a consistent snapshot while Wrapped runs, including
committed data still in the write-ahead log (WAL). A filesystem copy of the
live database file alone can miss those commits. If the CLI reports a lock or
cannot open the active WAL, stop Wrapped and other SQLite clients, then retry
with a fresh snapshot directory. Keep the original database and any sidecars
together so SQLite can recover if the last shutdown was unclean.
[SQLite Backup API](https://www.sqlite.org/backup.html) · [SQLite WAL files](https://www.sqlite.org/wal.html#the_wal_file)

Define this check in the shell you use for backup or restore. The stock SQLite
CLI lacks the `uuid_str` function used by Wrapped's schema. The command skips
SQL `CHECK` constraints to run the structural integrity check, and also checks
foreign keys. Success requires exactly `ok` and no foreign-key rows.
[SQLite integrity checks](https://www.sqlite.org/pragma.html#pragma_integrity_check)

```sh
check_db() {
    result=$(sqlite3 -init /dev/null -batch -bail -readonly "$1" \
        'PRAGMA ignore_check_constraints=ON; PRAGMA integrity_check; PRAGMA foreign_key_check;') ||
        return 1
    if [ "$result" != ok ]; then
        printf '%s\n' "$result" >&2
        return 1
    fi
}
```

Set `WRAPPED_DB_PATH` to the absolute path in your maintenance environment
and edit `backup_root` below to name an existing private backup directory
writable by the account running the command. Keep that directory outside the
live state directory. After taking the snapshot, the command switches only the
backup copy to DELETE journal mode so it can be stored as a single file.

```sh
(
    set -eu
    umask 077
    backup_root=/path/to/private/backups
    backup_dir=$(mktemp -d "$backup_root/snapshot.XXXXXXXX")
    cd "$backup_dir"
    sqlite3 -init /dev/null -batch -bail -readonly "$WRAPPED_DB_PATH" '.backup wrapped.sqlite'
    journal_mode=$(sqlite3 -init /dev/null -batch -bail wrapped.sqlite 'PRAGMA journal_mode=DELETE;')
    [ "$journal_mode" = delete ]
    check_db "$backup_dir/wrapped.sqlite"
    printf 'Verified backup: %s\n' "$backup_dir/wrapped.sqlite"
)
```

Retain the snapshot only after the command prints its verified path. For a
failed attempt, discard the incomplete snapshot directory and retry. Copy
verified snapshots to protected storage separate from the service host. Apply
your retention policy to local and remote copies.

## Restore to a fresh directory

1. Stop Wrapped and block ingest at the proxy or pause plugin refreshes until
   verification is complete. Keep the old state directory intact, including
   any SQLite sidecars, so you can switch back if needed.
2. Set `backup_file` to the verified standalone snapshot. Run the following as
   the service account, using a fresh `restore_dir` under a trusted, writable
   parent on local storage. For Compose, use a fresh volume and prepare the
   destination with the service UID/GID before updating the volume mount.

   ```sh
   (
       set -eu
       umask 077
       backup_file=/path/to/private/backups/snapshot.EXAMPLE/wrapped.sqlite
       restore_dir=/path/to/new/wrapped-state
       mkdir -m 700 "$restore_dir"
       install -m 600 "$backup_file" "$restore_dir/wrapped.sqlite"
       check_db "$restore_dir/wrapped.sqlite"
   )
   ```

   Confirm that the state directory and database belong to the service
   account, with modes `0700` and `0600` respectively. Use a regular database
   file with a single hard link. The fresh directory needs only the snapshot,
   with no sidecars from the old installation. If an operator stages the
   files as another user, set the service ownership before starting Wrapped.
3. Point `WRAPPED_DB_PATH` and any `SQLITE_TMPDIR` setting at the restored
   location. If the deployment requires a fixed path or mount, switch the
   fresh state into that location while the service is stopped. Start the
   same Wrapped version used for the backup, since service startup runs
   migrations. Use the existing ingest token and proxy configuration for
   the deployment, with credentials supplied from their protected files.
4. With access restricted to the test users or operators, open a saved report
   as its owner and compare its JSON, CSV, ZIP members and cover images with
   the expected snapshot. Verify that a different signed-in listener receives
   HTTP 404 for the same report, exports and covers. Reopen traffic and resume
   ingest after those checks pass. To revert a failed restore, stop Wrapped
   and switch its configuration or mount back to the untouched state directory.

## Restore rehearsal

The foreground service was rehearsed on macOS with SQLite 3.55.0. Two
synthetic listeners uploaded reports with four artwork references to one
stored cover. A read transaction held open before ingest kept both commits
in the WAL during backup. A later update to the original database was absent
from the restored snapshot. The restored service returned byte-identical JSON,
CSV, ZIP member contents and cover responses for each owner. Both listeners
received HTTP 404 for the other's report, exports and cover. Both database
copies passed the structural integrity and foreign-key checks.
