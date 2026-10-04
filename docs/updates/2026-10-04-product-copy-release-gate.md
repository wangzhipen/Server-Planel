# 2026-10-04 Product Copy Gate

The release-readiness copy check found several user-facing labels that exposed
implementation terms for desktop connectivity, application data paths, and the
Docker support component. Chinese and English labels now describe the user
visible state/action without changing API, execution, or permission behavior.

Validation on the clean candidate source: frontend typecheck passed; all 120
frontend tests passed; production frontend build and embedded asset check
passed with no missing or unreferenced assets; product copy gate passed; and
`internal/web` passed after regenerating the embedded runtime manifest.
