#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

if [ "$#" -eq 0 ]; then
    set -- 0.65.0 0.64.2 0.64.1 0.64.0 0.63.2 0.62.0
fi

umask 077
mkdir -p dist
run=$(mktemp -d "$PWD/dist/compatibility.XXXXXX")
export PREVIEW_PROXY_IP="${PREVIEW_PROXY_IP:-172.30.69.4}"
export PREVIEW_SUBNET="${PREVIEW_SUBNET:-172.30.69.0/29}"
export PREVIEW_DIR="$run/fixture"
export WRAPPED_AUTH_MODE=navidrome
make build-plugin
cp dist/navidrome-wrapped.ndp "$run/original.ndp"
./preview/prepare.sh "$run/original.ndp"
shasum -a 256 "$run/original.ndp" "$PREVIEW_DIR/plugins/navidrome-wrapped.ndp" "$PREVIEW_DIR/package/plugin.wasm"
printf 'Compatibility run files: %s\n' "$run"

compose() { docker compose -f preview/compose.yaml "$@"; }
run_version() (
    version=$1
    digest=$(awk -v v="$version" '$1 == v { print $2 }' preview/navidrome-images.txt)
    if [ -z "$digest" ]; then
        printf 'No pinned image for %s\n' "$version" >&2
        exit 1
    fi
    export PREVIEW_NAVIDROME_IMAGE="deluan/navidrome:$version@$digest"
    COMPOSE_PROJECT_NAME=$(printf 'wrapped-%s-%s' "${run##*/}" "$version" | tr '[:upper:].' '[:lower:]-')
    export COMPOSE_PROJECT_NAME
    export PREVIEW_DIR="$run/$version"
    export PREVIEW_ORIGINAL_PACKAGE="$run/original.ndp"
    export PREVIEW_NAVIDROME_PORT="${PREVIEW_NAVIDROME_PORT:-14535}"
    export PREVIEW_HTTPS_PORT="${PREVIEW_HTTPS_PORT:-18445}"
    cp -R "$run/fixture" "$PREVIEW_DIR" || exit 1
    printf '\nTesting %s\n' "$PREVIEW_NAVIDROME_IMAGE"
    trap '
        compose logs --no-color > "$PREVIEW_DIR/compose.log"
        compose stop wrapped && compose cp wrapped:/state "$PREVIEW_DIR/state"
        compose down -v
    ' EXIT
    case "$version" in
        0.62.0) export PREVIEW_MISSING_IMPORT=matcher_matchsongs ;;
        0.63.2) export PREVIEW_MISSING_IMPORT=scrobbleretriever_getscrobbles ;;
    esac
    compose up -d || exit 1
    if ! ./preview/smoke.sh; then
        printf 'Smoke check failed for %s. See %s/compose.log\n' "$version" "$PREVIEW_DIR" >&2
        exit 1
    fi
    printf 'Compatibility checks passed for %s.\n' "$version"
)

result=0
for version do
    run_version "$version" || result=1
done
exit "$result"
