// The panel itself: runtime, logs, releases and upgrade checks.
import { LoadingState } from "@/components/ui/states";
import { appPath } from "@/app/routes";
import { useEffect, useMemo, useRef, useState } from "react";
import { ArchiveRestore, CheckCircle2, Download, Loader2, RefreshCw, Server, Upload } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import "@/i18n/pages/usability-fixes";
import { HeartbeatCard } from "@/pages/system/heartbeat-card";
import { formatDuration, formatTimestamp } from "@/lib/formatters";
import { takePanelLogQuery } from "@/lib/panel-log-link";
import { PanelMigrationCard } from "@/pages/panel-migration";
import { PanelSelfCheckCard } from "@/pages/panel-selfcheck";
import { PanelUpdateCard } from "@/pages/panel-update";
import { field, productVersion, text } from "@/pages/system/shared";
import { PanelHTTPSCard } from "@/pages/system/panel-https";
import { PanelBackupCard } from "@/pages/system/panel-backup";
import { ClientDiagnosticsCard } from "@/pages/system/client-diagnostics";
import { Field } from "@/components/ui/field";

/* ---------------- System ---------------- */

interface SystemSettings { panelName: string; publicUrl: string; portRangeMin: number; portRangeMax: number; updateManifestUrl: string }

interface RuntimeInfo { version?: string; productVersion?: string; commit?: string; schemaVersion?: number; relayEndpoints?: string[]; bind?: string; trustedProxies?: string[]; portRange?: { min: number; max: number }; portMapListenHost?: string }

const systemApi = {
  get: () => v8Api.call<{ success: boolean; system: SystemSettings; runtime: RuntimeInfo }>("GET", "/api/v8/settings/system"),
  save: (system: SystemSettings) => v8Api.call<{ success: boolean; system: SystemSettings; runtime: RuntimeInfo }>("PUT", "/api/v8/settings/system", { system }),
  check: () => v8Api.call<{ success: boolean; result: { status: string; current?: string; latest?: string; notes?: string; url?: string; error?: string } }>("POST", "/api/v8/settings/system/update-check"),
  exportAll: () => v8Api.call<{ success: boolean; document: Record<string, unknown> }>("GET", "/api/v8/settings/export"),
  importAll: (document: unknown, includeSecurity: boolean, dryRun: boolean) => v8Api.call<{ success: boolean; applied: string[] }>("POST", "/api/v8/settings/import", { document, includeSecurity, dryRun }),
};

