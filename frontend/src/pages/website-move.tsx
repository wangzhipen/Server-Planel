// Moving a site to another host (internal/sitemove): choose the target and
// an optional database, then follow the steps.
import { useEffect, useState } from "react";
import { CheckCircle2, Circle, Loader2, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { formatBytes } from "@/lib/formatters";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/site-move";

type Step = { name: string; state: string; detail?: string };
type Job = { id: string; state: "running" | "done" | "failed"; error?: string; steps: Step[]; warnings?: string[] };
type HostRow = { id: string; name?: string; address?: string; os?: string; connectionMode?: string; enabled?: boolean };

const call = (body: object) => v8Api.call<{ job: Job }>("POST", "/api/v8/site-move", body);

export function SiteMoveDialog({ hostId, domain, onClose }: { hostId: string; domain: string; onClose: () => void }) {
  const { t, language } = useI18n();
  const said = (text: string) => (language === "en-US" ? englishServerMessage(text) || text : text);
  const [targets, setTargets] = useState<HostRow[] | null>(null);
  const [target, setTarget] = useState("");
  const [database, setDatabase] = useState("");
  const [disableSource, setDisableSource] = useState(false);
  const [job, setJob] = useState<Job | null>(null);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");

  useEffect(() => {
    v8Api.listHosts().then((result) => {
      const list = ((result.hosts || []) as HostRow[]).filter((host) => host.id !== hostId && host.enabled !== false && String(host.connectionMode || "").toLowerCase() === "agent" && !/windows/i.test(host.os || ""));
      setTargets(list);
      setTarget(list[0]?.id || "");
    }).catch((error) => { setTargets([]); setProblem(errorMessage(error, t)); });
  }, [hostId, t]);

  useEffect(() => {
    if (!job || job.state !== "running") return;
    const timer = window.setTimeout(() => call({ action: "status", id: job.id }).then((result) => setJob(result.job)).catch((error) => setProblem(errorMessage(error, t))), 2000);
    return () => window.clearTimeout(timer);
  }, [job, t]);

  async function start() {
    setBusy(true);
    setProblem("");
    try {
      setJob((await call({ action: "start", request: { sourceHost: hostId, targetHost: target, domain, database: database.trim(), disableSource } })).job);
    } catch (error) {
      setProblem(errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  const icon = (state: string) => state === "done" ? <CheckCircle2 className="h-4 w-4 text-success" /> : state === "failed" ? <XCircle className="h-4 w-4 text-destructive" /> : state === "running" ? <Loader2 className="h-4 w-4 animate-spin text-primary" /> : <Circle className="h-4 w-4 text-muted-foreground" />;
  const running = job?.state === "running";
  return <Dialog open onOpenChange={(open) => { if (!open && !running) onClose(); }}>
    <DialogContent className="max-w-lg">
      <DialogHeader><DialogTitle>{t("siteMove.title", { domain })}</DialogTitle><DialogDescription>{t("siteMove.description")}</DialogDescription></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        {!job ? <>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("siteMove.target")}</span>
            {targets === null ? <Loader2 className="h-4 w-4 animate-spin" /> : targets.length ? <Select className="h-9 w-full rounded-lg border bg-background px-3" value={target} onChange={(event) => setTarget(event.target.value)}>{targets.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}{host.address && host.name ? ` · ${host.address}` : ""}</option>)}</Select> : <p className="text-destructive">{t("siteMove.noTargets")}</p>}
          </label>
          <p className="text-xs text-muted-foreground">{t("siteMove.targetHint")}</p>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("siteMove.database")}</span><Input className="h-9 font-mono" value={database} maxLength={64} placeholder="wordpress" onChange={(event) => setDatabase(event.target.value)} /></label>
          <p className="text-xs text-muted-foreground">{t("siteMove.databaseHint")}</p>
          <label className="flex items-start gap-2"><Checkbox className="mt-0.5" checked={disableSource} onChange={(event) => setDisableSource(event.target.checked)} />{t("siteMove.disableSource")}</label>
        </> : <>
          <ul className="space-y-2">{job.steps.map((step) => <li key={step.name} className="flex items-start gap-2">{icon(step.state)}<span className="flex-1"><span className={step.state === "skipped" ? "text-muted-foreground" : ""}>{t(`siteMove.step_${step.name}`)}</span>{step.name === "pack" && step.state === "done" && step.detail ? <span className="text-xs text-muted-foreground"> · {formatBytes(Number(step.detail))}</span> : null}{step.state === "failed" && step.detail ? <span className="block text-xs text-destructive">{said(step.detail)}</span> : null}</span><span className="text-xs text-muted-foreground">{t(`siteMove.state_${step.state}`)}</span></li>)}</ul>
          {job.state === "done" && <p className="rounded-lg bg-success/10 p-2">{t("siteMove.done")} · {t("siteMove.dns")}</p>}
          {job.state === "failed" && <p className="rounded-lg bg-destructive/10 p-2 text-destructive">{t("siteMove.failed", { error: said(job.error || "") })}</p>}
          {Boolean(job.warnings?.length) && <div className="rounded-lg border border-warning/40 bg-warning/10 p-2 text-xs"><p className="font-medium">{t("siteMove.warnings")}</p>{job.warnings!.map((text) => <p key={text}>{said(text)}</p>)}</div>}
        </>}
        {problem && <p className="text-destructive">{problem}</p>}
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" disabled={running} onClick={onClose}>{t("siteMove.close")}</Button>
        {!job && <Button disabled={busy || !target} onClick={() => void start()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{busy ? t("siteMove.starting") : t("siteMove.start")}</Button>}
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}
