import { LoadingState } from "@/components/ui/states";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import "@/i18n/pages/security-vuln";

type JsonRecord = Record<string, unknown>;

interface VulnReport {
  os: string; packageManager: string; kernel: string; latestKernel?: string; rebootRequired: boolean; securityData: boolean; note: string;
  advisories: Array<{ id: string; severity: string; package: string }>;
  updates: Array<{ name: string; current?: string; available: string; repo?: string; security: boolean }>;
  findings: Array<{ key: string; severity: string; method: string; title: string; detail: string }>;
  warnings: string[];
}

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

/** How a finding was detected; nothing here is exploit verification. */
export function useMethodLabel() {
  const { t } = useI18n();
  return (method: string) => ({
    advisory: t("securityVuln.advisoryMatch"), repo: t("securityVuln.securityRepository"), version: t("securityVuln.versionMatch"),
    config: t("securityVuln.configurationCheck"), signature: t("securityVuln.signatureMatch"), log: t("securityVuln.logAnalysis"),
    process: t("securityVuln.processCheck"), baseline: t("securityVuln.baselineComparison"), package: t("securityVuln.packageVerification"), watch: t("securityVuln.realTimeWatch"),
  } as Record<string, string>)[method] || method;
}

/** Localised severity, including distribution advisory levels. */
export function useSeverityLabel() {
  const { t } = useI18n();
  return (value: string) => ({
    critical: t("securityVuln.critical"), high: t("securityVuln.high"), medium: t("securityVuln.medium"), low: t("securityVuln.low"), info: t("securityVuln.info"),
    important: t("securityVuln.important"), moderate: t("securityVuln.moderate"), unknown: t("securityVuln.unrated"),
  } as Record<string, string>)[value] || value;
}

const severityVariant = (value: string): "danger" | "warning" | "outline" => value === "critical" || value === "important" || value === "high" ? "danger" : value === "moderate" || value === "medium" ? "warning" : "outline";

/** Vulnerabilities and security updates for one host. */
export function VulnCard({ hostId, tick, onCheck, onPatch }: { hostId: string; tick: number; onCheck: () => void; onPatch: () => void }) {
  const { t } = useI18n();
  const methodLabel = useMethodLabel();
  const severityLabel = useSeverityLabel();
  const report = useV8Query((signal) => v8Api.getSecurityReport(hostId, "vuln", { signal }).then((value) => { const item = record(value); return { report: item.report as VulnReport | null, createdAt: String(item.createdAt || "") }; }), [hostId], { passSignal: true, refresh: tick, dedupKey: `security-vuln:${hostId}` });
  const data = report.data?.report;
  const advisories = new Map<string, { severity: string; packages: string[] }>();
  for (const item of data?.advisories || []) {
    const entry = advisories.get(item.id) || { severity: item.severity, packages: [] };
    entry.packages.push(item.package);
    advisories.set(item.id, entry);
  }
  const securityUpdates = data?.updates.filter((item) => item.security).length || 0;
  const canPatch = data && (advisories.size > 0 || securityUpdates > 0) && data.packageManager !== "apk";
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{t("securityVuln.vulnerabilitiesAndSecurityUpdates")}</CardTitle><CardDescription>{t("securityVuln.distributionSecurityAdvisoriesMatched")}</CardDescription></CardHeader>
      <CardContent className="space-y-3 text-sm">
        {report.loading && !data ? <LoadingState className="py-4" /> : data ? <>
          <p className="text-xs text-muted-foreground">{t("securityVuln.checked")} {formatTimestamp(report.data?.createdAt)} · {data.note}</p>
          <div className="flex flex-wrap gap-1.5 text-xs">
            <Badge variant="outline">{data.os || "?"}</Badge>
            <Badge variant="outline">{data.packageManager}</Badge>
            <Badge variant="outline">{t("securityVuln.kernel")} {data.kernel}</Badge>
            <Badge variant={advisories.size ? "danger" : "outline"}>{t("securityVuln.advisories", { n: advisories.size })}</Badge>
            <Badge variant="outline">{t("securityVuln.updates", { n: data.updates.length })}{securityUpdates ? ` · ${t("securityVuln.security", { n: securityUpdates })}` : ""}</Badge>
            {!data.securityData ? <Badge variant="warning">{t("securityVuln.noAdvisoryDataFrom")}</Badge> : null}
          </div>
          {data.warnings.map((warning) => <p key={warning} className="text-xs text-warning">{warning}</p>)}
          {data.findings.length ? <ul className="space-y-1 text-xs">{data.findings.map((item) => <li key={item.key} className="rounded-lg border p-2"><Badge variant={severityVariant(item.severity)}>{severityLabel(item.severity)}</Badge> <Badge variant="outline">{methodLabel(item.method)}</Badge> {item.title}<span className="block text-muted-foreground">{item.detail}</span></li>)}</ul> : null}
          {advisories.size ? (
            <details className="text-xs" open={advisories.size <= 8}>
              <summary className="cursor-pointer text-primary">{t("securityVuln.advisoriesDetectedBy", { n: advisories.size, m: methodLabel("advisory") })}</summary>
              <div className="mt-1 max-h-56 space-y-1 overflow-y-auto">
                {[...advisories.entries()].map(([id, item]) => <div key={id} className="flex flex-wrap items-baseline gap-2"><Badge variant={severityVariant(item.severity)}>{severityLabel(item.severity)}</Badge><span className="font-mono">{id}</span><span className="min-w-0 flex-1 break-all text-muted-foreground">{item.packages.join(", ")}</span></div>)}
              </div>
            </details>
          ) : data.securityData && !securityUpdates ? <p className="text-xs text-success">{t("securityVuln.noAdvisoriesApplyTo")}</p> : null}
          {data.updates.length ? <details className="text-xs"><summary className="cursor-pointer text-primary">{t("securityVuln.availableUpdates", { n: data.updates.length })}</summary><div className="mt-1 max-h-48 overflow-y-auto font-mono">{data.updates.slice(0, 300).map((item) => <div key={item.name}>{item.security ? "★ " : ""}{item.name} {item.current ? `${item.current} → ` : ""}{item.available}</div>)}</div></details> : null}
        </> : report.error ? <p role="alert" className="text-destructive">{t("securityVuln.theResultCouldNot")}</p> : <p className="text-muted-foreground">{t("securityVuln.noResultsYet")}</p>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={onCheck}>{t("securityVuln.checkVulnerabilities")}</Button>
          {canPatch ? <Button size="sm" onClick={onPatch}>{t("securityVuln.installSecurityUpdates")}</Button> : null}
        </div>
      </CardContent>
    </Card>
  );
}
