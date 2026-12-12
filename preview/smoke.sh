#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

dir=${PREVIEW_DIR:-dist/preview-repro}
nav="http://127.0.0.1:${PREVIEW_NAVIDROME_PORT:-14533}"
port=${PREVIEW_HTTPS_PORT:-18443}
host=wrapped-preview.test
base="https://$host:$port"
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
        --resolve "$host:$port:127.0.0.1" "$@"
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
for user in listener-a listener-b listener-no-report; do
    jq -n --arg user "$user" --rawfile password "$dir/$user.password" \
        '{userName:$user, name:$user, password:($password|rtrimstr("\n")), isAdmin:false, libraryIds:[1]}' |
        admin --data-binary @- "$nav/api/user" | jq -er .id > "$dir/$user.id"
    printf 'machine wrapped-proxy-preview.test login %s password %s\n' "$user" "$(cat "$dir/$user.password")" \
        > "$dir/$user.netrc"
done

for _ in 1 2 3 4 5 6 7 8 9 10; do
    songs=$(subsonic listener-a search3 --data 'query=Fixture' | jq -c '[.searchResult3.song[]?.id]')
    if [ "$(printf '%s' "$songs" | jq length)" -eq 2 ]; then break; fi
    sleep 1
done
first=$(printf '%s' "$songs" | jq -er '.[0]')
second=$(printf '%s' "$songs" | jq -er '.[1]')
for date in 1718409600000 1750000000000; do
    for user in listener-a listener-b; do
        subsonic "$user" scrobble --data "id=$first&time=$date&submission=true" > /dev/null
    done
    subsonic listener-a scrobble --data "id=$second&time=$((date + 10000))&submission=true" > /dev/null
done

db="$dir/state/wrapped.sqlite"
set_plugin() {
    jq -n --argjson enabled "$1" --argjson year "$2" --arg url "$ingest" --rawfile token "$dir/ingest-token" \
        --rawfile a "$dir/listener-a.id" --rawfile b "$dir/listener-b.id" '
        {enabled:$enabled, users:([$a,$b] | map(rtrimstr("\n")) | tojson), libraries:"[1]",
         config:({ingest_url:$url, ingest_token:($token|rtrimstr("\n")), report_year:$year}|tojson)}' |
        admin -X PUT --data-binary @- "$nav/api/plugin/navidrome-wrapped" |
        jq -e --argjson enabled "$1" '.enabled == $enabled' > /dev/null
}
for year in 2024 2025; do
    set_plugin false "$year"
    set_plugin true "$year"
    reports=0
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        reports=$(sqlite3 -readonly "$db" "SELECT count(*) FROM reports WHERE year=$year;")
        if [ "$reports" -eq 2 ]; then break; fi
        sleep 1
    done
    test "$reports" -eq 2
done

listener_id() {
    sqlite3 -readonly "$db" "SELECT listener_uuid FROM listeners WHERE navidrome_username='$1';"
}
as_user() {
    credentials=$1
    shift
    case "$mode" in
        navidrome) "$@" -b "$dir/$credentials.cookies" ;;
        proxy) "$@" --netrc-file "$dir/$credentials.netrc" ;;
    esac
}
redirects_to() {
    expected_redirect=$1
    request_path=$2
    shift 2
    actual_redirect=$(https -o /dev/null -w '%{redirect_url}' "$@" "$base$request_path")
    if [ "$actual_redirect" != "$base$expected_redirect" ]; then
        printf '%s expected redirect to %s, got %s\n' "$request_path" "$expected_redirect" "$actual_redirect" >&2
        exit 1
    fi
}
login() {
    printf '%s' "$(cat "$dir/$1.password")" |
        redirects_to "${2:-/}" / -c "$dir/$1.cookies" -H "Origin: $base" \
            --data-urlencode "username=$1" --data-urlencode "next=${2:-/}" --data-urlencode 'password@-'
}