export function Info({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return <div className="rounded-lg border bg-muted/20 p-3"><p className="text-xs text-muted-foreground">{label}</p><p className={`mt-1 break-all text-sm ${mono ? "font-mono" : ""}`}>{value || "—"}</p></div>;
}

export function SystemSection() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [system, setSystem] = useState<SystemSettings | null>(null);
  const [runtime, setRuntime] = useState<RuntimeInfo>({});
  const [busy, setBusy] = useState("");
  const [update, setUpdate] = useState<Awaited<ReturnType<typeof systemApi.check>>["result"] | null>(null);
  const [includeSecurity, setIncludeSecurity] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);
  useEffect(() => { systemApi.get().then((r) => { setSystem(r.system); setRuntime(r.runtime || {}); }).catch((e) => toast(tx("读取失败", "Load failed"), text(e))); }, []);
  if (!system) return <LoadingState />;
  const set = <K extends keyof SystemSettings>(key: K, value: SystemSettings[K]) => setSystem({ ...system, [key]: value });
  async function act(name: string, action: () => Promise<void>) {
    setBusy(name);
    try { await action(); } catch (e) { toast(tx("操作失败", "Operation failed"), text(e)); } finally { setBusy(""); }
  }
  return (
    <div className="space-y-6">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-3 rounded-lg border p-3 text-sm">
        <span className="min-w-0 flex-1 text-muted-foreground">{tx("首次设置向导：账号安全、面板地址与证书、第一台主机、通知渠道、面板备份。", "First-time setup wizard: account security, panel address and certificate, first host, notifications, panel backup.")}</span>
        <a className="text-primary hover:underline" href={appPath("/setup")}>{tx("打开首次设置向导", "Open the setup wizard")}</a>
      </div>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Server className="h-4 w-4" />{tx("运行信息", "Runtime")}</CardTitle>
          <CardDescription>{tx("由服务器环境配置决定，在此只读显示。", "Set by the server environment; shown read-only.")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <Info label={tx("版本", "Version")} value={productVersion(runtime.productVersion, runtime.version)} />
          <Info label={tx("提交", "Commit")} value={(runtime.commit || "").slice(0, 12)} mono />
          <Info label={tx("数据库结构版本", "Schema version")} value={String(runtime.schemaVersion ?? "")} />
          <Info label={tx("面板监听地址", "Panel listen address")} value={runtime.bind || ""} mono />
          <Info label={tx("Relay 地址（Agent 连接入口）", "Relay endpoints (Agent entry)")} value={(runtime.relayEndpoints || []).join(", ") || tx("未配置（Agent 直连面板）", "Not configured (Agents connect directly)")} mono />
          <Info label={tx("受信任的反向代理", "Trusted proxies")} value={(runtime.trustedProxies || []).join(", ")} mono />
          <Info label={tx("端口映射监听", "Port-mapping listener")} value={`${runtime.portMapListenHost || "0.0.0.0"} : ${runtime.portRange?.min ?? ""}–${runtime.portRange?.max ?? ""}`} mono />
        </CardContent>
      </Card>
      <PanelHTTPSCard />
      <PanelBackupCard />
      <ClientDiagnosticsCard />
      <PanelMigrationCard />
      <PanelUpdateCard />
      <PanelReleaseCard />
      <PanelLogCard />
      <HeartbeatCard />
      <PanelSelfCheckCard />
      <UpgradeCheckCard />
      <Card>
        <CardHeader>
          <CardTitle>{tx("系统设置", "System settings")}</CardTitle>
          <CardDescription>{tx("对外访问地址用于通知消息中的链接和 Agent 安装命令提示。端口映射范围只影响之后新建的映射。", "The public address is used in notification links and Agent install hints. The port range only affects mappings created afterwards.")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <Field label={tx("面板名称", "Panel name")}><Input className={`${field}`} maxLength={40} value={system.panelName} onChange={(e) => set("panelName", e.target.value)} placeholder="Server Panel" /></Field>
          <Field label={tx("对外访问地址", "Public address")}><Input className={`${field}`} type="url" value={system.publicUrl} onChange={(e) => set("publicUrl", e.target.value)} placeholder="https://panel.example.com" /></Field>
          <Field label={tx("端口映射起始端口", "Port-mapping range start")}><Input className={`${field}`} type="number" min={1024} max={65535} value={system.portRangeMin || ""} onChange={(e) => set("portRangeMin", Number(e.target.value))} placeholder={String(runtime.portRange?.min ?? 20000)} /></Field>
          <Field label={tx("端口映射结束端口", "Port-mapping range end")}><Input className={`${field}`} type="number" min={1024} max={65535} value={system.portRangeMax || ""} onChange={(e) => set("portRangeMax", Number(e.target.value))} placeholder={String(runtime.portRange?.max ?? 20999)} /></Field>
          <Field label={tx("更新源（返回 {\"version\":…} 的 HTTPS 地址）", "Update source (HTTPS URL returning {\"version\":…})")} className="md:col-span-2"><Input className={`${field}`} type="url" value={system.updateManifestUrl} onChange={(e) => set("updateManifestUrl", e.target.value)} placeholder="https://example.com/server-panel/latest.json" /></Field>
          <div className="flex flex-wrap gap-2 md:col-span-2">
            <Button disabled={busy !== ""} onClick={() => void act("save", async () => { const r = await systemApi.save(system); setSystem(r.system); setRuntime(r.runtime || {}); toast(tx("已保存", "Saved")); })}>{busy === "save" ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{tx("保存", "Save")}</Button>
            <Button variant="outline" disabled={busy !== ""} onClick={() => void act("check", async () => setUpdate((await systemApi.check()).result))}>{busy === "check" ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{tx("检查更新", "Check for updates")}</Button>
          </div>
          {update && <p role="status" className="text-sm md:col-span-2">
            {update.status === "unconfigured" && tx("尚未配置更新源。当前版本 {v}。", "No update source configured. Current version {v}.", { v: update.current || "—" })}
            {update.status === "current" && tx("已是最新版本 {v}。", "Up to date ({v}).", { v: update.current || "—" })}
            {update.status === "available" && <>{tx("有新版本 {l}（当前 {c}）。", "Version {l} is available (current {c}).", { l: update.latest || "", c: update.current || "" })} {update.notes} {update.url && <a className="text-primary underline" href={update.url} target="_blank" rel="noreferrer">{tx("查看", "Details")}</a>}</>}
            {(update.status === "unreachable" || update.status === "invalid") && <span className="text-destructive">{update.error}</span>}
          </p>}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{tx("配置导入导出", "Configuration import / export")}</CardTitle>
          <CardDescription>{tx("导出常规、监控、软件任务、系统、AI 和安全策略设置为 JSON（不含任何密码、密钥和通知渠道地址），可用于备份或在另一台面板上导入。", "Export general, monitoring, software-task, system, AI and security settings as JSON (no passwords, keys or channel URLs) to back up or import on another panel.")}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap items-center gap-3">
          <Button variant="outline" disabled={busy !== ""} onClick={() => void act("export", async () => {
            const { document } = await systemApi.exportAll();
            const blob = new Blob([JSON.stringify(document, null, 2)], { type: "application/json" });
            const link = Object.assign(window.document.createElement("a"), { href: URL.createObjectURL(blob), download: `server-panel-settings-${new Date().toISOString().slice(0, 10)}.json` });
            link.click();
            URL.revokeObjectURL(link.href);
          })}><Download className="h-4 w-4" />{tx("导出配置", "Export")}</Button>
          <Input ref={fileRef} type="file" accept="application/json,.json" className="hidden" onChange={(event) => {
            const file = event.target.files?.[0];
            event.target.value = "";
            if (!file) return;
            void act("import", async () => {
              const document = JSON.parse(await file.text());
              const preview = await systemApi.importAll(document, includeSecurity, true);
              if (!(await confirm(tx("将导入以下部分并覆盖当前设置：{parts}。继续？", "Import and overwrite these sections: {parts}. Continue?", { parts: preview.applied.join(", ") }), { destructive: true }))) return;
              await systemApi.importAll(document, includeSecurity, false);
              toast(tx("配置已导入，刷新页面后生效", "Imported; reload the page to see it"));
            });
          }} />
          <Button variant="outline" disabled={busy !== ""} onClick={() => fileRef.current?.click()}>{busy === "import" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Upload className="h-4 w-4" />}{tx("导入配置", "Import")}</Button>
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={includeSecurity} onChange={(e) => setIncludeSecurity(e.target.checked)} />{tx("同时导入安全策略（注意登录白名单可能把你挡在外面）", "Also import the security policy (an allowlist could lock you out)")}</label>
        </CardContent>
      </Card>
    </div>
  );
}

/* ---------------- Releases and rollback ---------------- */

interface PanelRelease { name: string; current: boolean; installedAt: string }

interface PanelReleaseInfo { current: string; previous?: string; releases: PanelRelease[]; available: boolean; pending: boolean; last?: { state: string; message?: string; restoreDb: boolean; from?: string; to?: string; at: string } }

/** The releases kept on this server, and going back to the previous one. */
type PanelLogEntry = { seq: number; time: string; level: "error" | "warn" | "info"; message: string; requestId?: string };

// PanelLogCard: the panel's own recent log lines (failed and slow requests
// carry their request ID), filtered by level and words, optionally followed.
export function PanelLogCard() {
  const { tx } = useI18n();
  // A request ID handed over from an error message: show every line of it.
  const [handed] = useState(takePanelLogQuery);
  const card = useRef<HTMLDivElement>(null);
  const [level, setLevel] = useState(handed ? "info" : "warn");
  const [query, setQuery] = useState(handed);
  useEffect(() => {
    if (handed) card.current?.scrollIntoView({ block: "start" });
  }, [handed]);
  const [follow, setFollow] = useState(false);
  const [entries, setEntries] = useState<PanelLogEntry[] | null>(null);
  const [error, setError] = useState("");
  const load = useMemo(() => async () => {
    try {
      const response = await v8Api.call<{ entries: PanelLogEntry[] }>("GET", `/api/v8/settings/panel-logs?level=${level}&limit=500&q=${encodeURIComponent(query.trim())}`);
      setEntries(response.entries || []);
      setError("");
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    }
  }, [level, query]);
  useEffect(() => {
    const timer = window.setTimeout(() => void load(), 300);
    return () => window.clearTimeout(timer);
  }, [load]);
  useEffect(() => {
    if (!follow) return;
    const timer = window.setInterval(() => void load(), 3000);
    return () => window.clearInterval(timer);
  }, [follow, load]);
  const tone = { error: "text-destructive", warn: "text-warning", info: "text-muted-foreground" };
  return (
    <Card ref={card}>
      <CardHeader>
        <CardTitle>{tx("面板日志", "Panel log")}</CardTitle>
        <CardDescription>{tx("面板进程最近 3000 行日志（重启后清空，完整历史见 journalctl -u server-panel）。失败和超过 5 秒的请求带有请求 ID、用户、主机和模块；用错误提示里的请求 ID 搜索，能看到这次请求的所有日志。主机上 Agent 的失败也带同一个 ID，可在主机上执行 journalctl -u server-panel-agent-v8 | grep 请求ID 查看。", "The panel process's last 3000 log lines (cleared on restart; the full history is in journalctl -u server-panel). Failed and slower-than-5-second requests carry their request ID, user, host and module; search for the ID from an error message to see every line of that request. The Agent logs its failures with the same ID: run journalctl -u server-panel-agent-v8 | grep <ID> on the host.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <Select className="w-auto h-9 rounded-md border bg-background px-2 text-sm" value={level} onChange={(event) => setLevel(event.target.value)} aria-label={tx("级别", "Level")}>
            <option value="error">{tx("只看错误", "Errors")}</option><option value="warn">{tx("警告及以上", "Warnings and errors")}</option><option value="info">{tx("全部", "All")}</option>
          </Select>
          <Input className="h-9 min-w-0 flex-1 rounded-md border bg-background px-3 text-sm" value={query} onChange={(event) => setQuery(event.target.value)} placeholder={tx("搜索文字或请求 ID", "Search text or a request ID")} />
          <label className="flex items-center gap-1.5 text-sm"><Checkbox checked={follow} onChange={(event) => setFollow(event.target.checked)} />{tx("自动刷新", "Follow")}</label>
          <Button size="sm" variant="outline" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{tx("刷新", "Refresh")}</Button>
        </div>
        {error && <p className="text-sm text-destructive">{error}</p>}
        <div className="max-h-96 overflow-auto rounded-md border bg-muted/30 p-2 font-mono text-xs">
          {entries === null ? <p className="text-muted-foreground">{tx("正在读取…", "Loading…")}</p> : entries.length === 0 ? <p className="text-muted-foreground">{tx("没有匹配的日志", "No matching lines")}</p> : [...entries].reverse().map((entry) => (
            <p key={entry.seq} className="break-all py-0.5"><span className="text-muted-foreground">{formatTimestamp(entry.time)}</span> <span className={tone[entry.level]}>{entry.level.toUpperCase()}</span> {entry.message}</p>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}

export function PanelReleaseCard() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [info, setInfo] = useState<PanelReleaseInfo | null>(null);
  const [restoreDb, setRestoreDb] = useState(false);
  const [waiting, setWaiting] = useState(false);
  const load = () => v8Api.call<{ success: boolean; release?: PanelReleaseInfo }>("GET", "/api/v8/settings/panel-release").then((r) => setInfo(r.release || null)).catch(() => setInfo(null));
  useEffect(() => { void load(); }, []);
  // While the panel restarts on the other release the requests fail; once it
  // answers again the page reloads into that release.
  useEffect(() => {
    if (!waiting) return;
    const started = Date.now();
    let seenDown = false;
    const timer = window.setInterval(async () => {
      try {
        // Any answer from the panel itself counts; a proxy's 502 does not.
        const response = await fetch("/api/v8/runtime", { cache: "no-store", credentials: "include" });
        const up = response.ok;
        if (up && (seenDown || Date.now() - started > 90_000)) window.location.reload();
        if (!up) seenDown = true;
      } catch { seenDown = true; }
    }, 3000);
    return () => window.clearInterval(timer);
  }, [waiting]);
  if (!info) return null;
  const rollback = async () => {
    const ok = await confirm(restoreDb
      ? tx("面板会切回 {to} 并重启，同时把数据库恢复到上次升级前（之后的设置、告警记录等改动会丢失）。", "The panel switches back to {to} and restarts, and the database goes back to before the last upgrade (changes since then are lost).", { to: info.previous || "" })
      : tx("面板会切回 {to} 并重启，约一分钟不可用。数据库保持不变。", "The panel switches back to {to} and restarts; it is unavailable for about a minute. The database is kept.", { to: info.previous || "" }), { title: tx("回滚到上一版本？", "Roll back to the previous release?"), confirmLabel: tx("回滚", "Roll back"), destructive: true });
    if (!ok) return;
    try {
      const response = await v8Api.call<{ success: boolean; message?: string }>("POST", "/api/v8/settings/panel-release/rollback", { restoreDb, confirm: "rollback" });
      if (!response.success) throw new Error(response.message || "failed");
      setWaiting(true);
      toast(tx("已开始回滚", "Rolling back"), tx("面板重启后页面会自动刷新。", "The page reloads once the panel is back."));
    } catch (error) {
      toast(tx("无法回滚", "Cannot roll back"), error instanceof Error ? error.message : String(error));
    }
  };
  const last = info.last;
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ArchiveRestore className="h-4 w-4" />{tx("版本与回滚", "Releases and rollback")}</CardTitle>
        <CardDescription>{tx("当前运行 {current}。新版本由发布流程推送并自动自检；出问题时可以在这里切回上一版本。", "Running {current}. New releases are pushed by the release process and checked automatically; if one misbehaves, switch back here.", { current: info.current || "—" })}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {waiting || info.pending || last?.state === "running" ? (
          <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{tx("正在回滚，面板会重启…", "Rolling back; the panel restarts…")}</p>
        ) : last ? (
          <p className={last.state === "failed" ? "text-destructive" : "text-muted-foreground"}>
            {last.state === "succeeded" ? tx("上次回滚：{from} → {to}，{at}", "Last rollback: {from} → {to}, {at}", { from: last.from || "", to: last.to || "", at: formatTimestamp(last.at) }) : tx("上次回滚失败（{at}）：{message}", "The last rollback failed ({at}): {message}", { at: formatTimestamp(last.at), message: last.message || "" })}
          </p>
        ) : null}
        {info.releases.length > 0 && <div className="flex flex-wrap gap-1.5">{info.releases.map((release) => <Badge key={release.name} variant={release.current ? "success" : "secondary"} title={formatTimestamp(release.installedAt)}>{release.name}{release.current ? ` · ${tx("当前", "current")}` : ""}</Badge>)}</div>}
        {!info.available ? (
          <p className="text-muted-foreground">{tx("这台服务器还没有安装回滚服务，下次升级时会自动装上。", "The rollback service is not installed yet; the next upgrade installs it.")}</p>
        ) : !info.previous ? (
          <p className="text-muted-foreground">{tx("服务器上没有保留更早的版本。", "No earlier release is kept on this server.")}</p>
        ) : (
          <div className="flex flex-wrap items-center gap-3">
            <Button variant="outline" disabled={waiting || info.pending} onClick={() => void rollback()}><ArchiveRestore className="h-4 w-4" />{tx("回滚到 {to}", "Roll back to {to}", { to: info.previous })}</Button>
            <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={restoreDb} onChange={(event) => setRestoreDb(event.target.checked)} />{tx("同时恢复升级前的数据库（一般不需要）", "Also restore the database from before the upgrade (rarely needed)")}</label>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

/* ---------------- Post-upgrade check ---------------- */

interface SmokeCheck { name: string; ok: boolean; ms: number; error?: string }

interface SmokeReport { ok: boolean; version: string; finishedAt: string; summary: string; failedHosts: number; panel: SmokeCheck[]; hosts: { id: string; name: string; os: string; ok: boolean; checks: SmokeCheck[] }[]; offlineHosts?: { id: string; name: string; os: string; lastHeartbeatAt?: string; offlineSeconds?: number }[] }

export function UpgradeCheckCard() {
  const { t, tx } = useI18n();
  const [report, setReport] = useState<SmokeReport | null | undefined>(undefined);
  useEffect(() => { v8Api.call<{ success: boolean; report?: SmokeReport }>("GET", "/api/v8/settings/upgrade-check").then((r) => setReport(r.report || null)).catch(() => setReport(null)); }, []);
  if (report === undefined) return null;
  const checkLabel = (name: string) => ({ reconnect: tx("重新连接", "reconnect"), "overview.get": tx("系统概览", "overview"), "processes.list": tx("进程列表", "processes"), "services.list": tx("服务列表", "services"), database: tx("数据库", "database"), hosts: tx("主机清单", "host list") } as Record<string, string>)[name] || name;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><CheckCircle2 className="h-4 w-4" />{tx("升级自检", "Post-upgrade check")}</CardTitle>
        <CardDescription>{tx("每次升级后，新版本会让升级前在线的每台主机重新连上，并执行只读操作（系统概览、进程、服务）。大面积失败时自动回滚到上一版本。", "After every upgrade the new release has each host that was online reconnect and answer read-only operations (overview, processes, services). A widespread failure rolls the upgrade back automatically.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {!report ? <p className="text-muted-foreground">{tx("还没有升级自检记录，下次升级后显示。", "No check yet; it appears after the next upgrade.")}</p> : <>
          <p className={report.ok ? "" : "text-destructive"}>{report.ok ? tx("通过", "Passed") : tx("未通过，升级已回滚", "Failed; the upgrade was rolled back")} · {report.version} · {formatTimestamp(report.finishedAt)} · {tx("{ok}/{all} 台主机正常", "{ok}/{all} hosts fine", { ok: report.hosts.length - report.failedHosts, all: report.hosts.length })}</p>
          <div className="space-y-1">{report.hosts.map((host) => <div key={host.id} className="flex flex-wrap items-center gap-2">
            <Badge variant={host.ok ? "success" : "danger"}>{host.ok ? "OK" : tx("失败", "Failed")}</Badge>
            <span className="font-medium">{host.name}</span><span className="text-xs text-muted-foreground">{host.os}</span>
            <span className="text-xs text-muted-foreground">{host.checks.map((check) => `${checkLabel(check.name)} ${check.ok ? `${check.ms}ms` : "✗"}`).join(" · ")}</span>
            {host.checks.filter((check) => !check.ok).map((check) => <span key={check.name} className="w-full text-xs text-destructive">{checkLabel(check.name)}：{check.error}</span>)}
          </div>)}</div>
          {report.offlineHosts?.length ? <div className="space-y-1">
            <p className="text-xs text-muted-foreground">{t("usabilityFixes.upgradeOfflineTitle")}</p>
            {report.offlineHosts.map((host) => <div key={host.id} className="flex flex-wrap items-center gap-2">
              <Badge variant="warning">{t("usabilityFixes.upgradeOffline")}</Badge>
              <span className="font-medium">{host.name}</span><span className="text-xs text-muted-foreground">{host.os}</span>
              <span className="text-xs text-muted-foreground">{host.lastHeartbeatAt ? t("usabilityFixes.upgradeOfflineDetail", { time: formatTimestamp(host.lastHeartbeatAt), for: formatDuration(host.offlineSeconds) }) : t("usabilityFixes.upgradeOfflineNoHeartbeat")}</span>
            </div>)}
          </div> : null}
        </>}
      </CardContent>
    </Card>
  );
}
