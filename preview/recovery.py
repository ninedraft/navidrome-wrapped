"""Exercise the Linux service on a fresh, bounded Docker tmpfs."""

import copy
import http.client
import json
import os
import signal
import sqlite3
import subprocess
import time
import uuid
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing, contextmanager
from pathlib import Path


STATE = Path("/state")
DB = STATE / "wrapped.sqlite"
WAL = STATE / "wrapped.sqlite-wal"
LOG = STATE / "wrapped.log"
BINARY = "/navidrome-wrapped"
TOKEN = "recovery-fixture-bearer"
LISTENER = "recovery-fixture-listener"
YEAR = 2025
COVERS = (
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC",
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGNgYPgPAAEDAQAIicLsAAAAAElFTkSuQmCC",
)


def request(path, *, port=8080, body=None):
    with closing(http.client.HTTPConnection("127.0.0.1", port, timeout=5)) as client:
        if body is None:
            client.request("GET", path, headers={"Remote-User": LISTENER})
        else:
            client.request("POST", path, json.dumps(body), {
                "Authorization": f"Bearer {TOKEN}", "Content-Type": "application/json",
            })
        response = client.getresponse()
        return response.status, response.read()


def wait_for(check, description):
    deadline = time.monotonic() + 4
    while time.monotonic() < deadline:
        try:
            if check():
                return
        except (ConnectionRefusedError, FileNotFoundError):
            pass
        time.sleep(0.001)
    raise AssertionError(f"Timed out waiting for {description}")


@contextmanager
def service():
    with LOG.open("ab") as log, subprocess.Popen([BINARY], stdout=log, stderr=log) as process:
        try:
            wait_for(lambda: request("/readyz", port=8081)[0] == 200, "Wrapped readiness")
            yield process
        finally:
            if process.poll() is None:
                process.terminate()
                try:
                    assert process.wait(timeout=5) == 0, "Wrapped did not stop cleanly"
                except subprocess.TimeoutExpired:
                    process.kill()
                    raise


def upload_fixture(generation):
    plays = generation + 2
    ranking = {"name": f"Fixture {generation}", "artist_name": "Fixture Artist", "plays": plays - 1}
    return {
        "navidrome_username": LISTENER, "schema_version": 1, "year": YEAR,
        "generated_at": f"{YEAR}-12-01T04:00:0{generation}Z",
        "report": {
            "timezone": "UTC", "first_play": f"{YEAR}-0{generation + 1}-03T19:00:00Z",
            "total_plays": plays, "unique_tracks": 1, "unresolved_plays": 1,
            "monthly_plays": [0] * generation + [plays] + [0] * (11 - generation),
            "top_tracks": [ranking], "top_artists": [{"name": "Fixture Artist", "plays": plays - 1}],
            "top_albums": [dict(ranking, cover_base64=COVERS[generation])],
        },
    }


def upload(body):
    return request("/api/v1/reports", body=body)


def verify_snapshot(body):
    with closing(sqlite3.connect(f"file:{DB}?mode=ro", uri=True)) as sql:
        sql.create_function("uuid_str", 1, lambda value: str(uuid.UUID(value)), deterministic=True)
        assert sql.execute("PRAGMA integrity_check").fetchall() == [("ok",)]
        assert sql.execute("PRAGMA foreign_key_check").fetchall() == []
        assert sql.execute("SELECT count(*) FROM reports").fetchone() == (1,)
        (listener_id,), = sql.execute("SELECT listener_uuid FROM listeners").fetchall()
        (digest, cover), = sql.execute("SELECT lower(hex(id)), blob FROM blobs").fetchall()
        assert sql.execute(
            "SELECT kind, rank, lower(hex(cover_blob_id)) FROM report_rankings "
            "WHERE cover_blob_id IS NOT NULL"
        ).fetchall() == [("album", 1, digest)]

    path = f"/api/v1/reports/{listener_id}/{YEAR}"
    expected = copy.deepcopy(body)
    del expected["navidrome_username"]
    del expected["report"]["top_albums"][0]["cover_base64"]
    expected["listener_uuid"] = listener_id
    status, data = request(f"{path}/report.json")
    assert status == 200 and json.loads(data) == expected, (status, data)
    assert request(f"{path}/covers/{digest}") == (200, cover)
    return digest


