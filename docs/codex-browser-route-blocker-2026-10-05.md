# Codex browser automation route mismatch

Status: unresolved tool blocker; production business acceptance NOT EXECUTED.

The user can manually load the production Server Panel login page. No login
credentials were entered by automation during these attempts.

## Reproduction

1. Open the existing login tab in the current Codex chat.
2. Bind that tab using the documented `cua.getTab` API, by observed tab ID or URL.
3. The operation times out after 30 seconds and resets the JavaScript kernel.

Latest desktop log, 2026-10-05 22:20:08 Asia/Shanghai:

- Browser listener conversation: `client-new-thread:fdafc68a-8769-4567-bf47-47214a3b307e`.
- Browser owner route: `/local/01a07ba9-c467-7553-a085-4646c2a84dcd`.
- Earlier requests for that formal conversation ID failed with
  `No ChatGPT browser route is available for browser session`.

These records establish inconsistent conversation registration. They do not
establish which internal application code produced the mismatch or prove that
the earlier protocol-policy rejection had the same cause.

Official navigation to the current chat returned success. Opening the existing
tab through the official panel tool returned `queued`. Restarting and switching
chats did not resolve the observed mismatch. No security policy was changed,
no alternative automation channel was used, and no production service was
modified. A supported application-level fix is required before browser business
acceptance can be completed.
