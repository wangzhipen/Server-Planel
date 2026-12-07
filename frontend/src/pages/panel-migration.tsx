import { LoadingState } from "@/components/ui/states";
import { useEffect, useState } from "react";
import { ArrowRightLeft, CheckCircle2, Download, Loader2, RefreshCw, Search, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { ErrorNotice } from "@/components/error-notice";
import { HostLink } from "@/components/host-link";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { downloadPanelBackup, type PanelBundle } from "@/lib/panel-backup";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import "@/i18n/pages/panel-migration";

/* Moving the panel to another server: a backup that carries a secret, the
   restore on the new server, and every Agent handed over to it once the new
   panel proves it holds that backup. */

export type MigrationHost = { hostId: string; hostName: string; platform: string; state: string; message?: string; at: string };
export type Migration = { active: boolean; id?: string; newUrl?: string; by?: string; createdAt?: string; handoverAt?: string; onSource: boolean; hosts: MigrationHost[] };
type MigrationCheck = { reachable: boolean; ready: boolean; proven: boolean; version?: string; message: string };

const pendingStates = new Set(["staged", "waiting"]);

/** The newest backup made after the migration started: it carries the secret. */
export function migrationBundle(bundles: PanelBundle[], startedAt?: string) {
  if (!startedAt) return undefined;
  const since = Date.parse(startedAt);
  return bundles.filter((bundle) => Date.parse(bundle.createdAt) >= since).sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt))[0];
}

/** Hosts by outcome, for the summary line. */
export function tally(hosts: MigrationHost[]) {
  const count = { switched: 0, pending: 0, failed: 0, other: 0 };
  for (const host of hosts) {
    if (host.state === "switched") count.switched++;
    else if (pendingStates.has(host.state) || host.state === "offline") count.pending++;
    else if (host.state === "failed" || host.state === "expired" || host.state === "unknown") count.failed++;
    else count.other++;
  }
  return count;
}

const api = {
  get: (signal?: AbortSignal) => v8Api.call<{ migration: Migration }>("GET", "/api/v8/settings/panel-migration", undefined, { signal }),
  start: (newUrl: string) => v8Api.call<{ migration: Migration; warning?: string }>("POST", "/api/v8/settings/panel-migration", { newUrl }),
  check: () => v8Api.call<MigrationCheck>("POST", "/api/v8/settings/panel-migration/check"),
  handover: () => v8Api.call<{ migration: Migration }>("POST", "/api/v8/settings/panel-migration/handover", { confirm: true }),
  refresh: () => v8Api.call<{ migration: Migration }>("POST", "/api/v8/settings/panel-migration/refresh"),
  cancel: () => v8Api.call<{ migration: Migration }>("DELETE", "/api/v8/settings/panel-migration"),
};