def disk_full(body):
    with closing(sqlite3.connect(DB)) as sql:
        assert sql.execute("PRAGMA wal_checkpoint(TRUNCATE)").fetchone()[0] == 0
    ballast = STATE / "ballast"
    try:
        with ballast.open("wb") as file:
            blocks = os.statvfs(STATE)
            os.posix_fallocate(file.fileno(), 0, blocks.f_bavail * blocks.f_frsize)
        assert os.statvfs(STATE).f_bavail == 0
        assert upload(body) == (500, b"could not save report\n")
        diagnostics = LOG.read_text()
        line, = [line for line in diagnostics.splitlines() if "report ingest failed" in line]
        assert "stage=store" in line and "status=500" in line and "sqlite_code=13" in line, line
        assert TOKEN not in line and LISTENER not in line and "Fixture" not in line
        print(f"Full tmpfs: {line}", flush=True)
    finally:
        ballast.unlink(missing_ok=True)


def interrupt(process, body, baseline):
    with closing(sqlite3.connect(DB)) as sql:
        # Spill dirty pages while the upload transaction still owns its changes.
        sql.executescript("""
            CREATE TABLE recovery_spill (payload BLOB);
            CREATE TRIGGER recovery_interruption AFTER INSERT ON report_rankings
            WHEN NEW.cover_blob_id IS NOT NULL
            BEGIN
                INSERT INTO recovery_spill SELECT zeroblob(4096) FROM (
                    WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<4096)
                    SELECT i FROM n
                );
            END;
        """)
        assert sql.execute("PRAGMA wal_checkpoint(TRUNCATE)").fetchone()[0] == 0

    with ThreadPoolExecutor(max_workers=1) as worker:
        response = worker.submit(upload, body)
        wait_for(lambda: WAL.stat().st_size >= 64 * 1024, "uncommitted WAL spill")
        process.send_signal(signal.SIGSTOP)
        _, stopped = os.waitpid(process.pid, os.WUNTRACED)
        try:
            assert os.WIFSTOPPED(stopped), "Wrapped exited before it could be stopped"
            assert not response.done(), "replacement responded before interruption"
            with closing(sqlite3.connect(f"file:{DB}?mode=ro", uri=True)) as sql:
                (generation,), = sql.execute("SELECT generated_at_unix FROM reports").fetchall()
                assert generation == baseline, "replacement committed before interruption"
        finally:
            process.kill()
            assert process.wait(timeout=5) == -signal.SIGKILL
        try:
            raise AssertionError(f"interrupted upload returned {response.result()!r}")
        except (http.client.RemoteDisconnected, ConnectionResetError):
            pass
    print("SIGKILL: reached WAL spill, received no HTTP response, and baseline was still committed", flush=True)


def main():
    mounts = [line.split()[:3] for line in Path("/proc/self/mounts").read_text().splitlines()]
    blocks = os.statvfs(STATE)
    assert ["tmpfs", str(STATE), "tmpfs"] in mounts and blocks.f_blocks * blocks.f_frsize == 32 << 20
    assert not any(STATE.iterdir()), "recovery rehearsal needs an empty tmpfs"
    os.umask(0o077)
    token_file = STATE / "token"
    token_file.write_text(TOKEN + "\n")
    os.environ.update(
        WRAPPED_DB_PATH=str(DB), WRAPPED_INGEST_TOKEN_FILE=str(token_file),
        WRAPPED_AUTH_MODE="proxy", WRAPPED_ADDR="127.0.0.1:8080", WRAPPED_PROBE_ADDR="127.0.0.1:8081",
    )
    original, replacement = (upload_fixture(i) for i in range(2))
    with service():
        assert upload(original) == (204, b"")
        original_digest = verify_snapshot(original)
        disk_full(replacement)
    with service() as process:
        assert verify_snapshot(original) == original_digest
        print("Restart after disk full: original export and cover intact", flush=True)
        with closing(sqlite3.connect(DB)) as sql:
            (generation,), = sql.execute("SELECT generated_at_unix FROM reports").fetchall()
        interrupt(process, replacement, generation)
    with service():
        assert verify_snapshot(original) == original_digest
        with closing(sqlite3.connect(DB)) as sql:
            assert sql.execute("SELECT count(*) FROM recovery_spill").fetchone() == (0,)
            sql.executescript("DROP TRIGGER recovery_interruption; DROP TABLE recovery_spill;")
        print("Restart after SIGKILL: original export and cover intact, scratch writes rolled back", flush=True)
        for body in (replacement, replacement, original):
            assert upload(body) == (204, b"")
            assert verify_snapshot(replacement) != original_digest
        print("Retry committed the replacement and reclaimed the old cover; replay and stale upload preserved it")
    subprocess.run([BINARY, "diagnose"], check=True, timeout=15)


if __name__ == "__main__":
    try:
        main()
    except Exception:
        if LOG.exists():
            print(LOG.read_text(), flush=True)
        raise
