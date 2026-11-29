import { LoadingState } from "@/components/ui/states";
import { useMemo, useState } from "react";
import { Ban, CheckCircle2, Download, Globe, KeyRound, Loader2, RefreshCw, ShieldAlert, ShieldCheck, Unlock } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { NavTab, NavTabs } from "@/components/ui/nav-tabs";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n, translate } from "@/i18n";
import "@/i18n/pages/security-p0p1";
import { statusText } from "@/i18n/status";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";

interface SurfacePortFinding {
  port: number;
  service: string;
  open: boolean;
  severity: string;
  noteZh: string;
  noteEn: string;
}

interface SurfacePathFinding {
  path: string;
  statusCode: number;
  exposed: boolean;
  severity: string;
  noteZh: string;
  noteEn: string;
}

interface SurfaceTLSInfo {
  checked: boolean;
  valid: boolean;
  subject?: string;
  issuer?: string;
  notAfter?: string;
  daysLeft?: number;
  version?: string;
  error?: string;
}

interface ExternalSurfaceReport {
  target: string;
  score: number;
  highRiskCount: number;
  scannedAt: string;
  ports: SurfacePortFinding[];
  tls: SurfaceTLSInfo;
  sensitivePaths: SurfacePathFinding[];
}

interface K8sClusterPosture {
  clusterId: string;
  clusterName: string;
  status: string;
  critical: number;
  high: number;
  drifts: number;
  notReady: number;
}

interface K8sPostureResponse {
  success: boolean;
  clusters: K8sClusterPosture[];
  criticalCves: number;
  highCves: number;
  externalDrifts: number;
  notReadyNodes: number;
}

interface FleetBanRecord {
  id: string;
  ip: string;
  reason?: string;
  ttlHours: number;
  status: string;
  appliedHosts: number;
  failedHosts: number;
  createdBy: string;
  createdAt: string;
  expiresAt: string;
}

interface SecretHygieneFinding {
  path: string;
  mode: string;
  kind: string;
  severity: string;
  noteZh: string;
  noteEn: string;
}

interface SecretHygieneReport {
  hostId: string;
  checkedAt: string;
  findings: SecretHygieneFinding[];
}

function sevBadge(sev: string): "danger" | "warning" | "outline" | "secondary" {
  if (sev === "critical" || sev === "high") return "danger";
  if (sev === "medium") return "warning";
  if (sev === "low") return "outline";
  return "secondary";
}

function scoreColor(score: number) {
  if (score >= 90) return "text-success";
  if (score >= 70) return "text-warning";
  return "text-destructive";
}

