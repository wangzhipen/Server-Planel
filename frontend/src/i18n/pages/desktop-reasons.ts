// Remote desktop reasons in words (pages/remote-desktop-reasons).
import { definePageMessages } from "@/i18n";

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
