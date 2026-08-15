# V4 Files/Transfer foundation

The V4 development history is now consolidated into `main`; `rewrite/v4-go`
remains as a historical branch. The Agent tunnel file channel now supports
the shared `file` and `transfer` purposes with bounded download frames and
streamed upload chunks. File entries return canonical child paths and
modification times, and upload finalization verifies size and SHA-256.

All file paths continue to be resolved by the Agent's configured
`AllowedRoots`. Existing symlinks are resolved before containment checks so a
link cannot redirect an operation outside its host's policy. The browser
bridge still creates the purpose-bound session first; the browser never sends
an Agent or filesystem target outside that session.

The remaining Phase 3C.4 work is cross-host task orchestration, persisted
transfer lifecycle state, remote desktop protocol selection, and real Windows
Service/desktop acceptance. No production credentials or test binaries are
part of this change.
