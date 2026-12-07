import { LoadingState } from "@/components/ui/states";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import { useMethodLabel, useSeverityLabel } from "@/pages/security-vuln";
import "@/i18n/pages/security-integrity";

type JsonRecord = Record<string, unknown>;

interface IntegrityReport { reinstalled?: boolean;
  snapshot: { files: Record<string, string>; modified: string[]; services: string[]; cron: Array<{ source: string; line: string }>; rcLocal: Array<{ source: string; line: string }>; preload: string[]; processes: Array<{ pid: string; user?: string; exe: string; command?: string; reason: string }> };
  baselineAt?: string; baselineCreated: boolean; note: string;
  changes: Array<{ kind: string; change: string; item: string }>;
  packageUpdated: string[];
  findings: Array<{ key: string; severity: string; method: string; title: string; detail: string }>;
}

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

const severityVariant = (value: string): "danger" | "warning" | "outline" => value === "critical" || value === "high" ? "danger" : value === "medium" ? "warning" : "outline";

/** File integrity, startup items, scheduled tasks and suspicious processes for one host. */
export function IntegrityCard({ hostId, tick, onCheck, onAccept }: { hostId: string; tick: number; onCheck: () => void; onAccept: () => void }) {
  const { t } = useI18n();
  const methodLabel = useMethodLabel();
  const severityLabel = useSeverityLabel();
  const report = useV8Query((signal) => v8Api.getSecurityReport(hostId, "integrity", { signal }).then((value) => { const item = record(value); return { report: item.report as IntegrityReport | null, createdAt: String(item.createdAt || "") }; }), [hostId], { passSignal: true, refresh: tick, dedupKey: `security-integrity:${hostId}` });
  const data = report.data?.report;
  const changeLabel = (change: string) => ({ added: t("securityIntegrity.added"), removed: t("securityIntegrity.removed"), changed: t("securityIntegrity.changed") } as Record<string, string>)[change] || change;
  const kindLabel = (kind: string) => ({ file: t("securityIntegrity.file"), service: t("securityIntegrity.service"), cron: t("securityIntegrity.cron"), rc: "rc.local" } as Record<string, string>)[kind] || kind;
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{t("securityIntegrity.fileIntegrityAndProcesses")}</CardTitle><CardDescription>{t("securityIntegrity.keyFilesSystemCommands")}</CardDescription></CardHeader>
      <CardContent className="space-y-3 text-sm">
        {report.loading && !data ? <LoadingState className="py-4" /> : data ? <>
          <p className="text-xs text-muted-foreground">{t("securityIntegrity.collected")} {formatTimestamp(report.data?.createdAt)} · {t("securityIntegrity.baseline")} {formatTimestamp(data.baselineAt)} · {data.note}</p>
          <div className="flex flex-wrap gap-1.5 text-xs">
            <Badge variant="outline">{t("securityIntegrity.files", { n: Object.keys(data.snapshot.files).length })}</Badge>
            <Badge variant="outline">{t("securityIntegrity.services", { n: data.snapshot.services.length })}</Badge>
            <Badge variant="outline">{t("securityIntegrity.cronEntries", { n: data.snapshot.cron.length })}</Badge>
            <Badge variant={data.changes.length ? "warning" : "outline"}>{data.baselineCreated ? t("securityIntegrity.baselineCreatedNow") : t("securityIntegrity.changesSinceBaseline", { n: data.changes.length })}</Badge>
            {data.packageUpdated.length ? <Badge variant="outline">{t("securityIntegrity.updatedByPackages", { n: data.packageUpdated.length })}</Badge> : null}
          </div>
          {data.findings.length ? <ul className="max-h-72 space-y-1 overflow-y-auto text-xs">{data.findings.map((item) => <li key={item.key} className="rounded-lg border p-2"><Badge variant={severityVariant(item.severity)}>{severityLabel(item.severity)}</Badge> <Badge variant="outline">{methodLabel(item.method)}</Badge> {item.title}<span className="block break-all text-muted-foreground">{item.detail}</span></li>)}</ul> : <p className="text-xs text-success">{t("securityIntegrity.matchesTheBaselineNo")}</p>}
          {data.changes.length ? <details className="text-xs"><summary className="cursor-pointer text-primary">{t("securityIntegrity.allChanges", { n: data.changes.length })}</summary><div className="mt-1 max-h-48 space-y-0.5 overflow-y-auto font-mono">{data.changes.map((item, index) => <div key={index} className="break-all">[{kindLabel(item.kind)} · {changeLabel(item.change)}] {item.item}</div>)}</div></details> : null}
          {data.snapshot.cron.length ? <details className="text-xs"><summary className="cursor-pointer text-primary">{t("securityIntegrity.scheduledTasks", { n: data.snapshot.cron.length })}</summary><div className="mt-1 max-h-48 space-y-0.5 overflow-y-auto font-mono">{data.snapshot.cron.map((item, index) => <div key={index} className="break-all"><span className="text-muted-foreground">{item.source}</span> {item.line}</div>)}</div></details> : null}
          <details className="text-xs"><summary className="cursor-pointer text-primary">{t("securityIntegrity.startupServices", { n: data.snapshot.services.length })}</summary><div className="mt-1 max-h-48 overflow-y-auto font-mono">{data.snapshot.services.join("  ")}</div></details>
        </> : report.error ? <p role="alert" className="text-destructive">{t("securityIntegrity.theResultCouldNot")}</p> : <p className="text-muted-foreground">{t("securityIntegrity.noResultsYetThe")}</p>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={onCheck}>{t("securityIntegrity.checkIntegrity")}</Button>
          {data && (data.changes.length || data.reinstalled) ? <Button size="sm" variant="ghost" onClick={onAccept}>{t("securityIntegrity.acceptCurrentStateAs")}</Button> : null}
        </div>
      </CardContent>
    </Card>
  );
}
