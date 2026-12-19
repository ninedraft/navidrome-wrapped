#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

if [ "$#" -ne 2 ]; then
    printf 'Usage: %s <listeners> <plays per listener>\n' "$0" >&2
    exit 2
fi
listeners=$1
plays=$2
case "$listeners:$plays" in
    1:5000|1:100000|1:1000000|10:100000|100:5000) ;;
    *) printf 'Use one of these listener:plays workloads: 1:5000, 1:100000, 1:1000000, 10:100000, 100:5000\n' >&2; exit 2 ;;
esac

umask 077
mkdir -p dist
run=$(mktemp -d "$PWD/dist/capacity.XXXXXX")
project=$(printf 'wrapped-%s' "${run##*/}" | tr '[:upper:].' '[:lower:]-')
export PREVIEW_DIR="$run/fixture"
export PREVIEW_SUBNET="${PREVIEW_SUBNET:-172.30.75.0/29}"
export PREVIEW_PROXY_IP="${PREVIEW_PROXY_IP:-172.30.75.4}"
export PREVIEW_NAVIDROME_PORT="${PREVIEW_NAVIDROME_PORT:-14538}"
export PREVIEW_HTTPS_PORT="${PREVIEW_HTTPS_PORT:-18448}"
digest=$(awk '$1 == "0.65.0" {print $2}' preview/navidrome-images.txt)
test -n "$digest"
export PREVIEW_NAVIDROME_IMAGE="deluan/navidrome:0.65.0@$digest"
export PREVIEW_SYNOLOGY=0 WRAPPED_AUTH_MODE=navidrome
compose() { docker compose -p "$project" -f preview/compose.yaml "$@"; }
cleanup() {
    compose logs --no-color > "$run/compose.log" || true
    compose down -v
}
printf 'Capacity run files: %s\n' "$run"
./preview/prepare.sh > "$run/prepare.log" 2>&1
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
compose up -d

nav="http://127.0.0.1:$PREVIEW_NAVIDROME_PORT"
admin() { curl -fsS --max-time 40 -H "@$run/admin-header" -H 'Content-Type: application/json' "$@"; }
nav_sql() { compose exec -T navidrome sqlite3 -batch -bail -cmd '.timeout 5000' "$@"; }
curl -fsS --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$nav/"
jq -n --rawfile password "$PREVIEW_DIR/fixture-admin.password" \
    '{username:"fixture-admin", password:($password|rtrimstr("\n"))}' |
    curl -fsS --max-time 10 -H 'Content-Type: application/json' --data-binary @- "$nav/auth/createAdmin" |
    jq -er '"X-ND-Authorization: Bearer " + .token' > "$run/admin-header"

i=0
while [ "$i" -lt "$listeners" ]; do
    i=$((i + 1))
    user_id=$(jq -n --arg user "capacity-$i" --rawfile password "$PREVIEW_DIR/listener-a.password" \
        '{userName:$user, name:$user, password:($password|rtrimstr("\n")), isAdmin:false}' |
        admin --data-binary @- "$nav/api/user" | jq -er .id)
    admin -X PUT --data '{"libraryIds":[1]}' "$nav/api/user/$user_id/library" > /dev/null
    printf '%s\n' "$user_id" >> "$run/user-ids"
done

db=/data/navidrome.db
deadline=$(($(date +%s) + 30))
until [ "$(nav_sql -readonly "$db" "SELECT count(*) FROM media_file WHERE title IN ('Fixture 1', 'Fixture 2');")" -eq 2 ]; do
    if [ "$(date +%s)" -ge "$deadline" ]; then
        printf 'Navidrome did not scan both fixture tracks.\n' >&2
        exit 1
    fi
    sleep 1
done

# Seed at most one million rows in this fresh Navidrome v0.65.0 volume.
nav_sql "$db" <<SQL
PRAGMA foreign_keys = ON;
WITH RECURSIVE plays(n) AS (
    VALUES (0) UNION ALL SELECT n + 1 FROM plays WHERE n + 1 < $plays
), tracks AS (
    SELECT id, row_number() OVER (ORDER BY title) - 1 AS slot
    FROM media_file WHERE title IN ('Fixture 1', 'Fixture 2')
)
INSERT INTO scrobbles (media_file_id, user_id, submission_time)
SELECT tracks.id, user.id, 1735689600 + n * 27
FROM user CROSS JOIN plays JOIN tracks ON tracks.slot = n % 2
WHERE user.user_name GLOB 'capacity-*';
SQL
test "$(nav_sql -readonly "$db" 'SELECT count(*) FROM scrobbles;')" -eq "$((listeners * plays))"

