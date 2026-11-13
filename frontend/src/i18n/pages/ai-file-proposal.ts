// Copy for the Agent's proposed file changes shown in the file manager (plan CA5).
import { definePageMessages } from "@/i18n";

const zh = {
  edit: "Agent 提议修改 {name}，等你确认",
  create: "Agent 提议新建 {name}，等你确认",
  more: "还有 {n} 个文件的修改等你确认",
  view: "查看差异",
  review: "去确认",
  title: "Agent 提议的修改：{path}",
  hint: "这里只是预览。批准或拒绝在 Agent 对话里的卡片上完成，批准后才会写入（会先备份，失败自动恢复）。",
  noDiff: "没有可显示的差异",
};

const en = {
  edit: "The Agent proposes a change to {name}, waiting for you",
  create: "The Agent proposes creating {name}, waiting for you",
  more: "{n} more file changes are waiting for you",
  view: "View diff",
  review: "Review",
  title: "Change proposed by the Agent: {path}",
  hint: "This is only a preview. Approve or reject it on the card in the Agent conversation; nothing is written until you approve (the file is backed up first and restored if the change fails).",
  noDiff: "No diff to show",
};

definePageMessages("aiFileProposal", zh, en);
