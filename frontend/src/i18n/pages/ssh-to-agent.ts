// Moving a Direct SSH host to the Agent with one click.
import { definePageMessages } from "@/i18n";

const zh = {
  button: "改用 Agent",
  title: "通过 SSH 安装 Agent",
  intro: "面板会用这台主机已保存的 SSH 连接执行 Agent 安装命令（与「添加主机 → Agent」里的命令相同），成功后主机改为通过 Agent 连接：监控、日志审计、远程桌面和更快的命令执行都随之可用。",
  needs: "需要：Linux（x86_64 或 arm64）、systemd，SSH 账号是 root 或可免密 sudo，主机能访问面板地址。",
  keep: "保存的 SSH 凭据会保留，安装失败时主机自动恢复为 SSH 直连。",
  start: "开始安装",
  cancel: "取消",
  close: "关闭",
  running: "正在安装（通常 1 分钟内完成）…",
  done: "Agent 已安装，主机已改为 Agent 连接。",
  failed: "安装没有完成，主机仍是 SSH 直连。",
  restoreFailed: "安装没有完成，而且主机没能恢复为 SSH 直连：请在编辑主机里把连接方式改回 SSH。",
  reasonConnect: "无法通过 SSH 执行：{detail}",
  reasonTimeout: "5 分钟内没有完成。",
  reasonExit: "安装命令以退出码 {detail} 结束，主机上的输出：",
  startFailed: "无法开始安装",
};

const en: typeof zh = {
  button: "Switch to Agent",
  title: "Install the Agent over SSH",
  intro: "The panel runs the Agent install command (the same one as Add host → Agent) over this host's saved SSH connection. When it succeeds the host connects through the Agent, which brings monitoring, log audit, remote desktop and faster commands.",
  needs: "Needs Linux (x86_64 or arm64) with systemd, an SSH account that is root or can sudo without a password, and access from the host to the panel address.",
  keep: "The saved SSH credential is kept, and if the install fails the host goes back to Direct SSH.",
  start: "Install",
  cancel: "Cancel",
  close: "Close",
  running: "Installing (usually within a minute)…",
  done: "The Agent is installed and the host now connects through it.",
  failed: "The install did not finish; the host still uses Direct SSH.",
  restoreFailed: "The install did not finish and the host could not be switched back to Direct SSH: edit the host and set the connection back to SSH.",
  reasonConnect: "Could not run it over SSH: {detail}",
  reasonTimeout: "It did not finish within 5 minutes.",
  reasonExit: "The install command ended with exit code {detail}. Output on the host:",
  startFailed: "Could not start the install",
};

definePageMessages("sshToAgent", zh, en);
