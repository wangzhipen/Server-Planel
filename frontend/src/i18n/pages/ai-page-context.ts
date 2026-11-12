// Copy for the page context chips above the AI composer.
import { definePageMessages } from "@/i18n";

const zh = {
  label: "AI 会参考你正在看的内容",
  remove: "不带上：{label}",
};

const en = {
  label: "The AI takes into account what you are looking at",
  remove: "Leave out: {label}",
};

definePageMessages("aiPageContext", zh, en);
