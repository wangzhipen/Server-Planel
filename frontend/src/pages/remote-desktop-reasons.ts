// What the Agent says about a host's desktop, in the reader's language (found
// in acceptance, r390, where "Linux GUI session is unavailable" showed in a
// Chinese page and a Linux host was told about Windows Home).
import "@/i18n/pages/desktop-reasons";

type Translator = (key: string) => string;

const AGENT_REASONS: Array<[RegExp, string]> = [
  [/^Linux GUI session is unavailable/i, "desktopReasons.linuxNoGui"],
  [/^No localhost VNC service returned an RFB greeting/i, "desktopReasons.noVnc"],
  [/^Windows Home does not provide a supported RDP server/i, "desktopReasons.homeNoRdp"],
  [/^Windows Home requires a localhost VNC service/i, "desktopReasons.homeNeedsVnc"],
  [/^No supported local desktop service is listening/i, "desktopReasons.noService"],
];

/** The Agent's reason in words; an unknown reason is shown as it came. */
export function desktopReason(reason: string | undefined, t: Translator) {
  const text = (reason || "").trim();
  const known = AGENT_REASONS.find(([pattern]) => pattern.test(text));
  return known ? t(known[1]) : text;
}

/** Why RDP is missing, for the host's own system. */
export function rdpMissingReason(os: string | undefined, t: Translator) {
  const name = (os || "").toLowerCase();
  if (name.includes("windows")) return t("desktopReasons.rdpWindows");
  if (/linux|ubuntu|debian|centos|rocky|alma|fedora|opencloudos|rhel|suse|arch/.test(name)) return t("desktopReasons.rdpLinux");
  return t("desktopReasons.rdpOther");
}
