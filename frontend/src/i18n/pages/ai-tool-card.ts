// Copy for the assistant's tool cards (plan I11).
import { definePageMessages } from "@/i18n";

const zh = {
  changes: "改动内容",
  result: "执行结果",
  check: "改动后检查",
  checkOk: "通过",
  checkFailed: "没有通过",
  changeId: "变更编号 {id}",
  autoRan: "自动执行",
  l3: "高危 L3",
  needsApproval: "待确认",
  running: "执行中 {time}",
  undone: "已撤销",
  expired: "已失效",
  rejected: "已拒绝",
  stopped: "已停止",
  failed: "失败",
  started: "已在后台启动",
  done: "完成",
  l3Warning: "高危操作：可能删除数据、中断服务或断开连接，且难以恢复。请逐字核对，确认时还需二次确认。",
  approve: "确认执行",
  reject: "拒绝",
};

const en = {
  changes: "Changes",
  result: "Result",
  check: "Check after the change",
  checkOk: "Passed",
  checkFailed: "Did not pass",
  changeId: "Change {id}",
  autoRan: "Ran automatically",
  l3: "High risk L3",
  needsApproval: "Needs approval",
  running: "Running {time}",
  undone: "Undone",
  expired: "Expired",
  rejected: "Rejected",
  stopped: "Stopped",
  failed: "Failed",
  started: "Started",
  done: "Done",
  l3Warning: "High-risk action: it can delete data, stop services or cut access and is hard to undo. Check it carefully; approving asks a second time.",
  approve: "Approve and run",
  reject: "Reject",
};

definePageMessages("aiToolCard", zh, en);
