import { useState } from "react";
import { Loader2, Search, Sparkles } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8AlertCenterEvent } from "@/api/generated/v8";
import { useI18n, localize } from "@/i18n";
import { errorMessage } from "@/errors";
import { askAI, clip } from "@/lib/ask-ai";
import { formatTimestamp } from "@/lib/formatters";
import { auditActionName } from "@/pages/audit-describe";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";

export type Evidence = { id: string; kind: "change" | "changes" | "metric" | "process" | "log" | "related" | "blackbox"; at?: string; title: string; titleEn: string; detail?: string; score: number };

/** The question for the AI: rank the causes and cite the evidence by ID. */
export function rootCausePrompt(event: { title: string; text?: string; firstAt?: string }, host: string, evidence: Evidence[]) {
  const lines = evidence.map((item) => `[${item.id}] (${item.kind}, ${localize("可能性", "likelihood")} ${Math.round(item.score * 100)}%${item.at && !item.at.startsWith("0001") ? `, ${formatTimestamp(item.at)}` : ""}) ${evidenceTitle(item)}${item.detail ? ` — ${item.detail}` : ""}`);
  return localize(
    "请为这条告警做根因分析。告警：「{title}」，主机 {host}，开始于 {at}。\n告警内容：{text}\n\n下面是面板收集到的证据（同时段的指标偏离、最忙的进程、新出现的错误日志、之前 30 分钟的变更和更早的告警），已按初步可能性排序。请：\n1. 列出最可能的 1–3 个根因，按可能性排序，每个都用 [E1] 这样的编号引用支持它的证据，并说明推理；\n2. 指出哪些证据只是巧合或结果；\n3. 证据不足时，先用只读工具补查（指出要查什么），再下结论；\n4. 给出处置步骤（需要改动主机时生成待确认操作）。\n\n证据：\n{lines}",
    "Find the root cause of this alert: \"{title}\" on {host}, starting {at}.\nAlert text: {text}\n\nBelow is the evidence the panel collected (metric deviations at the time, the busiest processes, new error log messages, changes in the 30 minutes before and earlier alerts), roughly ranked. Please:\n1. Give the 1–3 most likely root causes, most likely first, each citing its evidence by ID such as [E1], with your reasoning;\n2. Say which evidence is coincidence or a consequence;\n3. Where the evidence is thin, check with read-only tools first (say what), then conclude;\n4. Give the steps to fix it (propose confirmed actions for changes on the host).\n\nEvidence:\n{lines}",
    { title: event.title, host: host || "—", at: event.firstAt ? formatTimestamp(event.firstAt) : "—", text: clip(event.text || "—", 1200), lines: lines.join("\n") || localize("（没有找到明显的证据）", "(no clear evidence found)") },
  );
}

/** A change's title is often an audit code such as runbook.exec: show its name. */
export function evidenceTitle(item: Evidence) {
  const code = item.kind === "change" ? item.titleEn.replace(/^Change: /, "") : "";
  if (code && /^[a-z0-9_]+(\.[a-z0-9_-]+)+$/.test(code)) return localize("变更：", "Change: ") + auditActionName(code);
  return localize(item.title, item.titleEn);
}

const KIND_LABEL: Record<string, [string, string]> = {
  change: ["变更", "Change"],
  changes: ["变更", "Changes"],
  metric: ["指标", "Metric"],
  process: ["进程", "Process"],
  log: ["日志", "Log"],
  related: ["告警", "Alert"],
  blackbox: ["黑匣子", "Blackbox"],
};

/** Evidence for an alert's root cause, most likely first, and the AI's take on it. */
export function RootCausePanel({ event, host }: { event: V8AlertCenterEvent; host: string }) {
  const { t, tx } = useI18n();
  const [state, setState] = useState<{ loading: boolean; evidence?: Evidence[]; notes?: string[]; error?: string }>({ loading: false });

  async function gather() {
    setState({ loading: true });
    try {
      const response = await v8Api.call<{ evidence: Evidence[]; notes?: string[] }>("GET", `/api/v8/alert-center/events/${encodeURIComponent(event.id)}/evidence`);
      setState({ loading: false, evidence: response.evidence || [], notes: response.notes || [] });
      return response.evidence || [];
    } catch (error) {
      setState({ loading: false, error: errorMessage(error, t) });
      return null;
    }
  }

  async function analyse() {
    const evidence = state.evidence ?? (await gather());
    if (evidence === null) return;
    askAI({ prompt: rootCausePrompt({ title: event.title, text: event.text, firstAt: event.firstAt }, host, evidence), hostId: event.hostId || undefined });
  }

  return (
    <div className="space-y-2 rounded-md border bg-background p-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-xs font-medium">{tx("根因分析：同时段指标、进程、新错误日志与变更", "Root cause: metrics, processes, new errors and changes at the time")}</p>
        <div className="flex gap-1.5">
          <Button size="sm" variant="outline" disabled={state.loading} onClick={() => void gather()}>{state.loading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Search className="h-3.5 w-3.5" />}{state.evidence ? tx("重新收集", "Gather again") : tx("收集证据", "Gather evidence")}</Button>
          <Button size="sm" disabled={state.loading} onClick={() => void analyse()}><Sparkles className="h-3.5 w-3.5" />{tx("AI 根因分析", "AI root cause")}</Button>
        </div>
      </div>
      {state.error && <p role="alert" className="text-xs text-destructive">{state.error}</p>}
      {state.notes?.includes("no-journal") && <p className="text-xs text-muted-foreground">{tx("这台主机没有 systemd 日志，未比较错误日志。", "This host has no systemd journal, so error logs were not compared.")}</p>}
      {state.evidence && state.evidence.length === 0 && <p className="text-xs text-muted-foreground">{tx("没有找到明显的证据：指标与平时一致，之前没有变更或新的错误日志。可以让 AI 进一步排查。", "No clear evidence: metrics look as usual and there were no changes or new error messages before it. Ask the AI to dig further.")}</p>}
      {state.evidence && state.evidence.length > 0 && (
        <ol className="space-y-1 text-xs">
          {state.evidence.map((item) => (
            <li key={item.id} className="flex gap-2">
              <span className="num w-7 shrink-0 font-mono text-muted-foreground">{item.id}</span>
              <Badge variant={item.kind === "change" || item.kind === "changes" ? "warning" : item.kind === "log" ? "danger" : "secondary"} className="h-5 shrink-0">{tx(...(KIND_LABEL[item.kind] ?? ["证据", "Evidence"]))}</Badge>
              <span className="min-w-0 flex-1 break-words">{evidenceTitle(item)}{item.at && !item.at.startsWith("0001") ? <span className="text-muted-foreground"> · {formatTimestamp(item.at)}</span> : null}</span>
              <span className="w-24 shrink-0" title={tx("初步可能性（启发式）", "Rough likelihood (heuristic)")}>
                <span className="block h-1.5 rounded-full bg-muted"><span className="block h-1.5 rounded-full bg-primary" style={{ width: `${Math.round(item.score * 100)}%` }} /></span>
              </span>
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}
