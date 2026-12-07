// Copy for pages/ai-privacy.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "aiPrivacy",
  {
    couldNotLoadThe: "读取数据外发设置失败",
    saved: "已保存",
    saveFailed: "保存失败",
    dataSentToThe: "数据外发",
    whileTheAssistantWorks: "AI 助手工作时，对话内容以及它读取的日志、配置文件、命令输出会发送给你配置的模型服务商（例如 DeepSeek、通义千问）。面板不会把数据发给其他地方。",
    hidePasswordsKeysAnd: "发送前隐藏密码、密钥和令牌（推荐）",
    suchAsPasswordApi: "例如 PASSWORD=…、api_key、Bearer 令牌、数据库连接串里的密码和私钥，会替换成 [hidden]。字段名保留，AI 仍能看懂配置。",
    alsoHideIpAddresses: "同时隐藏 IP 地址",
    eachAddressBecomesA: "每个地址换成固定的代号（如 ip-3fa2c1），AI 仍能区分不同主机，但不知道真实地址。127.0.0.1 保留。",
    hidingIsOffPasswords: "已关闭隐藏：密码和密钥会原样发给模型服务商。",
  },
  {
    couldNotLoadThe: "Could not load the data settings",
    saved: "Saved",
    saveFailed: "Save failed",
    dataSentToThe: "Data sent to the model",
    whileTheAssistantWorks: "While the assistant works, the conversation and what it reads (logs, configuration files, command output) go to the model provider you configured, such as DeepSeek or Qwen. The panel sends them nowhere else.",
    hidePasswordsKeysAnd: "Hide passwords, keys and tokens before sending (recommended)",
    suchAsPasswordApi: "Such as PASSWORD=…, api_key, Bearer tokens, passwords in connection strings and private keys; they become [hidden]. Names stay, so the AI can still read the configuration.",
    alsoHideIpAddresses: "Also hide IP addresses",
    eachAddressBecomesA: "Each address becomes a fixed alias such as ip-3fa2c1: the AI can still tell hosts apart without learning where they are. 127.0.0.1 is kept.",
    hidingIsOffPasswords: "Hiding is off: passwords and keys go to the provider as they are.",
  },
);
