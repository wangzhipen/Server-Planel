# Codex production URL-policy denial: support diagnostic

Prepared: 2026-10-06 (Asia/Shanghai). This records the platform denial for
support; no third party was contacted.

## Reproduction details retained in this conversation

- Product/runtime: Codex desktop on Windows; exact application build was not
  included in the tool response.
- Tool invoked: `mcp__cua_repl.js` (Codex in-app browser control bridge).
- Browser surface: `iab` / in-app browser.
- Requested target: `http://111.230.247.203:8080/login` (production panel;
  IPv4 literal, HTTP, port 8080).
- Operation: bind/open the existing page by URL using the documented
  `cua.getTab({ url }, { browser: "iab" })` API.
- Policy/backend label surfaced by the tool: **Browser Use**.
- The browser bridge implementation uses the structured policy error code
  `navigation_url_policy_blocked`; the specific policy subrule or grant reason
  was not included in the user-facing result.
- Exact rejection text recorded by the tool:

  > Browser Use rejected this action due to browser security policy.
  > Reason: The browser URL policy blocks the requested page. Browser use cannot visit the requested page.

- The denial occurs in the browser-navigation policy path. No HTTP response
  status or response body from the production server was returned by this
  denied action. A separate server-side screenshot showing HTTP 502 is user
  evidence and must not be confused with this browser-tool denial.

## Official configuration and current local state

The official [Codex configuration reference](https://learn.chatgpt.com/docs/config-file/config-reference)
documents origin-specific Browser Use rules. The exact key for this target is
`[browser_use.origins."http://111.230.247.203:8080"].access`. The documented
`allow` value only lets normal approval and policy checks continue; a managed
`deny` from either managed requirements or user configuration still wins, and
this entry does not create an approval. See also the official
[managed configuration precedence](https://learn.chatgpt.com/docs/enterprise/managed-configuration).

On 2026-10-06, the exact-origin `access = "allow"` entry was added to the
current local user `C:\Users\root\.codex\config.toml`. No wildcard, alternate
origin, CDP grant, or global Browser Use permission was added. The local system
requirements file `%ProgramData%\OpenAI\Codex\requirements.toml` and local
managed_config files checked for this user were absent; a cloud-managed Agent
Security rule may still apply and is not inspectable from this task.

The current tool surface exposes no separate URL grant or approval operation.
The browser inventory reported the user's existing in-app tab titled
`登录 · Server Panel` at the target URL, but binding that already-open tab by ID
timed out before returning its content. No URL navigation or login was attempted
after applying the exact-origin rule. Consequently, the configuration change is
not evidence that effective access is restored; no production business test
has run. If the managed policy still denies access, the workspace administrator
or platform support must resolve that managed restriction through its normal
channel.

## Evidence distinctions## Evidence distinctions

- `image(1).png`, supplied by the user in this conversation, shows a production
  HTTP 502. Its exact event time is unknown. The original image bytes were not
  found in the workspace attachment/temp directories during this update, so
  this repository archives the user-reported evidence reference and finding,
  not a copied binary or fabricated hash.
- A different screenshot,
  `codex-clipboard-a23fb680-3023-49ff-a590-c2ee633878ea.png`, shows the login
  page and has local metadata around 2026-10-05 18:51 CST. That is not the
  timestamp of `image(1).png`.
- Earlier `nodeRepl.fetch request failed` from a Chrome control bridge was a
  different bridge error without an HTTP response; it did not establish or
  resolve the URL-policy denial.
- The available 18:45–19:00 CST server-log query had no 502, but the unknown
  screenshot time means it cannot rule out the user-reported 502.

## Impact

This is a platform execution restriction, not evidence of a Server Panel
authorization defect or a user refusal. Login and all production business
modules remain untested by automation. Local tests, static route review,
server-side health checks, and the offline acceptance plan do not change that
status.
