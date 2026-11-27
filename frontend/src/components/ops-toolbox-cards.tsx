import { useState } from "react";
import {
  Activity,
  Container,
  Copy,
  Database,
  Download,
  FileCode2,
  HardDrive,
  Network,
  Terminal,
} from "lucide-react";

import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { pickLanguage, useI18n, translate } from "@/i18n";
import "@/i18n/pages/ops-toolbox-cards";

type ToolTab = "capacity" | "network" | "builders" | "guard";

function formatBytes(bytes: number) {
  if (!bytes) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = bytes;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx++;
  }
  return `${value.toFixed(value >= 10 || idx === 0 ? 0 : 1)} ${units[idx]}`;
}

/**
 * Unified Operations Toolbox covering the 16-module enhancements:
 * - Directory disk usage & 7-day capacity exhaustion forecast
 * - Network diagnostics (DNS / TCP / TLS / Ping / Port owner)
 * - Visual systemd unit builder, safe flock/timeout cron wrapper & Docker upgrade planner
 * - High-risk SQL inspector, terminal snippet library & backup monthly reliability report
 */
export function OpsToolboxSection({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [tab, setTab] = useState<ToolTab>("capacity");

  // Capacity & Disk Usage
  const [usagePath, setUsagePath] = useState("/var");
  const [usageReport, setUsageReport] = useState<{ rootPath: string; totalBytes: number; entries: Array<{ path: string; bytes: number; percent: number }> } | null>(null);
  const [forecast, setForecast] = useState<{
    disk: { currentPercent: number; slopePerDay: number; daysUntilFull: number; warning7Days: boolean; summaryZh: string; summaryEn: string };
    memory: { currentPercent: number; slopePerDay: number; daysUntilFull: number; warning7Days: boolean; summaryZh: string; summaryEn: string };
  } | null>(null);
  const [busyCap, setBusyCap] = useState(false);

  // Network Diagnostics
  const [diagKind, setDiagKind] = useState("tls");
  const [diagTarget, setDiagTarget] = useState("example.com");
  const [diagPort, setDiagPort] = useState("443");
  const [diagRes, setDiagRes] = useState<{ ok: boolean; latencyMs: number; summary: string; details?: Record<string, string>; rawOutput?: string } | null>(null);
  const [busyDiag, setBusyDiag] = useState(false);

  // Builders: Systemd & Docker Upgrade
  const [svcName, setSvcName] = useState("my-api");
  const [svcExec, setSvcExec] = useState("/usr/local/bin/my-api");
  const [svcMem, setSvcMem] = useState("512M");
  const [unitPreview, setUnitPreview] = useState<{ unitPath: string; content: string } | null>(null);

  const [dockerContainer, setDockerContainer] = useState("");
  const [dockerTargetImg, setDockerTargetImg] = useState("");
  const [dockerPlan, setDockerPlan] = useState<{ steps: string[]; rollbackCommands: string } | null>(null);

  // Guard: SQL Inspector & Backup Monthly Report & Terminal Snippets
  const [sqlText, setSqlText] = useState("");
  const [sqlReport, setSqlReport] = useState<{ safe: boolean; highestSeverity: string; findings: Array<{ code: string; severity: string; messageZh: string; messageEn: string }> } | null>(null);
  const [snippets, setSnippets] = useState<Array<{ id: string; title: string; category: string; command: string }>>([]);

  const runCapacity = async () => {
    if (!hostId) return;
    setBusyCap(true);
    try {
      const [uRes, fRes] = await Promise.all([
        v8Api.call<{ report: typeof usageReport }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/storage/usage`, { path: usagePath.trim() || "/" }),
        v8Api.call<{ report: typeof forecast }>("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/monitoring/forecast`),
      ]);
      setUsageReport(uRes.report);
      setForecast(fRes.report);
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    } finally {
      setBusyCap(false);
    }
  };

  const runNetworkDiag = async () => {
    if (!hostId) return;
    setBusyDiag(true);
    try {
      const res = await v8Api.call<{ result: typeof diagRes }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/network/diagnose`, {
        kind: diagKind,
        target: diagTarget.trim(),
        port: Number(diagPort) || 0,
      });
      setDiagRes(res.result);
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    } finally {
      setBusyDiag(false);
    }
  };

  const buildUnit = async () => {
    if (!hostId) return;
    try {
      const res = await v8Api.call<{ preview: typeof unitPreview }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/services/unit-preview`, {
        name: svcName.trim(),
        execStart: svcExec.trim(),
        memoryMax: svcMem.trim(),
      });
      setUnitPreview(res.preview);
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    }
  };

  const buildDockerPlan = async () => {
    if (!hostId || !dockerContainer.trim() || !dockerTargetImg.trim()) return;
    try {
      const res = await v8Api.call<{ plan: typeof dockerPlan }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/docker/upgrade-plan`, {
        container: dockerContainer.trim(),
        targetImage: dockerTargetImg.trim(),
      });
      setDockerPlan(res.plan);
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    }
  };

  const inspectSQL = async () => {
    if (!sqlText.trim()) return;
    try {
      const res = await v8Api.call<{ report: typeof sqlReport }>("POST", "/api/v8/database/sql-inspect", { sql: sqlText });
      setSqlReport(res.report);
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    }
  };

  const downloadBackupReport = async () => {
    try {
      const res = await v8Api.call<{ report: { markdown: string } }>("GET", "/api/v8/backups/reliability-report");
      const blob = new Blob([res.report.markdown], { type: "text/markdown;charset=utf-8" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = "backup-reliability-report.md";
      a.click();
      URL.revokeObjectURL(url);
      toast(translate("ops-toolbox-cards.downloadedBackupReliabilityReport"));
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    }
  };

  const loadSnippets = async () => {
    try {
      const res = await v8Api.call<{ snippets: typeof snippets }>("GET", "/api/v8/terminal/snippets");
      setSnippets(res.snippets || []);
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    }
  };

  const copyText = (value: string) => {
    navigator.clipboard?.writeText(value).then(() => toast(translate("ops-toolbox-cards.copiedToClipboard")));
  };

  return (
    <Card>
      <CardContent className="space-y-4 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <Activity className="h-4 w-4 text-primary" />
          <h3 className="font-medium">{translate("ops-toolbox-cards.operationsToolboxForecastNetdiag")}</h3>
          <div className="ml-auto flex flex-wrap gap-1.5">
            <Button size="sm" variant={tab === "capacity" ? "default" : "outline"} onClick={() => setTab("capacity")}>
              <HardDrive className="h-3.5 w-3.5" />
              {translate("ops-toolbox-cards.diskForecast")}
            </Button>
            <Button size="sm" variant={tab === "network" ? "default" : "outline"} onClick={() => setTab("network")}>
              <Network className="h-3.5 w-3.5" />
              {translate("ops-toolbox-cards.netDiag")}
            </Button>
            <Button size="sm" variant={tab === "builders" ? "default" : "outline"} onClick={() => setTab("builders")}>
              <FileCode2 className="h-3.5 w-3.5" />
              {translate("ops-toolbox-cards.unitDocker")}
            </Button>
            <Button size="sm" variant={tab === "guard" ? "default" : "outline"} onClick={() => { setTab("guard"); void loadSnippets(); }}>
              <Database className="h-3.5 w-3.5" />
              {translate("ops-toolbox-cards.sqlSnippets")}
            </Button>
          </div>
        </div>

        {tab === "capacity" && (
          <div className="space-y-3 text-xs">
            <div className="flex flex-wrap items-center gap-2">
              <Input className="h-8 w-52 font-mono text-xs" value={usagePath} onChange={(e) => setUsagePath(e.target.value)} placeholder="/var" />
              <Button size="sm" disabled={!hostId || busyCap} onClick={runCapacity}>
                {busyCap ? translate("ops-toolbox-cards.analyzing") : translate("ops-toolbox-cards.analyzeDisk7dForecast")}
              </Button>
            </div>
            {forecast && (
              <div className="grid gap-2 sm:grid-cols-2">
                {[forecast.disk, forecast.memory].map((m, idx) => (
                  <div key={idx} className="rounded-lg border p-2.5">
                    <div className="flex items-center gap-2">
                      <span className="font-medium">{idx === 0 ? translate("ops-toolbox-cards.diskTrend") : translate("ops-toolbox-cards.memoryTrend")}</span>
                      <Badge variant={m.warning7Days ? "danger" : "success"}>{m.currentPercent}%</Badge>
                      {m.daysUntilFull >= 0 && (
                        <span className="text-muted-foreground">{translate("ops-toolbox-cards.dTo95", { d: m.daysUntilFull })}</span>
                      )}
                    </div>
                    <p className="mt-1 text-muted-foreground">{pickLanguage(m.summaryZh, m.summaryEn)}</p>
                  </div>
                ))}
              </div>
            )}
            {usageReport && (
              usageReport.entries.length > 0 ? (
                <ul className="divide-y rounded-lg border">
                  {usageReport.entries.slice(0, 12).map((entry) => (
                    <li key={entry.path} className="flex items-center gap-2 px-3 py-1.5">
                      <span className="min-w-0 flex-1 truncate font-mono">{entry.path}</span>
                      <span className="num text-muted-foreground">{formatBytes(entry.bytes)}</span>
                      <Badge variant={entry.percent >= 40 ? "warning" : "outline"}>{entry.percent}%</Badge>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="rounded-lg border px-3 py-2.5 text-muted-foreground">
                  {translate("ops-toolbox-cards.noDirEntries")}
                </p>
              )
            )}
          </div>
        )}

        {tab === "network" && (
          <div className="space-y-3 text-xs">
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-5">
              <Select className="h-8 text-xs" value={diagKind} onChange={(e) => setDiagKind(e.target.value)}>
                <option value="tls">{translate("ops-toolbox-cards.diagTls")}</option>
                <option value="dns">{translate("ops-toolbox-cards.diagDns")}</option>
                <option value="tcp">{translate("ops-toolbox-cards.diagTcp")}</option>
                <option value="ping">{translate("ops-toolbox-cards.diagPing")}</option>
                <option value="port_owner">{translate("ops-toolbox-cards.diagPortOwner")}</option>
              </Select>
              <Input className="h-8 text-xs sm:col-span-2" value={diagTarget} onChange={(e) => setDiagTarget(e.target.value)} placeholder="example.com / 1.1.1.1" />
              <Input className="h-8 text-xs" type="number" value={diagPort} onChange={(e) => setDiagPort(e.target.value)} placeholder="443" />
              <Button size="sm" disabled={!hostId || busyDiag} onClick={runNetworkDiag}>
                {busyDiag ? translate("ops-toolbox-cards.probing") : translate("ops-toolbox-cards.runProbe")}
              </Button>
            </div>
            {diagRes && (
              <div className="space-y-1.5 rounded-lg border p-3">
                <div className="flex items-center gap-2">
                  <Badge variant={diagRes.ok ? "success" : "danger"}>{diagRes.ok ? "OK" : "FAIL"}</Badge>
                  <span className="font-medium">{diagRes.summary}</span>
                  <span className="num ml-auto text-muted-foreground">{diagRes.latencyMs}ms</span>
                </div>
                {diagRes.details && Object.keys(diagRes.details).length > 0 && (
                  <div className="flex flex-wrap gap-2 text-muted-foreground">
                    {Object.entries(diagRes.details).map(([k, v]) => (
                      <span key={k} className="font-mono">{k}: {v}</span>
                    ))}
                  </div>
                )}
                {diagRes.rawOutput && (
                  <pre className="max-h-48 overflow-auto rounded bg-muted/50 p-2 font-mono text-micro">{diagRes.rawOutput}</pre>
                )}
              </div>
            )}
          </div>
        )}

        {tab === "builders" && (
          <div className="grid gap-4 text-xs md:grid-cols-2">
            <div className="space-y-2 rounded-lg border p-3">
              <div className="flex items-center gap-1.5 font-medium">
                <FileCode2 className="h-3.5 w-3.5 text-primary" />
                <span>{translate("ops-toolbox-cards.systemdUnitBuilder")}</span>
              </div>
              <Input className="h-8 text-xs" value={svcName} onChange={(e) => setSvcName(e.target.value)} placeholder="my-api" />
              <Input className="h-8 text-xs font-mono" value={svcExec} onChange={(e) => setSvcExec(e.target.value)} placeholder="/usr/local/bin/app" />
              <div className="flex gap-2">
                <Input className="h-8 w-28 text-xs" value={svcMem} onChange={(e) => setSvcMem(e.target.value)} placeholder="512M" />
                <Button size="sm" disabled={!hostId} onClick={buildUnit}>{translate("ops-toolbox-cards.previewUnit")}</Button>
                {unitPreview && <Button size="sm" variant="outline" onClick={() => copyText(unitPreview.content)}><Copy className="h-3 w-3" />{translate("ops-toolbox-cards.copy")}</Button>}
              </div>
              {unitPreview && <pre className="max-h-48 overflow-auto rounded bg-muted/50 p-2 font-mono text-micro">{unitPreview.content}</pre>}
            </div>

            <div className="space-y-2 rounded-lg border p-3">
              <div className="flex items-center gap-1.5 font-medium">
                <Container className="h-3.5 w-3.5 text-primary" />
                <span>{translate("ops-toolbox-cards.dockerUpgradeRollbackPlan")}</span>
              </div>
              <Input className="h-8 text-xs" value={dockerContainer} onChange={(e) => setDockerContainer(e.target.value)} placeholder={translate("ops-toolbox-cards.containerName")} />
              <Input className="h-8 text-xs font-mono" value={dockerTargetImg} onChange={(e) => setDockerTargetImg(e.target.value)} placeholder={translate("ops-toolbox-cards.targetImage")} />
              <Button size="sm" disabled={!hostId || !dockerContainer.trim() || !dockerTargetImg.trim()} onClick={buildDockerPlan}>
                {translate("ops-toolbox-cards.buildUpgradePlan")}
              </Button>
              {dockerPlan && (
                <div className="space-y-1 rounded bg-muted/50 p-2">
                  {dockerPlan.steps.map((s, i) => <p key={i}>{s}</p>)}
                  <pre className="mt-1 overflow-auto font-mono text-micro text-muted-foreground">{dockerPlan.rollbackCommands}</pre>
                </div>
              )}
            </div>
          </div>
        )}

        {tab === "guard" && (
          <div className="space-y-3 text-xs">
            <div className="space-y-2 rounded-lg border p-3">
              <div className="flex items-center justify-between gap-2">
                <span className="font-medium">{translate("ops-toolbox-cards.highRiskSqlPre")}</span>
                <Button size="sm" variant="outline" onClick={downloadBackupReport}>
                  <Download className="h-3.5 w-3.5" />
                  {translate("ops-toolbox-cards.exportBackupReportMd")}
                </Button>
              </div>
              <Textarea rows={3} className="font-mono text-xs" value={sqlText} onChange={(e) => setSqlText(e.target.value)} placeholder={translate("ops-toolbox-cards.sqlPlaceholder")} />
              <Button size="sm" disabled={!sqlText.trim()} onClick={inspectSQL}>{translate("ops-toolbox-cards.inspectSqlRisk")}</Button>
              {sqlReport && (
                <div className="space-y-1 rounded bg-muted/40 p-2">
                  <Badge variant={sqlReport.safe ? "success" : "danger"}>
                    {sqlReport.safe ? translate("ops-toolbox-cards.safe") : translate("ops-toolbox-cards.blockedRiskS", { n: sqlReport.findings.length })}
                  </Badge>
                  {sqlReport.findings.map((f, i) => (
                    <p key={i} className="text-destructive">{pickLanguage(f.messageZh, f.messageEn)}</p>
                  ))}
                </div>
              )}
            </div>

            {snippets.length > 0 && (
              <div className="space-y-1.5 rounded-lg border p-3">
                <div className="flex items-center gap-1.5 font-medium">
                  <Terminal className="h-3.5 w-3.5 text-primary" />
                  <span>{translate("ops-toolbox-cards.opsTerminalSnippetLibrary")}</span>
                </div>
                <ul className="divide-y">
                  {snippets.map((sn) => (
                    <li key={sn.id} className="flex flex-wrap items-center gap-2 py-1.5">
                      <Badge variant="outline">
                        {sn.category === "diagnose"
                          ? translate("ops-toolbox-cards.catDiagnose")
                          : sn.category === "network"
                            ? translate("ops-toolbox-cards.catNetwork")
                            : sn.category === "storage"
                              ? translate("ops-toolbox-cards.catStorage")
                              : sn.category === "service"
                                ? translate("ops-toolbox-cards.catService")
                                : sn.category === "docker"
                                  ? translate("ops-toolbox-cards.catDocker")
                                  : sn.category}
                      </Badge>
                      <span className="font-medium">{sn.title}</span>
                      <code className="min-w-0 flex-1 truncate rounded bg-muted px-1.5 py-0.5 font-mono text-micro">{sn.command}</code>
                      <Button size="sm" variant="ghost" className="h-6 px-2" onClick={() => copyText(sn.command)}>
                        <Copy className="h-3 w-3" />
                      </Button>
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
