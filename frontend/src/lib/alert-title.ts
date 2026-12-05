// Panel alerts are titled "告警触发 · <rule> · <host>" so that a message in a
// chat or mail reads on its own. In a list that already shows the host (and
// the alert's state), those parts only repeat what the row says.

/** The title without a trailing " · <host>" when the row shows the host. */
export function withoutHostSuffix(title: string, host?: string) {
  const name = (host || "").trim();
  if (!name) return title;
  const suffix = ` · ${name}`;
  return title.endsWith(suffix) && title.length > suffix.length ? title.slice(0, -suffix.length) : title;
}

/** The title for an alert row that shows the host and a state badge. */
export function alertRowTitle(title: string, host?: string) {
  const rest = title.replace(/^告警(?:触发|恢复) · /, "");
  return withoutHostSuffix(rest || title, host);
}
