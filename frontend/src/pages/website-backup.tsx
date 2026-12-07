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
import "@/i18n/pages/website-backup";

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
      toast(t("websiteBackup.loadingBackupsFailed"), errorMessage(error, t));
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
      const source = siteSource(hostId, domain, root, t("websiteBackup.site", { d: domain }));
      const check = await v8Api.preflightBackup({ source, storageId: "local" });
      if (check.status === "BLOCKED") {
        const reasons = ((check.checks || []) as Array<Record<string, string>>).filter((item) => String(item.status).toUpperCase() === "BLOCKED").map((item) => item.detail || item.key).join("；");
        throw new Error(reasons || t("websiteBackup.preflightBlocked"));
      }
      const planned = await v8Api.planBackup({ source, storageId: "local" });
      if (planned.plan.canExecute !== true) throw new Error((Array.isArray(planned.plan.warnings) ? planned.plan.warnings.map(String).join("；") : "") || t("websiteBackup.cannotBackUpYet"));
      await v8Api.createBackupArtifact({ source, planId: String(planned.plan.id || ""), storageId: "local", policyId: "", confirm: true, idempotencyKey: createRequestId() });
      toast(t("websiteBackup.backupStarted"), t("websiteBackup.itAppearsInThe"));
      await load();
    } catch (error) {
      toast(t("websiteBackup.backupFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function saveSchedule(enabled: boolean) {
    setBusy("policy");
    try {
      if (policy) {
        if (!enabled) {
          if (!await confirm(t("websiteBackup.stopScheduledBackupsExisting"), { title: t("websiteBackup.stopScheduledBackups"), confirmLabel: t("websiteBackup.stop"), destructive: true })) return;
          await v8Api.deleteBackupPolicy(policy.id, { confirm: true });
        } else {
          // Preserve the policy ID and existing schedule if validation/storage
          // fails; archives and scheduler state may still reference this ID.
          await v8Api.updateBackupPolicy(policy.id, { ...policy, schedule, retentionCount: keep, maxAgeDays: Math.max(keep * (schedule === "weekly" ? 7 : 1), 7), enabled: true });
        }
      } else if (enabled) {
        await v8Api.createBackupPolicy({ id: "", name: t("websiteBackup.siteBackup", { d: domain }), source: siteSource(hostId, domain, root, t("websiteBackup.site", { d: domain })), storageId: "local", schedule, cron: "", retentionCount: keep, maxAgeDays: Math.max(keep * (schedule === "weekly" ? 7 : 1), 7), enabled: true });
      }
      toast(enabled ? t("websiteBackup.scheduleSaved") : t("websiteBackup.scheduledBackupsStopped"), domain);
      await load();
    } catch (error) {
      toast(t("websiteBackup.saveFailed"), errorMessage(error, t));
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
      toast(t("websiteBackup.downloadFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  const stateBadge = (item: V8BackupArtifact) => item.state === "succeeded" ? <Badge variant={item.verification === "verified" ? "success" : "secondary"}>{item.verification === "verified" ? t("websiteBackup.verified") : t("websiteBackup.done")}</Badge> : item.state === "failed" ? <Badge variant="danger">{t("websiteBackup.failed")}</Badge> : ["cancelled", "expired", "interrupted"].includes(item.state) ? <Badge variant="secondary">{statusText(item.state, t)}</Badge> : <Badge variant="outline"><Loader2 className="h-3 w-3 animate-spin" />{t("websiteBackup.running")}</Badge>;

  return (
    <Dialog open={open} onOpenChange={(value) => !busy && onOpenChange(value)}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Archive className="h-5 w-5" />{t("websiteBackup.siteBackup2")} · {domain}</DialogTitle>
          <DialogDescription>{t("websiteBackup.backsUpToThe", { root })}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4 text-sm">
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border p-3">
            <div>
              <p className="font-medium">{t("websiteBackup.backUpNow")}</p>
              <p className="text-xs text-muted-foreground">{t("websiteBackup.packsTheWholeSite")}</p>
            </div>
            <Button onClick={() => void backupNow()} disabled={Boolean(busy)}>{busy === "now" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Archive className="h-4 w-4" />}{t("websiteBackup.startBackup")}</Button>
          </div>

          <div className="space-y-3 rounded-xl border p-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="flex items-center gap-2 font-medium"><CalendarClock className="h-4 w-4" />{t("websiteBackup.scheduledBackups")}</p>
              {policy ? <Badge variant={policy.enabled ? "success" : "secondary"}>{policy.enabled ? t("websiteBackup.on") : t("websiteBackup.off")}</Badge> : <Badge variant="secondary">{t("websiteBackup.off2")}</Badge>}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Select value={schedule} onChange={(event) => setSchedule(event.target.value as "daily" | "weekly")} className="w-auto h-9 rounded-lg border bg-background px-3">
                <option value="daily">{t("websiteBackup.daily")}</option>
                <option value="weekly">{t("websiteBackup.weekly")}</option>
              </Select>
              <span>{t("websiteBackup.keepTheLast")}</span>
              <Input type="number" min={1} max={365} value={keep} onChange={(event) => setKeep(Math.max(1, Math.min(365, Number(event.target.value) || 1)))} className="h-9 w-20 rounded-lg border bg-background px-3" />
              <span>{t("websiteBackup.copies")}</span>
              <div className="ml-auto flex gap-2">
                {policy && <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => void saveSchedule(false)} disabled={Boolean(busy)}>{t("websiteBackup.stop")}</Button>}
                <Button size="sm" variant="outline" onClick={() => void saveSchedule(true)} disabled={Boolean(busy)}>{busy === "policy" && <Loader2 className="h-4 w-4 animate-spin" />}{policy ? t("websiteBackup.update") : t("websiteBackup.turnOn")}</Button>
              </div>
            </div>
            {policy?.lastRunAt && <p className="text-xs text-muted-foreground">{t("websiteBackup.lastRun", { t: new Date(policy.lastRunAt).toLocaleString(uiLocale()), r: policy.lastResult || "—" })}{policy.nextRunAt ? t("websiteBackup.next", { n: new Date(policy.nextRunAt).toLocaleString(uiLocale()) }) : ""}</p>}
          </div>

          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <p className="font-medium">{t("websiteBackup.backups")}</p>
              <div className="flex gap-1">
                <Button size="sm" variant="ghost" onClick={() => void load()}><RefreshCw className="h-4 w-4" />{t("common.refresh")}</Button>
                <Button size="sm" variant="ghost" onClick={() => { onOpenChange(false); window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: "/backups" } })); }}><ExternalLink className="h-4 w-4" />{t("websiteBackup.restoreInBackupCenter")}</Button>
              </div>
            </div>
            {artifacts === null ? <LoadingState className="py-6" /> : artifacts.length === 0 ? <p className="rounded-lg border border-dashed p-4 text-center text-muted-foreground">{t("websiteBackup.noBackupsOfThis")}</p> : (
              <ul className="max-h-64 divide-y overflow-auto rounded-xl border">
                {artifacts.slice(0, 30).map((item) => (
                  <li key={item.id} className="flex flex-wrap items-center gap-3 px-3 py-2">
                    <span className="num min-w-36 text-xs">{new Date(item.createdAt).toLocaleString(uiLocale())}</span>
                    {stateBadge(item)}
                    <span className="num text-xs text-muted-foreground">{item.size ? formatBytes(item.size) : "—"}</span>
                    {item.policyId && <span className="text-xs text-muted-foreground">{t("websiteBackup.scheduled")}</span>}
                    <Button size="sm" variant="ghost" className="ml-auto" onClick={() => void download(item)} disabled={item.state !== "succeeded" || Boolean(busy)}>{busy === item.id ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}{t("websiteBackup.download")}</Button>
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
