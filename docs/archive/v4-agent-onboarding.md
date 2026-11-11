# V4 Agent Onboarding

Zero-config enrollment creates a short-lived, single-use registration capability. An administrator requests it with `POST /api/v4/agent/enrollment-token`; the plaintext token is returned once with `Cache-Control: no-store` and only its SHA-256-derived hash is stored in SQLite.

The Linux installer no longer requires a pre-created Host, address, `hostId`, or `agentId`. It prompts for the token without echoing it, registers over HTTPS, then writes only the returned Agent credential into a `0600` service configuration. On first registration the Panel creates an enabled Agent Host. A second enrollment that reports an existing `machineId` is rejected rather than being allowed to replace that Host's credential. Existing installations retain their credential and reconnect normally; explicit admin-approved re-enrollment is a separate future workflow.

The Panel derives the observed address from the HTTP connection. It does not trust any address supplied in Agent identity metadata. The Agent reports hostname, machine ID, OS, version, kernel, architecture, and active interface addresses for asset display.

The existing pre-bound Host registration endpoint remains supported for backward compatibility. Enrollment tokens expire after 15 minutes and cannot be replayed.
