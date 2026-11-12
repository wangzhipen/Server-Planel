// Copy for objects named in the assistant's answers (plan I3).
import { definePageMessages } from "@/i18n";

const zh = {
  open: "打开",
  ask: "问 AI 这个对象",
  askPrompt: "看一下{kind} {name}（{id}）现在的状态，有问题的话说明原因。",
  copyName: "复制名称",
  copyId: "复制 ID",
  kind: { container: "容器", site: "网站", alert: "告警" },
};

const en = {
  open: "Open",
  ask: "Ask AI about it",
  askPrompt: "Check the current state of {kind} {name} ({id}) and explain any problem.",
  copyName: "Copy name",
  copyId: "Copy ID",
  kind: { container: "container", site: "website", alert: "alert" },
};

definePageMessages("aiEntity", zh, en);
