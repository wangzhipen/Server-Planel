// Copy for lib/ask-prompts.ts, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "askPrompts",
  {
    thisTaskFailedFind: "这个任务失败了：{name}。请找出失败原因，并给出修复办法（需要改动主机时直接生成待确认操作）。任务详情与日志：",
    investigateThisAlertFind: "收到这条告警，请排查原因、判断影响并给出处理建议：",
    analyseThisLogErrors: "请分析这段日志（{source}）：找出错误与异常、可能的原因和下一步排查方向。",
    thisIsRecentTerminal: "这是终端里最近的输出，请解释发生了什么；如果有报错，说明原因和修复办法：",
    runTheRunbookOn: "请在这台主机上按预案「{name}」执行：先用只读工具确认现状并说明发现；需要变更时把这些步骤用 plan_submit 合成一次确认；执行后验证结果并总结。预案步骤：",
    writeAPostmortemFor: "请为这次告警「{title}」做事件复盘：根据下面的时间线（告警前 30 分钟的变更、同主机的其他告警），必要时用只读工具补充证据，输出 Markdown：**影响**、**时间线**、**根因**（说明证据）、**触发因素**（是否与某次变更有关）、**处理过程**、**后续改进**（监控、预案、配置）。时间线：",
    theseAreTheRecent: "这是主机 {host} 最近的错误日志按消息聚类后的结果（次数、首末时间、样例）。请判断哪些是真正的问题、可能的原因和处理优先级，哪些可以忽略：",
    analyseThisTextFrom: "请分析这段内容（来自剪贴板，可能是日志、报错或配置）：说明它是什么、有没有错误或异常、可能的原因和下一步怎么做。",
    reviewTheFileExplain: "请检查这个文件 {path}：解释它的作用，指出错误或有风险的配置，并给出修改建议（需要修改时用 config_edit 生成待确认操作）。",
  },
  {
    thisTaskFailedFind: "This task failed: {name}. Find the cause and how to fix it (propose confirmed actions if the host needs changes). Task details and logs:",
    investigateThisAlertFind: "Investigate this alert: find the cause, judge the impact and suggest what to do:",
    analyseThisLogErrors: "Analyse this log ({source}): errors and anomalies, likely causes and what to check next.",
    thisIsRecentTerminal: "This is recent terminal output. Explain what happened; for errors, give the cause and the fix:",
    runTheRunbookOn: "Run the runbook \"{name}\" on this host: check the current state with read-only tools and report what you find; batch the changes into one plan_submit confirmation; verify and summarise afterwards. Steps:",
    writeAPostmortemFor: "Write a postmortem for the alert \"{title}\": from the timeline below (changes in the 30 minutes before, other alerts on the host), adding evidence with read-only tools if needed, give Markdown: **Impact**, **Timeline**, **Root cause** (with evidence), **Trigger** (related to a change?), **Response**, **Follow-ups** (monitoring, runbooks, configuration). Timeline:",
    theseAreTheRecent: "These are the recent error logs of {host}, grouped by message (count, first and last time, a sample). Say which are real problems, their likely causes and priority, and which can be ignored:",
    analyseThisTextFrom: "Analyse this text from the clipboard (a log, an error or a configuration, perhaps): what it is, any errors or anomalies, likely causes and what to do next.",
    reviewTheFileExplain: "Review the file {path}: explain what it does, point out errors or risky settings and suggest changes (use config_edit for a confirmed change).",
  },
);
