#!/usr/bin/env python3
"""Create a V1.1 release tarball with explicit Unix modes on any host OS."""

from __future__ import annotations

import hashlib
import os
from pathlib import Path
import sys
import tarfile


EXECUTABLES = {
    "server-panel",
    "server-panel-agent",
    "server-panel-docker-broker",
    "server-panel-vm-executor",
    "server-panel-migrate",
    "server-panel-admin",
    "server-panelctl",
    "install.sh",
    "deploy/install.sh",
    "deploy/uninstall.sh",
    "deploy/upgrade.sh",
    "deploy/panel-backup.sh",
    "deploy/panel-restore.sh",
    "deploy/upgrade-recover.sh",
    "deploy/rollback.sh",
    "deploy/panel-rollback.sh",
    "deploy/panel-upgrade.sh",
    "deploy/agent/install-docker-broker.sh",
    "deploy/agent/install-linux.sh",
    "deploy/agent/install-v8-linux.sh",
    "deploy/agent/install-vm-executor.sh",
    "deploy/vm/install-private-panel-entry.sh",
    "deploy/deps/setup.sh",
    "deploy/deps/pg-wrapper.sh",
}


def fail(message: str) -> None:
    raise SystemExit(message)


def main() -> None:
    if len(sys.argv) != 3:
        fail("usage: package-release.py RELEASE_DIRECTORY OUTPUT_TAR_GZ")

    root = Path(sys.argv[1]).resolve(strict=True)
    output = Path(sys.argv[2]).resolve()
    if not root.is_dir():
        fail("release source must be a directory")
    if output.exists():
        fail(f"release package already exists: {output}")
    if output.is_relative_to(root):
        fail("release package must be outside the release directory")
    for relative in EXECUTABLES:
        path = root / relative
        if path.is_symlink() or not path.is_file():
            fail(f"required executable is missing or unsafe: {relative}")

    paths = sorted(root.rglob("*"), key=lambda item: item.relative_to(root).as_posix())
    if any(path.is_symlink() for path in paths):
        fail("release archive does not permit symbolic links")

    output.parent.mkdir(parents=True, exist_ok=True)
    with output.open("xb") as raw, tarfile.open(fileobj=raw, mode="w:gz", format=tarfile.PAX_FORMAT) as archive:
        for path in paths:
            relative = path.relative_to(root).as_posix()
            info = archive.gettarinfo(str(path), arcname=relative)
            info.uid = 0
            info.gid = 0
            info.uname = "root"
            info.gname = "root"
            if path.is_dir():
                info.mode = 0o755
                archive.addfile(info)
            elif path.is_file():
                info.mode = 0o755 if relative in EXECUTABLES else 0o644
                with path.open("rb") as source:
                    archive.addfile(info, source)
            else:
                fail(f"unsupported release file type: {relative}")

    with tarfile.open(output, mode="r:gz") as archive:
        members = archive.getmembers()
        names = [member.name for member in members]
        if len(names) != len(set(names)):
            fail("release tar contains duplicate paths")
        by_name = {member.name: member for member in members}
        for relative in EXECUTABLES:
            member = by_name.get(relative)
            if member is None or not member.isfile() or member.mode & 0o111 != 0o111:
                fail(f"release tar executable mode verification failed: {relative}")

    digest = hashlib.sha256(output.read_bytes()).hexdigest()
    print(f"release package created: {output} ({output.stat().st_size} bytes; sha256={digest})")


if __name__ == "__main__":
    main()