check_reports() {
    for owner in listener-a listener-b; do
        case "$owner" in
            listener-a) other='listener-b'; plays=2 ;;
            listener-b) other='listener-a'; plays=1 ;;
        esac
        uuid=$(listener_id "$owner")
        as_user "$owner" redirects_to "/wrapped/$uuid/2025" /
        as_user "$owner" redirects_to "/wrapped/$uuid/2024" '/?year=2024'
        as_user "$owner" https -fL "$base/" > "$dir/$owner-gallery.html"
        grep -q '<option value="2025" selected>2025</option>' "$dir/$owner-gallery.html"
        grep -q '<option value="2024">2024</option>' "$dir/$owner-gallery.html"
        as_user "$owner" https -fL "$base/?year=2024" > "$dir/$owner-gallery.html"
        grep -q '<option value="2024" selected>2024</option>' "$dir/$owner-gallery.html"

        cover=$(sqlite3 -readonly "$db" "SELECT lower(hex(cover_blob_id)) FROM report_rankings
            WHERE listener_uuid='$uuid' AND year=2025 AND kind='album' AND rank=1;")
        test -n "$cover"
        api="/api/v1/reports/$uuid/2025"
        for path in "/wrapped/$uuid/2025" "$api/report.json" "$api/report.csv" "$api/report.zip" "$api/covers/$cover"; do
            as_user "$owner" expect 200 "$path" -H 'Remote-User: fixture-marker'
            as_user "$other" expect 404 "$path" -H "Remote-User: $owner"
            case "$mode:$path" in
                navidrome:/wrapped/*) expect 302 "$path" -H "Remote-User: $owner" ;;
                *) expect 401 "$path" -H "Remote-User: $owner" ;;
            esac
        done
        as_user "$owner" https -f "$base$api/report.json" |
            jq -e --argjson plays "$plays" --arg uuid "$uuid" \
                '.listener_uuid == $uuid and (.report | .total_plays == $plays and .unique_tracks == $plays and .unresolved_plays == 0)' >/dev/null
        as_user "$owner" https -f -o "$dir/$owner-report.zip" "$base$api/report.zip"
        unzip -tq "$dir/$owner-report.zip"
    done
    as_user listener-no-report https -f "$base/" > "$dir/no-report.html"
    grep -q 'No report available yet' "$dir/no-report.html"
    printf '%s mode passed report discovery, year selection, empty state, and ownership checks.\n' "$mode"
}

mode=navidrome
https -f "$base/" -H 'Remote-User: listener-a' > "$dir/sign-in.html"
grep -q 'autocomplete="current-password"' "$dir/sign-in.html"
expect 401 / -H "Origin: $base" --data 'username=listener-a&password=incorrect'
expect 403 / -H 'Origin: https://elsewhere.test' --data 'username=listener-a&password=incorrect'
bookmark="/wrapped/$(listener_id listener-a)/2024"
https -fL "$base$bookmark" > "$dir/bookmark.html"
grep -q "name=\"next\" value=\"$bookmark\"" "$dir/bookmark.html"
login listener-a "$bookmark"
login listener-b
login listener-no-report
check_reports

expect 403 /logout -b "$dir/listener-a.cookies" -H 'Sec-Fetch-Site: cross-site' --data ''
as_user listener-a expect 200 "$bookmark"
expect 303 /logout -b "$dir/listener-a.cookies" -c "$dir/signed-out.cookies" -H "Origin: $base" --data ''
as_user listener-a expect 302 "$bookmark"

compose stop navidrome
expect 503 / -H "Origin: $base" --data 'username=listener-a&password=incorrect'
compose start navidrome
printf 'Navidrome mode passed credential rejection, outage, cross-origin, bookmark, and session revocation checks.\n'

status=0
for _ in 1 2 3 4 5 6 7 8 9 10 11 12; do
    status=$(https -o /dev/null -w '%{http_code}' -H 'Origin: https://elsewhere.test' --data '' "$base/")
    if [ "$status" = 429 ]; then break; fi
    test "$status" = 403
done
test "$status" = 429
expect 200 /
printf 'The proxy rate-limited sign-in POSTs with 429 and continued to serve GET /.\n'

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
compose exec -T navidrome curl -s --connect-timeout 2 -o /dev/null \
    "http://${PREVIEW_PROXY_IP:-172.30.66.4}:8080/" || status=$?
test "$status" = 7
printf 'Ingest returned 401 without a bearer, 400 at 8 MiB, and 413 above 8 MiB. Direct backend connection refused.\n'

export WRAPPED_AUTH_MODE=proxy
compose up -d --force-recreate --no-deps wrapped
mode=proxy
host=wrapped-proxy-preview.test
base="https://$host:$port"
as_user listener-a https -fL --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$base/"
expect 401 / -H 'Remote-User: listener-a'
expect 400 /api/v1/reports -H "@$dir/ingest-header" -H 'Content-Type: application/json' --data '{}'
check_reports

export WRAPPED_AUTH_MODE=navidrome
compose up -d --force-recreate --no-deps wrapped
host=wrapped-preview.test
base="https://$host:$port"
https -f --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$base/"
expect 401 "/api/v1/reports/$(listener_id listener-b)/2025/report.json" -b "$dir/listener-b.cookies"
printf 'A session issued before the service restart returned 401.\n'
