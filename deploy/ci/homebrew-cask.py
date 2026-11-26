#!/usr/bin/env python3
"""Generate a Homebrew Cask formula from packaging/homebrew/server-panel.rb."""

import argparse
from pathlib import Path


def main() -> None:
    parser = argparse.ArgumentParser(description="Render Server Panel Homebrew Cask")
    parser.add_argument("--version", required=True, help="Desktop version, e.g. 2.8.441")
    parser.add_argument("--base-url", required=True, help="Public HTTPS base URL without trailing slash")
    parser.add_argument("--arm64-sha256", required=True, help="SHA-256 of darwin-arm64.dmg")
    parser.add_argument("--intel-sha256", required=True, help="SHA-256 of darwin-amd64.dmg")
    parser.add_argument("--out", required=True, help="Output .rb file path")
    args = parser.parse_args()

    template_path = Path(__file__).resolve().parents[2] / "packaging" / "homebrew" / "server-panel.rb"
    text = template_path.read_text(encoding="utf-8")
    rendered = (
        text.replace("{{VERSION}}", args.version.strip())
        .replace("{{BASE_URL}}", args.base_url.strip().rstrip("/"))
        .replace("{{ARM64_SHA256}}", args.arm64_sha256.strip().lower())
        .replace("{{INTEL_SHA256}}", args.intel_sha256.strip().lower())
    )
    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(rendered, encoding="utf-8")


if __name__ == "__main__":
    main()
