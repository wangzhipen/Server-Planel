# V4 Remote Desktop Security Baseline

Remote Desktop must follow `Browser WSS -> Panel -> authenticated Agent tunnel -> 127.0.0.1:3389`. The Panel must authorize each session through `HostAccessResolver`, bind it to one user/host/agent/purpose tuple, and clear supplied RDP credentials when the session ends. Credentials must never be written to SQLite, audit records, URLs, logs, or browser storage.

This phase deliberately does not expose a direct Panel-to-public-3389 path. The repository currently has no Agent tunnel or browser RDP renderer, therefore RDP remains unavailable rather than presenting a misleading connection control. Before enabling it, implement capability detection (RDP service, loopback listener, Remote Desktop enabled, and unsupported Windows Home notice), timeout/cancellation, browser-close cleanup, and cross-user isolation tests.
