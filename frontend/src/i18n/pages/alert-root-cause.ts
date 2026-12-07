// Copy for pages/alert-root-cause.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "alertRootCause",
  {
    likelihood: "可能性",
    noClearEvidenceFound: "（没有找到明显的证据）",
    findTheRootCause: "请为这条告警做根因分析。告警：「{title}」，主机 {host}，开始于 {at}。\n告警内容：{text}\n\n下面是面板收集到的证据（同时段的指标偏离、最忙的进程、新出现的错误日志、之前 30 分钟的变更和更早的告警），已按初步可能性排序。请：\n1. 列出最可能的 1–3 个根因，按可能性排序，每个都用 [E1] 这样的编号引用支持它的证据，并说明推理；\n2. 指出哪些证据只是巧合或结果；\n3. 证据不足时，先用只读工具补查（指出要查什么），再下结论；\n4. 给出处置步骤（需要改动主机时生成待确认操作）。\n\n证据：\n{lines}",
    change: "变更：",
    rootCauseMetricsProcesses: "根因分析：同时段指标、进程、新错误日志与变更",
    gatherAgain: "重新收集",
    gatherEvidence: "收集证据",
    aiRootCause: "AI 根因分析",
    thisHostHasNo: "这台主机没有 systemd 日志，未比较错误日志。",
    noClearEvidenceMetrics: "没有找到明显的证据：指标与平时一致，之前没有变更或新的错误日志。可以让 AI 进一步排查。",
    roughLikelihoodHeuristic: "初步可能性（启发式）",
  },
  {
    likelihood: "likelihood",
    noClearEvidenceFound: "(no clear evidence found)",
    findTheRootCause: "Find the root cause of this alert: \"{title}\" on {host}, starting {at}.\nAlert text: {text}\n\nBelow is the evidence the panel collected (metric deviations at the time, the busiest processes, new error log messages, changes in the 30 minutes before and earlier alerts), roughly ranked. Please:\n1. Give the 1–3 most likely root causes, most likely first, each citing its evidence by ID such as [E1], with your reasoning;\n2. Say which evidence is coincidence or a consequence;\n3. Where the evidence is thin, check with read-only tools first (say what), then conclude;\n4. Give the steps to fix it (propose confirmed actions for changes on the host).\n\nEvidence:\n{lines}",
    change: "Change: ",
    rootCauseMetricsProcesses: "Root cause: metrics, processes, new errors and changes at the time",
    gatherAgain: "Gather again",
    gatherEvidence: "Gather evidence",
    aiRootCause: "AI root cause",
    thisHostHasNo: "This host has no systemd journal, so error logs were not compared.",
    noClearEvidenceMetrics: "No clear evidence: metrics look as usual and there were no changes or new error messages before it. Ask the AI to dig further.",
    roughLikelihoodHeuristic: "Rough likelihood (heuristic)",
  },
);
