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
import "@/i18n/pages/alert-root-cause";
import { translate } from "@/i18n";

export type Evidence = { id: string; kind: "change" | "changes" | "metric" | "process" | "log" | "related" | "blackbox"; at?: string; title: string; titleEn: string; detail?: string; score: number };

/** The question for the AI: rank the causes and cite the evidence by ID. */
export function rootCausePrompt(event: { title: string; text?: string; firstAt?: string }, host: string, evidence: Evidence[]) {
  const lines = evidence.map((item) => `[${item.id}] (${item.kind}, ${translate("alertRootCause.likelihood")} ${Math.round(item.score * 100)}%${item.at && !item.at.startsWith("0001") ? `, ${formatTimestamp(item.at)}` : ""}) ${evidenceTitle(item)}${item.detail ? ` — ${item.detail}` : ""}`);
  return translate("alertRootCause.findTheRootCause", { title: event.title, host: host || "—", at: event.firstAt ? formatTimestamp(event.firstAt) : "—", text: clip(event.text || "—", 1200), lines: lines.join("\n") || translate("alertRootCause.noClearEvidenceFound") });
}

/** A change's title is often an audit code such as runbook.exec: show its name. */
export function evidenceTitle(item: Evidence) {
  const code = item.kind === "change" ? item.titleEn.replace(/^Change: /, "") : "";
  if (code && /^[a-z0-9_]+(\.[a-z0-9_-]+)+$/.test(code)) return translate("alertRootCause.change") + auditActionName(code);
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
        <p className="text-xs font-medium">{t("alertRootCause.rootCauseMetricsProcesses")}</p>
        <div className="flex gap-1.5">
          <Button size="sm" variant="outline" disabled={state.loading} onClick={() => void gather()}>{state.loading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Search className="h-3.5 w-3.5" />}{state.evidence ? t("alertRootCause.gatherAgain") : t("alertRootCause.gatherEvidence")}</Button>
          <Button size="sm" disabled={state.loading} onClick={() => void analyse()}><Sparkles className="h-3.5 w-3.5" />{t("alertRootCause.aiRootCause")}</Button>
        </div>
      </div>
      {state.error && <p role="alert" className="text-xs text-destructive">{state.error}</p>}
      {state.notes?.includes("no-journal") && <p className="text-xs text-muted-foreground">{t("alertRootCause.thisHostHasNo")}</p>}
      {state.evidence && state.evidence.length === 0 && <p className="text-xs text-muted-foreground">{t("alertRootCause.noClearEvidenceMetrics")}</p>}
      {state.evidence && state.evidence.length > 0 && (
        <ol className="space-y-1 text-xs">
          {state.evidence.map((item) => (
            <li key={item.id} className="flex gap-2">
              <span className="num w-7 shrink-0 font-mono text-muted-foreground">{item.id}</span>
              <Badge variant={item.kind === "change" || item.kind === "changes" ? "warning" : item.kind === "log" ? "danger" : "secondary"} className="h-5 shrink-0">{tx(...(KIND_LABEL[item.kind] ?? ["证据", "Evidence"]))}</Badge>
              <span className="min-w-0 flex-1 break-words">{evidenceTitle(item)}{item.at && !item.at.startsWith("0001") ? <span className="text-muted-foreground"> · {formatTimestamp(item.at)}</span> : null}</span>
              <span className="w-24 shrink-0" title={t("alertRootCause.roughLikelihoodHeuristic")}>
                <span className="block h-1.5 rounded-full bg-muted"><span className="block h-1.5 rounded-full bg-primary" style={{ width: `${Math.round(item.score * 100)}%` }} /></span>
              </span>
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}
