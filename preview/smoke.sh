#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

dir=dist/preview-repro
nav="http://127.0.0.1:${PREVIEW_NAVIDROME_PORT:-14533}"
port=${PREVIEW_HTTPS_PORT:-18443}
base="https://wrapped-preview.test:$port"
ingest=https://wrapped-preview.test:18443/api/v1/reports
umask 077

compose() { docker compose -f preview/compose.yaml "$@"; }
admin() { curl -fsS -H "@$dir/admin-header" -H 'Content-Type: application/json' "$@"; }
subsonic() {
    listener=$1
    endpoint=$2
    shift 2
    printf '%s' "$(cat "$dir/$listener.password")" |
        curl -fsS --data-urlencode 'p@-' --data "u=$listener&v=1.16.1&c=wrapped-preview&f=json" \
            "$@" "$nav/rest/$endpoint.view" |
        jq -e '."subsonic-response" | select(.status == "ok")'
}
https() {
    curl -sS --max-time 25 --cacert "$dir/ca.crt" \
        --resolve "wrapped-preview.test:$port:127.0.0.1" "$@"
}
expect() {
    expected=$1
    path=$2
    shift 2
    actual=$(https -o /dev/null -w '%{http_code}' "$@" "$base$path")
    if [ "$actual" != "$expected" ]; then
        printf '%s expected HTTP %s, got %s\n' "$path" "$expected" "$actual" >&2
        exit 1
    fi
}

curl -fsS --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$nav/"
jq -n --rawfile password "$dir/fixture-admin.password" \
    '{username:"fixture-admin", password:($password|rtrimstr("\n"))}' |
    curl -fsS -H 'Content-Type: application/json' --data-binary @- "$nav/auth/createAdmin" |
    jq -er '"X-ND-Authorization: Bearer " + (.token // error("missing admin token"))' > "$dir/admin-header"
for user in listener-a listener-b; do
    jq -n --arg user "$user" --rawfile password "$dir/$user.password" \
        '{userName:$user, name:$user, password:($password|rtrimstr("\n")), isAdmin:false, libraryIds:[1]}' |
        admin --data-binary @- "$nav/api/user" | jq -er .id > "$dir/$user.id"
    printf 'machine wrapped-preview.test login %s password %s\n' "$user" "$(cat "$dir/$user.password")" \
        > "$dir/$user.netrc"
done

for _ in 1 2 3 4 5 6 7 8 9 10; do
    songs=$(subsonic listener-a search3 --data 'query=Fixture' | jq -c '[.searchResult3.song[]?.id]')
    if [ "$(printf '%s' "$songs" | jq length)" -eq 2 ]; then break; fi
    sleep 1
done
first=$(printf '%s' "$songs" | jq -er '.[0]')
second=$(printf '%s' "$songs" | jq -er '.[1]')
for user in listener-a listener-b; do
    subsonic "$user" scrobble --data "id=$first&time=1750000000000&submission=true" > /dev/null
done
subsonic listener-a scrobble --data "id=$second&time=1750000010000&submission=true" > /dev/null

jq -n --arg url "$ingest" --rawfile token "$dir/ingest-token" \
    --rawfile a "$dir/listener-a.id" --rawfile b "$dir/listener-b.id" '
    {enabled:true, users:([$a,$b] | map(rtrimstr("\n")) | tojson), libraries:"[1]",
     config:({ingest_url:$url, ingest_token:($token|rtrimstr("\n")), report_year:2025}|tojson)}' |
    admin -X PUT --data-binary @- "$nav/api/plugin/navidrome-wrapped" | jq -e .enabled > /dev/null

db="$dir/state/wrapped.sqlite"
for _ in 1 2 3 4 5 6 7 8 9 10; do
    if [ "$(sqlite3 -readonly "$db" 'SELECT count(*) FROM reports WHERE year=2025;')" -eq 2 ]; then break; fi
    sleep 1
done

for owner in listener-a listener-b; do
    case "$owner" in
        listener-a) other='listener-b'; plays=2 ;;
        listener-b) other='listener-a'; plays=1 ;;
    esac
    uuid=$(sqlite3 -readonly "$db" "SELECT listener_uuid FROM listeners WHERE navidrome_username='$owner';")
    cover=$(sqlite3 -readonly "$db" "SELECT lower(hex(cover_blob_id)) FROM report_rankings
        WHERE listener_uuid='$uuid' AND year=2025 AND kind='album' AND rank=1;")
    test -n "$cover"
    api="/api/v1/reports/$uuid/2025"
    for path in "/wrapped/$uuid/2025" "$api/report.json" "$api/report.csv" "$api/report.zip" "$api/covers/$cover"; do
        expect 200 "$path" --netrc-file "$dir/$owner.netrc" -H 'Remote-User: fixture-marker'
        expect 404 "$path" --netrc-file "$dir/$other.netrc" -H "Remote-User: $owner"
        expect 401 "$path" -H "Remote-User: $owner"
    done
    https --netrc-file "$dir/$owner.netrc" "$base$api/report.json" |
        jq -e --argjson plays "$plays" \
            '.report | .total_plays == $plays and .unique_tracks == $plays and .unresolved_plays == 0' >/dev/null
    https -f --netrc-file "$dir/$owner.netrc" -o "$dir/$owner-report.zip" "$base$api/report.zip"
    unzip -tq "$dir/$owner-report.zip"
done
printf 'Both listeners passed HTML, JSON, CSV, CSV ZIP, and cover ownership checks.\n'

printf 'Authorization: Bearer %s\n' "$(cat "$dir/ingest-token")" > "$dir/ingest-header"
expect 401 /api/v1/reports -H 'Content-Type: application/json' --data '{}'
status=$(compose exec -T navidrome curl -sS --max-time 5 --cacert /preview-ca.crt \
    -o /dev/null -w '%{http_code}' -H @- -H 'Content-Type: application/json' \
    --data '{}' "$ingest" < "$dir/ingest-header")
test "$status" = 400
dd if=/dev/zero bs=1048576 count=8 2>/dev/null |
    expect 400 /api/v1/reports -H "@$dir/ingest-header" -H 'Content-Type: application/json' --data-binary @-
{ dd if=/dev/zero bs=1048576 count=8 2>/dev/null; printf x; } |
    expect 413 /api/v1/reports -H "@$dir/ingest-header" -H 'Content-Type: application/json' --data-binary @-

status=0
compose exec -T navidrome curl -s --connect-timeout 2 -o /dev/null http://172.30.66.4:8080/ || status=$?
test "$status" = 7
printf 'Ingest returned 401 without a bearer, 400 at 8 MiB, and 413 above 8 MiB. Direct backend connection refused.\n'
