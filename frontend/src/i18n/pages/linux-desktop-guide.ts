// Guide for a Linux host without a graphical session (pages/linux-desktop-guide).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "linuxDesktopGuide",
  {
    title: "这台 Linux 主机还没有可登录的桌面",
    body: "可以一键安装轻量的 Xfce 桌面和 xrdp，之后用面板创建的账号通过 RDP 登录，不需要有人在主机前登录图形界面。",
    step1: "安装 Xfce 桌面和 xrdp（约 200–500 MB，通常 3–10 分钟）",
    step2: "在下方「桌面登录账号」里创建一个登录账号并测试",
    step3: "协议选 RDP，填入该账号后连接",
    install: "一键安装",
    installAsk: "将在主机上安装 Xfce 桌面、中文字体和 xrdp（约 200–500 MB），装好后 Agent 会重新连接一次以上报新的远程桌面。继续吗？",
    installTitle: "安装轻量桌面",
    started: "已开始安装桌面环境",
    installing: "正在安装，通常需要 3–10 分钟…",
    done: "安装完成，Agent 正在重新连接，稍后会自动刷新状态…",
    failed: "上次安装失败：{line}",
    retry: "重新安装",
    xrdpOnly: "已有桌面环境，只需安装 xrdp",
  },
  {
    title: "This Linux host has no desktop to sign in to yet",
    body: "Install the light Xfce desktop and xrdp in one click, then sign in over RDP with an account the panel creates; nobody has to sign in at the host's screen.",
    step1: "Install the Xfce desktop and xrdp (about 200–500 MB, usually 3–10 minutes)",
    step2: "Create a sign-in account under Desktop sign-in accounts below and test it",
    step3: "Pick RDP as the protocol, fill in that account and connect",
    install: "Install",
    installAsk: "Installs Xfce, CJK fonts and xrdp on the host (about 200–500 MB); the Agent then reconnects once to report the new remote desktop. Continue?",
    installTitle: "Install a light desktop",
    started: "Desktop installation started",
    installing: "Installing; usually 3–10 minutes…",
    done: "Installed. The Agent is reconnecting; the status refreshes by itself shortly…",
    failed: "The last install failed: {line}",
    retry: "Install again",
    xrdpOnly: "A desktop is there already; only xrdp is installed",
  },
);