export function PanelMigrationCard() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [tick, setTick] = useState(0);
  const state = useV8Query((signal) => api.get(signal).then((response) => response.migration), [tick], { passSignal: true, dedupKey: `panel-migration:${tick}` });
  const [migration, setMigration] = useState<Migration | null>(null);
  useEffect(() => { if (state.data) setMigration(state.data); }, [state.data]);
  const [address, setAddress] = useState("");
  const [busy, setBusy] = useState("");
  const [check, setCheck] = useState<MigrationCheck | null>(null);
  const current = migration || state.data;
  const handedOver = Boolean(current?.handoverAt);
  const pending = Boolean(current?.hosts.some((host) => pendingStates.has(host.state)));

  // Follow the hosts while their watchers wait.
  useEffect(() => {
    if (!current?.onSource || !handedOver || !pending) return;
    const timer = window.setInterval(() => { api.refresh().then((response) => setMigration(response.migration)).catch(() => undefined); }, 30000);
    return () => window.clearInterval(timer);
  }, [current?.onSource, handedOver, pending]);

  async function act<T>(name: string, run: () => Promise<T>, done?: (value: T) => void) {
    setBusy(name);
    try {
      const value = await run();
      done?.(value);
    } catch (error) {
      toast(t("panelMigration.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function start() {
    if (!await confirm(t("panelMigration.thePanelMakesA"), { title: t("panelMigration.startThePanelMigration"), confirmLabel: t("panelMigration.start") })) return;
    await act("start", () => api.start(address), (response) => {
      setMigration(response.migration);
      if (response.warning) toast(t("panelMigration.startedBackUpBy"), response.warning);
    });
  }

  async function handover() {
    if (!await confirm(t("panelMigration.thePanelStagesA"), { title: t("panelMigration.handTheAgentsTo"), confirmLabel: t("panelMigration.handOver") })) return;
    await act("handover", api.handover, (response) => setMigration(response.migration));
  }

  async function cancel() {
    const done = current && !current.onSource;
    if (!await confirm(done
      ? t("panelMigration.clearTheMigrationRecord")
      : t("panelMigration.cancelTheMigrationHosts"), { title: done ? t("panelMigration.finishTheMigration") : t("panelMigration.cancelTheMigration"), confirmLabel: done ? t("panelMigration.clear") : t("panelMigration.cancelMigration"), destructive: !done })) return;
    await act("cancel", api.cancel, (response) => { setMigration(response.migration); setCheck(null); });
  }

  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ArrowRightLeft className="h-4 w-4" />{t("panelMigration.moveThePanelTo")}</CardTitle>
        <CardDescription>{t("panelMigration.threeStepsMakeAnd")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4 text-sm">
        {state.error && !current ? <ErrorNotice error={state.error} onRetry={() => setTick((value) => value + 1)} compact />
          : !current ? <LoadingState className="py-4" />
          : !current.active ? (
            <div className="flex flex-wrap items-end gap-2">
              <label className="min-w-64 flex-1 space-y-1"><span className="text-muted-foreground">{t("panelMigration.theNewPanelS")}</span><Input className="h-9 w-full rounded-lg border bg-background px-3 font-mono" value={address} onChange={(event) => setAddress(event.target.value)} placeholder="http://203.0.113.10:8080" /></label>
              <Button disabled={busy !== "" || !address.trim()} onClick={() => void start()}>{busy === "start" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArrowRightLeft className="h-4 w-4" />}{t("panelMigration.start2")}</Button>
            </div>
          ) : !current.onSource ? (
            <div className="space-y-2">
              <p className="flex items-center gap-2"><CheckCircle2 className="h-4 w-4 text-success" />{t("panelMigration.thisIsTheNew", { u: current.newUrl || "" })}</p>
              <p className="text-xs text-muted-foreground">{t("panelMigration.onceEveryHostIs")}</p>
              <Button variant="outline" size="sm" disabled={busy !== ""} onClick={() => void cancel()}>{t("panelMigration.finishTheMigration")}</Button>
            </div>
          ) : (
            <MigrationSteps migration={current} busy={busy} check={check}
              onCheck={() => void act("check", api.check, setCheck)}
              onHandover={() => void handover()}
              onRefresh={() => void act("refresh", api.refresh, (response) => setMigration(response.migration))}
              onCancel={() => void cancel()} />
          )}
      </CardContent>
    </Card>
  );
}

function Step({ index, title, done, children }: { index: number; title: string; done?: boolean; children: React.ReactNode }) {
  return (
    <section className="space-y-2 rounded-lg border p-3">
      <h4 className="flex items-center gap-2 font-medium"><span className={cn("flex h-5 w-5 items-center justify-center rounded-full text-micro", done ? "bg-success text-white" : "bg-muted text-muted-foreground")}>{done ? "✓" : index}</span>{title}</h4>
      {children}
    </section>
  );
}

function MigrationSteps({ migration, busy, check, onCheck, onHandover, onRefresh, onCancel }: { migration: Migration; busy: string; check: MigrationCheck | null; onCheck: () => void; onHandover: () => void; onRefresh: () => void; onCancel: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [tick, setTick] = useState(0);
  const backups = useV8Query((signal) => v8Api.call<{ pending: boolean; bundles: PanelBundle[] }>("GET", "/api/v8/settings/panel-backups", undefined, { signal }), [tick], { passSignal: true, dedupKey: `panel-migration-backups:${tick}` });
  const release = useV8Query((signal) => v8Api.call<{ release?: { current?: string } }>("GET", "/api/v8/settings/panel-release", undefined, { signal }), [], { passSignal: true, dedupKey: "panel-release-info" });
  const bundle = migrationBundle(backups.data?.bundles || [], migration.createdAt);
  const [passphrase, setPassphrase] = useState("");
  const [again, setAgain] = useState("");
  const [downloading, setDownloading] = useState(false);
  const [downloaded, setDownloaded] = useState(false);
  useEffect(() => {
    if (bundle || !backups.data?.pending) return;
    const timer = window.setTimeout(() => setTick((value) => value + 1), 4000);
    return () => window.clearTimeout(timer);
  }, [bundle, backups.data?.pending, tick]);
  const count = tally(migration.hosts);
  const stateLabel = (host: MigrationHost) => ({
    staged: t("panelMigration.stagedWaiting"), waiting: t("panelMigration.waitingForTheNew"), switched: t("panelMigration.switched"), failed: t("panelMigration.failed"),
    expired: t("panelMigration.gaveUp"), offline: t("panelMigration.unreachableProbablySwitched"), local: t("panelMigration.panelMachineStays"),
    ssh: t("panelMigration.sshNoSwitchNeeded"), skipped: t("panelMigration.disabled"), unknown: t("panelMigration.noMigrationTask"),
  } as Record<string, string>)[host.state] || host.state;
  const tone = (state: string) => state === "switched" ? "success" : state === "failed" || state === "expired" || state === "unknown" ? "danger" : pendingStates.has(state) || state === "offline" ? "warning" : "outline";
  return (
    <div className="space-y-3">
      <p className="text-muted-foreground">{t("panelMigration.startedMovingToAt", { by: migration.by || "", at: formatTimestamp(migration.createdAt || ""), u: migration.newUrl || "" })}</p>
      <Step index={1} title={t("panelMigration.downloadTheMigrationBackup")} done={downloaded}>
        {backups.error && !backups.data ? <ErrorNotice error={backups.error} onRetry={() => setTick((value) => value + 1)} compact />
          : !bundle ? <p className="flex items-center gap-2 text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{backups.data?.pending === false ? t("panelMigration.noBackupSinceThe") : t("panelMigration.makingTheMigrationBackup")}</p>
          : <>
            <p>{t("panelMigration.migrationBackup")}<span className="font-mono text-xs">{bundle.name}</span>{t("panelMigration.setAPassphraseTo", { t: formatTimestamp(bundle.createdAt) })}</p>
            <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]">
              <Input className="w-auto h-9 rounded-lg border bg-background px-3" type="password" autoComplete="new-password" placeholder={t("panelMigration.passphrase8Characters")} value={passphrase} onChange={(event) => setPassphrase(event.target.value)} />
              <Input className="w-auto h-9 rounded-lg border bg-background px-3" type="password" autoComplete="new-password" placeholder={t("panelMigration.repeat")} value={again} onChange={(event) => setAgain(event.target.value)} />
              <Button size="sm" className="h-9" disabled={downloading || passphrase.length < 8 || passphrase !== again} onClick={() => {
                setDownloading(true);
                downloadPanelBackup(bundle.name, passphrase).then(() => { setDownloaded(true); setPassphrase(""); setAgain(""); toast(t("panelMigration.encryptedMigrationBackupDownloaded")); }).catch((error) => toast(t("panelMigration.downloadFailed"), errorMessage(error, t))).finally(() => setDownloading(false));
              }}>{downloading ? <LoadingState className="py-4" /> : <Download className="h-4 w-4" />}{t("panelMigration.encryptAndDownload")}</Button>
            </div>
          </>}
      </Step>
      <Step index={2} title={t("panelMigration.installAndRestoreOn")} done={Boolean(check?.proven)}>
        <ol className="list-decimal space-y-1 pl-5 text-muted-foreground">
          <li>{t("panelMigration.installTheSamePanel", { v: release.data?.release?.current || "—" })}</li>
          <li>{t("panelMigration.copyTheEncFile")}<code className="mt-1 block break-all rounded bg-muted px-2 py-1 font-mono text-xs">/opt/server-panel/current/deploy/panel-restore.sh {bundle ? `${bundle.name}.enc` : "panel-backup-….tar.gz.enc"}</code></li>
          <li>{t("panelMigration.whenTheRestoreIs")}</li>
        </ol>
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="outline" disabled={busy !== ""} onClick={onCheck}>{busy === "check" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Search className="h-4 w-4" />}{t("panelMigration.checkTheNewPanel")}</Button>
          {check && <span className={cn("flex items-center gap-1 text-xs", check.proven ? "text-success" : check.ready ? "text-warning" : "text-destructive")}>{check.proven ? <CheckCircle2 className="h-3.5 w-3.5" /> : <XCircle className="h-3.5 w-3.5" />}{check.message}{check.version ? ` · ${check.version}` : ""}</span>}
        </div>
      </Step>
      <Step index={3} title={t("panelMigration.handTheAgentsTo")} done={handedOverDone(migration)}>
        <p className="text-muted-foreground">{t("panelMigration.youCanHandOver")}</p>
        {!migration.handoverAt ? (
          <Button size="sm" disabled={busy !== ""} onClick={onHandover}>{busy === "handover" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArrowRightLeft className="h-4 w-4" />}{t("panelMigration.handOverTheAgents")}</Button>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <span>{t("panelMigration.switchedWaitingFailedOther", { a: count.switched, b: count.pending, c: count.failed, d: count.other })}</span>
              <Button size="sm" variant="ghost" className="h-7" disabled={busy !== ""} onClick={onRefresh}>{busy === "refresh" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}{t("panelMigration.refresh")}</Button>
            </div>
            <ul className="divide-y rounded-lg border">
              {migration.hosts.map((host) => (
                <li key={host.hostId} className="flex flex-wrap items-center gap-2 px-3 py-2">
                  <HostLink hostId={host.hostId} name={host.hostName} className="font-medium" />
                  <span className="text-xs text-muted-foreground">{host.platform === "windows" ? "Windows" : "Linux"}</span>
                  <Badge variant={tone(host.state)} className="ml-auto">{stateLabel(host)}</Badge>
                  {host.message && host.state !== "staged" ? <p className="w-full break-words text-xs text-muted-foreground">{host.message}</p> : null}
                </li>
              ))}
            </ul>
            {count.failed > 0 && <p className="text-xs text-muted-foreground">{t("panelMigration.forFailedHostsCancel")}</p>}
          </>
        )}
      </Step>
      <Button variant="outline" size="sm" className="border-destructive/50 text-destructive hover:bg-destructive/10" disabled={busy !== ""} onClick={onCancel}>{busy === "cancel" ? <Loader2 className="h-4 w-4 animate-spin" /> : <XCircle className="h-4 w-4" />}{t("panelMigration.cancelTheMigration")}</Button>
    </div>
  );
}

function handedOverDone(migration: Migration) {
  return Boolean(migration.handoverAt) && migration.hosts.every((host) => !pendingStates.has(host.state) && host.state !== "offline" && host.state !== "failed" && host.state !== "expired" && host.state !== "unknown");
}
