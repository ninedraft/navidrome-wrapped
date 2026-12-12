import gzip
import io
import re
import sys
import tarfile
from pathlib import Path


def add(archive, name, data, mode=0o644):
    entry = tarfile.TarInfo(name)
    entry.uname = entry.gname = "root"
    entry.mode = mode
    entry.size = len(data)
    archive.addfile(entry, io.BytesIO(data))


arch, version, revision, binary = sys.argv[1:]
binary = Path(binary)
match = re.fullmatch(r"v?(\d+\.\d+\.\d+)(?:[-+][\w.+-]+)?", version, re.ASCII)
if not match or not re.fullmatch(r"[0-9]+", revision):
    sys.exit(
        "SPK_VERSION must start with a release version and SPK_REVISION must be numeric"
    )
platform = {"amd64": "x86_64", "arm64": "armada37xx rtd1296 rtd1619 rtd1619b"}[arch]
info = f'''package="navidrome-wrapped"
version="{match[1]}-{revision}"
arch="{platform}"
os_min_ver="7.0-41890"
maintainer="ninedraft"
displayname="Navidrome Wrapped"
description="Yearly listening reports for Navidrome"
install_dep_packages="navidrome>=0.65.0"
precheckstartstop="no"
'''

payload = io.BytesIO()
with (
    gzip.GzipFile(filename="", fileobj=payload, mode="wb", mtime=0) as compressed,
    tarfile.open(fileobj=compressed, mode="w", format=tarfile.USTAR_FORMAT) as archive,
):
    add(archive, "bin/navidrome-wrapped", binary.read_bytes(), 0o755)
    add(
        archive,
        "navidrome-wrapped.ndp",
        Path("dist/navidrome-wrapped-synology.ndp").read_bytes(),
    )

source = Path("synology")
dest = Path(f"dist/synology/navidrome-wrapped-dsm7-{arch}.spk")
temporary = binary.with_name(dest.name)
with tarfile.open(temporary, "w", format=tarfile.USTAR_FORMAT) as archive:
    add(archive, "INFO", info.encode())
    add(archive, "package.tgz", payload.getvalue())
    add(archive, "LICENSE", Path("LICENSE").read_bytes())
    for name in ("PACKAGE_ICON.PNG", "PACKAGE_ICON_256.PNG", "conf/privilege"):
        add(archive, name, (source / name).read_bytes())
    for name in ("preinst", "postinst", "preuninst", "postuninst", "postupgrade"):
        add(archive, f"scripts/{name}", b"#!/bin/sh\nexit 0\n", 0o755)
    for name in ("start-stop-status", "preupgrade"):
        add(archive, f"scripts/{name}", (source / "scripts" / name).read_bytes(), 0o755)
temporary.replace(dest)
