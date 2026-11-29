// An alert's loop in its drawer (plan I7): four fixed steps, from the AI's
// analysis to the suggested fix, the check that it worked and a postmortem
// filed in the knowledge base, without leaving the drawer.
import { ErrorNotice } from "@/components/error-notice";
import "@/i18n/pages/alert-loop";
import { Suspense, lazy, useState, type ReactNode } from "react";
import { BookOpenCheck, Loader2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8AlertCenterEvent } from "@/api/generated/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { useV8Query } from "@/hooks/use-v8-query";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { RootCausePanel } from "@/pages/alert-root-cause";
import { RemedyPanel, type AlertEvent } from "@/pages/alert-remedy";
import { type HostOption } from "@/pages/alerts/shared";

const AIMessageContent = lazy(() => import("@/components/ai-message").then((module) => ({ default: module.AIMessageContent })));

type Postmortem = { id: string; status: string; summary?: string; content: string; error?: string; createdAt: string };

/** What the verify step says, from the fix's own status and the alert's. */
export function verifyState(event: Pick<V8AlertCenterEvent, "state" | "resolvedAt"> & { remediation?: { status?: string } | null }): { key: string; tone: "success" | "warning" | "danger" | "secondary" } {
  const status = event.remediation?.status || "";
  if (status === "verified") return { key: "verified", tone: "success" };
  if (status === "unresolved") return { key: "unresolved", tone: "danger" };
  if (status === "failed" || status === "cancelled") return { key: "failed", tone: "danger" };
  if (status === "running") return { key: "running", tone: "secondary" };
  if (status === "verifying") return { key: "verifying", tone: "secondary" };
  if (event.state === "resolved") return { key: "resolvedAlone", tone: "success" };
  if (status === "dryrun") return { key: "dryrun", tone: "secondary" };
  if (status === "skipped") return { key: "skipped", tone: "warning" };
  return { key: event.state === "firing" ? "stillFiring" : "none", tone: event.state === "firing" ? "warning" : "secondary" };
}

function Step({ index, title, children }: { index: number; title: string; children: ReactNode }) {
  return (
    <section className="flex gap-2.5">
      <span className="num mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-primary/10 text-micro font-semibold text-primary">{index}</span>
      <div className="min-w-0 flex-1 space-y-1.5">
        <p className="text-xs font-semibold">{title}</p>
        {children}
      </div>
    </section>
  );
}

export function AlertLoop({ event, isAdmin, hosts, hostName, onNavigate, onChanged }: { event: AlertEvent; isAdmin: boolean; hosts: HostOption[]; hostName: (id?: string) => string; onNavigate: (path: string) => void; onChanged: () => void }) {
  const { t, language } = useI18n();
  const verify = verifyState(event);
  return (
    <div className="space-y-3 rounded-md border bg-background p-2.5">
      <Step index={1} title={t("alertLoop.steps.analyse")}><RootCausePanel event={event} host={event.hostId ? hostName(event.hostId) : ""} /></Step>
      <Step index={2} title={t("alertLoop.steps.fix")}>
        {event.state === "firing" || event.remediation ? <RemedyPanel event={event} isAdmin={isAdmin} hosts={hosts} hostName={hostName} onNavigate={onNavigate} onChanged={onChanged} /> : <p className="text-xs text-muted-foreground">{t("alertLoop.noFix")}</p>}
      </Step>
      <Step index={3} title={t("alertLoop.steps.verify")}>
        <p className="flex flex-wrap items-center gap-2 text-xs"><Badge variant={verify.tone}>{t(`alertLoop.verify.${verify.key}`, { time: event.resolvedAt ? formatTimestamp(event.resolvedAt) : "" })}</Badge></p>
      </Step>
      <Step index={4} title={t("alertLoop.steps.review")}><PostmortemStep event={event} isAdmin={isAdmin} language={language} /></Step>
    </div>
  );
}

function PostmortemStep({ event, isAdmin, language }: { event: AlertEvent; isAdmin: boolean; language: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [writing, setWriting] = useState(false);
  const saved = useV8Query<{ report?: Postmortem | null }>((signal) => v8Api.call("GET", `/api/v8/alert-center/events/${encodeURIComponent(event.id)}/postmortem`, undefined, { signal }), [event.id], { passSignal: true, dedupKey: `alert-postmortem-${event.id}` });
  const report = saved.data?.report || null;
  async function write() {
    setWriting(true);
    try {
      await v8Api.call("POST", `/api/v8/alert-center/events/${encodeURIComponent(event.id)}/postmortem?lang=${encodeURIComponent(language)}&tz=${encodeURIComponent(Intl.DateTimeFormat().resolvedOptions().timeZone || "")}`);
      toast(t("alertLoop.review.saved"));
    } catch (error) {
      toast(t("alertLoop.review.failed"), errorMessage(error, t));
    } finally {
      setWriting(false);
      saved.reload();
    }
  }
  return (
    <div className="space-y-1.5 text-xs">
      <div className="flex flex-wrap items-center gap-2">
        {report ? <span className="text-muted-foreground">{t("alertLoop.review.written", { time: formatTimestamp(report.createdAt) })}</span> : <span className="min-w-0 flex-1 text-muted-foreground">{isAdmin ? t("alertLoop.review.none") : t("alertLoop.review.adminOnly")}</span>}
        {isAdmin && <Button size="sm" variant={report ? "outline" : "default"} className="ml-auto" disabled={writing} onClick={() => void write()}>{writing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <BookOpenCheck className="h-3.5 w-3.5" />}{report ? t("alertLoop.review.rewrite") : t("alertLoop.review.write")}</Button>}
      </div>
      {writing && <p className="text-muted-foreground">{t("alertLoop.review.writing")}</p>}
      {saved.error && <ErrorNotice error={saved.error} onRetry={saved.reload} compact />}
      {report?.status === "failed" && report.error && <p className="text-destructive">{report.error}</p>}
      {report?.content && (
        <div className="ai-answer max-h-96 overflow-auto rounded-md border bg-muted/20 p-2.5">
          <Suspense fallback={<Loader2 className="h-4 w-4 animate-spin" />}><AIMessageContent content={report.content} /></Suspense>
        </div>
      )}
    </div>
  );
}
