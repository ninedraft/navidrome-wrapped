#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

make build-synology-plugin
umask 077
run=$(mktemp -d "$PWD/dist/synology-preview.XXXXXX")
digest=$(awk '$1 == "0.65.0" { print $2 }' preview/navidrome-images.txt)
COMPOSE_PROJECT_NAME=$(printf 'wrapped-%s' "${run##*/}" | tr '[:upper:].' '[:lower:]-')
export COMPOSE_PROJECT_NAME
export PREVIEW_NAVIDROME_IMAGE="deluan/navidrome:0.65.0@$digest"
export PREVIEW_DIR="$run/fixture"
export PREVIEW_NAVIDROME_PORT="${PREVIEW_NAVIDROME_PORT:-14537}"
export PREVIEW_HTTPS_PORT="${PREVIEW_HTTPS_PORT:-18447}"
export PREVIEW_PROXY_IP="${PREVIEW_PROXY_IP:-172.30.70.4}"
export PREVIEW_SUBNET="${PREVIEW_SUBNET:-172.30.70.0/29}"
export PREVIEW_SYNOLOGY=1
export COMPOSE_FILE=preview/compose.yaml:preview/compose.synology.yaml

./preview/prepare.sh dist/navidrome-wrapped-synology.ndp
printf 'Synology loopback run files: %s\n' "$run"
trap '
    docker compose logs --no-color > "$run/compose.log"
    docker compose down -v
' EXIT
docker compose up -d
./preview/smoke.sh
