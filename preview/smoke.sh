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

export COMPOSE_FILE="${COMPOSE_FILE:-preview/compose.yaml}"
compose() { docker compose "$@"; }
database=/state/wrapped.sqlite
if [ "${PREVIEW_SYNOLOGY:-}" = 1 ]; then
    local_port=18080
    ingest="http://127.0.0.1:$local_port/api/v1/reports"
    database=/state/private/wrapped.sqlite
fi
query_reports() { compose exec -T wrapped sqlite3 -readonly "$database" "$1"; }
admin() { curl -fsS -H "@$dir/admin-header" -H 'Content-Type: application/json' "$@"; }
subsonic() {
    listener=$1
    endpoint=$2
    shift 2
    printf 'p=%s' "$(cat "$dir/$listener.password")" > "$dir/scrobble-auth"
    curl -fsS --max-time 120 --data "@$dir/scrobble-auth" --data "u=$listener&v=1.16.1&c=wrapped-preview&f=json" \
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

prepare_listeners() {
    curl -fsS --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$nav/"
    jq -n --rawfile password "$dir/fixture-admin.password" \
        '{username:"fixture-admin", password:($password|rtrimstr("\n"))}' |
        curl -fsS -H 'Content-Type: application/json' --data-binary @- "$nav/auth/createAdmin" |
        jq -er '"X-ND-Authorization: Bearer " + (.token // error("missing admin token"))' > "$dir/admin-header"
    restricted_library=1
    if [ -z "${PREVIEW_MISSING_IMPORT:-}" ]; then
        restricted_library=$(admin --data '{"name":"Restricted fixture","path":"/restricted"}' "$nav/api/library" | jq -er .id)
    fi
    for user in listener-a listener-b listener-no-report; do
        libraries='[1]'
        if [ "$user" = listener-a ] && [ "$restricted_library" != 1 ]; then
            libraries="[1,$restricted_library]"
        fi
        jq -n --arg user "$user" --rawfile password "$dir/$user.password" \
            '{userName:$user, name:$user, password:($password|rtrimstr("\n")), isAdmin:false}' |
            admin --data-binary @- "$nav/api/user" | jq -er .id > "$dir/$user.id"
        if [ -z "${PREVIEW_MISSING_IMPORT:-}" ]; then
            jq -n --argjson libraries "$libraries" '{libraryIds:$libraries}' |
                admin -X PUT --data-binary @- "$nav/api/user/$(cat "$dir/$user.id")/library" >/dev/null
        fi
        printf 'machine wrapped-proxy-preview.test login %s password %s\n' "$user" "$(cat "$dir/$user.password")" \
            > "$dir/$user.netrc"
    done
}
prepare_listeners

plugin_config() {
    jq -n --argjson enabled "$1" --argjson year "$2" --arg url "$3" --rawfile token "$dir/ingest-token" \
        --rawfile a "$dir/listener-a.id" --rawfile b "$dir/listener-b.id" '
        {enabled:$enabled, users:([$a,$b] | map(rtrimstr("\n")) | tojson), libraries:"[1]",
         config:({ingest_url:$url, ingest_token:($token|rtrimstr("\n")), report_year:$year, report_timezone:"Europe/Nicosia"}|tojson)}'
}
plugin_api="$nav/api/plugin/navidrome-wrapped"
set_plugin() {
    plugin_config "$1" "$2" "${3:-$ingest}" |
        admin -X PUT --data-binary @- "$plugin_api" |
        jq -e --argjson enabled "$1" '.enabled == $enabled' > /dev/null
}
if [ -n "${PREVIEW_MISSING_IMPORT:-}" ]; then
    set_plugin false 2025
    status=$(plugin_config true 2025 "$ingest" |
        curl -sS -o "$dir/plugin-error.json" -w '%{http_code}' -H "@$dir/admin-header" \
            -H 'Content-Type: application/json' -X PUT --data-binary @- "$plugin_api")
    test "$status" = 422
    jq -er --arg import "$PREVIEW_MISSING_IMPORT" \
        '.message | select(contains($import) and contains("is not exported"))' "$dir/plugin-error.json"
    printf 'Expected plugin rejection (HTTP %s) for missing host import %s.\n' "$status" "$PREVIEW_MISSING_IMPORT"
    exit 0
fi

wait_for_fixture_tracks() {
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        songs=$(subsonic listener-b search3 --data 'query=Fixture' | jq -c '[.searchResult3.song[]?.id]')
        if [ "$(printf '%s' "$songs" | jq length)" -eq 2 ]; then break; fi
        sleep 1
    done
    test "$(printf '%s' "$songs" | jq length)" -eq 2
    first=$(printf '%s' "$songs" | jq -er '.[0]')
    second=$(printf '%s' "$songs" | jq -er '.[1]')
}
seed_plays() {
    wait_for_fixture_tracks
    for date in 1718409600000 1750000000000; do
        for user in listener-a listener-b; do
            subsonic "$user" scrobble --data "id=$first&time=$date&submission=true" > /dev/null
        done
        subsonic listener-a scrobble --data "id=$second&time=$((date + 10000))&submission=true" > /dev/null
    done
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        restricted=$(subsonic listener-a search3 --data 'query=Restricted' | jq -r '.searchResult3.song[0].id // empty')
        if [ -n "$restricted" ]; then break; fi
        sleep 1
    done
    test -n "$restricted"
    subsonic listener-b search3 --data 'query=Restricted' | jq -e '.searchResult3.song | length == 0' >/dev/null
    subsonic listener-a scrobble --data "id=$restricted&time=1750000000000&submission=true" >/dev/null
    # More than one history page, including equal timestamps at the page boundary.
    awk -v id="$first" 'BEGIN { for (i=0;i<1000;i++) printf "%sid=%s&time=1750000000000",(i ? "&" : ""),id }' > "$dir/scrobbles.form"
    for _ in 1 2 3 4 5; do
        subsonic listener-a scrobble --data "@$dir/scrobbles.form" --data 'submission=true' >/dev/null
    done
    # Midnight for the 2025 window in Europe/Nicosia is 22:00 UTC on both boundaries.
    for timestamp in 1735682399000 1735682400000 1764539999000 1764540000000; do
        subsonic listener-a scrobble --data "id=$first&time=$timestamp&submission=true" >/dev/null
    done
    subsonic listener-no-report scrobble --data "id=$first&time=1750000000000&submission=true" >/dev/null
}
seed_plays

collect_reports() {
    for year in 2024 2025; do
        set_plugin false "$year"
        set_plugin true "$year"
        reports=0
        for _ in 1 2 3 4 5 6 7 8 9 10; do
            reports=$(query_reports "SELECT count(*) FROM reports WHERE year=$year;")
            if [ "$reports" -eq 2 ]; then break; fi
            sleep 1
        done
        if [ "$reports" -ne 2 ]; then
            printf 'Expected two %s reports, got %s.\n' "$year" "$reports" >&2
            exit 1
        fi
    done
    compose logs --no-color navidrome | grep -E 'Scheduled recurring task.*cron="0 4 \* \* \*".*scheduleID=nightly'
    test "$(query_reports 'SELECT count(*) FROM listeners;')" -eq 2
}
collect_reports

listener_id() {
    query_reports "SELECT listener_uuid FROM listeners WHERE navidrome_username='$1';"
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
            listener-a) other='listener-b'; plays=5005; tracks=3; unresolved=1 ;;
            listener-b) other='listener-a'; plays=1; tracks=1; unresolved=0 ;;
        esac
        uuid=$(listener_id "$owner")
        as_user "$owner" redirects_to "/wrapped/$uuid/2025" /
        as_user "$owner" redirects_to "/wrapped/$uuid/2024" '/?year=2024'
        as_user "$owner" https -fL "$base/" > "$dir/$owner-gallery.html"
        grep -q '<option value="2025" selected>2025</option>' "$dir/$owner-gallery.html"
        grep -q '<option value="2024">2024</option>' "$dir/$owner-gallery.html"
        as_user "$owner" https -fL "$base/?year=2024" > "$dir/$owner-gallery.html"
        grep -q '<option value="2024" selected>2024</option>' "$dir/$owner-gallery.html"

        covers=$(query_reports "SELECT lower(hex(cover_blob_id)) FROM report_rankings
            WHERE listener_uuid='$uuid' AND year=2025 AND kind IN ('album','track') AND rank=1;")
        test "$(printf '%s\n' "$covers" | grep -cE '^[0-9a-f]{64}$')" -eq 2
        api="/api/v1/reports/$uuid/2025"
        # Cover URLs consist only of the hex digests checked above.
        set -- "/wrapped/$uuid/2025" "$api/report.json" "$api/report.csv" "$api/report.zip"
        for cover in $covers; do set -- "$@" "$api/covers/$cover"; done
        for path do
            as_user "$owner" expect 200 "$path" -H 'Remote-User: fixture-marker'
            as_user "$other" expect 404 "$path" -H "Remote-User: $owner"
            case "$mode:$path" in
                navidrome:/wrapped/*) expect 302 "$path" -H "Remote-User: $owner" ;;
                *) expect 401 "$path" -H "Remote-User: $owner" ;;
            esac
        done
        as_user "$owner" https -f "$base$api/report.json" |
            jq -e --argjson plays "$plays" --argjson tracks "$tracks" --argjson unresolved "$unresolved" --arg uuid "$uuid" '
                .listener_uuid == $uuid and (.report | .timezone == "Europe/Nicosia" and
                .total_plays == $plays and .unique_tracks == $tracks and .unresolved_plays == $unresolved and
                all(.top_tracks[]; .name != "Restricted Track"))' >/dev/null
        if [ "$owner" = listener-a ]; then
            test "$(query_reports "SELECT plays FROM report_months
                WHERE listener_uuid='$uuid' AND year=2025 AND month IN (1, 11) ORDER BY month;")" = "$(printf '1\n1')"
        fi
        as_user "$owner" https -f -o "$dir/$owner-report.zip" "$base$api/report.zip"
        unzip -tq "$dir/$owner-report.zip"
    done
    as_user listener-no-report https -f "$base/" > "$dir/no-report.html"
    grep -q 'No report available yet' "$dir/no-report.html"
    printf '%s mode passed report discovery, year selection, empty state, and ownership checks.\n' "$mode"
}

snapshot_versions() {
    query_reports 'SELECT listener_uuid, year, generated_at_unix FROM reports
        WHERE year IN (2024, 2025) ORDER BY listener_uuid, year;'
}
wait_for_log() {
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        compose logs --no-color navidrome > "$dir/navidrome.log"
        count=$(grep -Fc "$1" "$dir/navidrome.log" || :)
        if [ "$count" -ge "$2" ]; then return 0; fi
        sleep 1
    done
    printf 'Missing Navidrome log message: %s\n' "$1" >&2
    return 1
}
check_redaction() {
    compose logs --no-color > "$dir/security.log"
    for secret in "$dir/ingest-token" "$dir/"*.password; do
        if grep -Fqf "$secret" "$dir/security.log"; then
            printf 'Fixture secret appeared in container logs.\n' >&2
            exit 1
        fi
    done
    for user in listener-a listener-b listener-no-report; do
        basic=$(printf '%s:%s' "$user" "$(cat "$dir/$user.password")" | openssl base64 -A)
        if grep -Fq "$basic" "$dir/security.log"; then
            printf 'Fixture Basic credentials appeared in container logs.\n' >&2
            exit 1
        fi
    done
    if grep -Eq 'wrapped-invalid-password-canary|[?&]t=[[:xdigit:]]{32}(&|[[:space:]"])|[?&]s=[A-Z2-7]{26}(&|[[:space:]"])' "$dir/security.log"; then
        printf 'Fixture sign-in form credentials appeared in container logs.\n' >&2
        exit 1
    fi
}

check_synology() {
    mode=proxy
    host=wrapped-proxy-preview.test
    base="https://$host:$port"
    check_reports

    local_expect() {
        want=$1
        url=$2
        shift 2
        got=$(compose exec -T navidrome curl -sS --max-time 25 -o /dev/null -w '%{http_code}' "$@" "$url")
        if [ "$got" != "$want" ]; then
            printf '%s expected HTTP %s, got %s\n' "$url" "$want" "$got" >&2
            exit 1
        fi
    }

    report_path="/api/v1/reports/$(listener_id listener-a)/2025/report.json"
    as_user listener-a https -f "$base$report_path" > "$dir/report-before.json"
    jq 'del(.listener_uuid) | .navidrome_username = "listener-a"' "$dir/report-before.json" > "$dir/replay.json"
    printf 'Authorization: Bearer %s\n' "$(cat "$dir/ingest-token")" > "$dir/ingest-header"
    local_expect 204 "$ingest" -H @/wrapped-upload-headers --data-binary @- < "$dir/replay.json"
    jq '.generated_at = "2025-12-01T04:00:00Z"' "$dir/replay.json" |
        local_expect 204 "$ingest" -H @/wrapped-upload-headers --data-binary @-
    local_expect 401 "$ingest" --data '{}'
    local_expect 401 "$ingest" -H 'Authorization: Bearer incorrect' --data '{}'
    { dd if=/dev/zero bs=1048576 count=8 2>/dev/null; printf x; } |
        local_expect 413 "$ingest" -H @/wrapped-upload-headers --data-binary @-
    expect 404 /api/v1/reports -H "@$dir/ingest-header" --data '{}'
    for path in / /logout "/wrapped/$(listener_id listener-a)/2025" "$report_path"; do
        local_expect 404 "http://127.0.0.1:$local_port$path" -H 'Remote-User: listener-a'
    done
    if compose exec -T -u 65534 proxy test -x /report; then
        printf 'The report socket directory is reachable by an unrelated account.\n' >&2
        exit 1
    fi
    docker run --rm --network "${COMPOSE_PROJECT_NAME}_default" --entrypoint /bin/sh "$PREVIEW_NAVIDROME_IMAGE" -ec '
        curl -fsS --max-time 5 -o /dev/null "http://$1:4533/"
        status=0
        curl -s --max-time 5 -o /dev/null "http://$1:$2/api/v1/reports" || status=$?
        if [ "$status" -ne 7 ]; then
            printf "Expected the peer connection to ingest to be refused, got curl exit %s.\n" "$status" >&2
            exit 1
        fi
    ' sh "$PREVIEW_PROXY_IP" "$local_port"

    before=$(snapshot_versions)
    set_plugin false 2025
    set_plugin true 2025 http://127.0.0.1:8081/preview/redirect
    wait_for_log 'ingest returned HTTP 307' 2
    set_plugin false 2025
    set_plugin true 2025 http://wrapped-proxy-preview.test:18443/api/v1/reports
    wait_for_log 'ingest_url must use HTTP or HTTPS with 127.0.0.1 or [::1]' 1
    test "$(snapshot_versions)" = "$before"

    compose exec -T -u 10001:101 wrapped sh -ec '
        printf "8080\n" > /state/private/ingest-port
        /package/scripts/start-stop-status restart
    '
    compose exec -T -u 10001:101 wrapped /package/scripts/start-stop-status status
    as_user listener-a https -f --retry 5 --retry-all-errors --max-time 5 "$base$report_path" > "$dir/report-after.json"
    cmp "$dir/report-before.json" "$dir/report-after.json"
    ingest=http://127.0.0.1:8080/api/v1/reports
    local_expect 204 "$ingest" -H @/wrapped-upload-headers --data-binary @- < "$dir/replay.json"

    last_generation=$(query_reports 'SELECT max(generated_at_unix) FROM reports WHERE year=2025;')
    set_plugin false 2025
    set_plugin true 2025
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        refreshed=$(query_reports "SELECT count(*) FROM reports WHERE year=2025 AND generated_at_unix > $last_generation;")
        if [ "$refreshed" -eq 2 ]; then break; fi
        sleep 1
    done
    if [ "$refreshed" -ne 2 ]; then
        printf 'Expected two new reports after restarting on port 8080, got %s.\n' "$refreshed" >&2
        exit 1
    fi
    check_redaction
    printf 'Packaged loopback ingest, peer isolation, HTTPS ownership, restart persistence and fresh uploads on port 8080 passed.\n'
}

check_credential_tls() {
    # The proxy serves the same trusted certificate on this alias, which is absent from its SANs.
    WRAPPED_NAVIDROME_URL=https://proxy:18445 compose up -d --force-recreate --no-deps wrapped
    https -f --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$base/"
    printf '%s' "$(cat "$dir/listener-a.password")" |
        expect 503 / -H "Origin: $base" --data-urlencode 'username=listener-a' --data-urlencode 'password@-'
    compose up -d --force-recreate --no-deps wrapped
    https -f --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$base/"
    printf 'Wrapped rejected a trusted upstream certificate for the wrong hostname.\n'
}

check_sign_in() {
    https -f "$base/" -H 'Remote-User: listener-a' > "$dir/sign-in.html"
    grep -q 'autocomplete="current-password"' "$dir/sign-in.html"
    expect 401 / -H "Origin: $base" -H 'Remote-User: listener-a' \
        -D "$dir/rejected-sign-in.headers" --data 'username=listener-a&password=wrapped-invalid-password-canary'
    if grep -qi '^Set-Cookie:' "$dir/rejected-sign-in.headers"; then
        printf 'Rejected sign-in issued a cookie.\n' >&2
        exit 1
    fi
    expect 403 / -H 'Origin: https://elsewhere.test' --data 'username=listener-a&password=incorrect'
    bookmark="/wrapped/$(listener_id listener-a)/2024"
    https -fL "$base$bookmark" > "$dir/bookmark.html"
    grep -q "name=\"next\" value=\"$bookmark\"" "$dir/bookmark.html"
    login listener-a "$bookmark"
    login listener-b
    login listener-no-report
}

check_sign_out_and_outage() {
    expect 403 /logout -b "$dir/listener-a.cookies" -H 'Sec-Fetch-Site: cross-site' --data ''
    as_user listener-a expect 200 "$bookmark"
    expect 303 /logout -b "$dir/listener-a.cookies" -c "$dir/signed-out.cookies" -H "Origin: $base" --data ''
    as_user listener-a expect 302 "$bookmark"

    compose stop navidrome
    expect 503 / -H "Origin: $base" --data 'username=listener-a&password=incorrect'
    compose start navidrome
    curl -fsS --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$nav/"
    printf 'Navidrome mode passed credential rejection, outage, cross-origin, bookmark, and session revocation checks.\n'
}

check_sign_in_rate_limit() {
    status=0
    for attempt in 1 2 3 4 5 6 7 8 9 10 11 12; do
        status=$(https -o /dev/null -w '%{http_code}' -H "Origin: $base" \
            -H "X-Forwarded-For: 192.0.2.$attempt" -H "X-Real-IP: 192.0.2.$attempt" \
            --data 'username=listener-a&password=wrapped-invalid-password-canary' "$base/")
        if [ "$status" = 429 ]; then break; fi
        # Navidrome can throttle the shared upstream address before the edge does.
        case "$status" in
            401|503) ;;
            *) printf 'Unexpected failed sign-in status %s.\n' "$status" >&2; exit 1 ;;
        esac
    done
    if [ "$status" != 429 ]; then
        printf 'Expected the original client to receive 429, got %s.\n' "$status" >&2
        exit 1
    fi
    expect 200 /
    status=$(printf '%s' "$(cat "$dir/listener-b.password")" |
        compose exec -T navidrome curl -sS --max-time 10 --cacert /preview-ca.crt \
            -o /dev/null -w '%{http_code}' -H 'Origin: https://wrapped-preview.test:18443' \
            --data-urlencode 'username=listener-b' --data-urlencode 'password@-' \
            'https://wrapped-preview.test:18443/')
    if [ "$status" != 303 ]; then
        printf 'Expected the separate client to receive 303, got %s.\n' "$status" >&2
        exit 1
    fi
    printf 'The proxy rejected failed sign-in traffic despite forged IP headers, served GET /, and accepted a valid sign-in from a separate client IP.\n'
}

check_ingest_limits() {
    printf 'Authorization: Bearer %s\n' "$(cat "$dir/ingest-token")" > "$dir/ingest-header"
    expect 401 /api/v1/reports -H 'Content-Type: application/json' --data '{}'
    expect 401 /api/v1/reports -H 'Authorization: Bearer incorrect' -H 'Content-Type: application/json' --data '{}'
    status=$(compose exec -T navidrome curl -sS --max-time 5 --cacert /preview-ca.crt \
        -o /dev/null -w '%{http_code}' -H @- -H 'Content-Type: application/json' \
        --data '{}' "$ingest" < "$dir/ingest-header")
    test "$status" = 400
    dd if=/dev/zero bs=1048576 count=8 2>/dev/null |
        expect 400 /api/v1/reports -H "@$dir/ingest-header" -H 'Content-Type: application/json' --data-binary @-
    { dd if=/dev/zero bs=1048576 count=8 2>/dev/null; printf x; } |
        expect 413 /api/v1/reports -H "@$dir/ingest-header" -H 'Content-Type: application/json' --data-binary @-

    printf 'Ingest returned 401 without a bearer, 400 at 8 MiB, and 413 above 8 MiB.\n'
}

check_backend_isolation() {
    status=0
    compose exec -T navidrome curl -s --max-time 5 -o /dev/null \
        "http://${PREVIEW_PROXY_IP:-172.30.66.4}:8080/" || status=$?
    test "$status" = 7
    printf '%s mode refused a direct backend connection from a peer.\n' "$mode"
}

check_proxy_auth() {
    export WRAPPED_AUTH_MODE=proxy
    compose up -d --force-recreate --no-deps wrapped
    mode=proxy
    host=wrapped-proxy-preview.test
    base="https://$host:$port"
    as_user listener-a https -fL --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$base/"
    (
        # The password-mode edge strips identity even with a proxy-mode backend.
        host=wrapped-preview.test
        base="https://$host:$port"
        expect 401 / -H 'Remote-User: listener-a'
    )
    check_backend_isolation
    expect 401 / -H 'Remote-User: listener-a'
    expect 400 /api/v1/reports -H "@$dir/ingest-header" -H 'Content-Type: application/json' --data '{}'
    check_reports
}

check_upload_replay() {
    report_path="/api/v1/reports/$(listener_id listener-a)/2025/report.json"
    as_user listener-a https -f "$base$report_path" > "$dir/report-before.json"
    jq 'del(.listener_uuid) | .navidrome_username = "listener-a"' "$dir/report-before.json" > "$dir/replay.json"
    expect 204 /api/v1/reports -H "@$dir/ingest-header" -H 'Content-Type: application/json' --data-binary "@$dir/replay.json"
    jq '.generated_at = "2025-12-01T04:00:00Z"' "$dir/replay.json" |
        expect 204 /api/v1/reports -H "@$dir/ingest-header" -H 'Content-Type: application/json' --data-binary @-
    as_user listener-a https -f "$base$report_path" > "$dir/report-after.json"
    cmp "$dir/report-before.json" "$dir/report-after.json"
    printf 'Equal and stale uploads returned 204 and preserved the snapshot.\n'
}

check_session_restart() {
    export WRAPPED_AUTH_MODE=navidrome
    compose up -d --force-recreate --no-deps wrapped
    host=wrapped-preview.test
    base="https://$host:$port"
    https -f --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$base/"
    expect 401 "/api/v1/reports/$(listener_id listener-b)/2025/report.json" -b "$dir/listener-b.cookies"
    printf 'A session issued before the service restart returned 401.\n'
}

check_ingest_rotation() (
    set_plugin false 2025
    before=$(query_reports 'SELECT max(generated_at_unix) FROM reports WHERE year=2025;')
    query_reports '.dump' > "$dir/rotation-before.sql"
    previous=$(mktemp "$dir/previous-token.XXXXXX")
    temporary=
    trap 'rm -f "$previous"; if [ -n "$temporary" ]; then rm -f "$temporary"; fi' EXIT
    cp "$dir/ingest-token" "$previous"
    temporary=$(mktemp "$dir/ingest-token.XXXXXX")
    openssl rand -hex 32 > "$temporary"
    mv -f "$temporary" "$dir/ingest-token"

    compose up -d --force-recreate --no-deps wrapped
    https -f --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$base/"
    expect 401 /api/v1/reports -H "@$dir/ingest-header" -H 'Content-Type: application/json' --data-binary "@$dir/replay.json"
    printf 'Authorization: Bearer %s\n' "$(cat "$dir/ingest-token")" > "$dir/ingest-header"
    expect 204 /api/v1/reports -H "@$dir/ingest-header" -H 'Content-Type: application/json' --data-binary "@$dir/replay.json"
    query_reports '.dump' > "$dir/rotation-after.sql"
    cmp "$dir/rotation-before.sql" "$dir/rotation-after.sql"

    set_plugin false 2025
    set_plugin true 2025
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        refreshed=$(query_reports "SELECT count(*) FROM reports WHERE year=2025 AND generated_at_unix > $before;")
        if [ "$refreshed" -eq 2 ]; then break; fi
        sleep 1
    done
    test "$refreshed" -eq 2
    check_redaction
    if grep -Fqf "$previous" "$dir/security.log"; then
        printf 'The previous ingest token appeared in container logs.\n' >&2
        exit 1
    fi
    printf 'Token rotation rejected the old bearer, accepted a replay with the replacement, preserved saved snapshots, and resumed uploads for both listeners.\n'
)

check_ingest_failures() {
    set_plugin false 2025
    before=$(snapshot_versions)
    set_plugin true 2025 https://wrapped-preview.test:18443/preview/redirect
    wait_for_log 'ingest returned HTTP 307' 2
    test "$(snapshot_versions)" = "$before"

    set_plugin false 2025
    set_plugin true 2025 https://wrapped-preview.test:18443/preview/unavailable
    wait_for_log 'ingest returned HTTP 503' 2
    test "$(compose logs --no-color proxy | grep -c 'POST /preview/unavailable HTTP/1.1" 503')" -eq 4
    test "$(snapshot_versions)" = "$before"

    if [ -n "${PREVIEW_ORIGINAL_PACKAGE:-}" ]; then
        set_plugin false 2025
        compose stop navidrome
        mv "$dir/plugins/navidrome-wrapped.ndp" "$dir/granted.ndp"
        cp "$PREVIEW_ORIGINAL_PACKAGE" "$dir/plugins/navidrome-wrapped.ndp"
        compose start navidrome
        curl -fsS --retry 5 --retry-all-errors --max-time 5 -o /dev/null "$nav/"
        set_plugin false 2025
        set_plugin true 2025
        wait_for_log 'HTTP transport failed on retry' 2
        test "$(snapshot_versions)" = "$before"
    else
        set_plugin false 2025
        set_plugin true 2025
    fi

    check_redaction
    printf 'Redirect, retry and transport failures preserved existing reports. Fixture passwords and bearer were absent from logs.\n'
}

if [ "${PREVIEW_SYNOLOGY:-}" = 1 ]; then
    check_synology
    exit 0
fi

mode=navidrome
check_credential_tls
check_backend_isolation
check_sign_in
check_reports
check_sign_out_and_outage
check_sign_in_rate_limit
check_ingest_limits
check_proxy_auth
check_upload_replay
check_session_restart
check_ingest_rotation
check_ingest_failures
