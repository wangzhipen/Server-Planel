// File distribution (plan C-14, internal/filedist): keep a file or folder on
// this host in step across several hosts, by hand or on a schedule.
import { useCallback, useEffect, useMemo, useState } from "react";
import { ArrowLeft, Loader2, Pencil, Play, Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { hostDisplayName } from "@/lib/host-name";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import "@/i18n/pages/file-dist";

type HostResult = { hostId: string; status: string; copied: number; unchanged: number; failed: number; error?: string };
type Run = { id: string; status: string; startedAt: string; finishedAt?: string; files: number; bytes: number; error?: string; hosts: HostResult[] };
export type DistJob = { id: string; name: string; sourceHostId: string; sourcePath: string; targets: string[]; destination: string; intervalMinutes: number; paused?: boolean; lastRun?: Run };
type HostRow = { id: string; name?: string; address?: string; os?: string; connectionMode?: string; enabled?: boolean };
type Draft = { id?: string; name: string; sourcePath: string; targets: string[]; destination: string; intervalMinutes: number; paused: boolean };

const BASE = "/api/v8/file-distributions";
const INTERVALS = [0, 15, 30, 60, 360, 720, 1440, 10080];

/** The hosts a distribution can reach: enabled Linux hosts on the Agent. */
export function distTargets(hosts: HostRow[], sourceHostId: string): HostRow[] {
  return hosts.filter((host) => host.id !== sourceHostId && host.enabled !== false && String(host.connectionMode || "").toLowerCase() === "agent" && !/windows/i.test(host.os || ""));
}

/** The folder name a source path ends in, as the default name of a job. */
export function distName(path: string): string {
  const trimmed = path.replace(/\/+$/, "");
  return trimmed.split("/").pop() || trimmed || "/";
}

export function FileDistDialog({ hostId, path, onClose }: { hostId: string; path: string; onClose: () => void }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const said = useCallback((text: string) => (language === "en-US" ? englishServerMessage(text) || text : text), [language]);
  const [jobs, setJobs] = useState<DistJob[] | null>(null);
  const [hosts, setHosts] = useState<HostRow[]>([]);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const targets = useMemo(() => distTargets(hosts, hostId), [hosts, hostId]);
  const hostName = (id: string) => hostDisplayName(id, hosts, t);
  const intervalLabel = (minutes: number) => minutes === 0 ? t("fileDist.manual") : t("fileDist.every", { n: minutes === 10080 ? t("fileDist.week") : minutes === 1440 ? t("fileDist.day") : minutes >= 60 ? t("fileDist.hours", { n: minutes / 60 }) : t("fileDist.minutes", { n: minutes }) });

  const load = useCallback(async () => {
    try {
      const result = await v8Api.call<{ jobs: DistJob[] }>("GET", BASE);
      setJobs((result.jobs || []).filter((job) => job.sourceHostId === hostId));
    } catch (error) {
      setJobs([]);
      setProblem(errorMessage(error, t));
    }
  }, [hostId, t]);

  useEffect(() => {
    void load();
    v8Api.listHosts().then((result) => setHosts((result.hosts || []) as HostRow[])).catch(() => setHosts([]));
  }, [load]);

  const running = Boolean(jobs?.some((job) => job.lastRun?.status === "running"));
  useEffect(() => {
    if (!running) return;
    const timer = window.setTimeout(() => void load(), 3000);
    return () => window.clearTimeout(timer);
  }, [running, jobs, load]);

  function startNew() {
    setProblem("");
    setDraft({ name: distName(path), sourcePath: path, targets: [], destination: path.replace(/\/[^/]*\/?$/, "") || "/srv", intervalMinutes: 0, paused: false });
  }

  async function act(work: () => Promise<void>) {
    setBusy(true);
    setProblem("");
    try {
      await work();
    } catch (error) {
      setProblem(said(errorMessage(error, t)));
    } finally {
      setBusy(false);
    }
  }

  const save = (run: boolean) => act(async () => {
    if (!draft) return;
    const saved = await v8Api.call<{ job: DistJob }>("POST", BASE, { ...draft, sourceHostId: hostId });
    if (run && saved.job?.id) await v8Api.call("POST", `${BASE}/${encodeURIComponent(saved.job.id)}/run`);
    toast(run ? t("fileDist.started") : t("fileDist.savedToast"));
    setDraft(null);
    await load();
  });
  const runNow = (job: DistJob) => act(async () => {
    await v8Api.call("POST", `${BASE}/${encodeURIComponent(job.id)}/run`);
    toast(t("fileDist.started"));
    await load();
  });
  const remove = (job: DistJob) => act(async () => {
    if (!(await confirm(t("fileDist.deleteAsk", { name: job.name }), { destructive: true, confirmLabel: t("fileDist.delete") }))) return;
    await v8Api.call("DELETE", `${BASE}/${encodeURIComponent(job.id)}`);
    toast(t("fileDist.deleted"));
    await load();
  });

  const statusVariant = (status: string) => status === "done" ? "success" : status === "running" ? "default" : status === "partial" ? "warning" : "danger";
  const toggleTarget = (id: string, on: boolean) => setDraft((value) => value && { ...value, targets: on ? [...value.targets, id] : value.targets.filter((item) => item !== id) });

  return <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent className="max-w-2xl">
      <DialogHeader><DialogTitle>{t("fileDist.title")}</DialogTitle><DialogDescription>{t("fileDist.description")}</DialogDescription></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        {draft ? <>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("fileDist.name")}</span><Input className="h-9" value={draft.name} maxLength={80} onChange={(event) => setDraft({ ...draft, name: event.target.value })} /></label>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("fileDist.source")}</span><Input className="h-9 font-mono" value={draft.sourcePath} onChange={(event) => setDraft({ ...draft, sourcePath: event.target.value })} /><span className="text-xs text-muted-foreground">{t("fileDist.sourceHint")}</span></label>
          <div className="space-y-1"><span className="text-muted-foreground">{t("fileDist.targets")}</span>
            {targets.length ? <div className="grid max-h-40 gap-1 overflow-y-auto rounded-lg border p-2 sm:grid-cols-2">{targets.map((host) => <label key={host.id} className="flex items-center gap-2"><Checkbox checked={draft.targets.includes(host.id)} onChange={(event) => toggleTarget(host.id, event.target.checked)} /><span className="truncate">{host.name || host.address}</span></label>)}</div> : <p className="text-destructive">{t("fileDist.noTargets")}</p>}
            <span className="text-xs text-muted-foreground">{t("fileDist.targetsHint")}</span>
          </div>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("fileDist.destination")}</span><Input className="h-9 font-mono" value={draft.destination} onChange={(event) => setDraft({ ...draft, destination: event.target.value })} /><span className="text-xs text-muted-foreground">{t("fileDist.destinationHint")}</span></label>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("fileDist.schedule")}</span>
            <Select className="h-9 w-full rounded-lg border bg-background px-3" value={String(draft.intervalMinutes)} onChange={(event) => setDraft({ ...draft, intervalMinutes: Number(event.target.value) })}>{INTERVALS.map((minutes) => <option key={minutes} value={minutes}>{intervalLabel(minutes)}</option>)}</Select>
          </label>
          {draft.intervalMinutes > 0 && <label className="flex items-center gap-2"><Checkbox checked={draft.paused} onChange={(event) => setDraft({ ...draft, paused: event.target.checked })} />{t("fileDist.paused")}</label>}
        </> : jobs === null ? <Loader2 className="h-4 w-4 animate-spin" /> : <>
          <div className="flex items-center justify-between"><span className="font-medium">{t("fileDist.saved")}</span><Button size="sm" variant="outline" disabled={busy} onClick={startNew}><Plus className="h-4 w-4" />{t("fileDist.new")}</Button></div>
          {jobs.length === 0 ? <p className="text-muted-foreground">{t("fileDist.none")}</p> : <ul className="space-y-2">{jobs.map((job) => {
            const run = job.lastRun;
            return <li key={job.id} className="space-y-1 rounded-lg border p-2">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{job.name}</span>
                {run && <Badge variant={statusVariant(run.status)}>{t(`fileDist.status_${run.status}`)}</Badge>}
                {job.paused && <Badge variant="secondary">{t("fileDist.pausedBadge")}</Badge>}
                <span className="ml-auto flex gap-1">
                  <Button size="sm" variant="outline" disabled={busy || run?.status === "running"} onClick={() => void runNow(job)}><Play className="h-4 w-4" />{t("fileDist.run")}</Button>
                  <Button size="sm" variant="ghost" aria-label={t("fileDist.edit")} disabled={busy} onClick={() => { setProblem(""); setDraft({ id: job.id, name: job.name, sourcePath: job.sourcePath, targets: job.targets, destination: job.destination, intervalMinutes: job.intervalMinutes, paused: Boolean(job.paused) }); }}><Pencil className="h-4 w-4" /></Button>
                  <Button size="sm" variant="ghost" aria-label={t("fileDist.delete")} disabled={busy || run?.status === "running"} onClick={() => void remove(job)}><Trash2 className="h-4 w-4" /></Button>
                </span>
              </div>
              <p className="font-mono text-xs text-muted-foreground">{job.sourcePath} → {job.destination} · {intervalLabel(job.intervalMinutes)}</p>
              <p className="text-xs text-muted-foreground">{run ? `${t("fileDist.lastRun", { when: formatTimestamp(run.startedAt) })} · ${t("fileDist.summary", { files: run.files, size: formatBytes(run.bytes) })}` : t("fileDist.never")}</p>
              {run?.error && <p className="text-xs text-destructive">{said(run.error)}</p>}
              {run && <ul className="space-y-0.5 text-xs">{run.hosts.map((item) => <li key={item.hostId} className="flex flex-wrap gap-x-2">
                <span className="font-medium">{hostName(item.hostId)}</span>
                <span className={item.status === "failed" ? "text-destructive" : "text-muted-foreground"}>{t(`fileDist.host_${item.status}`)}</span>
                {item.status !== "waiting" && <span className="text-muted-foreground">{t("fileDist.hostCounts", { copied: item.copied, unchanged: item.unchanged, failed: item.failed })}</span>}
                {item.error && <span className="text-destructive">{said(item.error)}</span>}
              </li>)}</ul>}
            </li>;
          })}</ul>}
        </>}
        {problem && <p role="alert" className="whitespace-pre-wrap text-destructive">{problem}</p>}
      </DialogBody>
      <DialogFooter>
        {draft ? <>
          <Button variant="outline" disabled={busy} onClick={() => { setProblem(""); setDraft(null); }}><ArrowLeft className="h-4 w-4" />{t("fileDist.back")}</Button>
          <Button variant="outline" loading={busy} disabled={!draft.targets.length} onClick={() => void save(false)}>{t("fileDist.save")}</Button>
          <Button loading={busy} disabled={!draft.targets.length} onClick={() => void save(true)}><Play className="h-4 w-4" />{t("fileDist.saveRun")}</Button>
        </> : <Button variant="outline" disabled={busy} onClick={onClose}>{t("fileDist.close")}</Button>}
      </DialogFooter>
      {confirmDialog}
    </DialogContent>
  </Dialog>;
}
