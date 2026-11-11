# V8 Network Protocol Alignment

This document records the active V8 network contract and the checks that keep
the panel and Agent transports separate from external AI Provider traffic.

## Active transports

| Surface | Transport | Contract source |
| --- | --- | --- |
| React API and Runtime metadata/SSE | same-origin HTTP | `/api/v8/*` and `/api/v8/runtime/events` |
| React terminal/file/browser sockets | same-origin WS or WSS | runtime `websocketScheme` |
| Linux/Windows Agent tunnel | WS or WSS to `agentEndpoint` | `/agent/v8/tunnel` |
| AI Provider | HTTPS from backend only | AI Service Provider Registry |

The Go listener remains HTTP capable for a trusted LAN or reverse-proxy
deployment. `TrustedProxyPolicy` maps a trusted forwarded HTTPS request to
`wss`; it never changes the Provider URL. The runtime response now exposes
`panelScheme`, `panelBaseURL`, `apiBasePath`, `websocketScheme`, and
`agentEndpoint` so enrollment and browser clients consume one generated V8
network description. SSE keepalives and published resource events bind the
same request-derived fields at the stream boundary, so reconnect consumers do
not fall back to an empty or stale endpoint.

## Provider boundary

Provider API keys are encrypted at rest and opened only inside the AI Service.
The browser receives a redacted provider projection. Registry writes and
health probes require HTTPS by default; isolated tests may opt into an explicit
`NewProviderStoreWithPolicy` policy. All AI paths share a bounded HTTP
transport with connection pooling, keep-alive, TLS verification, and request
context cancellation. Trace events contain only request ID, stage and elapsed
milliseconds. DNS, connect, TLS, provider TTFB and first-token markers never
contain URL, key, prompt or tool data.

## Agent migration

Agent configuration stores the panel URL and derives the tunnel path at run
time. `http` maps to `ws`, `https` maps to `wss`, and the path is always the
formal `/agent/v8/tunnel` endpoint. A historical `:8444` or Provider URL is not
used as an Agent endpoint. Enrollment responses include the same runtime
network fields used by the install command, making a URL migration explicit
before the Agent is restarted.

## Verification

- `go test ./internal/runtimecontract ./internal/web ./internal/ai`
- `go test ./...`
- `npm run typecheck`, `npm test`, and production build
- Runtime HTTP and trusted-forwarded-HTTPS contract tests
- Strict Provider HTTPS validation and shared-pool streaming timing tests
- Real Agent/SSH/monitoring/WebShell integration tests use the disposable
  `192.168.64.125` acceptance host; no destructive remote operation is part of
  protocol verification.
