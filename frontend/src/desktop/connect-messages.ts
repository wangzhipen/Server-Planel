// Why the client could not use an address someone typed, worded for what
// they can do about it.
import "@/i18n/pages/desktop-connect";
import type { Translator } from "@/i18n";

/** The specific reason, or "" to fall back to the general wording. */
export function connectFailure(result: { code?: string; url?: string; why?: string }, t: Translator) {
  const url = result.url || "";
  if (result.code === "httpsOnly") return t("desktopConnect.httpsOnly", { url });
  if (result.code !== "unreachable") return "";
  if (result.why === "dns") return t("desktopConnect.dns", { url });
  if (result.why === "refused") return t("desktopConnect.refused", { url });
  if (result.why === "timeout") return t("desktopConnect.timeout", { url });
  return "";
}
