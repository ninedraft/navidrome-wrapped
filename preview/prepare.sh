#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

package=${1:-dist/navidrome-wrapped.ndp}
if [ "$#" -eq 0 ] && [ "${PREVIEW_SYNOLOGY:-}" != 1 ]; then
    make build-plugin
fi
arch=$(docker version --format '{{.Server.Arch}}')
case "$arch" in
    amd64|arm64) ;;
    *) printf 'Unsupported Docker architecture: %s\n' "$arch" >&2; exit 1 ;;
esac

dir=${PREVIEW_DIR:-dist/preview-repro}
umask 077
mkdir "$dir"
mkdir "$dir/package" "$dir/plugins" "$dir/music" "$dir/restricted" "$dir/tls"
chmod 755 "$dir/music" "$dir/restricted" "$dir/plugins" "$dir/tls"
if [ "${PREVIEW_SYNOLOGY:-}" = 1 ]; then
    tar -xf "dist/synology/navidrome-wrapped-dsm7-$arch.spk" -C "$dir/package"
    mkdir "$dir/package/target"
    tar -xzf "$dir/package/package.tgz" -C "$dir/package/target"
    chmod 755 "$dir/package" "$dir/package/scripts" "$dir/package/target" "$dir/package/target/bin"
    cp "$dir/package/target/navidrome-wrapped.ndp" "$dir/plugins/"
else
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -o "$dir/wrapped-linux" ./cmd/navidrome-wrapped
    # Grant only the preview endpoint access in this copy of the package.
    unzip -p "$package" plugin.wasm > "$dir/package/plugin.wasm"
    cp LICENSE "$dir/package/"
    unzip -p "$package" manifest.json | jq --arg ip "${PREVIEW_PROXY_IP:-172.30.66.4}" \
        '.permissions.http.requiredHosts = ["wrapped-preview.test", $ip]' > "$dir/package/manifest.json"
    go tool zip "$dir/package" > "$dir/plugins/navidrome-wrapped.ndp"
fi

openssl rand -hex 32 > "$dir/ingest-token"
if [ "${PREVIEW_SYNOLOGY:-}" = 1 ]; then
    printf 'Authorization: Bearer %s\nContent-Type: application/json\n' "$(cat "$dir/ingest-token")" > "$dir/upload-headers"
fi
for user in fixture-admin listener-a listener-b listener-no-report; do
    openssl rand -hex 16 > "$dir/$user.password"
done
for user in listener-a listener-b listener-no-report; do
    htpasswd -ni "$user" < "$dir/$user.password"
done > "$dir/listeners.htpasswd"
chmod 644 "$dir/listeners.htpasswd"

openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj '/CN=Wrapped preview CA' \
    -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign' \
    -keyout "$dir/ca.key" -out "$dir/ca.crt"
openssl req -new -newkey rsa:2048 -nodes -subj '/CN=wrapped-preview.test' \
    -keyout "$dir/tls/server.key" -out "$dir/server.csr"
cat > "$dir/server.ext" <<'EXT'
basicConstraints=critical,CA:FALSE
extendedKeyUsage=serverAuth
subjectAltName=DNS:wrapped-preview.test,DNS:wrapped-proxy-preview.test
EXT
openssl x509 -req -days 30 -in "$dir/server.csr" -CA "$dir/ca.crt" -CAkey "$dir/ca.key" \
    -CAcreateserial -extfile "$dir/server.ext" -out "$dir/tls/server.crt"
chmod 644 "$dir/ca.crt"

for track in 1 2; do
    ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((440 * track)):duration=2" \
        -metadata "title=Fixture $track" -metadata 'artist=Fixture Artist' \
        -metadata 'album=Fixture Album' -metadata "track=$track" "$dir/music/$track.flac"
done
ffmpeg -loglevel error -i "$dir/music/1.flac" -c:a copy \
    -metadata 'title=Restricted Track' -metadata 'album=Restricted Album' "$dir/restricted/track.flac"
ffmpeg -loglevel error -f lavfi -i 'color=c=teal:s=128x128' -frames:v 1 \
    -update 1 "$dir/music/cover.jpg"
chmod 644 "$dir/music/"* "$dir/restricted/"*
