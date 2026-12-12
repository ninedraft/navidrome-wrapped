package main

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

const (
	infoFormat = `package="navidrome-wrapped"
version="%s-%s"
arch="%s"
os_min_ver="7.0-41890"
maintainer="ninedraft"
displayname="Navidrome Wrapped"
description="Yearly listening reports for Navidrome"
install_dep_packages="navidrome>=0.65.0"
precheckstartstop="no"
`
	noopScript = "#!/bin/sh\nexit 0\n"
)

var (
	versionPattern  = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+)(?:[-+][\w.+-]+)?$`)
	revisionPattern = regexp.MustCompile(`^[0-9]+$`)
)

type tarEntry struct {
	name   string
	source string
	data   []byte
	mode   int64
}

func main() {
	if err := pack(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func pack(args []string) error {
	if len(args) != 4 {
		return errors.New("usage: go run ./synology/pack.go <amd64|arm64> <version> <revision> <binary>")
	}
	arch, version, revision, binary := args[0], args[1], args[2], args[3]
	var platform string
	switch arch {
	case "amd64":
		platform = "x86_64"
	case "arm64":
		platform = "armada37xx rtd1296 rtd1619 rtd1619b"
	default:
		return fmt.Errorf("unsupported SPK architecture %q", arch)
	}
	match := versionPattern.FindStringSubmatch(version)
	if match == nil || !revisionPattern.MatchString(revision) {
		return errors.New("SPK_VERSION must start with a release version and SPK_REVISION must be numeric")
	}

	var payload bytes.Buffer
	compressed := gzip.NewWriter(&payload)
	payloadErr := writeTar(compressed, []tarEntry{
		{name: "bin/navidrome-wrapped", source: binary, mode: 0o755},
		{name: "navidrome-wrapped.ndp", source: "dist/navidrome-wrapped-synology.ndp"},
	})
	if err := errors.Join(payloadErr, compressed.Close()); err != nil {
		return fmt.Errorf("write package.tgz: %w", err)
	}

	return writeSPK("dist/synology/navidrome-wrapped-dsm7-"+arch+".spk", []tarEntry{
		{name: "INFO", data: fmt.Appendf(nil, infoFormat, match[1], revision, platform)},
		{name: "package.tgz", data: payload.Bytes()},
		{name: "LICENSE", source: "LICENSE"},
		{name: "PACKAGE_ICON.PNG", source: "synology/PACKAGE_ICON.PNG"},
		{name: "PACKAGE_ICON_256.PNG", source: "synology/PACKAGE_ICON_256.PNG"},
		{name: "conf/privilege", source: "synology/conf/privilege"},
		{name: "scripts/preinst", data: []byte(noopScript), mode: 0o755},
		{name: "scripts/postinst", data: []byte(noopScript), mode: 0o755},
		{name: "scripts/preuninst", data: []byte(noopScript), mode: 0o755},
		{name: "scripts/postuninst", data: []byte(noopScript), mode: 0o755},
		{name: "scripts/postupgrade", data: []byte(noopScript), mode: 0o755},
		{name: "scripts/start-stop-status", source: "synology/scripts/start-stop-status", mode: 0o755},
		{name: "scripts/preupgrade", source: "synology/scripts/preupgrade", mode: 0o755},
	})
}

func writeSPK(dest string, entries []tarEntry) error {
	dir, err := os.MkdirTemp(filepath.Dir(dest), ".pack-")
	if err != nil {
		return fmt.Errorf("create SPK staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	temp := filepath.Join(dir, filepath.Base(dest))
	file, err := os.Create(temp)
	if err != nil {
		return fmt.Errorf("create SPK: %w", err)
	}
	writeErr := writeTar(file, entries)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("write SPK: %w", err)
	}
	if err := os.Rename(temp, dest); err != nil {
		return fmt.Errorf("publish SPK: %w", err)
	}
	return nil
}

func writeTar(output io.Writer, entries []tarEntry) error {
	archive := tar.NewWriter(output)
	for _, entry := range entries {
		data := entry.data
		if data == nil {
			var err error
			data, err = os.ReadFile(entry.source)
			if err != nil {
				return fmt.Errorf("read archive entry: %w", err)
			}
		}
		header := tar.Header{
			Name:   entry.name,
			Mode:   cmp.Or(entry.mode, 0o644),
			Size:   int64(len(data)),
			Uname:  "root",
			Gname:  "root",
			Format: tar.FormatUSTAR,
		}
		if err := archive.WriteHeader(&header); err != nil {
			return fmt.Errorf("write tar header for %s: %w", entry.name, err)
		}
		if _, err := archive.Write(data); err != nil {
			return fmt.Errorf("write tar entry %s: %w", entry.name, err)
		}
	}
	if err := archive.Close(); err != nil {
		return fmt.Errorf("close tar archive: %w", err)
	}
	return nil
}