export function SecurityP0P1Section({
  hostIds,
  hostLabel,
}: {
  hostIds: string[];
  hostLabel: (id: string) => string;
}) {
  const { t, language } = useI18n();
  const isEn = language === "en-US";
  const { toast } = useToast();
  const [subTab, setSubTab] = useState<"surface" | "k8s" | "fleetban" | "hygiene">("surface");

  // O5 External Attack Surface
  const [target, setTarget] = useState("");
  const [checkWebPaths, setCheckWebPaths] = useState(true);
  const [surfaceBusy, setSurfaceBusy] = useState(false);
  const [surfaceReport, setSurfaceReport] = useState<ExternalSurfaceReport | null>(null);
  const [surfaceMarkdown, setSurfaceMarkdown] = useState("");

  // K8s Security Posture
  const [k8sTick, setK8sTick] = useState(0);
  const k8sQuery = useV8Query(
    (signal) => v8Api.call<K8sPostureResponse>("GET", "/api/v8/security/k8s-posture", undefined, { signal }),
    [],
    { passSignal: true, refresh: k8sTick, dedupKey: "security-k8s-posture" }
  );

  // Fleet-Wide IP Ban
  const [banTick, setBanTick] = useState(0);
  const [banIP, setBanIP] = useState("");
  const [banReason, setBanReason] = useState("");
  const [banTTL, setBanTTL] = useState("24");
  const [banBusy, setBanBusy] = useState(false);
  const [liftingId, setLiftingId] = useState("");
  const bansQuery = useV8Query(
    (signal) => v8Api.call<{ success: boolean; bans: FleetBanRecord[] }>("GET", "/api/v8/security/fleet-bans", undefined, { signal }),
    [],
    { passSignal: true, refresh: banTick, dedupKey: "security-fleet-bans" }
  );

  // Secret & Credential Hygiene — prefer the first online host instead of an offline one.
  const realHostIds = useMemo(() => hostIds.filter((id) => id && id !== "panel"), [hostIds]);
  const monQuery = useV8Query(
    (signal) => v8Api.getMonitoringOverview({ signal }),
    [],
    { passSignal: true, dedupKey: "monitoring-overview", cacheTtlMs: 15000 }
  );
  const defaultHygieneHostId = useMemo(() => {
    const hosts = (monQuery.data as { hosts?: Array<{ hostId?: string; online?: boolean; status?: string }> } | undefined)?.hosts || [];
    const onlineSet = new Set(
      hosts.filter((h) => h.online === true || h.status === "online").map((h) => String(h.hostId || ""))
    );
    return realHostIds.find((id) => onlineSet.has(id)) || realHostIds[0] || "";
  }, [monQuery.data, realHostIds]);
  const [hygieneHostId, setHygieneHostId] = useState("");
  const effectiveHostId = hygieneHostId || defaultHygieneHostId;
  const [hygieneBusy, setHygieneBusy] = useState(false);
  const [hygieneReport, setHygieneReport] = useState<SecretHygieneReport | null>(null);

  async function runSurfaceScan() {
    const clean = target.trim();
    if (!clean) {
      toast(translate("security-p0p1.enterAPublicIp"));
      return;
    }
    setSurfaceBusy(true);
    try {
      const res = await v8Api.call<{ success: boolean; report?: ExternalSurfaceReport; markdown?: string; message?: string }>(
        "POST",
        "/api/v8/security/external-surface",
        { target: clean, checkWebPaths }
      );
      if (res.success === false || !res.report) {
        throw new Error(res.message || translate("security-p0p1.externalSurfaceScanFailed"));
      }
      setSurfaceReport(res.report);
      setSurfaceMarkdown(res.markdown || "");
      toast(translate("security-p0p1.externalSurfaceScanComplete"));
    } catch (err) {
      toast(translate("security-p0p1.externalSurfaceScanFailed"), errorMessage(err, t));
    } finally {
      setSurfaceBusy(false);
    }
  }

  function downloadMarkdown() {
    if (!surfaceMarkdown || !surfaceReport) return;
    const blob = new Blob([surfaceMarkdown], { type: "text/markdown;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `security-surface-${surfaceReport.target.replace(/[^A-Za-z0-9._-]/g, "_")}.md`;
    a.click();
    URL.revokeObjectURL(url);
  }

  async function submitFleetBan() {
    const cleanIP = banIP.trim();
    if (!cleanIP) {
      toast(translate("security-p0p1.enterAnIpOr"));
      return;
    }
    const ttl = Math.max(1, Math.min(720, Number(banTTL) || 24));
    setBanBusy(true);
    try {
      const res = await v8Api.call<{ success: boolean; ban?: FleetBanRecord; message?: string }>(
        "POST",
        "/api/v8/security/fleet-bans",
        { ip: cleanIP, reason: banReason.trim(), ttlHours: ttl }
      );
      if (res.success === false) {
        throw new Error(res.message || translate("security-p0p1.fleetBanFailed"));
      }
      setBanIP("");
      setBanReason("");
      setBanTick((v) => v + 1);
      toast(
        translate("security-p0p1.fleetWideBanDispatched"),
        res.ban
          ? translate("security-p0p1.hostsAppliedFailed", {
              ok: res.ban.appliedHosts,
              fail: res.ban.failedHosts,
            })
          : undefined
      );
    } catch (err) {
      toast(translate("security-p0p1.fleetBanFailed"), errorMessage(err, t));
    } finally {
      setBanBusy(false);
    }
  }

  async function liftFleetBan(banId: string) {
    setLiftingId(banId);
    try {
      const res = await v8Api.call<{ success: boolean; message?: string }>(
        "DELETE",
        `/api/v8/security/fleet-bans/${encodeURIComponent(banId)}`
      );
      if (res.success === false) {
        throw new Error(res.message || translate("security-p0p1.failedToLiftFleet"));
      }
      setBanTick((v) => v + 1);
      toast(translate("security-p0p1.fleetBanLifted"));
    } catch (err) {
      toast(translate("security-p0p1.failedToLiftFleet"), errorMessage(err, t));
    } finally {
      setLiftingId("");
    }
  }

  async function runSecretHygiene() {
    if (!effectiveHostId) {
      toast(translate("security-p0p1.selectAManagedHost"));
      return;
    }
    setHygieneBusy(true);
    try {
      const res = await v8Api.call<{ success: boolean; report?: SecretHygieneReport; message?: string }>(
        "POST",
        `/api/v8/security/hosts/${encodeURIComponent(effectiveHostId)}/secret-hygiene`,
        {}
      );
      if (res.success === false || !res.report) {
        throw new Error(res.message || translate("security-p0p1.secretHygieneScanFailed"));
      }
      setHygieneReport(res.report);
      toast(translate("security-p0p1.secretHygieneScanComplete"));
    } catch (err) {
      toast(translate("security-p0p1.secretHygieneScanFailed"), errorMessage(err, t));
    } finally {
      setHygieneBusy(false);
    }
  }

  const k8sData = k8sQuery.data;
  const bans = bansQuery.data?.bans || [];

  return (
    <div className="space-y-4">
      <NavTabs label={translate("security-p0p1.advancedSecurity")} className="gap-1 border-b pb-1">
        <NavTab active={subTab === "surface"} onClick={() => setSubTab("surface")} className="h-auto px-3 py-1.5 text-sm">
          <Globe className="mr-1.5 h-4 w-4" />
          {translate("security-p0p1.externalSurface")}
        </NavTab>
        <NavTab active={subTab === "k8s"} onClick={() => setSubTab("k8s")} className="h-auto px-3 py-1.5 text-sm">
          <ShieldAlert className="mr-1.5 h-4 w-4" />
          {translate("security-p0p1.k8sPosture")}
        </NavTab>
        <NavTab active={subTab === "fleetban"} onClick={() => setSubTab("fleetban")} className="h-auto px-3 py-1.5 text-sm">
          <Ban className="mr-1.5 h-4 w-4" />
          {translate("security-p0p1.fleetWideBan")}
        </NavTab>
        <NavTab active={subTab === "hygiene"} onClick={() => setSubTab("hygiene")} className="h-auto px-3 py-1.5 text-sm">
          <KeyRound className="mr-1.5 h-4 w-4" />
          {translate("security-p0p1.secretHygiene")}
        </NavTab>
      </NavTabs>

      {subTab === "surface" ? (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">{translate("security-p0p1.externalAttackSurfaceScan")}</CardTitle>
            <CardDescription>
              {translate("security-p0p1.probeAPublicIp")}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex flex-wrap items-center gap-3">
              <Input
                value={target}
                onChange={(e) => setTarget(e.target.value)}
                placeholder={translate("security-p0p1.eGExampleCom")}
                className="max-w-sm"
              />
              <label className="flex items-center gap-2 text-sm text-muted-foreground">
                <Checkbox checked={checkWebPaths} onChange={(e) => setCheckWebPaths(e.target.checked)} />
                {translate("security-p0p1.probeSensitivePathsGit")}
              </label>
              <Button onClick={runSurfaceScan} disabled={surfaceBusy}>
                {surfaceBusy ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Globe className="mr-1.5 h-4 w-4" />}
                {translate("security-p0p1.runScan")}
              </Button>
              {surfaceMarkdown ? (
                <Button variant="outline" onClick={downloadMarkdown}>
                  <Download className="mr-1.5 h-4 w-4" />
                  {translate("security-p0p1.downloadReportMd")}
                </Button>
              ) : null}
            </div>

            {surfaceReport ? (
              <div className="space-y-4 pt-2">
                <div className="grid gap-3 md:grid-cols-3">
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{translate("security-p0p1.externalScore")}</div>
                    <div className={cn("mt-1 text-3xl font-semibold tabular-nums", scoreColor(surfaceReport.score))}>
                      {surfaceReport.score} <span className="text-sm font-normal text-muted-foreground">/ 100</span>
                    </div>
                  </div>
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{translate("security-p0p1.highRiskFindings")}</div>
                    <div className="mt-1 text-3xl font-semibold tabular-nums">{surfaceReport.highRiskCount}</div>
                  </div>
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{translate("security-p0p1.tlsCertificate")}</div>
                    <div className="mt-1 text-sm">
                      {!surfaceReport.tls.checked ? (
                        <span className="text-muted-foreground">{translate("security-p0p1.n443ClosedNotChecked")}</span>
                      ) : surfaceReport.tls.valid ? (
                        <span className="flex items-center gap-1 text-success">
                          <ShieldCheck className="h-4 w-4" />
                          {translate("security-p0p1.validDLeft", {
                            d: surfaceReport.tls.daysLeft ?? 0,
                            v: surfaceReport.tls.version || "TLS",
                          })}
                        </span>
                      ) : (
                        <span className="text-destructive">{surfaceReport.tls.error || translate("security-p0p1.invalidOrExpired")}</span>
                      )}
                    </div>
                  </div>
                </div>

                <div>
                  <h4 className="mb-2 text-sm font-medium">{translate("security-p0p1.openPortFindings")}</h4>
                  <div className="divide-y rounded-lg border">
                    {surfaceReport.ports.filter((p) => p.open).length === 0 ? (
                      <div className="p-3 text-sm text-muted-foreground">{translate("security-p0p1.noScannedPortsResponded")}</div>
                    ) : (
                      surfaceReport.ports
                        .filter((p) => p.open)
                        .map((p) => (
                          <div key={p.port} className="flex flex-wrap items-center justify-between gap-2 p-3 text-sm">
                            <div className="flex items-center gap-2">
                              <span className="font-mono font-medium">:{p.port}</span>
                              <span>{p.service}</span>
                              <Badge variant={sevBadge(p.severity)}>{statusText(p.severity, t)}</Badge>
                            </div>
                            <span className="text-xs text-muted-foreground">{isEn ? p.noteEn : p.noteZh}</span>
                          </div>
                        ))
                    )}
                  </div>
                </div>

                {surfaceReport.sensitivePaths && surfaceReport.sensitivePaths.length > 0 ? (
                  <div>
                    <h4 className="mb-2 text-sm font-medium">{translate("security-p0p1.sensitiveWebPathProbes")}</h4>
                    <div className="divide-y rounded-lg border">
                      {surfaceReport.sensitivePaths.map((sp) => (
                        <div key={sp.path} className="flex flex-wrap items-center justify-between gap-2 p-3 text-sm">
                          <div className="flex items-center gap-2">
                            <span className="font-mono">{sp.path}</span>
                            <Badge variant={sp.exposed ? "danger" : "secondary"}>
                              {sp.exposed ? translate("security-p0p1.exposed", { c: sp.statusCode }) : `HTTP ${sp.statusCode || "-"}`}
                            </Badge>
                          </div>
                          <span className="text-xs text-muted-foreground">{isEn ? sp.noteEn : sp.noteZh}</span>
                        </div>
                      ))}
                    </div>
                  </div>
                ) : null}
              </div>
            ) : null}
          </CardContent>
        </Card>
      ) : subTab === "k8s" ? (
        <Card>
          <CardHeader className="flex flex-row items-center justify-between">
            <div>
              <CardTitle className="text-base">{translate("security-p0p1.unifiedKubernetesSecurityPosture")}</CardTitle>
              <CardDescription>
                {translate("security-p0p1.aggregatesCriticalHighImage")}
              </CardDescription>
            </div>
            <Button variant="outline" size="sm" onClick={() => setK8sTick((v) => v + 1)}>
              <RefreshCw className="mr-1.5 h-4 w-4" />
              {translate("security-p0p1.refresh")}
            </Button>
          </CardHeader>
          <CardContent className="space-y-4">
            {k8sQuery.loading && !k8sData ? (
              <div className="py-8 text-center">
                <LoadingState className="py-4" />
              </div>
            ) : (
              <>
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{translate("security-p0p1.criticalCves")}</div>
                    <div className="mt-1 text-2xl font-semibold tabular-nums text-destructive">{k8sData?.criticalCves ?? 0}</div>
                  </div>
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{translate("security-p0p1.highCves")}</div>
                    <div className="mt-1 text-2xl font-semibold tabular-nums text-warning">{k8sData?.highCves ?? 0}</div>
                  </div>
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{translate("security-p0p1.externalDrifts")}</div>
                    <div className="mt-1 text-2xl font-semibold tabular-nums">{k8sData?.externalDrifts ?? 0}</div>
                  </div>
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{translate("security-p0p1.notreadyNodes")}</div>
                    <div className="mt-1 text-2xl font-semibold tabular-nums">{k8sData?.notReadyNodes ?? 0}</div>
                  </div>
                </div>

                <div className="divide-y rounded-lg border">
                  {!k8sData?.clusters?.length ? (
                    <div className="p-4 text-sm text-muted-foreground">
                      {translate("security-p0p1.noKubernetesClustersConnected")}
                    </div>
                  ) : (
                    k8sData.clusters.map((cl) => (
                      <div key={cl.clusterId} className="flex flex-wrap items-center justify-between gap-2 p-3 text-sm">
                        <div className="flex items-center gap-2">
                          <span className="font-medium">{cl.clusterName || cl.clusterId}</span>
                          <Badge variant="outline">{statusText(cl.status || "connected", t)}</Badge>
                        </div>
                        <div className="flex flex-wrap items-center gap-2 text-xs">
                          <Badge variant={cl.critical > 0 ? "danger" : "secondary"}>Critical: {cl.critical}</Badge>
                          <Badge variant={cl.high > 0 ? "warning" : "secondary"}>High: {cl.high}</Badge>
                          <Badge variant={cl.drifts > 0 ? "warning" : "secondary"}>{translate("security-p0p1.drifts")}: {cl.drifts}</Badge>
                          <Badge variant={cl.notReady > 0 ? "danger" : "secondary"}>NotReady: {cl.notReady}</Badge>
                        </div>
                      </div>
                    ))
                  )}
                </div>
              </>
            )}
          </CardContent>
        </Card>
      ) : subTab === "fleetban" ? (
        <Card>
          <CardHeader className="flex flex-row items-center justify-between">
            <div>
              <CardTitle className="text-base">{translate("security-p0p1.fleetWideIpBan")}</CardTitle>
              <CardDescription>
                {translate("security-p0p1.syncAnIpCidr")}
              </CardDescription>
            </div>
            <Button variant="outline" size="sm" onClick={() => setBanTick((v) => v + 1)}>
              <RefreshCw className="mr-1.5 h-4 w-4" />
              {translate("security-p0p1.refresh")}
            </Button>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="grid gap-3 md:grid-cols-4">
              <Input
                value={banIP}
                onChange={(e) => setBanIP(e.target.value)}
                placeholder={translate("security-p0p1.ipCidrEG")}
              />
              <Input
                value={banReason}
                onChange={(e) => setBanReason(e.target.value)}
                placeholder={translate("security-p0p1.reasonOptional")}
              />
              <Input
                type="number"
                min={1}
                max={720}
                value={banTTL}
                onChange={(e) => setBanTTL(e.target.value)}
                placeholder={translate("security-p0p1.ttlHours")}
              />
              <Button variant="destructive" onClick={submitFleetBan} disabled={banBusy}>
                {banBusy ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Ban className="mr-1.5 h-4 w-4" />}
                {translate("security-p0p1.banAcrossFleet")}
              </Button>
            </div>

            <div className="divide-y rounded-lg border">
              {bans.length === 0 ? (
                <div className="p-4 text-sm text-muted-foreground">{translate("security-p0p1.noFleetWideBans")}</div>
              ) : (
                bans.map((b) => (
                  <div key={b.id} className="flex flex-wrap items-center justify-between gap-3 p-3 text-sm">
                    <div className="space-y-0.5">
                      <div className="flex items-center gap-2">
                        <span className="font-mono font-medium">{b.ip}</span>
                        <Badge variant={b.status === "active" ? "danger" : "secondary"}>
                          {b.status === "active" ? translate("security-p0p1.active") : translate("security-p0p1.lifted")}
                        </Badge>
                        <span className="text-xs text-muted-foreground">
                          {translate("security-p0p1.okFailed", { ok: b.appliedHosts, fail: b.failedHosts })}
                        </span>
                      </div>
                      <div className="text-xs text-muted-foreground">
                        {b.reason ? `${b.reason} · ` : ""}
                        {translate("security-p0p1.expires", { t: formatTimestamp(b.expiresAt) })}
                      </div>
                    </div>
                    {b.status === "active" ? (
                      <Button variant="outline" size="sm" disabled={liftingId === b.id} onClick={() => liftFleetBan(b.id)}>
                        {liftingId === b.id ? <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" /> : <Unlock className="mr-1.5 h-3.5 w-3.5" />}
                        {translate("security-p0p1.liftBan")}
                      </Button>
                    ) : null}
                  </div>
                ))
              )}
            </div>
          </CardContent>
        </Card>
      ) : (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">{translate("security-p0p1.secretCredentialHygieneScanner")}</CardTitle>
            <CardDescription>
              {translate("security-p0p1.readOnlyCheckFor")}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex flex-wrap items-center gap-3">
              <Select
                value={effectiveHostId}
                onChange={(e) => setHygieneHostId(e.target.value)}
                className="w-64"
              >
                {realHostIds.length === 0 ? (
                  <option value="">{translate("security-p0p1.noManagedHosts")}</option>
                ) : (
                  realHostIds.map((id) => (
                    <option key={id} value={id}>
                      {hostLabel(id)}
                    </option>
                  ))
                )}
              </Select>
              <Button onClick={runSecretHygiene} disabled={hygieneBusy || !effectiveHostId}>
                {hygieneBusy ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <KeyRound className="mr-1.5 h-4 w-4" />}
                {translate("security-p0p1.runReadOnlyScan")}
              </Button>
            </div>

            {hygieneReport ? (
              <div className="space-y-2 pt-2">
                <div className="text-xs text-muted-foreground">
                  {translate("security-p0p1.hostChecked", {
                    h: hostLabel(hygieneReport.hostId),
                    t: formatTimestamp(hygieneReport.checkedAt),
                  })}
                </div>
                <div className="divide-y rounded-lg border">
                  {hygieneReport.findings.length === 0 ? (
                    <div className="flex items-center gap-2 p-4 text-sm text-success">
                      <CheckCircle2 className="h-4 w-4" />
                      {translate("security-p0p1.noOverlyPermissivePrivate")}
                    </div>
                  ) : (
                    hygieneReport.findings.map((f) => (
                      <div key={`${f.kind}:${f.path}`} className="flex flex-wrap items-center justify-between gap-2 p-3 text-sm">
                        <div className="flex flex-wrap items-center gap-2">
                          <Badge variant={sevBadge(f.severity)}>{f.kind === "private_key" ? translate("security-p0p1.privateKey") : ".env"}</Badge>
                          <span className="font-mono text-xs">{f.path}</span>
                          <Badge variant="outline" className="font-mono">mode {f.mode}</Badge>
                        </div>
                        <span className="text-xs text-muted-foreground">{isEn ? f.noteEn : f.noteZh}</span>
                      </div>
                    ))
                  )}
                </div>
              </div>
            ) : null}
          </CardContent>
        </Card>
      )}
    </div>
  );
}
