// Change tracking (design C): readable names of tracked entries, shared by
// the host change list, the compare dialog and the duty card.
import "@/i18n/pages/changes";

type T = (key: string, values?: Record<string, string | number>) => string;

/** Readable name of a tracked entry: accounts and ports read as words. */
export function stateSubject(category: string, key: string, t: T) {
  if (category === "account") {
    const [kind, name = "", ...rest] = key.split(":");
    if (kind === "user") return t("changes.subj_user", { name });
    if (kind === "sudo") return t("changes.subj_sudo", { name });
    if (kind === "key") return t("changes.subj_key", { name, fp: rest.join(":").slice(0, 19) });
  }
  if (category === "listen") {
    const [proto, ...address] = key.split(":");
    if (address.length) return `${proto.toUpperCase()} ${address.join(":")}`;
  }
  return key;
}
