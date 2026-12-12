#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

temp=$(mktemp -d)
trap 'rm -rf "$temp"' EXIT

unzip -p dist/navidrome-wrapped.ndp manifest.json |
    jq -e '.permissions.http | has("requiredHosts") | not' > /dev/null
for arch in amd64 arm64; do
    case "$arch" in
        amd64) dsm_arch=x86_64; machine=x86-64 ;;
        arm64) dsm_arch='armada37xx rtd1296 rtd1619 rtd1619b'; machine=aarch64 ;;
    esac
    spk=$PWD/dist/synology/navidrome-wrapped-dsm7-$arch.spk
    target=$temp/$arch
    mkdir "$target"
    tar -xf "$spk" -C "$target"
    grep -Fx "arch=\"$dsm_arch\"" "$target/INFO"
    grep -Fx 'os_min_ver="7.0-41890"' "$target/INFO"
    grep -Fx 'install_dep_packages="navidrome>=0.65.0"' "$target/INFO"
    grep -Ex 'version="[0-9]+\.[0-9]+\.[0-9]+-[0-9]+"' "$target/INFO"
    jq -e '.defaults["run-as"] == "package"' "$target/conf/privilege" > /dev/null
    cmp LICENSE "$target/LICENSE"
    file "$target/PACKAGE_ICON.PNG" | grep -F '64 x 64'
    file "$target/PACKAGE_ICON_256.PNG" | grep -F '256 x 256'
    for script in preinst postinst preuninst postuninst preupgrade postupgrade start-stop-status; do
        test -x "$target/scripts/$script"
        sh -n "$target/scripts/$script"
    done
    tar -xzf "$target/package.tgz" -C "$target"
    test -x "$target/bin/navidrome-wrapped"
    file "$target/bin/navidrome-wrapped" | grep -Ei "$machine.*(static|statically linked)"
    cmp dist/navidrome-wrapped-synology.ndp "$target/navidrome-wrapped.ndp"
    unzip -tq "$target/navidrome-wrapped.ndp"
    unzip -p "$target/navidrome-wrapped.ndp" manifest.json | jq -e '
        .config.schema.properties.ingest_url.title == "Ingest URL" and
        .permissions.http.requiredHosts == ["127.0.0.1"]' > /dev/null
done
