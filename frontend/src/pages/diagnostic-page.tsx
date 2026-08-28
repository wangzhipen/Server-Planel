import { useEffect, useMemo, useState } from "react";
import { CheckCircle2, CircleDashed, Loader2, ShieldCheck, Sparkles } from "lucide-react";
import { providerID, providerModel, selectAIProvider, v8Api, type V8AIDiagnosticRequest } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { createTranslator, useI18n, type Translator } from "@/i18n";
import { errorMessage } from "@/errors";
import { hasCapability } from "@/api/capabilities";
import { statusLabel } from "@/i18n/status";

export type DiagnosticStatus = "collecting" | "analyzing" | "completed";
export interface DiagnosticSections { problem: string; cause: string; recommendation: string }

export function splitDiagnosticReport(report: string, t: Translator = createTranslator()): DiagnosticSections {
  const sections: DiagnosticSections = { problem: "", cause: "", recommendation: "" };
  let current: keyof DiagnosticSections | "" = "";
  for (const rawLine of report.split(/\r?\n/)) {
    const line = rawLine.trim();
    const heading = line.replace(/^#+\s*/, "").replace(/[：:]$/, "").toLowerCase();
    if (["problem", "问题", "当前状态", "status"].includes(heading)) current = "problem";
    else if (["cause", "原因", "可能原因", "排查方向"].includes(heading)) current = "cause";
    else if (["recommendation", "建议", "优化建议", "建议处理方案"].includes(heading)) current = "recommendation";
    else if (current && line) sections[current] += (sections[current] ? "\n" : "") + line;
  }
  if (!sections.problem && report.trim()) sections.problem = report.trim();
  if (!sections.cause) sections.cause = t("diagnostic.fallbackCause");
  if (!sections.recommendation) sections.recommendation = t("diagnostic.fallbackRecommendation");
  return sections;
}

export function DiagnosticPage({ hostId: preferredHostId, locked = false, hostReady: requestedHostReady, hostReadyMessage: requestedHostReadyMessage }: { hostId?: string; locked?: boolean; hostReady?: boolean; hostReadyMessage?: string } = {}) {
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const activeHostId = preferredHostId || selectedHostId;
  const { toast } = useToast();
  const hosts = useAsync(v8Api.listHosts, []);
  const hostCapabilities = useAsync(() => activeHostId ? v8Api.getHostCapabilities(activeHostId) : Promise.resolve(undefined), [activeHostId]);
  const selectedHost = hosts.data?.hosts.find((host) => host.id === activeHostId);
  const connectionMode = String(selectedHost?.connectionMode || "agent").toLowerCase();
  const agent = hostCapabilities.data?.agent;
  const capabilityReady = Boolean(activeHostId && hostCapabilities.data && !hostCapabilities.error && (connectionMode === "direct" || agent?.status === "online") && (connectionMode === "direct" || hasCapability(agent?.capabilities, "monitoring")));
  const hostReady = requestedHostReady ?? capabilityReady;
  const hostReadyMessage = requestedHostReadyMessage || (hostCapabilities.loading ? t("core.loading") : hostCapabilities.error ? errorMessage(hostCapabilities.error, t) : capabilityReady ? "" : hostCapabilities.data ? t("core.noCapability") : t("core.offlineHint"));
  const providers = useAsync(v8Api.listAIProviders, []);
  const provider = useMemo(() => selectAIProvider(providers.data), [providers.data]);
  const [question, setQuestion] = useState(t("diagnostic.defaultQuestion"));
  const [status, setStatus] = useState<DiagnosticStatus | null>(null);
  const [sections, setSections] = useState<DiagnosticSections | null>(null);
  const [rawReport, setRawReport] = useState("");

  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id);
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);

  async function runDiagnostic() {
    const providerId = providerID(provider);
    if (!activeHostId || !providerId || !hostReady) {
      if (!hostReady) {
        toast(t("errors.diagnostic"), hostReadyMessage || t("core.offlineHint"));
        return;
      }
      toast(t("errors.diagnostic"), !activeHostId ? t("diagnostic.noHost") : t("diagnostic.noProvider"));
      return;
    }
    const payload: V8AIDiagnosticRequest = { kind: "workflow", providerId, model: providerModel(provider), hostId: activeHostId, service: "", question, reasoning: false };
    setSections(null);
    setRawReport("");
    setStatus("collecting");
    try {
      await new Promise<void>((resolve) => window.setTimeout(resolve, 0));
      setStatus("analyzing");
      const result = await v8Api.diagnoseAI(payload);
      const report = result.report || t("diagnostic.noReport");
      setRawReport(report);
      setSections(splitDiagnosticReport(report, t));
      setStatus("completed");
    } catch (error) {
      setStatus(null);
      toast(t("errors.diagnostic"), errorMessage(error, t));
    }
  }

  return (
    <div className="space-y-6">
      <div><p className="text-2xl font-semibold tracking-tight">{t("diagnostic.title")}</p><p className="mt-1 text-sm text-muted-foreground">{t("diagnostic.description")}</p></div>
      {!hostReady && <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30"><CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">{hostReadyMessage || t("core.offlineHint")}</CardContent></Card>}
      {!locked && <label className="block text-sm"><span className="font-medium">{t("common.selectHost")}</span><select aria-label={t("common.selectHost")} value={activeHostId} onChange={(event) => setSelectedHostId(event.target.value)} className="mt-2 h-10 w-full rounded-md border bg-background px-3"><option value="">{t("common.selectHost")}</option>{hosts.data?.hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</select></label>}
      <Card><CardHeader><div className="flex items-center justify-between"><div><CardTitle className="flex items-center gap-2"><Sparkles className="h-4 w-4 text-primary" />{t("diagnostic.assistant")}</CardTitle><CardDescription>{t("diagnostic.readOnlyDescription")}</CardDescription></div><Badge variant={status === "completed" ? "success" : "secondary"}>{status ? statusLabel(status, t) : t("status.pending")}</Badge></div></CardHeader><CardContent><div className="grid gap-4 md:grid-cols-[1fr_auto] md:items-end"><div><label htmlFor="diagnostic-question" className="text-sm font-medium">{t("diagnostic.question")}</label><Textarea id="diagnostic-question" value={question} onChange={(event) => setQuestion(event.target.value)} className="mt-2 min-h-24" disabled={status === "collecting" || status === "analyzing"} /></div><Button onClick={runDiagnostic} disabled={!activeHostId || !hostReady || status === "collecting" || status === "analyzing"}>{status === "collecting" || status === "analyzing" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Sparkles className="h-4 w-4" />}{t("diagnostic.start")}</Button></div></CardContent></Card>
      <div className="grid gap-4 md:grid-cols-3">{(["collecting", "analyzing", "completed"] as DiagnosticStatus[]).map((item) => <StatusStep key={item} status={item} current={status} />)}</div>
      {sections && <section className="grid gap-4 lg:grid-cols-3"><ReportCard title={t("diagnostic.problem")} value={sections.problem} /><ReportCard title={t("diagnostic.cause")} value={sections.cause} /><ReportCard title={t("diagnostic.recommendation")} value={sections.recommendation} /></section>}
      {rawReport && <Card><CardHeader><CardTitle>{t("diagnostic.originalReport")}</CardTitle><CardDescription>{t("diagnostic.reportDescription")}</CardDescription></CardHeader><CardContent><pre className="whitespace-pre-wrap text-sm leading-6 text-muted-foreground">{rawReport}</pre></CardContent></Card>}
      <Card className="border-emerald-200 bg-emerald-50/70 dark:border-emerald-900 dark:bg-emerald-950/20"><CardContent className="flex gap-3 pt-5 text-sm text-emerald-800 dark:text-emerald-200"><ShieldCheck className="mt-0.5 h-4 w-4 shrink-0" /><span>{t("diagnostic.securityNote")}</span></CardContent></Card>
    </div>
  );
}

function StatusStep({ status, current }: { status: DiagnosticStatus; current: DiagnosticStatus | null }) {
  const { t } = useI18n();
  const labels: Record<DiagnosticStatus, string> = { collecting: t("diagnostic.collecting"), analyzing: t("diagnostic.analyzing"), completed: t("diagnostic.completed") };
  const done = current === "completed" || current === "analyzing" && status === "collecting";
  const active = current === status;
  const Icon = done ? CheckCircle2 : CircleDashed;
  return <Card className={active ? "border-primary" : ""}><CardContent className="flex items-center gap-3 pt-5"><Icon className={done ? "h-4 w-4 text-emerald-600" : active ? "h-4 w-4 animate-pulse text-primary" : "h-4 w-4 text-muted-foreground"} /><span className="text-sm font-medium">{labels[status]}</span></CardContent></Card>;
}

function ReportCard({ title, value }: { title: string; value: string }) {
  const { t } = useI18n();
  return <Card><CardHeader><CardTitle className="text-sm">{title}</CardTitle></CardHeader><CardContent><p className="whitespace-pre-wrap text-sm leading-6 text-muted-foreground">{value || t("common.noData")}</p></CardContent></Card>;
}
