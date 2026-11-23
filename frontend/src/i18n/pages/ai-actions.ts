// Toasts and follow-up messages from actions on the assistant's page.
import { definePageMessages } from "@/i18n";

const zh = {
  exported: "对话已导出",
  exportedTo: "{name}，已保存到下载文件夹",
  declinedGoOn: "我拒绝了「{label}」，这一步跳过不做。继续完成清单里其余能做的步骤；都做完了就总结。",
  undone: "已撤销",
  undoFailed: "撤销失败",
};

const en: typeof zh = {
  exported: "Conversation exported",
  exportedTo: "{name}, saved to your Downloads folder",
  declinedGoOn: "I declined \"{label}\"; skip that step. Carry on with the rest of the checklist that you can do, then sum up.",
  undone: "Undone",
  undoFailed: "Undo failed",
};

definePageMessages("aiActions", zh, en);
