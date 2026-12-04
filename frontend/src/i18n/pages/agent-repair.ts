// Restarting or reinstalling a down Agent over the host's saved SSH connection.
import { definePageMessages } from "@/i18n";

const zh = {
  title: "通过 SSH 修复 Agent",
  hint: "Agent 掉线时，面板可以用这台主机保存的 SSH 凭据登录进去重启或重装 Agent（只限 Linux，且添加主机时保存过 SSH 凭据）。",
  restart: "重启 Agent",
  reinstall: "重装 Agent",
  confirmRestart: "用保存的 SSH 凭据登录这台主机并重启 Agent 服务？",
  confirmReinstall: "用保存的 SSH 凭据登录这台主机并重新安装 Agent？会签发新的注册凭证，主机的设置和数据保留。",
  running: "正在通过 SSH 处理…",
  done: "已完成，Agent 通常在 1 分钟内重新连上。",
  failed: "没有完成。",
  reasonCredential: "这台主机没有保存 SSH 凭据。",
  reasonConnect: "无法通过 SSH 登录：{detail}",
  reasonTimeout: "5 分钟内没有完成。",
  reasonExit: "命令以退出码 {detail} 结束。",
  startFailed: "无法开始修复",
};

const en: typeof zh = {
  title: "Repair the Agent over SSH",
  hint: "When the Agent is down, the panel can sign in with this host's saved SSH credential and restart or reinstall the Agent (Linux only, and only if an SSH credential was saved for the host).",
  restart: "Restart Agent",
  reinstall: "Reinstall Agent",
  confirmRestart: "Sign in to this host with the saved SSH credential and restart the Agent service?",
  confirmReinstall: "Sign in to this host with the saved SSH credential and reinstall the Agent? A new registration token is issued; the host's settings and data are kept.",
  running: "Working over SSH…",
  done: "Done. The Agent usually reconnects within a minute.",
  failed: "It did not finish.",
  reasonCredential: "No SSH credential is saved for this host.",
  reasonConnect: "Could not sign in over SSH: {detail}",
  reasonTimeout: "It did not finish within 5 minutes.",
  reasonExit: "The command ended with exit code {detail}.",
  startFailed: "Could not start the repair",
};

definePageMessages("agentRepair", zh, en);
