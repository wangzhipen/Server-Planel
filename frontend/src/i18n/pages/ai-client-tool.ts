// Copy for the cards of tools that run on the user's own computer (plan CA2).
import { definePageMessages } from "@/i18n";

const zh = {
  onThisComputer: "在这台电脑上",
  waiting: "等待客户端",
  running: "正在客户端里运行",
  ran: "已运行",
  skipped: "已跳过",
  failed: "未完成：{error}",
  expired: "已失效",
  askedInClient: "客户端会弹出确认，同意后才会运行。",
  needsClient: "这一步要在 Windows 客户端里运行（检查本机网络、截图、读取本机文件或剪贴板、打开页面）。在浏览器里可以跳过，AI 会换一种办法。",
  run: "运行",
  skip: "跳过",
};

const en = {
  onThisComputer: "On this computer",
  waiting: "Waiting for the client",
  running: "Running in the client",
  ran: "Ran",
  skipped: "Skipped",
  failed: "Not finished: {error}",
  expired: "Expired",
  askedInClient: "The client asks you first; nothing runs until you agree.",
  needsClient: "This step runs in the Windows client (checking this computer's network, a screenshot, a local file or the clipboard, opening pages). In a browser you can skip it and the AI will go another way.",
  run: "Run",
  skip: "Skip",
};

definePageMessages("aiClientTool", zh, en);
