import { LoadingState } from "@/components/ui/states";
import { uiLocale } from "@/lib/formatters";
import { useCallback, useEffect, useState } from "react";
import { statusText } from "@/i18n/status";
import { Archive, CalendarClock, Download, ExternalLink, Loader2, RefreshCw } from "lucide-react";
import { v8Api, type V8BackupArtifact, type V8BackupPolicy, type V8BackupSource } from "@/api/v8";
import { fetchArchive } from "@/lib/backup-download";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatBytes } from "@/lib/formatters";
import { createRequestId } from "@/lib/request-id";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";

/** The backup-center source for one site's root folder. */
function siteSource(hostId: string, domain: string, root: string, label: string): V8BackupSource {
  return { id: `site-${domain}`, kind: "files", name: label, path: root, engine: "", port: 0, database: "", credentialId: "", hostId, applicationInstanceId: "", includes: [], excludes: [] };
}

// Archive listings omit the source path, so the stable source id counts too.
const sameSource = (source: { id?: string; hostId?: string; path?: string; kind?: string } | undefined, hostId: string, root: string, domain: string) => source?.kind === "files" && source.hostId === hostId && (source.id === `site-${domain}` || (source.path || "").replace(/\/+$/, "") === root.replace(/\/+$/, ""));

export function siteCovered(source: Partial<V8BackupSource>, hostId: string, root: string, domain: string) { return sameSource(source, hostId, root, domain); }

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

/** sitePolicy is the daily backup a new site gets unless the box is
 * unticked (delivery plan 2.4): the site folder, seven copies kept. */
export function sitePolicy(hostId: string, domain: string, root: string, tx: Tx): V8BackupPolicy {
  return { id: "", name: tx("网站 {d} 定时备份", "Site {d} backup", { d: domain }), source: siteSource(hostId, domain, root, tx("网站 {d}", "Site {d}", { d: domain })), storageId: "local", schedule: "daily", cron: "", retentionCount: 7, maxAgeDays: 7, enabled: true } as V8BackupPolicy;
}

/**
 * removeSiteBackups deletes the scheduled backups of a site that is being
 * deleted, so they do not back up a leftover folder and then fail every day
 * (found in acceptance, r390). Archives already made are kept.
 */
export async function removeSiteBackups(hostId: string, domain: string, root: string): Promise<number> {
  const policies = await v8Api.listBackupPolicies();
  const matching = (policies.policies || []).filter((item) => sameSource(item.source as V8BackupSource, hostId, root, domain));
  for (const policy of matching) await v8Api.deleteBackupPolicy(String(policy.id), { confirm: true });
  return matching.length;
}

/** ensureSiteBackup adds the daily backup of a site that was just created,
 * unless a policy already covers its folder. */
export async function ensureSiteBackup(hostId: string, domain: string, root: string, tx: Tx): Promise<"created" | "exists"> {
  const policies = await v8Api.listBackupPolicies();
  if ((policies.policies || []).some((item) => sameSource(item.source as V8BackupSource, hostId, root, domain))) return "exists";
  await v8Api.createBackupPolicy(sitePolicy(hostId, domain, root, tx));
  return "created";
}

/** Backs up a site's folder through the backup center: now, on a schedule,
 * and lists its archives for download. Restores stay in the backup center. */
