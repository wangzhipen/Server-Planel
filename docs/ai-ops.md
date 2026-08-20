# AI Ops Assistant (v4.1)

Server-side AI operations assistant for Server Panel. The assistant is strictly
read-only: it analyzes platform context and suggests commands; it never
executes commands or mutates resources, and any suggested command requires
explicit user confirmation in a terminal.

## Architecture

- `internal/ai` — provider registry (encrypted keys), conversations, messages,
  usage, and OpenAI-compatible SSE streaming.
- `internal/web/ai.go` — HTTP API under `/api/v4/ai/*` and the read-only
  command-suggestion catalog.
- `web/static/js/ai-runtime.js` — the floating assistant (conversations, model
  select, context toggle, command suggestions, fault-analysis entry).
- `web/static/js/ai-provider-settings.js` — admin Provider management in
  Settings (keys are encrypted server-side; the browser only sees redacted
  hints).
- Host context is assembled in `cmd/panel` from Monitoring (current + 1h
  history), Alerts (firing), and Agent (status + capability). It is read-only
  and never includes credentials.

## Provider support

- OpenAI-compatible API, 阿里百炼 (DashScope) compatible API, and custom
  BaseURL. All use the OpenAI chat-completions wire format.
- Providers are stored server-side in `ai_providers` with the API key encrypted
  (AES-256-GCM) using `PANEL_CREDENTIAL_ENCRYPTION_KEY`. The env-configured
  default provider (`PANEL_AI_*`) continues to work.
- Management endpoints (admin only): `POST /api/v4/ai/providers`,
  `PATCH/DELETE /api/v4/ai/providers/{id}`, `POST /api/v4/ai/providers/{id}/test`.
- Connection status detection via the `/test` endpoint; failures are explicit.

## Configuration

- Env default provider: `PANEL_AI_PROVIDER_ID/NAME/BASE_URL/MODEL/API_KEY/REASONING`.
- Encryption key: `PANEL_CREDENTIAL_ENCRYPTION_KEY` (base64 32-byte, mode 600).
- Without any provider the assistant fails closed and reports 未配置模型.

## Security policy

- API keys are encrypted at rest and never returned to the browser (only a
  masked hint), never written to logs, and redacted from provider errors.
- Credentials, passwords, and tokens are never placed into prompts or model
  payloads; the host context contains only read-only operational metrics.
- Provider endpoints are validated (HTTPS by default; private/HTTP only when
  explicitly allowed) to prevent SSRF.
- Command suggestions are curated read-only diagnostics with risk levels; the
  UI only offers "copy" and requires manual confirmation in a terminal.

## Usage

- Open the AI float (bottom-right). Select a provider/model, toggle 上下文 to
  include or exclude host context, and ask for analysis.
- 命令建议 returns read-only diagnostic commands for the selected host OS.
- Monitoring / Alerts / Terminal pages expose AI 分析 entry buttons
  (CPU / 磁盘 / 网络 / 服务) that open the assistant with the relevant context.
- Admins manage Providers under 设置 → AI (save / test / delete).
