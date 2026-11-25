# Versions

The `VERSION` file at the repository root is the one source of the product version. Every other version-like name below is either derived from it, counts something else, or is an internal name that never changes with a release.

| Name | Example | Where it comes from | Where it is shown |
| --- | --- | --- | --- |
| **Product version** | `1.1.0` | `VERSION` (semantic versioning). `frontend/package.json` and its lock file mirror it; CI (`deploy/version_test.go`) fails when they differ. | Sign-in page, Settings → System → Runtime, `/health` and `/api/v8/runtime` (`productVersion`), the desktop client's About. |
| **Build number** `rN` | `r434` | The newest `release` in `internal/changelog/changelog.json`. | Next to the product version, as in `1.1.0 (r434)`; the changelog. |
| **Build identity** (`BuildVersion`) | `v1.1.0-1a2b3c4d-r434` | `v<x.y.z>-<commit>-r<N>`, where `x.y.z` is the product version without its prerelease part (`1.2.0-rc.1` gives `v1.2.0-…`). The Deploy workflow and `deploy/build-release.sh` derive it from `VERSION`; the release script refuses an identity whose `x.y.z` differs. | `/health` (`version`), `/api/v8/runtime` (`serverVersion`), the `X-ServerPanel-Version` header, `release-manifest.json`, release directories under `/opt/server-panel/releases/`, the release package name and its GitHub Release. Agents report it plus `+<source fingerprint>` (Hosts → Agent upgrade). |
| **Desktop client version** | `2.8.434` | `desktop/VERSION` (`<major>.<minor>`) plus the build number `N`. Windows file properties (`desktop/app.rc`) carry the same `<major>.<minor>`. | The client's About and its update files (`update.json`). |
| **Schema version** | `28` | `CurrentSchemaVersion` in `internal/runtimecontract/runtime.go`; changes only with a database migration. | Settings → System → Runtime, `/health` (`schemaVersion`), `release-manifest.json`. |
| **API path** `v8` | `/api/v8/…` | `APIVersion` and `AgentProtocolVersion` in `internal/runtimecontract`. **Internal name, not a product version.** | URLs of the API and the Agent tunnel (`/agent/v8/tunnel`), `apiVersion` in runtime metadata. |
| **Go module path** `-v4` | `github.com/dapenginfo/server-panel-v4` | `go.mod`. **Internal name, not a product version.** The `PANEL_V4_*` environment variables and the Docker image's `server-panel-v4` binary are from the same era. | Nowhere a customer looks: Go import paths, configuration variable names. |
| **Old Agent minimum** | `7.0.1` | `MinAgentVersion`: Agents from the old numeric line must be at least this. Release Agents (build identities) are accepted by protocol instead. | `/api/v8/runtime` (`minAgentVersion`). |

The API path (`v8`) and the Go module path (`-v4`) never change with releases. Renaming either would break every client, Agent and import, so they stay as they are even though the numbers look like versions; do not compare them with the product version.

## How versions are compared

- The panel accepts any Agent whose version is a build identity, because every message carries the protocol version (`AgentProtocolVersion`). An Agent counts as up to date when its identity equals the panel's or its source fingerprint (`+…`) matches; older numeric Agents must be at least `MinAgentVersion`.
- The desktop client compares builds with the panel by `rN` and offers an update when it is older. Its own update check compares the desktop client version, so that format stays the same.
- Build identities must never go back: production ran `v1.1.0-…` before `VERSION` became the source, so `VERSION` started at `1.1.0` and must not be set below it (`deploy/version_test.go` checks this).

## Making a release

1. Edit `VERSION` only when the product version changes (`1.1.1`, `1.2.0-rc.1`, `1.2.0`, and so on), and set the same value as `"version"` in `frontend/package.json` and `frontend/package-lock.json` (both places in the lock file).
2. Add the release to `internal/changelog/changelog.json`; its number is the build number.
3. Run the Deploy workflow (see [deploy-actions.md](deploy-actions.md)), or `deploy/build-release.sh` with `VERSION=v<x.y.z>-<commit>-r<N>`. Both read `VERSION` and inject the product version and the build identity.

The React bundle (`web/static/react`) is not in git: the release build makes it from `frontend/`, and the Deploy workflow attaches each installed package to a GitHub Release. To build it locally, run `bash scripts/build-bundle.sh`.
