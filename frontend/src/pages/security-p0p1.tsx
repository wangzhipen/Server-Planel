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
import { useI18n } from "@/i18n";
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
  const { tx, t, language } = useI18n();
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

  // Secret & Credential Hygiene
  const realHostIds = useMemo(() => hostIds.filter((id) => id && id !== "panel"), [hostIds]);
  const [hygieneHostId, setHygieneHostId] = useState(() => realHostIds[0] || "");
  const effectiveHostId = hygieneHostId || realHostIds[0] || "";
  const [hygieneBusy, setHygieneBusy] = useState(false);
  const [hygieneReport, setHygieneReport] = useState<SecretHygieneReport | null>(null);

  async function runSurfaceScan() {
    const clean = target.trim();
    if (!clean) {
      toast(tx("请输入公网 IP 或域名", "Enter a public IP or domain"));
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
        throw new Error(res.message || tx("外部视角体检失败", "External surface scan failed"));
      }
      setSurfaceReport(res.report);
      setSurfaceMarkdown(res.markdown || "");
      toast(tx("外部攻击面体检完成", "External surface scan complete"));
    } catch (err) {
      toast(tx("外部视角体检失败", "External surface scan failed"), errorMessage(err, t));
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
      toast(tx("请输入要封禁的 IP 或 CIDR", "Enter an IP or CIDR to ban"));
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
        throw new Error(res.message || tx("全舰队封禁失败", "Fleet ban failed"));
      }
      setBanIP("");
      setBanReason("");
      setBanTick((v) => v + 1);
      toast(
        tx("已下发全舰队封禁", "Fleet-wide ban dispatched"),
        res.ban
          ? tx("成功 {ok} 台，失败 {fail} 台", "{ok} hosts applied, {fail} failed", {
              ok: res.ban.appliedHosts,
              fail: res.ban.failedHosts,
            })
          : undefined
      );
    } catch (err) {
      toast(tx("全舰队封禁失败", "Fleet ban failed"), errorMessage(err, t));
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
        throw new Error(res.message || tx("全局解封失败", "Failed to lift fleet ban"));
      }
      setBanTick((v) => v + 1);
      toast(tx("已触发全局解封", "Fleet ban lifted"));
    } catch (err) {
      toast(tx("全局解封失败", "Failed to lift fleet ban"), errorMessage(err, t));
    } finally {
      setLiftingId("");
    }
  }

  async function runSecretHygiene() {
    if (!effectiveHostId) {
      toast(tx("请先选择一台托管主机", "Select a managed host first"));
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
        throw new Error(res.message || tx("敏感凭据巡检失败", "Secret hygiene scan failed"));
      }
      setHygieneReport(res.report);
      toast(tx("敏感凭据卫生巡检完成", "Secret hygiene scan complete"));
    } catch (err) {
      toast(tx("敏感凭据巡检失败", "Secret hygiene scan failed"), errorMessage(err, t));
    } finally {
      setHygieneBusy(false);
    }
  }

  const k8sData = k8sQuery.data;
  const bans = bansQuery.data?.bans || [];

  return (
    <div className="space-y-4">
      <NavTabs label={tx("高级安全能力", "Advanced security")} className="gap-1 border-b pb-1">
        <NavTab active={subTab === "surface"} onClick={() => setSubTab("surface")} className="h-auto px-3 py-1.5 text-sm">
          <Globe className="mr-1.5 h-4 w-4" />
          {tx("外部视角体检", "External surface")}
        </NavTab>
        <NavTab active={subTab === "k8s"} onClick={() => setSubTab("k8s")} className="h-auto px-3 py-1.5 text-sm">
          <ShieldAlert className="mr-1.5 h-4 w-4" />
          {tx("K8s 安全态势", "K8s posture")}
        </NavTab>
        <NavTab active={subTab === "fleetban"} onClick={() => setSubTab("fleetban")} className="h-auto px-3 py-1.5 text-sm">
          <Ban className="mr-1.5 h-4 w-4" />
          {tx("全舰队联动封禁", "Fleet-wide ban")}
        </NavTab>
        <NavTab active={subTab === "hygiene"} onClick={() => setSubTab("hygiene")} className="h-auto px-3 py-1.5 text-sm">
          <KeyRound className="mr-1.5 h-4 w-4" />
          {tx("凭据卫生巡检", "Secret hygiene")}
        </NavTab>
      </NavTabs>

      {subTab === "surface" ? (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">{tx("外部攻击面体检（O5）", "External Attack Surface Scan (O5)")}</CardTitle>
            <CardDescription>
              {tx(
                "从外部视角探测目标公网 IP/域名的高危端口暴露（2375/3306/5432/6379/6443/9200/27017 等）、TLS 证书状态与敏感路径泄露。",
                "Probe a public IP or domain from the outside for high-risk open ports, TLS certificate health, and exposed sensitive web paths."
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex flex-wrap items-center gap-3">
              <Input
                value={target}
                onChange={(e) => setTarget(e.target.value)}
                placeholder={tx("例如：example.com 或 203.0.113.10", "e.g. example.com or 203.0.113.10")}
                className="max-w-sm"
              />
              <label className="flex items-center gap-2 text-sm text-muted-foreground">
                <Checkbox checked={checkWebPaths} onChange={(e) => setCheckWebPaths(e.target.checked)} />
                {tx("检测敏感路径（/.git/HEAD、/.env、/metrics 等）", "Probe sensitive paths (/.git/HEAD, /.env, /metrics)")}
              </label>
              <Button onClick={runSurfaceScan} disabled={surfaceBusy}>
                {surfaceBusy ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Globe className="mr-1.5 h-4 w-4" />}
                {tx("开始体检", "Run scan")}
              </Button>
              {surfaceMarkdown ? (
                <Button variant="outline" onClick={downloadMarkdown}>
                  <Download className="mr-1.5 h-4 w-4" />
                  {tx("下载合规报告 (.md)", "Download report (.md)")}
                </Button>
              ) : null}
            </div>

            {surfaceReport ? (
              <div className="space-y-4 pt-2">
                <div className="grid gap-3 md:grid-cols-3">
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{tx("外部安全评分", "External score")}</div>
                    <div className={cn("mt-1 text-3xl font-semibold tabular-nums", scoreColor(surfaceReport.score))}>
                      {surfaceReport.score} <span className="text-sm font-normal text-muted-foreground">/ 100</span>
                    </div>
                  </div>
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{tx("高危暴露项", "High-risk findings")}</div>
                    <div className="mt-1 text-3xl font-semibold tabular-nums">{surfaceReport.highRiskCount}</div>
                  </div>
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{tx("TLS 证书状态", "TLS certificate")}</div>
                    <div className="mt-1 text-sm">
                      {!surfaceReport.tls.checked ? (
                        <span className="text-muted-foreground">{tx("未开放 443 或未检测", "443 closed / not checked")}</span>
                      ) : surfaceReport.tls.valid ? (
                        <span className="flex items-center gap-1 text-success">
                          <ShieldCheck className="h-4 w-4" />
                          {tx("有效 · 剩余 {d} 天（{v}）", "Valid · {d}d left ({v})", {
                            d: surfaceReport.tls.daysLeft ?? 0,
                            v: surfaceReport.tls.version || "TLS",
                          })}
                        </span>
                      ) : (
                        <span className="text-destructive">{surfaceReport.tls.error || tx("证书无效或已过期", "Invalid or expired")}</span>
                      )}
                    </div>
                  </div>
                </div>

                <div>
                  <h4 className="mb-2 text-sm font-medium">{tx("开放端口检测结果", "Open port findings")}</h4>
                  <div className="divide-y rounded-lg border">
                    {surfaceReport.ports.filter((p) => p.open).length === 0 ? (
                      <div className="p-3 text-sm text-muted-foreground">{tx("未探测到开放的高危或常见端口。", "No scanned ports responded as open.")}</div>
                    ) : (
                      surfaceReport.ports
                        .filter((p) => p.open)
                        .map((p) => (
                          <div key={p.port} className="flex flex-wrap items-center justify-between gap-2 p-3 text-sm">
                            <div className="flex items-center gap-2">
                              <span className="font-mono font-medium">:{p.port}</span>
                              <span>{p.service}</span>
                              <Badge variant={sevBadge(p.severity)}>{p.severity}</Badge>
                            </div>
                            <span className="text-xs text-muted-foreground">{isEn ? p.noteEn : p.noteZh}</span>
                          </div>
                        ))
                    )}
                  </div>
                </div>

                {surfaceReport.sensitivePaths && surfaceReport.sensitivePaths.length > 0 ? (
                  <div>
                    <h4 className="mb-2 text-sm font-medium">{tx("敏感 Web 路径探测", "Sensitive web path probes")}</h4>
                    <div className="divide-y rounded-lg border">
                      {surfaceReport.sensitivePaths.map((sp) => (
                        <div key={sp.path} className="flex flex-wrap items-center justify-between gap-2 p-3 text-sm">
                          <div className="flex items-center gap-2">
                            <span className="font-mono">{sp.path}</span>
                            <Badge variant={sp.exposed ? "danger" : "secondary"}>
                              {sp.exposed ? tx("已暴露 ({c})", "Exposed ({c})", { c: sp.statusCode }) : `HTTP ${sp.statusCode || "-"}`}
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
              <CardTitle className="text-base">{tx("Kubernetes 集群统一安全态势", "Unified Kubernetes Security Posture")}</CardTitle>
              <CardDescription>
                {tx("汇总所有可访问集群的镜像高危漏洞、敏感外部配置漂移与 NotReady 异常节点。", "Aggregates Critical/High image CVEs, sensitive external drifts, and NotReady nodes across clusters.")}
              </CardDescription>
            </div>
            <Button variant="outline" size="sm" onClick={() => setK8sTick((v) => v + 1)}>
              <RefreshCw className="mr-1.5 h-4 w-4" />
              {tx("刷新", "Refresh")}
            </Button>
          </CardHeader>
          <CardContent className="space-y-4">
            {k8sQuery.loading && !k8sData ? (
              <div className="py-8 text-center">
                <Loader2 className="mx-auto h-5 w-5 animate-spin" />
              </div>
            ) : (
              <>
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{tx("严重漏洞 (Critical)", "Critical CVEs")}</div>
                    <div className="mt-1 text-2xl font-semibold tabular-nums text-destructive">{k8sData?.criticalCves ?? 0}</div>
                  </div>
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{tx("高危漏洞 (High)", "High CVEs")}</div>
                    <div className="mt-1 text-2xl font-semibold tabular-nums text-warning">{k8sData?.highCves ?? 0}</div>
                  </div>
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{tx("高危外部漂移", "External drifts")}</div>
                    <div className="mt-1 text-2xl font-semibold tabular-nums">{k8sData?.externalDrifts ?? 0}</div>
                  </div>
                  <div className="rounded-lg border p-3">
                    <div className="text-xs text-muted-foreground">{tx("NotReady 节点", "NotReady nodes")}</div>
                    <div className="mt-1 text-2xl font-semibold tabular-nums">{k8sData?.notReadyNodes ?? 0}</div>
                  </div>
                </div>

                <div className="divide-y rounded-lg border">
                  {!k8sData?.clusters?.length ? (
                    <div className="p-4 text-sm text-muted-foreground">
                      {tx("当前未接入 Kubernetes 集群，接入后将自动汇总各集群安全态势。", "No Kubernetes clusters connected yet.")}
                    </div>
                  ) : (
                    k8sData.clusters.map((cl) => (
                      <div key={cl.clusterId} className="flex flex-wrap items-center justify-between gap-2 p-3 text-sm">
                        <div className="flex items-center gap-2">
                          <span className="font-medium">{cl.clusterName || cl.clusterId}</span>
                          <Badge variant="outline">{cl.status || "connected"}</Badge>
                        </div>
                        <div className="flex flex-wrap items-center gap-2 text-xs">
                          <Badge variant={cl.critical > 0 ? "danger" : "secondary"}>Critical: {cl.critical}</Badge>
                          <Badge variant={cl.high > 0 ? "warning" : "secondary"}>High: {cl.high}</Badge>
                          <Badge variant={cl.drifts > 0 ? "warning" : "secondary"}>{tx("漂移", "Drifts")}: {cl.drifts}</Badge>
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
              <CardTitle className="text-base">{tx("全舰队联动封禁（一键拉黑 / 解封）", "Fleet-Wide IP Ban Sync")}</CardTitle>
              <CardDescription>
                {tx("将恶意 IP 或网段同步下发至所有已启用托管主机的防火墙，支持 TTL 有效期与一键全局解封（自动拒绝环回及宽网段防误封）。", "Sync an IP/CIDR ban across all enabled managed hosts with TTL tracking and one-click global unban.")}
              </CardDescription>
            </div>
            <Button variant="outline" size="sm" onClick={() => setBanTick((v) => v + 1)}>
              <RefreshCw className="mr-1.5 h-4 w-4" />
              {tx("刷新", "Refresh")}
            </Button>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="grid gap-3 md:grid-cols-4">
              <Input
                value={banIP}
                onChange={(e) => setBanIP(e.target.value)}
                placeholder={tx("恶意 IP / CIDR，如 198.51.100.7", "IP / CIDR, e.g. 198.51.100.7")}
              />
              <Input
                value={banReason}
                onChange={(e) => setBanReason(e.target.value)}
                placeholder={tx("封禁原因（可选）", "Reason (optional)")}
              />
              <Input
                type="number"
                min={1}
                max={720}
                value={banTTL}
                onChange={(e) => setBanTTL(e.target.value)}
                placeholder={tx("有效期（小时）", "TTL (hours)")}
              />
              <Button variant="destructive" onClick={submitFleetBan} disabled={banBusy}>
                {banBusy ? <Loader2 className="mr-1.5 h-4 w-4 animate-spin" /> : <Ban className="mr-1.5 h-4 w-4" />}
                {tx("全舰队封禁", "Ban across fleet")}
              </Button>
            </div>

            <div className="divide-y rounded-lg border">
              {bans.length === 0 ? (
                <div className="p-4 text-sm text-muted-foreground">{tx("暂无全舰队封禁记录。", "No fleet-wide bans recorded.")}</div>
              ) : (
                bans.map((b) => (
                  <div key={b.id} className="flex flex-wrap items-center justify-between gap-3 p-3 text-sm">
                    <div className="space-y-0.5">
                      <div className="flex items-center gap-2">
                        <span className="font-mono font-medium">{b.ip}</span>
                        <Badge variant={b.status === "active" ? "danger" : "secondary"}>
                          {b.status === "active" ? tx("生效中", "Active") : tx("已解封", "Lifted")}
                        </Badge>
                        <span className="text-xs text-muted-foreground">
                          {tx("成功 {ok} / 失败 {fail}", "{ok} ok / {fail} failed", { ok: b.appliedHosts, fail: b.failedHosts })}
                        </span>
                      </div>
                      <div className="text-xs text-muted-foreground">
                        {b.reason ? `${b.reason} · ` : ""}
                        {tx("到期：{t}", "Expires: {t}", { t: formatTimestamp(b.expiresAt) })}
                      </div>
                    </div>
                    {b.status === "active" ? (
                      <Button variant="outline" size="sm" disabled={liftingId === b.id} onClick={() => liftFleetBan(b.id)}>
                        {liftingId === b.id ? <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" /> : <Unlock className="mr-1.5 h-3.5 w-3.5" />}
                        {tx("全局解封", "Lift ban")}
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
            <CardTitle className="text-base">{tx("敏感凭据与权限卫生巡检", "Secret & Credential Hygiene Scanner")}</CardTitle>
            <CardDescription>
              {tx("只读检查主机上权限过宽的私钥文件（> 600）及全局可读的 .env 文件；仅返回路径与权限元数据，绝不读取或回传任何密钥内容。", "Read-only check for overly permissive private keys (> 600) and world-readable .env files. Returns metadata only and never reads secret values.")}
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
                  <option value="">{tx("暂无可用托管主机", "No managed hosts")}</option>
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
                {tx("开始只读巡检", "Run read-only scan")}
              </Button>
            </div>

            {hygieneReport ? (
              <div className="space-y-2 pt-2">
                <div className="text-xs text-muted-foreground">
                  {tx("主机：{h} · 检查时间：{t}", "Host: {h} · Checked: {t}", {
                    h: hostLabel(hygieneReport.hostId),
                    t: formatTimestamp(hygieneReport.checkedAt),
                  })}
                </div>
                <div className="divide-y rounded-lg border">
                  {hygieneReport.findings.length === 0 ? (
                    <div className="flex items-center gap-2 p-4 text-sm text-success">
                      <CheckCircle2 className="h-4 w-4" />
                      {tx("未发现权限过宽的私钥或全局可读 .env 文件。", "No overly permissive private keys or world-readable .env files found.")}
                    </div>
                  ) : (
                    hygieneReport.findings.map((f) => (
                      <div key={`${f.kind}:${f.path}`} className="flex flex-wrap items-center justify-between gap-2 p-3 text-sm">
                        <div className="flex flex-wrap items-center gap-2">
                          <Badge variant={sevBadge(f.severity)}>{f.kind === "private_key" ? tx("私钥", "Private key") : ".env"}</Badge>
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
