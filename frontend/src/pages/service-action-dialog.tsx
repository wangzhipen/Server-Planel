import { useEffect, useState } from "react";
import { AlertTriangle, CheckCircle2, ChevronRight, Clock, FileText, Loader2, RotateCcw, XCircle } from "lucide-react";
import { FailureReasonCard } from "@/components/failure-reason";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import "@/i18n/pages/service-action-dialog";

export type ServiceActionReport = { ok: boolean; error?: string; output?: string; state?: string; subState?: string; status?: string; logs?: string[]; durationMs?: number };
export type ServiceActionRun = { service: string; action: string; phase: "confirm" | "running" | "done"; report?: ServiceActionReport; error?: string };

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

function verb(action: string, tx: Tx) {
  const labels: Record<string, [string, string]> = { start: ["启动", "Start"], stop: ["停止", "Stop"], restart: ["重启", "Restart"], reload: ["重新加载", "Reload"], enable: ["设为自动启动", "Automatic startup"], manual: ["设为手动启动", "Manual startup"], delayed: ["设为延迟自动启动", "Automatic (Delayed)"], disable: ["禁用启动", "Disable startup"] };
  const label = labels[action];
  return label ? tx(label[0], label[1]) : action;
}

function stateLabel(state: string | undefined, sub: string | undefined, tx: Tx) {
  if (state === "active") return sub === "running" || !sub ? tx("运行中", "Running") : tx("已激活（{s}）", "Active ({s})", { s: sub });
  if (state === "inactive") return tx("已停止", "Stopped");
  if (state === "failed") return tx("运行失败", "Failed");
  if (state === "activating") return tx("正在启动", "Starting");
  if (state === "deactivating") return tx("正在停止", "Stopping");
  return state || tx("未知", "Unknown");
}

function Section({ title, children, open }: { title: string; children: React.ReactNode; open?: boolean }) {
  return (
    <details open={open} className="group rounded-lg border border-border/70">
      <summary className="flex cursor-pointer select-none items-center gap-1.5 px-3 py-2 text-xs font-medium text-muted-foreground hover:text-foreground">
        <ChevronRight className="h-3.5 w-3.5 transition-transform group-open:rotate-90" />{title}
      </summary>
      <div className="border-t border-border/70">{children}</div>
    </details>
  );
}

function Mono({ text }: { text: string }) {
  return <pre className="max-h-56 overflow-auto whitespace-pre-wrap break-all bg-muted/30 p-3 font-mono text-micro leading-relaxed">{text}</pre>;
}

/** Seconds since the action started, so a slow start reads as progress. */
function Elapsed() {
  const [seconds, setSeconds] = useState(0);
  useEffect(() => {
    const started = Date.now();
    const timer = window.setInterval(() => setSeconds(Math.floor((Date.now() - started) / 1000)), 500);
    return () => window.clearInterval(timer);
  }, []);
  return <span className="tabular-nums">{seconds}s</span>;
}

/** Confirm a service action, show it running, then say how it went: the
 * service's state afterwards, what the command printed and, on failure, the
 * service's last log lines. */
