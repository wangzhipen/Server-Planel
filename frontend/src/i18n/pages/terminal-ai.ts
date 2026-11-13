// Copy for the terminal's AI sidebar (plan I8).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "AI 协作",
  privacy: "终端内容只在你点下面的按钮时才发给 AI。",
  explain: "解释最近的输出",
  explainAsk: "解释终端里最近的输出：发生了什么，有没有报错，下一步做什么。",
  suggest: "建议下一条命令",
  suggestPlaceholder: "想做什么？可不填，例如：看 nginx 为什么起不来",
  suggestAsk: "根据最近的输出，给出下一步要执行的命令。",
  insert: "插入到命令行",
  insertHint: "只插入，不执行；检查后自己按回车",
  copy: "复制",
  copied: "已复制",
  chat: "在对话里继续",
  errorSeen: "最近的输出里像是有报错：",
  errorAsk: "问 AI 这个报错",
  empty: "终端里还没有输出",
  notConnected: "连接终端后才能用",
};

const en = {
  title: "AI help",
  privacy: "Terminal text is sent to the AI only when you press a button below.",
  explain: "Explain recent output",
  explainAsk: "Explain the recent terminal output: what happened, any error, and what to do next.",
  suggest: "Suggest the next command",
  suggestPlaceholder: "What do you want to do? Optional, e.g. find out why nginx will not start",
  suggestAsk: "From the recent output, give the next command to run.",
  insert: "Insert at the prompt",
  insertHint: "Inserted, not run: check it and press Enter yourself",
  copy: "Copy",
  copied: "Copied",
  chat: "Continue in the chat",
  errorSeen: "The recent output looks like an error:",
  errorAsk: "Ask AI about this error",
  empty: "No terminal output yet",
  notConnected: "Connect the terminal first",
};

definePageMessages("terminalAI", zh, en);
