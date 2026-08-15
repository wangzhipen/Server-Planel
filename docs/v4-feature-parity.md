# V4 Feature Parity

V4 is developed in `rewrite/v4-go` and is not a production replacement until every core capability reaches parity.

| Area | V3 | V4 current | Status |
| --- | --- | --- | --- |
| Server-side authentication | JWT/browser state | HttpOnly server session | partial |
| Users and Host access | SQLite | V3 import + centralized resolver | partial |
| Hosts | SQLite | V3 import + server-selected Host | partial |
| Encrypted credentials | AES-256-GCM | SQLite resolver with V3 AES-GCM envelope compatibility; consumed only by the authorized Direct resolver | partial |
| Server pages | SPA | SSR Shell routes | partial |
| Direct SSH/WebShell | available | Phase 2.1 complete: authorized Direct SSH, strict host-key verification, WSS PTY, resize, interrupt, heartbeat, reconnect and server-side cleanup; browser multi-tab UI remains pending | partial |
| Monitoring | available | Phase 2.1 complete: Direct Linux current sample, SQLite history (1h/6h/24h/7d), API, SSR real/history view, network/disk I/O rates and process top; Agent/Windows sources remain pending | partial |
| Selected Host | browser state | Phase 2.1 complete: server session selection with authorized URL → session → first accessible Host precedence | complete |
| Linux/Windows Agent | available | Phase 3A.1 Linux acceptance complete: HTTPS one-time registration, hashed credentials, heartbeats, liveness, Linux metrics, reconnect, Panel restart recovery and shared monitoring history; Agent Shell/Files and Windows remain pending | partial |
| Files/Transfer | available | planned Phase 3 | missing |
| Software/Operations/Alerts/Audit | available | planned Phase 4 | missing |
| AI/RDP/VNC | available | planned Phase 5 | missing |

No production cutover is permitted while this table has core `partial` or `missing` rows.