export function ServiceActionDialog({ run, onConfirm, onClose, onViewLogs }: { run: ServiceActionRun | null; onConfirm: () => void; onClose: () => void; onViewLogs: (service: string) => void }) {
  const { t, tx } = useI18n();
  const action = run?.action || "";
  const service = run?.service || "";
  const report = run?.report;
  const failed = run?.phase === "done" && (Boolean(run.error) || report?.ok === false);
  const destructive = action === "stop" || action === "disable";
  return (
    <Dialog open={Boolean(run)} onOpenChange={(open) => { if (!open && run?.phase !== "running") onClose(); }}>
      <DialogContent className="max-w-xl">
        {run?.phase === "confirm" ? (
          <>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2">{destructive ? <AlertTriangle className="h-4 w-4 text-warning" /> : null}{t("serviceActionDialog.text", { verb: verb(action, tx), name: service })}</DialogTitle>
              <DialogDescription>
                {action === "stop" ? t("serviceActionDialog.anythingThatDependsOn")
                  : action === "restart" ? t("serviceActionDialog.theServiceIsBriefly")
                  : action === "reload" ? t("serviceActionDialog.reReadsItsConfiguration")
                  : t("serviceActionDialog.theResultAndThe")}
              </DialogDescription>
            </DialogHeader>
            <div className="flex justify-end gap-2">
              <Button variant="outline" onClick={onClose}>{t("serviceActionDialog.cancel")}</Button>
              <Button variant={destructive ? "destructive" : "default"} onClick={onConfirm}>{verb(action, tx)}</Button>
            </div>
          </>
        ) : run?.phase === "running" ? (
          <div className="flex flex-col items-center gap-3 py-8 text-center">
            <Loader2 className="h-8 w-8 animate-spin text-primary" />
            <DialogTitle className="text-base">{t("serviceActionDialog.ing", { verb: verb(action, tx), name: service })}</DialogTitle>
            <DialogDescription>{t("serviceActionDialog.elapsed")}<Elapsed />{t("serviceActionDialog.theStateIsChecked")}</DialogDescription>
          </div>
        ) : run ? (
          <>
            <div className={cn("flex items-start gap-3 rounded-xl border p-4", failed ? "border-destructive/40 bg-destructive/5" : "border-success/40 bg-success/5")}>
              {failed ? <XCircle className="mt-0.5 h-6 w-6 shrink-0 text-destructive" /> : <CheckCircle2 className="mt-0.5 h-6 w-6 shrink-0 text-success" />}
              <div className="min-w-0 flex-1">
                <DialogTitle className="text-base">{failed ? t("serviceActionDialog.couldNot", { verb: verb(action, tx), name: service }) : t("serviceActionDialog.done", { verb: verb(action, tx), name: service })}</DialogTitle>
                <DialogDescription className="mt-1">
                  {run.error ? run.error : failed ? (report?.error?.startsWith("service is") ? t("serviceActionDialog.theCommandRanBut") : report?.error || "") : t("serviceActionDialog.theServiceIsWhere")}
                </DialogDescription>
              </div>
            </div>
            {report ? (
              <div className="grid grid-cols-2 gap-2 text-sm max-[360px]:grid-cols-1">
                <div className="rounded-lg border border-border/70 px-3 py-2">
                  <p className="text-micro text-muted-foreground">{t("serviceActionDialog.stateNow")}</p>
                  <p className="mt-0.5 flex items-center gap-1.5 font-medium"><span className={cn("h-2 w-2 rounded-full", report.state === "active" ? "bg-success" : report.state === "failed" ? "bg-destructive" : "bg-muted-foreground/50")} />{stateLabel(report.state, report.subState, tx)}</p>
                </div>
                <div className="rounded-lg border border-border/70 px-3 py-2">
                  <p className="text-micro text-muted-foreground">{t("serviceActionDialog.took")}</p>
                  <p className="mt-0.5 flex items-center gap-1.5 font-medium tabular-nums"><Clock className="h-3.5 w-3.5 text-muted-foreground" />{((report.durationMs || 0) / 1000).toFixed(1)} s</p>
                </div>
              </div>
            ) : null}
            {failed ? <FailureReasonCard sources={[run.error, report?.error, report?.output, report?.logs]} /> : null}
            <div className="space-y-2">
              {report?.logs?.length ? <Section title={t("serviceActionDialog.recentLogsLines", { n: report.logs.length })} open><Mono text={report.logs.join("\n")} /></Section> : null}
              {report?.output ? <Section title={t("serviceActionDialog.commandOutput")} open={failed}><Mono text={report.output} /></Section> : null}
              {report?.status ? <Section title={t("serviceActionDialog.serviceDetailsStatus")}><Mono text={report.status} /></Section> : null}
            </div>
            <div className="flex flex-wrap justify-end gap-2">
              <Button variant="outline" onClick={() => onViewLogs(service)}><FileText className="h-4 w-4" />{t("serviceActionDialog.fullLogs")}</Button>
              {failed ? <Button variant="outline" onClick={onConfirm}><RotateCcw className="h-4 w-4" />{t("serviceActionDialog.tryAgain")}</Button> : null}
              <Button onClick={onClose}>{t("serviceActionDialog.done2")}</Button>
            </div>
          </>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