resources() {
    printf '%s CPU (microseconds), current memory and peak memory (bytes)\n' "$1"
    compose exec -T "$1" sh -c 'head -n 1 /sys/fs/cgroup/cpu.stat && cat /sys/fs/cgroup/memory.current /sys/fs/cgroup/memory.peak'
}
{
    printf 'Workload: %s listeners x %s plays\nBefore refresh\n' "$listeners" "$plays"
    resources navidrome
    resources wrapped
} > "$run/result.txt"

jq -n --rawfile ids "$run/user-ids" --rawfile token "$PREVIEW_DIR/ingest-token" '
    {enabled:true, users:($ids|split("\n")|map(select(length > 0))|tojson), libraries:"[1]",
     config:({ingest_url:"https://wrapped-preview.test:18443/api/v1/reports",
              ingest_token:($token|rtrimstr("\n")), report_year:2025, report_timezone:"UTC"}|tojson)}' |
    admin -X PUT --data-binary @- "$nav/api/plugin/navidrome-wrapped" | jq -e '.enabled' > /dev/null

queue=/data/plugins/navidrome-wrapped/taskqueue.db
deadline=$(($(date +%s) + 180))
while :; do
    finished=$(nav_sql -readonly "$queue" "SELECT count(*) FROM tasks WHERE queue_name = 'refresh' AND status IN ('completed', 'failed');" 2>/dev/null || printf 0)
    if [ "$finished" -ge "$listeners" ] || [ "$(date +%s)" -ge "$deadline" ]; then break; fi
    sleep 1
done

compose logs --no-color --no-log-prefix --timestamps navidrome > "$run/navidrome.log"
{
    printf 'After refresh\n'
    resources navidrome
    resources wrapped
    printf 'Queue state (status|count) and elapsed time (ms from first enqueue to latest task update)\n'
    nav_sql -readonly "$queue" "
        SELECT status, count(*) FROM tasks WHERE queue_name = 'refresh' GROUP BY status;
        SELECT max(updated_at) - min(created_at) FROM tasks WHERE queue_name = 'refresh';
    "
    printf 'Scheduler and per-listener upload timings (ms)\n'
    sed -nE '/Wrapped refresh queued|Wrapped refresh (upload accepted|failed)/s/^.*(Wrapped refresh [^"]*).*$/\1/p' "$run/navidrome.log"
    awk '
        /plugin=navidrome-wrapped/ && /queue=refresh/ {
            split(substr($1, 12), clock, ":")
            seconds = clock[1] * 3600 + clock[2] * 60 + clock[3]
        }
        /msg="Executing task"/ && /plugin=navidrome-wrapped/ && /queue=refresh/ { started = seconds }
        /msg="Task (completed|failed after all retries)"/ && /plugin=navidrome-wrapped/ && /queue=refresh/ {
            elapsed = seconds - started
            if (elapsed < 0) elapsed += 86400
            printf "Navidrome worker duration_ms=%.0f\n", elapsed * 1000
        }
    ' "$run/navidrome.log"
} >> "$run/result.txt"
cat "$run/result.txt"

test "$finished" -eq "$listeners"
test "$(nav_sql -readonly "$queue" "SELECT count(*) FROM tasks WHERE queue_name = 'refresh' AND status = 'completed';")" -eq "$listeners"
matched=$(compose exec -T wrapped sqlite3 -readonly /state/wrapped.sqlite "
    SELECT count(*) FROM reports JOIN listeners USING (listener_uuid)
    WHERE year = 2025 AND total_plays = $plays AND unique_tracks = 2 AND unresolved_plays = 0
    AND navidrome_username GLOB 'capacity-*';
")
test "$matched" -eq "$listeners"
printf 'Verified %s saved reports with %s plays each.\n' "$matched" "$plays" | tee -a "$run/result.txt"