export function SiteBackupDialog({ hostId, domain, root, open, onOpenChange }: { hostId: string; domain: string; root: string; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [artifacts, setArtifacts] = useState<V8BackupArtifact[] | null>(null);
  const [policy, setPolicy] = useState<V8BackupPolicy | null>(null);
  const [busy, setBusy] = useState("");
  const [schedule, setSchedule] = useState<"daily" | "weekly">("daily");
  const [keep, setKeep] = useState(7);

  const load = useCallback(async () => {
    try {
      const [list, policies] = await Promise.all([v8Api.listBackupArtifacts({ query: `?hostId=${encodeURIComponent(hostId)}` }), v8Api.listBackupPolicies()]);
      setArtifacts((list.artifacts || []).filter((item) => sameSource(item.source, hostId, root, domain)).sort((a, b) => String(b.createdAt).localeCompare(String(a.createdAt))));
      const found = (policies.policies || []).find((item) => sameSource(item.source as V8BackupSource, hostId, root, domain)) as unknown as V8BackupPolicy | undefined;
      setPolicy(found || null);
      if (found) {
        setSchedule(found.schedule === "weekly" ? "weekly" : "daily");
        setKeep(found.retentionCount || 7);
      }
    } catch (error) {
      setArtifacts([]);
      toast(tx("读取备份失败", "Loading backups failed"), errorMessage(error, t));
    }
  }, [hostId, root, domain, t, toast, tx]);

  useEffect(() => { if (open) { setArtifacts(null); void load(); } }, [open, load]);
  const running = (artifacts || []).some((item) => !["succeeded", "failed", "cancelled", "expired", "interrupted"].includes(item.state));
  useEffect(() => {
    if (!open || !running) return;
    const timer = window.setInterval(() => void load(), 4000);
    return () => window.clearInterval(timer);
  }, [open, running, load]);

  async function backupNow() {
    setBusy("now");
    try {
      const source = siteSource(hostId, domain, root, tx("网站 {d}", "Site {d}", { d: domain }));
      const check = await v8Api.preflightBackup({ source, storageId: "local" });
      if (check.status === "BLOCKED") {
        const reasons = ((check.checks || []) as Array<Record<string, string>>).filter((item) => String(item.status).toUpperCase() === "BLOCKED").map((item) => item.detail || item.key).join("；");
        throw new Error(reasons || tx("预检未通过", "Preflight blocked"));
      }
      const planned = await v8Api.planBackup({ source, storageId: "local" });
      if (planned.plan.canExecute !== true) throw new Error((Array.isArray(planned.plan.warnings) ? planned.plan.warnings.map(String).join("；") : "") || tx("暂时不能备份", "Cannot back up yet"));
      await v8Api.createBackupArtifact({ source, planId: String(planned.plan.id || ""), storageId: "local", policyId: "", confirm: true, idempotencyKey: createRequestId() });
      toast(tx("备份已开始", "Backup started"), tx("完成后显示在下方列表", "It appears in the list below when done"));
      await load();
    } catch (error) {
      toast(tx("备份失败", "Backup failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function saveSchedule(enabled: boolean) {
    setBusy("policy");
    try {
      if (policy) {
        if (!enabled) {
          if (!await confirm(tx("停止定时备份？已有的备份文件会保留。", "Stop scheduled backups? Existing archives are kept."), { title: tx("停止定时备份", "Stop scheduled backups"), confirmLabel: tx("停止", "Stop"), destructive: true })) return;
          await v8Api.deleteBackupPolicy(policy.id, { confirm: true });
        } else {
          // Preserve the policy ID and existing schedule if validation/storage
          // fails; archives and scheduler state may still reference this ID.
          await v8Api.updateBackupPolicy(policy.id, { ...policy, schedule, retentionCount: keep, maxAgeDays: Math.max(keep * (schedule === "weekly" ? 7 : 1), 7), enabled: true });
        }
      } else if (enabled) {
        await v8Api.createBackupPolicy({ id: "", name: tx("网站 {d} 定时备份", "Site {d} backup", { d: domain }), source: siteSource(hostId, domain, root, tx("网站 {d}", "Site {d}", { d: domain })), storageId: "local", schedule, cron: "", retentionCount: keep, maxAgeDays: Math.max(keep * (schedule === "weekly" ? 7 : 1), 7), enabled: true });
      }
      toast(enabled ? tx("定时备份已保存", "Schedule saved") : tx("已停止定时备份", "Scheduled backups stopped"), domain);
      await load();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function download(item: V8BackupArtifact) {
    setBusy(item.id);
    try {
      const response = await fetchArchive(item, v8Api);
      const url = URL.createObjectURL(await response.blob());
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = `${domain}-${String(item.createdAt).slice(0, 10)}.${item.format || "tar.gz"}`;
      anchor.click();
      URL.revokeObjectURL(url);
    } catch (error) {
      toast(tx("下载失败", "Download failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  const stateBadge = (item: V8BackupArtifact) => item.state === "succeeded" ? <Badge variant={item.verification === "verified" ? "success" : "secondary"}>{item.verification === "verified" ? tx("已校验", "Verified") : tx("完成", "Done")}</Badge> : item.state === "failed" ? <Badge variant="danger">{tx("失败", "Failed")}</Badge> : ["cancelled", "expired", "interrupted"].includes(item.state) ? <Badge variant="secondary">{statusText(item.state, t)}</Badge> : <Badge variant="outline"><Loader2 className="h-3 w-3 animate-spin" />{tx("进行中", "Running")}</Badge>;

  return (
    <Dialog open={open} onOpenChange={(value) => !busy && onOpenChange(value)}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Archive className="h-5 w-5" />{tx("网站备份", "Site backup")} · {domain}</DialogTitle>
          <DialogDescription>{tx("备份网站目录 {root} 到备份中心，可下载或在备份中心一键恢复（恢复前会自动做一次安全备份）。", "Backs up {root} to the backup center; download it or restore from the backup center (a safety backup is taken first).", { root })}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4 text-sm">
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border p-3">
            <div>
              <p className="font-medium">{tx("立即备份", "Back up now")}</p>
              <p className="text-xs text-muted-foreground">{tx("打包整个网站目录，通常几秒到几分钟。", "Packs the whole site folder; seconds to minutes.")}</p>
            </div>
            <Button onClick={() => void backupNow()} disabled={Boolean(busy)}>{busy === "now" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Archive className="h-4 w-4" />}{tx("开始备份", "Start backup")}</Button>
          </div>

          <div className="space-y-3 rounded-xl border p-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="flex items-center gap-2 font-medium"><CalendarClock className="h-4 w-4" />{tx("定时备份", "Scheduled backups")}</p>
              {policy ? <Badge variant={policy.enabled ? "success" : "secondary"}>{policy.enabled ? tx("已开启", "On") : tx("已停用", "Off")}</Badge> : <Badge variant="secondary">{tx("未开启", "Off")}</Badge>}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Select value={schedule} onChange={(event) => setSchedule(event.target.value as "daily" | "weekly")} className="w-auto h-9 rounded-lg border bg-background px-3">
                <option value="daily">{tx("每天", "Daily")}</option>
                <option value="weekly">{tx("每周", "Weekly")}</option>
              </Select>
              <span>{tx("保留最近", "Keep the last")}</span>
              <Input type="number" min={1} max={365} value={keep} onChange={(event) => setKeep(Math.max(1, Math.min(365, Number(event.target.value) || 1)))} className="h-9 w-20 rounded-lg border bg-background px-3" />
              <span>{tx("份", "copies")}</span>
              <div className="ml-auto flex gap-2">
                {policy && <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => void saveSchedule(false)} disabled={Boolean(busy)}>{tx("停止", "Stop")}</Button>}
                <Button size="sm" variant="outline" onClick={() => void saveSchedule(true)} disabled={Boolean(busy)}>{busy === "policy" && <Loader2 className="h-4 w-4 animate-spin" />}{policy ? tx("更新", "Update") : tx("开启", "Turn on")}</Button>
              </div>
            </div>
            {policy?.lastRunAt && <p className="text-xs text-muted-foreground">{tx("上次执行：{t}（{r}）", "Last run: {t} ({r})", { t: new Date(policy.lastRunAt).toLocaleString(uiLocale()), r: policy.lastResult || "—" })}{policy.nextRunAt ? tx("；下次：{n}", "; next: {n}", { n: new Date(policy.nextRunAt).toLocaleString(uiLocale()) }) : ""}</p>}
          </div>

          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <p className="font-medium">{tx("备份记录", "Backups")}</p>
              <div className="flex gap-1">
                <Button size="sm" variant="ghost" onClick={() => void load()}><RefreshCw className="h-4 w-4" />{t("common.refresh")}</Button>
                <Button size="sm" variant="ghost" onClick={() => { onOpenChange(false); window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: "/backups" } })); }}><ExternalLink className="h-4 w-4" />{tx("去备份中心恢复", "Restore in backup center")}</Button>
              </div>
            </div>
            {artifacts === null ? <LoadingState className="py-6" /> : artifacts.length === 0 ? <p className="rounded-lg border border-dashed p-4 text-center text-muted-foreground">{tx("还没有这个网站的备份", "No backups of this site yet")}</p> : (
              <ul className="max-h-64 divide-y overflow-auto rounded-xl border">
                {artifacts.slice(0, 30).map((item) => (
                  <li key={item.id} className="flex flex-wrap items-center gap-3 px-3 py-2">
                    <span className="num min-w-36 text-xs">{new Date(item.createdAt).toLocaleString(uiLocale())}</span>
                    {stateBadge(item)}
                    <span className="num text-xs text-muted-foreground">{item.size ? formatBytes(item.size) : "—"}</span>
                    {item.policyId && <span className="text-xs text-muted-foreground">{tx("定时", "Scheduled")}</span>}
                    <Button size="sm" variant="ghost" className="ml-auto" onClick={() => void download(item)} disabled={item.state !== "succeeded" || Boolean(busy)}>{busy === item.id ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}{tx("下载", "Download")}</Button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </div>
        {confirmDialog}
      </DialogContent>
    </Dialog>
  );
}
