// Copy for "Waiting for me" (plan C-11): the items in the inbox and the
// client's tray, and what each step answers.
import { definePageMessages } from "@/i18n";

const zh = {
  ai: "AI 修改：{what}",
  aiHigh: "高危 AI 修改：{what}",
  mcp: "{who} 请求：{what}",
  alert: "告警：{what}",
  alertCritical: "严重告警：{what}",
  rolloutRunning: "Agent 升级进行中（{n}%）",
  rolloutStopped: "Agent 升级停在中途，剩下的主机还没升级",
  rollouts: "Agent 升级 · {n}",
  rolloutStoppedHint: "批次停下了，已升级的主机不受影响。",
  rolloutRunningHint: "进行中，可以随时取消，没轮到的主机不会动。",
  retry: "继续升级剩下的",
  cancel: "取消",
  view: "查看",
  acked: "告警已确认，告警中心会继续跟踪到恢复",
  done: "已执行",
  failed: "执行失败：{error}",
  rejected: "已拒绝",
  approved: "已批准",
  cancelled: "已请求取消，正在升级的那台做完就停",
  retried: "已开始升级剩下的主机",
  gone: "这一项已经处理过了",
  actFailed: "处理失败",
};

const en: typeof zh = {
  ai: "AI change: {what}",
  aiHigh: "High-risk AI change: {what}",
  mcp: "{who} asks: {what}",
  alert: "Alert: {what}",
  alertCritical: "Critical alert: {what}",
  rolloutRunning: "Agent upgrade running ({n}%)",
  rolloutStopped: "Agent upgrade stopped partway; the remaining hosts are not upgraded",
  rollouts: "Agent upgrades · {n}",
  rolloutStoppedHint: "The batch stopped. Hosts already upgraded are not affected.",
  rolloutRunningHint: "Running. You can cancel it; hosts not reached yet stay as they are.",
  retry: "Upgrade the rest",
  cancel: "Cancel",
  view: "View",
  acked: "Alert acknowledged; the alert center keeps tracking it until it clears",
  done: "Done",
  failed: "Failed: {error}",
  rejected: "Declined",
  approved: "Approved",
  cancelled: "Cancel requested; the host being upgraded finishes first",
  retried: "Upgrading the remaining hosts",
  gone: "This was already handled",
  actFailed: "Could not do that",
};

definePageMessages("pending", zh, en);
