// Copy of the escalation levels (autopilot) and the noisiest-rules card
// (alert statistics).
import { definePageMessages } from "@/i18n";

const zh = {
  levels: {
    title: "继续升级",
    hint: "第一级之后仍没人确认，可以再升级两次，每级换一个渠道。确认或恢复后不再升级。",
    level: "第 {n} 级",
    after: "发出后",
    minutes: "分钟",
    to: "升级到",
    add: "添加一级",
    remove: "删除这一级",
    order: "每一级的时间要比上一级晚",
    noChannel: "这一级没有选渠道，不会生效",
  },
  fatigue: {
    title: "最吵的规则",
    description: "近 {days} 天触发最多的告警规则。触发多、几乎没人确认的，按过去 7 天的数据给出建议。",
    empty: "近 {days} 天没有规则触发 5 次以上。",
    rule: "规则",
    firings: "触发",
    duration: "平均持续",
    acked: "被确认",
    minutes: "{n} 分钟",
    suggestion: "建议",
    threshold: "阈值 {from} → {to}（过去 7 天 P95 为 {p95}）",
    durationChange: "持续时间 {from} → {to} 秒（多数告警几分钟内自己恢复）",
    avoided: "按这次的记录，可少触发 {n} 次（共 {total} 次）",
    noSuggestion: "没有建议：阈值已高于平时水平，可能是真问题，建议写预案",
    acknowledgedEnough: "经常有人处理，不建议放宽",
    apply: "应用",
    applyConfirm: "把「{rule}」改为：{change}？",
    applied: "规则已更新",
    allHosts: "所有主机",
    hosts: "{n} 台主机",
  },
};

const en: typeof zh = {
  levels: {
    title: "Escalate further",
    hint: "If nobody acknowledges after the first level, escalate twice more, each level to another channel. Acknowledging or recovery stops it.",
    level: "Level {n}",
    after: "After",
    minutes: "minutes",
    to: "Send to",
    add: "Add a level",
    remove: "Remove this level",
    order: "Each level must come later than the one before",
    noChannel: "This level has no channel and does nothing",
  },
  fatigue: {
    title: "Noisiest rules",
    description: "The alert rules that fired most in the last {days} days. Rules that fire a lot and are rarely acknowledged get a suggestion from the last 7 days of data.",
    empty: "No rule fired five times or more in the last {days} days.",
    rule: "Rule",
    firings: "Fired",
    duration: "Avg. duration",
    acked: "Acknowledged",
    minutes: "{n} min",
    suggestion: "Suggestion",
    threshold: "Threshold {from} → {to} (P95 over 7 days: {p95})",
    durationChange: "Duration {from} → {to} s (most alerts cleared within minutes)",
    avoided: "On this record it would have fired {n} times fewer (of {total})",
    noSuggestion: "No suggestion: the threshold is already above normal levels; this may be a real problem worth a runbook",
    acknowledgedEnough: "People act on it often; loosening is not advised",
    apply: "Apply",
    applyConfirm: "Change “{rule}” to: {change}?",
    applied: "Rule updated",
    allHosts: "All hosts",
    hosts: "{n} hosts",
  },
};

definePageMessages("alertTuning", zh, en);
