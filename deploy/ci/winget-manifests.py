#!/usr/bin/env python3
"""Fill the winget manifest drafts (packaging/winget) for one client build.

    winget-manifests.py <client-version> <ServerPanel.exe> <https-source> <out-dir>

Writes the three manifests with the version, the installer's SHA-256 and its
address (<source>/desktop/ServerPanel.exe). Nothing is submitted: sending them
to microsoft/winget-pkgs is a public step the owner takes (packaging/README.md).
Without an https source the address stays a placeholder and a note says so.
"""
import hashlib
import pathlib
import re
import sys


def main() -> int:
    if len(sys.argv) != 5:
        print(__doc__.strip(), file=sys.stderr)
        return 2
    version, exe, source, out = sys.argv[1:]
    if not re.fullmatch(r"[0-9]+(\.[0-9]+){1,3}", version):
        print(f"unexpected client version {version!r}", file=sys.stderr)
        return 1
    digest = hashlib.sha256(pathlib.Path(exe).read_bytes()).hexdigest().upper()
    source = source.strip().rstrip("/")
    url = f"{source}/desktop/ServerPanel.exe" if source.startswith("https://") else ""
    root = pathlib.Path(__file__).resolve().parents[2] / "packaging" / "winget"
    target = pathlib.Path(out)
    target.mkdir(parents=True, exist_ok=True)
    for path in sorted(root.glob("*.yaml")):
        text = path.read_text(encoding="utf-8")
        text = re.sub(r"(?m)^PackageVersion: .*$", f"PackageVersion: {version}", text)
        text = re.sub(r"(?m)^(\s*InstallerSha256: ).*$", rf"\g<1>{digest}", text)
        if url:
            text = re.sub(r"(?m)^(\s*InstallerUrl: ).*$", rf"\g<1>{url}", text)
        text = re.sub(r"(?m)^# Draft.*\n(#.*\n)*", "", text)
        (target / path.name).write_text(text, encoding="utf-8")
    note = [f"winget manifests for Server Panel {version}", f"InstallerSha256: {digest}"]
    if url:
        note.append(f"InstallerUrl: {url}")
    else:
        note.append("InstallerUrl is still a placeholder: set the repository variable DESKTOP_UPDATE_SOURCE (or PANEL_PUBLIC_URL) to an https address.")
    note.append("Not submitted. Check with `winget validate --manifest .` before a pull request to microsoft/winget-pkgs.")
    (target / "README.txt").write_text("\n".join(note) + "\n", encoding="utf-8")
    print("\n".join(note))
    return 0


if __name__ == "__main__":
    sys.exit(main())
