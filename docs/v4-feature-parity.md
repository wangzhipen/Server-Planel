# V4 Feature Parity

V4 is developed in `rewrite/v4-go` and is not a production replacement until every core capability reaches parity.

| Area | V3 | V4 current | Status |
| --- | --- | --- | --- |
| Server-side authentication | JWT/browser state | HttpOnly server session | partial |
| Users and Host access | SQLite | V3 import + centralized resolver | partial |
| Hosts | SQLite | V3 import + server-selected Host | partial |
| Encrypted credentials | AES-256-GCM | SQLite resolver with V3 AES-GCM envelope compatibility; consumed only by the authorized Direct resolver | partial |
| Server pages | SPA | SSR Shell routes | partial |
| Direct SSH/WebShell | available | authorized Direct SSH handshake, strict host-key verification and WSS SSH PTY; terminal browser renderer/multi-session UI remains pending | partial |
| Monitoring | available | Direct Linux current sample, API, SSR summary, network rates and process top; history and Agent/Windows sources remain pending | partial |
| Linux/Windows Agent | available | planned Phase 3 | missing |
| Files/Transfer | available | planned Phase 3 | missing |
| Software/Operations/Alerts/Audit | available | planned Phase 4 | missing |
| AI/RDP/VNC | available | planned Phase 5 | missing |

No production cutover is permitted while this table has core `partial` or `missing` rows.
