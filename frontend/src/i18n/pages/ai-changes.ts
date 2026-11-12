// Copy for what an AI change card says after it ran: the check and the undo.
import { definePageMessages } from "@/i18n";

const zh = {
  verified: "已验证",
  verifyFailed: "验证未通过",
  unverified: "未检查",
  verifiedTitle: "改动后的检查：{detail}",
  undoable: "可撤销：{summary}",
  undoFiles: "已备份 {count} 个文件，可撤销",
  notUndoable: "不能撤销：{reason}",
  undoAfter: "执行后可以一键撤销",
  undo: "撤销",
  undone: "已撤销",
  undoneNote: "已撤销：{summary}",
  undoFailed: "撤销失败",
};

const en = {
  verified: "Verified",
  verifyFailed: "Check failed",
  unverified: "Not checked",
  verifiedTitle: "Check after the change: {detail}",
  undoable: "Can be undone: {summary}",
  undoFiles: "{count} files backed up; can be undone",
  notUndoable: "Cannot be undone: {reason}",
  undoAfter: "Can be undone in one click after it runs",
  undo: "Undo",
  undone: "Undone",
  undoneNote: "Undone: {summary}",
  undoFailed: "Undo failed",
};

definePageMessages("aiChanges", zh, en);
