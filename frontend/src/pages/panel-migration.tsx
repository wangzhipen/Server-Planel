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
  const { tx, t } = useI18n();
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
      toast(tx("操作失败", "Operation failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function start() {
    if (!await confirm(tx("面板会马上生成一份新的面板数据备份，它带有本次迁移的标记。之后在旧面板上做的修改不会带到新面板，请在迁移完成前尽量不要再改配置。", "The panel makes a fresh panel data backup now; it carries this migration's mark. Changes made on this panel afterwards do not reach the new one, so avoid changing settings until the migration is done."), { title: tx("开始迁移面板", "Start the panel migration"), confirmLabel: tx("开始", "Start") })) return;
    await act("start", () => api.start(address), (response) => {
      setMigration(response.migration);
      if (response.warning) toast(tx("已开始，但需要手动备份", "Started; back up by hand"), response.warning);
    });
  }

  async function handover() {
    if (!await confirm(tx("面板会在每台 Agent 主机上布置一个迁移任务：它每 20 秒检查一次新地址，只有当新面板证明它恢复了本次迁移的备份时，才把 Agent 改连新面板并重启 Agent；在那之前主机上什么都不改，7 天内没等到就自动放弃。旧面板本机的 Agent 和 SSH 直连的主机不需要切换。", "The panel stages a migration task on every Agent host: every 20 seconds it checks the new address, and only once the new panel proves it restored this migration's backup does it point the Agent there and restart it. Nothing on the host changes before that, and it gives up after 7 days. The Agent on this panel's own machine and hosts reached over SSH need no switch."), { title: tx("把 Agent 移交新面板", "Hand the Agents to the new panel"), confirmLabel: tx("移交", "Hand over") })) return;
    await act("handover", api.handover, (response) => setMigration(response.migration));
  }

  async function cancel() {
    const done = current && !current.onSource;
    if (!await confirm(done
      ? tx("清除迁移记录？新面板将不再回应迁移检查。", "Clear the migration record? The new panel stops answering migration checks.")
      : tx("取消迁移？还在等待的主机会删除迁移任务、保持连接旧面板；已经切换的主机留在新面板。", "Cancel the migration? Hosts still waiting drop their migration task and stay on this panel; hosts that already switched stay on the new one."), { title: done ? tx("完成迁移", "Finish the migration") : tx("取消迁移", "Cancel the migration"), confirmLabel: done ? tx("清除", "Clear") : tx("取消迁移", "Cancel migration"), destructive: !done })) return;
    await act("cancel", api.cancel, (response) => { setMigration(response.migration); setCheck(null); });
  }

  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ArrowRightLeft className="h-4 w-4" />{tx("迁移面板到新服务器", "Move the panel to a new server")}</CardTitle>
        <CardDescription>{tx("三步：生成并下载迁移备份 → 在新服务器安装面板并恢复 → 把 Agent 移交过去。Agent 只会连向证明自己恢复了这份备份的新面板，冒充的地址骗不走它们。", "Three steps: make and download the migration backup, install the panel on the new server and restore it there, then hand the Agents over. Agents only move to a panel that proves it restored this backup, so an impostor address cannot take them.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4 text-sm">
        {state.error && !current ? <ErrorNotice error={state.error} onRetry={() => setTick((value) => value + 1)} compact />
          : !current ? <LoadingState className="py-4" />
          : !current.active ? (
            <div className="flex flex-wrap items-end gap-2">
              <label className="min-w-64 flex-1 space-y-1"><span className="text-muted-foreground">{tx("新面板的地址（Agent 能访问到的）", "The new panel's address (reachable by the Agents)")}</span><Input className="h-9 w-full rounded-lg border bg-background px-3 font-mono" value={address} onChange={(event) => setAddress(event.target.value)} placeholder="http://203.0.113.10:8080" /></label>
              <Button disabled={busy !== "" || !address.trim()} onClick={() => void start()}>{busy === "start" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArrowRightLeft className="h-4 w-4" />}{tx("开始迁移", "Start")}</Button>
            </div>
          ) : !current.onSource ? (
            <div className="space-y-2">
              <p className="flex items-center gap-2"><CheckCircle2 className="h-4 w-4 text-success" />{tx("这台是迁移后的新面板（{u}），Agent 会陆续连上来。", "This is the new panel after the migration ({u}); Agents arrive as they switch.", { u: current.newUrl || "" })}</p>
              <p className="text-xs text-muted-foreground">{tx("所有主机都连上后，清除迁移记录即可。", "Once every host is back, clear the migration record.")}</p>
              <Button variant="outline" size="sm" disabled={busy !== ""} onClick={() => void cancel()}>{tx("完成迁移", "Finish the migration")}</Button>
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
  const { tx, t } = useI18n();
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
    staged: tx("已布置，等待", "Staged, waiting"), waiting: tx("等待新面板", "Waiting for the new panel"), switched: tx("已切换", "Switched"), failed: tx("失败", "Failed"),
    expired: tx("已放弃", "Gave up"), offline: tx("连不上（可能已切换）", "Unreachable (probably switched)"), local: tx("面板本机，不切换", "Panel machine, stays"),
    ssh: tx("SSH 直连，无需切换", "SSH, no switch needed"), skipped: tx("已停用", "Disabled"), unknown: tx("没有迁移任务", "No migration task"),
  } as Record<string, string>)[host.state] || host.state;
  const tone = (state: string) => state === "switched" ? "success" : state === "failed" || state === "expired" || state === "unknown" ? "danger" : pendingStates.has(state) || state === "offline" ? "warning" : "outline";
  return (
    <div className="space-y-3">
      <p className="text-muted-foreground">{tx("{by} 于 {at} 开始迁移到 {u}", "{by} started moving to {u} at {at}", { by: migration.by || "", at: formatTimestamp(migration.createdAt || ""), u: migration.newUrl || "" })}</p>
      <Step index={1} title={tx("下载迁移备份", "Download the migration backup")} done={downloaded}>
        {backups.error && !backups.data ? <ErrorNotice error={backups.error} onRetry={() => setTick((value) => value + 1)} compact />
          : !bundle ? <p className="flex items-center gap-2 text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{backups.data?.pending === false ? tx("还没有开始迁移之后的备份；可在上方「面板数据备份」点「立即备份」。", "No backup since the migration started; use Back up now in Panel data backup above.") : tx("正在生成迁移备份…", "Making the migration backup…")}</p>
          : <>
            <p>{tx("迁移备份：", "Migration backup: ")}<span className="font-mono text-xs">{bundle.name}</span>{tx("（{t}）。下载前设置加密口令，恢复时要用。", " ({t}). Set a passphrase to encrypt it; the restore asks for it.", { t: formatTimestamp(bundle.createdAt) })}</p>
            <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]">
              <Input className="w-auto h-9 rounded-lg border bg-background px-3" type="password" autoComplete="new-password" placeholder={tx("加密口令（至少 8 位）", "Passphrase (8+ characters)")} value={passphrase} onChange={(event) => setPassphrase(event.target.value)} />
              <Input className="w-auto h-9 rounded-lg border bg-background px-3" type="password" autoComplete="new-password" placeholder={tx("再输入一次", "Repeat")} value={again} onChange={(event) => setAgain(event.target.value)} />
              <Button size="sm" className="h-9" disabled={downloading || passphrase.length < 8 || passphrase !== again} onClick={() => {
                setDownloading(true);
                downloadPanelBackup(bundle.name, passphrase).then(() => { setDownloaded(true); setPassphrase(""); setAgain(""); toast(tx("已下载加密的迁移备份", "Encrypted migration backup downloaded")); }).catch((error) => toast(tx("下载失败", "Download failed"), errorMessage(error, t))).finally(() => setDownloading(false));
              }}>{downloading ? <LoadingState className="py-4" /> : <Download className="h-4 w-4" />}{tx("加密并下载", "Encrypt and download")}</Button>
            </div>
          </>}
      </Step>
      <Step index={2} title={tx("在新服务器上安装并恢复", "Install and restore on the new server")} done={Boolean(check?.proven)}>
        <ol className="list-decimal space-y-1 pl-5 text-muted-foreground">
          <li>{tx("在新服务器上安装同一版本的面板（当前 {v}），开放与旧面板相同的端口。", "Install the same panel version on the new server (now {v}) and open the same ports as here.", { v: release.data?.release?.current || "—" })}</li>
          <li>{tx("把下载的 .enc 文件复制过去，以 root 运行（会提示输入口令）：", "Copy the .enc file there and run as root (asks for the passphrase):")}<code className="mt-1 block break-all rounded bg-muted px-2 py-1 font-mono text-xs">/opt/server-panel/current/deploy/panel-restore.sh {bundle ? `${bundle.name}.enc` : "panel-backup-….tar.gz.enc"}</code></li>
          <li>{tx("恢复完成后点「检测新面板」。", "When the restore is done, use Check the new panel.")}</li>
        </ol>
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="outline" disabled={busy !== ""} onClick={onCheck}>{busy === "check" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Search className="h-4 w-4" />}{tx("检测新面板", "Check the new panel")}</Button>
          {check && <span className={cn("flex items-center gap-1 text-xs", check.proven ? "text-success" : check.ready ? "text-warning" : "text-destructive")}>{check.proven ? <CheckCircle2 className="h-3.5 w-3.5" /> : <XCircle className="h-3.5 w-3.5" />}{check.message}{check.version ? ` · ${check.version}` : ""}</span>}
        </div>
      </Step>
      <Step index={3} title={tx("把 Agent 移交新面板", "Hand the Agents to the new panel")} done={handedOverDone(migration)}>
        <p className="text-muted-foreground">{tx("可以在新面板就绪之前先移交：Agent 会一直等到新面板恢复好再切换。", "You can hand over before the new panel is ready: the Agents wait until it is restored, then switch.")}</p>
        {!migration.handoverAt ? (
          <Button size="sm" disabled={busy !== ""} onClick={onHandover}>{busy === "handover" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArrowRightLeft className="h-4 w-4" />}{tx("移交 Agent", "Hand over the Agents")}</Button>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <span>{tx("已切换 {a} · 等待 {b} · 失败 {c} · 其他 {d}", "Switched {a} · waiting {b} · failed {c} · other {d}", { a: count.switched, b: count.pending, c: count.failed, d: count.other })}</span>
              <Button size="sm" variant="ghost" className="h-7" disabled={busy !== ""} onClick={onRefresh}>{busy === "refresh" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}{tx("刷新状态", "Refresh")}</Button>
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
            {count.failed > 0 && <p className="text-xs text-muted-foreground">{tx("失败的主机可以「取消迁移」后重新开始，或在新面板上用「重新安装 Agent」的命令接入。", "For failed hosts, cancel and start again, or enrol them on the new panel with its Agent install command.")}</p>}
          </>
        )}
      </Step>
      <Button variant="outline" size="sm" className="border-destructive/50 text-destructive hover:bg-destructive/10" disabled={busy !== ""} onClick={onCancel}>{busy === "cancel" ? <Loader2 className="h-4 w-4 animate-spin" /> : <XCircle className="h-4 w-4" />}{tx("取消迁移", "Cancel the migration")}</Button>
    </div>
  );
}

function handedOverDone(migration: Migration) {
  return Boolean(migration.handoverAt) && migration.hosts.every((host) => !pendingStates.has(host.state) && host.state !== "offline" && host.state !== "failed" && host.state !== "expired" && host.state !== "unknown");
}
