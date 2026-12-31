// The summary table of a task run on many hosts at once (plan A4).
import { definePageMessages } from "@/i18n";

const zh = {
  shortened: "已精简明细",
  title: "{total} 台主机并行检查",
  host: "主机",
  status: "结果",
  summary: "结论",
  proposed: "{n} 项建议修改，尚未执行",
  tokens: "共 {tokens} Token",
  statuses: { ok: "正常", issues: "有问题", failed: "失败", over_budget: "超出预算", timeout: "超时", skipped: "已跳过", cancelled: "已取消" },
};

const en = {
  shortened: "Details shortened",
  title: "{total} hosts checked in parallel",
  host: "Host",
  status: "Result",
  summary: "Finding",
  proposed: "{n} suggested changes, not run",
  tokens: "{tokens} tokens in all",
  statuses: { ok: "OK", issues: "Issues", failed: "Failed", over_budget: "Over budget", timeout: "Timed out", skipped: "Skipped", cancelled: "Cancelled" },
};

definePageMessages("aiFanout", zh, en);
