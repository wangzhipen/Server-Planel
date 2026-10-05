#!/usr/bin/env bash
# Creates an online, consistent SQLite backup of the active V8 data file.
# The source is opened read-only; no panel service stop is required.
set -euo pipefail
umask 077

readonly SOURCE=/var/lib/server-panel/data/v8-panel.db
readonly BACKUP_ROOT=/opt/server-panel/backup
readonly STAMP=$(date -u +%Y%m%dT%H%M%SZ)
readonly BACKUP_DIR="$BACKUP_ROOT/v1.1-precutover-live-$STAMP"
readonly SNAPSHOT="$BACKUP_DIR/v8-panel.db"
readonly METADATA="$BACKUP_DIR/snapshot-verification.json"

[[ -r "$SOURCE" ]] || { echo "active V8 SQLite database is unavailable" >&2; exit 1; }
[[ ! -e "$BACKUP_DIR" ]] || { echo "snapshot destination already exists" >&2; exit 1; }
systemctl is-active --quiet server-panel-v8.service || { echo "active V8 service must remain running for online backup" >&2; exit 1; }
install -d -m 0700 "$BACKUP_DIR"
export SOURCE SNAPSHOT METADATA
python3 - <<'PY'
import hashlib
import json
import os
import sqlite3
from datetime import datetime, timezone

source_path = os.environ["SOURCE"]
snapshot_path = os.environ["SNAPSHOT"]
metadata_path = os.environ["METADATA"]
source = sqlite3.connect(f"file:{source_path}?mode=ro", uri=True, timeout=10)
try:
    source.execute("PRAGMA busy_timeout=10000")
    destination = sqlite3.connect(snapshot_path, timeout=10)
    try:
        source.backup(destination, pages=256, sleep=0.05)
        integrity = destination.execute("PRAGMA integrity_check").fetchone()[0]
        if integrity != "ok":
            raise SystemExit("online snapshot integrity check failed")
        tables = {row[0] for row in destination.execute("SELECT name FROM sqlite_master WHERE type='table'")}
        counts = {}
        for table in ("users", "hosts", "tasks", "ai_providers", "audit_events"):
            if table in tables:
                counts[table] = destination.execute(f'SELECT count(*) FROM "{table}"').fetchone()[0]
    finally:
        destination.close()
finally:
    source.close()
os.chmod(snapshot_path, 0o600)
digest = hashlib.sha256()
size = 0
with open(snapshot_path, "rb") as stream:
    for chunk in iter(lambda: stream.read(1024 * 1024), b""):
        size += len(chunk)
        digest.update(chunk)
metadata = {
    "source": source_path,
    "snapshot": snapshot_path,
    "sha256": digest.hexdigest(),
    "size": size,
    "integrity": integrity,
    "counts": counts,
    "createdAt": datetime.now(timezone.utc).isoformat(),
}
with open(metadata_path, "x", encoding="utf-8") as stream:
    json.dump(metadata, stream, separators=(",", ":"))
    stream.write("\n")
os.chmod(metadata_path, 0o600)
print(f"snapshot={snapshot_path}")
print(f"sha256={digest.hexdigest()}")
print(f"bytes={size}")
print(f"integrity={integrity}")
print("aggregate_counts=" + ",".join(f"{key}:{value}" for key, value in sorted(counts.items())))
PY
