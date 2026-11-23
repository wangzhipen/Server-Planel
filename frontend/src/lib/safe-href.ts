// safeHref returns a trimmed URL only when its protocol is http(s), or a
// same-origin relative path starting with "/" when allowRelative is true.
// Returns "" for javascript:, data:, vbscript:, or malformed inputs.
export function safeHref(raw: unknown, allowRelative = false): string {
  if (typeof raw !== "string") return "";
  const trimmed = raw.trim();
  if (!trimmed) return "";
  if (allowRelative && trimmed.startsWith("/") && !trimmed.startsWith("//")) {
    return trimmed;
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === "http:" || parsed.protocol === "https:") {
      return trimmed;
    }
  } catch {
    // invalid URL
  }
  return "";
}
