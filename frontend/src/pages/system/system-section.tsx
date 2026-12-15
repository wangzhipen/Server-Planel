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
import { ErrorHotspotsCard } from "@/pages/error-hotspots";
import { DataUsageCard } from "@/pages/data-usage";
import { PanelUpdateCard } from "@/pages/panel-update";
import { field, productVersion, text } from "@/pages/system/shared";
import { PanelHTTPSCard } from "@/pages/system/panel-https";
import { PanelBackupCard } from "@/pages/system/panel-backup";
import { ClientDiagnosticsCard } from "@/pages/system/client-diagnostics";
import { LicenseCard } from "@/pages/system/license-card";
import { Field } from "@/components/ui/field";
import "@/i18n/pages/system-section";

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
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [system, setSystem] = useState<SystemSettings | null>(null);
  const [runtime, setRuntime] = useState<RuntimeInfo>({});
  const [busy, setBusy] = useState("");
  const [update, setUpdate] = useState<Awaited<ReturnType<typeof systemApi.check>>["result"] | null>(null);
  const [includeSecurity, setIncludeSecurity] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);
  useEffect(() => { systemApi.get().then((r) => { setSystem(r.system); setRuntime(r.runtime || {}); }).catch((e) => toast(t("systemSection.loadFailed"), text(e))); }, []);
  if (!system) return <LoadingState />;
  const set = <K extends keyof SystemSettings>(key: K, value: SystemSettings[K]) => setSystem({ ...system, [key]: value });
  async function act(name: string, action: () => Promise<void>) {
    setBusy(name);
    try { await action(); } catch (e) { toast(t("systemSection.operationFailed"), text(e)); } finally { setBusy(""); }
  }
  return (
    <div className="space-y-6">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-3 rounded-lg border p-3 text-sm">
        <span className="min-w-0 flex-1 text-muted-foreground">{t("systemSection.firstTimeSetupWizard")}</span>
        <a className="text-primary hover:underline" href={appPath("/setup")}>{t("systemSection.openTheSetupWizard")}</a>
      </div>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Server className="h-4 w-4" />{t("systemSection.runtime")}</CardTitle>
          <CardDescription>{t("systemSection.setByTheServer")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <Info label={t("systemSection.version")} value={productVersion(runtime.productVersion, runtime.version)} />
          <Info label={t("systemSection.commit")} value={(runtime.commit || "").slice(0, 12)} mono />
          <Info label={t("systemSection.schemaVersion")} value={String(runtime.schemaVersion ?? "")} />
          <Info label={t("systemSection.panelListenAddress")} value={runtime.bind || ""} mono />
          <Info label={t("systemSection.relayEndpointsAgentEntry")} value={(runtime.relayEndpoints || []).join(", ") || t("systemSection.notConfiguredAgentsConnect")} mono />
          <Info label={t("systemSection.trustedProxies")} value={(runtime.trustedProxies || []).join(", ")} mono />
          <Info label={t("systemSection.portMappingListener")} value={`${runtime.portMapListenHost || "0.0.0.0"} : ${runtime.portRange?.min ?? ""}–${runtime.portRange?.max ?? ""}`} mono />
        </CardContent>
      </Card>
      <LicenseCard />
      <PanelHTTPSCard />
      <PanelBackupCard />
      <ClientDiagnosticsCard />
      <PanelMigrationCard />
      <PanelUpdateCard />
      <PanelReleaseCard />
      <PanelLogCard />
      <HeartbeatCard />
      <PanelSelfCheckCard />
      <ErrorHotspotsCard />
      <DataUsageCard />
      <UpgradeCheckCard />
      <Card>
        <CardHeader>
          <CardTitle>{t("systemSection.systemSettings")}</CardTitle>
          <CardDescription>{t("systemSection.thePublicAddressIs")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <Field label={t("systemSection.panelName")}><Input className={`${field}`} maxLength={40} value={system.panelName} onChange={(e) => set("panelName", e.target.value)} placeholder="Server Panel" /></Field>
          <Field label={t("systemSection.publicAddress")}><Input className={`${field}`} type="url" value={system.publicUrl} onChange={(e) => set("publicUrl", e.target.value)} placeholder="https://panel.example.com" /></Field>
          <Field label={t("systemSection.portMappingRangeStart")}><Input className={`${field}`} type="number" min={1024} max={65535} value={system.portRangeMin || ""} onChange={(e) => set("portRangeMin", Number(e.target.value))} placeholder={String(runtime.portRange?.min ?? 20000)} /></Field>
          <Field label={t("systemSection.portMappingRangeEnd")}><Input className={`${field}`} type="number" min={1024} max={65535} value={system.portRangeMax || ""} onChange={(e) => set("portRangeMax", Number(e.target.value))} placeholder={String(runtime.portRange?.max ?? 20999)} /></Field>
          <Field label={t("systemSection.updateSourceHttpsUrl")} className="md:col-span-2"><Input className={`${field}`} type="url" value={system.updateManifestUrl} onChange={(e) => set("updateManifestUrl", e.target.value)} placeholder="https://example.com/server-panel/latest.json" /></Field>
          <div className="flex flex-wrap gap-2 md:col-span-2">
            <Button disabled={busy !== ""} onClick={() => void act("save", async () => { const r = await systemApi.save(system); setSystem(r.system); setRuntime(r.runtime || {}); toast(t("systemSection.saved")); })}>{busy === "save" ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{t("systemSection.save")}</Button>
            <Button variant="outline" disabled={busy !== ""} onClick={() => void act("check", async () => setUpdate((await systemApi.check()).result))}>{busy === "check" ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{t("systemSection.checkForUpdates")}</Button>
          </div>
          {update && <p role="status" className="text-sm md:col-span-2">
            {update.status === "unconfigured" && t("systemSection.noUpdateSourceConfigured", { v: update.current || "—" })}
            {update.status === "current" && t("systemSection.upToDate", { v: update.current || "—" })}
            {update.status === "available" && <>{t("systemSection.versionIsAvailableCurrent", { l: update.latest || "", c: update.current || "" })} {update.notes} {update.url && <a className="text-primary underline" href={update.url} target="_blank" rel="noreferrer">{t("systemSection.details")}</a>}</>}
            {(update.status === "unreachable" || update.status === "invalid") && <span className="text-destructive">{update.error}</span>}
          </p>}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("systemSection.configurationImportExport")}</CardTitle>
          <CardDescription>{t("systemSection.exportGeneralMonitoringSoftware")}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap items-center gap-3">
          <Button variant="outline" disabled={busy !== ""} onClick={() => void act("export", async () => {
            const { document } = await systemApi.exportAll();
            const blob = new Blob([JSON.stringify(document, null, 2)], { type: "application/json" });
            const link = Object.assign(window.document.createElement("a"), { href: URL.createObjectURL(blob), download: `server-panel-settings-${new Date().toISOString().slice(0, 10)}.json` });
            link.click();
            URL.revokeObjectURL(link.href);
          })}><Download className="h-4 w-4" />{t("systemSection.export")}</Button>
          <Input ref={fileRef} type="file" accept="application/json,.json" className="hidden" onChange={(event) => {
            const file = event.target.files?.[0];
            event.target.value = "";
            if (!file) return;
            void act("import", async () => {
              const document = JSON.parse(await file.text());
              const preview = await systemApi.importAll(document, includeSecurity, true);
              if (!(await confirm(t("systemSection.importAndOverwriteThese", { parts: preview.applied.join(", ") }), { destructive: true }))) return;
              await systemApi.importAll(document, includeSecurity, false);
              toast(t("systemSection.importedReloadThePage"));
            });
          }} />
          <Button variant="outline" disabled={busy !== ""} onClick={() => fileRef.current?.click()}>{busy === "import" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Upload className="h-4 w-4" />}{t("systemSection.import")}</Button>
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={includeSecurity} onChange={(e) => setIncludeSecurity(e.target.checked)} />{t("systemSection.alsoImportTheSecurity")}</label>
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
  const { t } = useI18n();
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
        <CardTitle>{t("systemSection.panelLog")}</CardTitle>
        <CardDescription>{t("systemSection.thePanelProcessS")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <Select className="w-auto h-9 rounded-md border bg-background px-2 text-sm" value={level} onChange={(event) => setLevel(event.target.value)} aria-label={t("systemSection.level")}>
            <option value="error">{t("systemSection.errors")}</option><option value="warn">{t("systemSection.warningsAndErrors")}</option><option value="info">{t("systemSection.all")}</option>
          </Select>
          <Input className="h-9 min-w-0 flex-1 rounded-md border bg-background px-3 text-sm" value={query} onChange={(event) => setQuery(event.target.value)} placeholder={t("systemSection.searchTextOrA")} />
          <label className="flex items-center gap-1.5 text-sm"><Checkbox checked={follow} onChange={(event) => setFollow(event.target.checked)} />{t("systemSection.follow")}</label>
          <Button size="sm" variant="outline" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{t("systemSection.refresh")}</Button>
        </div>
        {error && <p className="text-sm text-destructive">{error}</p>}
        <div className="max-h-96 overflow-auto rounded-md border bg-muted/30 p-2 font-mono text-xs">
          {entries === null ? <p className="text-muted-foreground">{t("systemSection.loading")}</p> : entries.length === 0 ? <p className="text-muted-foreground">{t("systemSection.noMatchingLines")}</p> : [...entries].reverse().map((entry) => (
            <p key={entry.seq} className="break-all py-0.5"><span className="text-muted-foreground">{formatTimestamp(entry.time)}</span> <span className={tone[entry.level]}>{entry.level.toUpperCase()}</span> {entry.message}</p>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}

export function PanelReleaseCard() {
  const { t } = useI18n();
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
      ? t("systemSection.thePanelSwitchesBack", { to: info.previous || "" })
      : t("systemSection.thePanelSwitchesBack2", { to: info.previous || "" }), { title: t("systemSection.rollBackToThe"), confirmLabel: t("systemSection.rollBack"), destructive: true });
    if (!ok) return;
    try {
      const response = await v8Api.call<{ success: boolean; message?: string }>("POST", "/api/v8/settings/panel-release/rollback", { restoreDb, confirm: "rollback" });
      if (!response.success) throw new Error(response.message || "failed");
      setWaiting(true);
      toast(t("systemSection.rollingBack"), t("systemSection.thePageReloadsOnce"));
    } catch (error) {
      toast(t("systemSection.cannotRollBack"), error instanceof Error ? error.message : String(error));
    }
  };
  const last = info.last;
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ArchiveRestore className="h-4 w-4" />{t("systemSection.releasesAndRollback")}</CardTitle>
        <CardDescription>{t("systemSection.runningNewReleasesAre", { current: info.current || "—" })}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {waiting || info.pending || last?.state === "running" ? (
          <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{t("systemSection.rollingBackThePanel")}</p>
        ) : last ? (
          <p className={last.state === "failed" ? "text-destructive" : "text-muted-foreground"}>
            {last.state === "succeeded" ? t("systemSection.lastRollback", { from: last.from || "", to: last.to || "", at: formatTimestamp(last.at) }) : t("systemSection.theLastRollbackFailed", { at: formatTimestamp(last.at), message: last.message || "" })}
          </p>
        ) : null}
        {info.releases.length > 0 && <div className="flex flex-wrap gap-1.5">{info.releases.map((release) => <Badge key={release.name} variant={release.current ? "success" : "secondary"} title={formatTimestamp(release.installedAt)}>{release.name}{release.current ? ` · ${t("systemSection.current")}` : ""}</Badge>)}</div>}
        {!info.available ? (
          <p className="text-muted-foreground">{t("systemSection.theRollbackServiceIs")}</p>
        ) : !info.previous ? (
          <p className="text-muted-foreground">{t("systemSection.noEarlierReleaseIs")}</p>
        ) : (
          <div className="flex flex-wrap items-center gap-3">
            <Button variant="outline" disabled={waiting || info.pending} onClick={() => void rollback()}><ArchiveRestore className="h-4 w-4" />{t("systemSection.rollBackTo", { to: info.previous })}</Button>
            <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={restoreDb} onChange={(event) => setRestoreDb(event.target.checked)} />{t("systemSection.alsoRestoreTheDatabase")}</label>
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
  const { t } = useI18n();
  const [report, setReport] = useState<SmokeReport | null | undefined>(undefined);
  useEffect(() => { v8Api.call<{ success: boolean; report?: SmokeReport }>("GET", "/api/v8/settings/upgrade-check").then((r) => setReport(r.report || null)).catch(() => setReport(null)); }, []);
  if (report === undefined) return null;
  const checkLabel = (name: string) => ({ reconnect: t("systemSection.reconnect"), "overview.get": t("systemSection.overview"), "processes.list": t("systemSection.processes"), "services.list": t("systemSection.services"), database: t("systemSection.database"), hosts: t("systemSection.hostList") } as Record<string, string>)[name] || name;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><CheckCircle2 className="h-4 w-4" />{t("systemSection.postUpgradeCheck")}</CardTitle>
        <CardDescription>{t("systemSection.afterEveryUpgradeThe")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {!report ? <p className="text-muted-foreground">{t("systemSection.noCheckYetIt")}</p> : <>
          <p className={report.ok ? "" : "text-destructive"}>{report.ok ? t("systemSection.passed") : t("systemSection.failedTheUpgradeWas")} · {report.version} · {formatTimestamp(report.finishedAt)} · {t("systemSection.hostsFine", { ok: report.hosts.length - report.failedHosts, all: report.hosts.length })}</p>
          <div className="space-y-1">{report.hosts.map((host) => <div key={host.id} className="flex flex-wrap items-center gap-2">
            <Badge variant={host.ok ? "success" : "danger"}>{host.ok ? "OK" : t("systemSection.failed")}</Badge>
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
