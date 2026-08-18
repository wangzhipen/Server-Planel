# V4 API AI, Alerts, and Audit Acceptance

## Executed

- Authenticated against the current HTTPS Panel runtime with an isolated
  acceptance administrator.
- `/api/v4/ai/providers` returned an empty provider list because no
  `PANEL_AI_*` provider is configured. An AI chat request with a persisted
  conversation returned an SSE error event instead of attempting an
  unauthenticated or arbitrary outbound request.
- AI conversation create/get and usage-summary APIs returned successfully;
  the conversation remained server-owned.
- Created a live CPU threshold rule for the Linux Agent Host, listed the rule,
  collected current monitoring, and read the resulting alert list. The rule
  creation event was visible through `/api/v4/audit`.
- The audit response contained no password or token markers.
- Browser navigation to `https://127.0.0.1:8444` was attempted through the
  in-app browser and was blocked by `ERR_CERT_AUTHORITY_INVALID`. No browser
  certificate bypass was added. API/WSS acceptance above used a local client
  with certificate validation disabled only for the self-signed test endpoint.

## Remaining

- A legitimate external AI Provider URL, model, and key must be supplied in
  the runtime before real provider streaming can be accepted.
- Visible browser Smoke remains environment-blocked by the self-signed local
  HTTPS certificate; the same routes were checked through authenticated API
  calls where possible.
