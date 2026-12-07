// Copy for pages/hosts/shared.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "hostsShared",
  {
    windowsOneLineInstall: "Windows 一键安装（在目标主机上以管理员身份打开 PowerShell 执行）",
    linuxOneLineInstall: "Linux 一键安装（在目标主机上以 root 执行）",
    installCommandCopied: "安装命令已复制",
    copyFailed: "复制失败",
    copyCommand: "复制命令",
    theScriptDownloadsThe: "脚本会从本面板下载与当前版本一致的 Windows Agent 并校验 SHA-256，安装为 ServerPanelAgent 系统服务。远程桌面：专业版/Server 走原生 RDP（3389），家庭版由 Agent 直接共享屏幕（含登录界面），无需另装 VNC。",
    theScriptDownloadsThe2: "脚本会从本面板下载与当前版本一致的 Agent 并校验 SHA-256，安装为受限的系统服务；检测到 Docker 时会一并安装受限 Docker 代理。默认允许的文件目录：/var/www、/tmp、/var/log、/opt/server-panel/apps，可用 ALLOWED_ROOTS=目录1:目录2 覆盖。",
  },
  {
    windowsOneLineInstall: "Windows one-line install (run in an administrator PowerShell on the target host)",
    linuxOneLineInstall: "Linux one-line install (run as root on the target host)",
    installCommandCopied: "Install command copied",
    copyFailed: "Copy failed",
    copyCommand: "Copy command",
    theScriptDownloadsThe: "The script downloads the Windows Agent matching this panel, verifies its SHA-256 and installs the ServerPanelAgent service. Remote desktop: Pro/Server use native RDP (3389); on Home the Agent shares the screen itself, sign-in screen included, with no VNC to install.",
    theScriptDownloadsThe2: "The script downloads the Agent matching this panel, verifies its SHA-256 and installs it as a restricted service; with Docker present it also installs the restricted Docker broker. Default file roots: /var/www, /tmp, /var/log, /opt/server-panel/apps; override with ALLOWED_ROOTS=dir1:dir2.",
  },
);
