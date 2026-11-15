// What the Agent says about a host's desktop, in the reader's language (found
// in acceptance, r390, where "Linux GUI session is unavailable" showed in a
// Chinese page and a Linux host was told about Windows Home).
import { definePageMessages } from "@/i18n";

type Translator = (key: string) => string;

definePageMessages(
  "desktopReasons",
  {
    linuxNoGui: "这台 Linux 主机没有图形会话（未安装桌面或无人登录图形界面）",
    noVnc: "主机本地没有可用的 VNC 服务",
    homeNoRdp: "Windows 家庭版不带 RDP 服务",
    homeNeedsVnc: "Windows 家庭版需要本地 VNC 服务",
    noService: "主机本地没有可用的远程桌面服务",
    rdpLinux: "主机没有开启 3389 远程桌面（Linux 需要安装 xrdp）",
    rdpWindows: "主机没有开启 3389 远程桌面（Windows 家庭版不带 RDP 服务）",
    rdpOther: "主机没有开启 3389 远程桌面",
  },
  {
    linuxNoGui: "This Linux host has no graphical session (no desktop installed, or nobody signed in to one)",
    noVnc: "No VNC service is running on the host",
    homeNoRdp: "Windows Home has no RDP service",
    homeNeedsVnc: "Windows Home needs a local VNC service",
    noService: "No remote desktop service is running on the host",
    rdpLinux: "The host serves no RDP on 3389 (Linux needs xrdp)",
    rdpWindows: "The host serves no RDP on 3389 (Windows Home has none)",
    rdpOther: "The host serves no RDP on 3389",
  },
);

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
