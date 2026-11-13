// Automatic fixes (plan A3): the settings and what a fix that did not run
// says on its alert.
import { definePageMessages } from "@/i18n";

const zh = {
  dryRun: "演练",
  dryRunTitle: "只记录本来会执行什么，不做任何修改",
  dryRunBadge: "演练",
  dryRunLine: "演练记录：{note}",
  skippedBadge: "未自动处置",
  skippedLine: "没有自动执行「{name}」：{reason}",
  limits: "硬性限制（不能关闭）：只运行 L2 预案；同一条告警最多自动处置一次；失败或没解决问题后，同类处置 24 小时内不再自动执行；隔离中的主机、AI 访问不是「完全」的主机、处于维护窗口的告警都不会自动处置。",
  maxPerHour: "每台主机每小时最多自动处置",
  times: "次",
  dryRunCount: "{n} 类在演练",
};

const en = {
  dryRun: "Dry run",
  dryRunTitle: "Only record what would have run; change nothing",
  dryRunBadge: "Dry run",
  dryRunLine: "Dry run: {note}",
  skippedBadge: "Not fixed automatically",
  skippedLine: "\"{name}\" did not run by itself: {reason}",
  limits: "Hard limits (always on): only L2 runbooks run; each alert is fixed by itself at most once; after a fix fails or does not help, the same fix does not run by itself for 24 hours; isolated hosts, hosts whose AI access is not full and alerts in a maintenance window are never fixed by themselves.",
  maxPerHour: "Automatic fixes per host per hour, at most",
  times: "",
  dryRunCount: "{n} in dry run",
};

definePageMessages("autonomy", zh, en);
