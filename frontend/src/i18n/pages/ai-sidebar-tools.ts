// The tools under the assistant's conversation list, as icons in a short window.
import { definePageMessages } from "@/i18n";

const zh = {
  modelSettings: "模型配置",
  modelSettingsWith: "模型配置 · {model}",
  operations: "AI 运维中心",
  memory: "长期记忆",
  memoryWith: "长期记忆 · {n} 条",
};

const en = {
  modelSettings: "Model settings",
  modelSettingsWith: "Model settings · {model}",
  operations: "AI operations",
  memory: "Memory",
  memoryWith: "Memory · {n}",
};

definePageMessages("aiSidebarTools", zh, en);
