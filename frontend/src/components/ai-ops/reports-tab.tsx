// Reports the assistant wrote, with feedback.
import "@/i18n/pages/ai-reports";
import "@/i18n/pages/duty";
import { useMemo, useState } from "react";
import { Loader2, RefreshCw, Search, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { AIMessageContent } from "@/components/ai-message";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { LoadFailed } from "@/components/load-failed";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { formatTokens, type Report } from "@/components/ai-ops/shared";
import { ReportActions } from "@/components/ai-ops/report-findings";

// The panel names these reports itself; the part after the dot is a time or a kind.
export const reportTitle = (report: Report, tx: (zh: string, en: string) => string) => {
  const name = report.kind === "inspection" ? "AI inspection" : report.kind === "diagnostic" ? "AI diagnosis" : "";
  if (!name) return report.title;
  const rest = report.title.split(" · ").slice(1).join(" · ");
  return tx(report.title, rest ? `${name} · ${rest}` : name);
};

const reportKinds = (tx: (zh: string, en: string) => string, t: (key: string) => string): Array<[string, string]> => [["", tx("全部", "All")], ["case", tx("处理记录", "Cases")], ["diagnostic", tx("诊断", "Diagnostics")], ["incident", tx("故障分析", "Incidents")], ["inspection", tx("巡检", "Inspections")], ["postmortem", t("aiReports.postmortem")], ["handover", t("duty.handover")], ["task", tx("定时任务", "Scheduled")]];

function reportKindLabel(kind: string, tx: (zh: string, en: string) => string, t: (key: string) => string) {
  if (kind === "postmortem") return t("aiReports.postmortem");
  if (kind === "handover") return t("duty.handover");
  return kind === "case" ? tx("处理记录", "Case") : kind === "diagnostic" ? tx("诊断", "Diagnostic") : kind === "incident" ? tx("故障", "Incident") : kind === "task" ? tx("定时任务", "Scheduled") : tx("巡检", "Inspection");
}

function reportKindVariant(report: Report) {
  return report.status === "failed" ? "danger" : report.kind === "incident" ? "warning" : report.kind === "case" ? "success" : "secondary";
}

export function ReportsTab({ initialKind = "" }: { initialKind?: string }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [kind, setKind] = useState(initialKind);
  const [search, setSearch] = useState("");
  const reports = useV8Query(`ai-reports:${kind}`, () => v8Api.call<{ reports: Report[] }>("GET", `/api/v8/ai/reports?limit=100${kind ? `&kind=${kind}` : ""}`), [kind], { retry: 0 });
  const [selectedId, setSelectedId] = useState("");
  // Phones show the list or one report, not both.
  const [reading, setReading] = useState(false);
  const all = reports.data?.reports || [];
  const needle = search.trim().toLowerCase();
  const rows = useMemo(() => (needle ? all.filter((report) => `${report.title} ${report.summary || ""} ${report.hostId || ""}`.toLowerCase().includes(needle)) : all), [all, needle]);
  const selected = rows.find((report) => report.id === selectedId) || rows[0] || null;
  async function remove(report: Report) {
    if (!(await confirm(tx("删除这份报告？", "Delete this report?"), { destructive: true, confirmLabel: tx("删除", "Delete") }))) return;
    try {
      await v8Api.call("DELETE", `/api/v8/ai/reports/${encodeURIComponent(report.id)}`);
      setSelectedId("");
      setReading(false);
      reports.reload();
    } catch (error) {
      toast(tx("删除失败", "Delete failed"), errorMessage(error, t));
    }
  }
  return (
    <div className="space-y-3">
      {confirmDialog}
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <div role="tablist" aria-label={tx("报告类型", "Report type")} className="no-scrollbar flex min-w-0 gap-1 overflow-x-auto rounded-xl border bg-muted p-1">
          {reportKinds(tx, t).map(([value, label]) => (
            <PlainButton key={value} type="button" role="tab" aria-selected={kind === value} onClick={() => { setKind(value); setSelectedId(""); setReading(false); }} className={cn("h-8 shrink-0 rounded-lg px-3 text-xs font-medium transition-colors", kind === value ? "bg-card text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{label}</PlainButton>
          ))}
        </div>
        <label className="flex h-10 min-w-0 flex-1 items-center gap-2 rounded-xl border bg-card px-3 text-sm sm:max-w-xs">
          <Search className="h-4 w-4 shrink-0 text-muted-foreground" />
          <Input value={search} onChange={(event) => setSearch(event.target.value)} placeholder={tx("搜索标题或摘要", "Search titles and summaries")} aria-label={tx("搜索报告", "Search reports")} className="min-w-0 flex-1 bg-transparent outline-none" />
        </label>
        <Button size="icon" variant="outline" className="h-10 w-10 shrink-0 self-end sm:self-auto" onClick={() => reports.reload()} aria-label={tx("刷新", "Refresh")}><RefreshCw className={cn("h-4 w-4", reports.refreshing && "animate-spin")} /></Button>
      </div>
      <div className="grid h-[min(64vh,640px)] min-h-[360px] gap-3 md:grid-cols-[minmax(0,300px)_minmax(0,1fr)]">
        <div className={cn("min-h-0 flex-col overflow-hidden rounded-xl border bg-card", reading ? "hidden md:flex" : "flex")}>
          <p className="shrink-0 border-b px-3 py-2 text-xs text-muted-foreground">{reports.loading && !all.length ? tx("加载中…", "Loading…") : tx("共 {n} 份", "{n} reports", { n: rows.length })}</p>
          <div className="min-h-0 flex-1 space-y-1 overflow-y-auto overscroll-contain p-2">
            {reports.loading && !all.length ? <Loader2 className="m-3 h-4 w-4 animate-spin" /> : null}
            {reports.error && !all.length ? <LoadFailed onRetry={reports.reload} /> : null}
            {!reports.loading && !reports.error && !rows.length ? <p className="p-3 text-xs leading-relaxed text-muted-foreground">{needle ? tx("没有匹配的报告。", "No matching report.") : tx("还没有报告。长任务结束后可以在对话里整理成处理记录；开启告警分析或定时巡检后也会出现在这里。", "No reports yet. Write a long task up from its chat, or turn on alert analysis or inspections.")}</p> : null}
            {rows.map((report) => {
              const active = selected?.id === report.id;
              return (
                <PlainButton key={report.id} type="button" onClick={() => { setSelectedId(report.id); setReading(true); }} aria-current={active ? "true" : undefined} className={cn("block w-full rounded-lg border px-3 py-2.5 text-left transition-colors", active ? "border-primary/60 bg-accent text-accent-foreground" : "border-transparent bg-card hover:border-border hover:bg-muted")}>
                  <span className="flex min-w-0 items-center gap-2">
                    <Badge variant={reportKindVariant(report)} className="shrink-0">{reportKindLabel(report.kind, tx, t)}</Badge>
                    <span className="min-w-0 flex-1 truncate text-sm font-medium text-foreground">{reportTitle(report, tx)}</span>
                  </span>
                  <span className="mt-1 block truncate text-xs text-muted-foreground">{formatTimestamp(report.createdAt)}{report.tokens ? ` · ${formatTokens(report.tokens)} tokens` : ""}</span>
                  {report.summary && <span className="mt-1 line-clamp-2 block text-xs leading-relaxed text-muted-foreground">{report.summary}</span>}
                </PlainButton>
              );
            })}
          </div>
        </div>
        <div className={cn("min-h-0 min-w-0 flex-col overflow-hidden rounded-xl border bg-card", reading ? "flex" : "hidden md:flex")}>
          {selected ? (
            <>
              <div className="shrink-0 space-y-2 border-b bg-card px-4 py-3">
                <div className="flex items-start gap-2">
                  <Button size="sm" variant="ghost" className="-ml-2 h-8 shrink-0 md:hidden" onClick={() => setReading(false)}>{tx("‹ 返回", "‹ Back")}</Button>
                  <div className="min-w-0 flex-1">
                    <p className="break-words text-base font-semibold leading-snug">{reportTitle(selected, tx)}</p>
                    <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
                      <Badge variant={reportKindVariant(selected)}>{reportKindLabel(selected.kind, tx, t)}</Badge>
                      {selected.status === "failed" && <Badge variant="danger">{tx("失败", "Failed")}</Badge>}
                      <span>{formatTimestamp(selected.createdAt)}</span>
                      {selected.elapsedMs ? <span>· {tx("耗时 {n} 秒", "{n}s", { n: Math.round(selected.elapsedMs / 1000) })}</span> : null}
                      {selected.tokens ? <span>· {formatTokens(selected.tokens)} tokens</span> : null}
                    </div>
                  </div>
                  <Button size="sm" variant="ghost" className="shrink-0 text-destructive hover:bg-destructive/10" onClick={() => void remove(selected)}><Trash2 className="h-3.5 w-3.5" />{tx("删除", "Delete")}</Button>
                </div>
                {selected.tools?.length ? <div className="flex flex-wrap gap-1">{selected.tools.map((tool) => <span key={tool} className="rounded-md border bg-muted px-1.5 py-0.5 font-mono text-micro text-muted-foreground">{tool}</span>)}</div> : null}
              </div>
              <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain bg-card px-4 py-3">
                {selected.error && <p className="mb-3 rounded-lg border border-destructive/30 bg-destructive/10 p-3 text-sm text-destructive">{selected.error}</p>}
                <div className="ai-answer"><AIMessageContent content={selected.content || ""} /></div>
                <ReportActions report={selected} />
                <ReportFeedback key={selected.id} report={selected} onSaved={() => reports.reload()} />
              </div>
            </>
          ) : <p className="m-auto p-6 text-sm text-muted-foreground">{tx("选择一份报告查看", "Pick a report")}</p>}
        </div>
      </div>
    </div>
  );
}

// ReportFeedback: was the analysis right? Later analyses of the same alert
// are told the verdict.
function ReportFeedback({ report, onSaved }: { report: Report; onSaved: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [note, setNote] = useState(report.feedbackNote || "");
  const [busy, setBusy] = useState(false);
  async function save(feedback: "useful" | "wrong" | "") {
    setBusy(true);
    try {
      await v8Api.call("POST", `/api/v8/ai/reports/${encodeURIComponent(report.id)}/feedback`, { feedback, note: feedback ? note : "" });
      toast(feedback ? tx("已记录评价", "Feedback saved") : tx("已清除评价", "Feedback cleared"));
      onSaved();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="mt-4 space-y-2 border-t pt-3">
      <div className="flex flex-wrap items-center gap-2 text-xs">
        <span className="text-muted-foreground">{tx("这份分析准确吗？", "Was this analysis right?")}</span>
        <Button size="sm" variant={report.feedback === "useful" ? "default" : "outline"} disabled={busy} onClick={() => void save("useful")}>{tx("有用", "Useful")}</Button>
        <Button size="sm" variant={report.feedback === "wrong" ? "destructive" : "outline"} disabled={busy} onClick={() => void save("wrong")}>{tx("不准确", "Wrong")}</Button>
        {report.feedback && <Button size="sm" variant="ghost" disabled={busy} onClick={() => void save("")}>{tx("清除", "Clear")}</Button>}
        {report.feedbackBy && <span className="text-muted-foreground">{tx("评价人", "by")} {report.feedbackBy}</span>}
      </div>
      <Input className="h-9 w-full rounded-md border bg-background px-3 text-xs" value={note} maxLength={500} placeholder={tx("说明（可选）：实际原因是什么，下次分析会参考", "Note (optional): what the real cause was; later analyses take it into account")} onChange={(event) => setNote(event.target.value)} />
    </div>
  );
}
