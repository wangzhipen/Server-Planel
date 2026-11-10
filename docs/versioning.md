# Versions

- **Product version**: the `VERSION` file at the repository root (semantic versioning, starting at `1.0.0-rc.1`). This is the version customers see on the sign-in page, under Settings → System → Runtime, and in `/health` (`productVersion`).
- **Build number**: the release number `rN`. It is shown next to the product version, as in `1.0.0-rc.1 (r368)`.
- **Build identity** (`BuildVersion`): `v<x.y.z>-<commit>-r<N>`, where `x.y.z` is the product version without its prerelease part. Agents report this identity plus `+<source fingerprint>`. The panel accepts any Agent with a release identity, because every message carries the protocol version (`AgentProtocolVersion`). Older numeric Agents must be at least `MinAgentVersion`.
- **Desktop client**: `2.0.<build>`. The update check compares this number, so its format stays the same. The client compares builds with the panel by `rN` and offers an update when it is older.

## Making a release

1. Edit `VERSION` only when the product version changes (`1.0.0-rc.2`, `1.0.0`, and so on).
2. Run `ops-review/release/release3.sh rN`. It reads `VERSION` and injects both values.
