import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { ErrorNotice } from "@/components/error-notice";
import { ObjectHistory } from "@/components/object-history";
import { statusText } from "@/i18n/status";
import { useEffect, useMemo, useState } from "react";
import { Eye, History, Loader2, Plus, RefreshCw, RotateCw, Save, Trash2 } from "lucide-react";
import { v8Api, type V8DockerAction } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { VersionsDialog, keepVersion } from "@/pages/file-tools";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
import { TrialOption, trialDefault, trialPayload, useTrialLine, type TrialRecord } from "@/components/trial/trial-option";
import "@/i18n/pages/compose-manage";

/* One Compose project in depth: service health, the compose file with its
   history, the .env with secrets masked, and pull-and-recreate. */

export type ComposeService = { service: string; name: string; image: string; state: string; health?: string; status: string; ports?: string };
type EnvEntry = { key: string; value: string; secret: boolean; keep?: boolean };
type Project = { file: string; content: string; env: EnvEntry[]; envExists: boolean; services: ComposeService[]; psError?: string };

const MASK = "••••••";
const base = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/compose`;

/** Counts for the health line: running, healthy, unhealthy, stopped. */
export function healthSummary(services: ComposeService[]) {
  const running = services.filter((item) => item.state === "running").length;
  return {
    total: services.length,
    running,
    healthy: services.filter((item) => item.health === "healthy").length,
    unhealthy: services.filter((item) => item.health === "unhealthy").length,
    starting: services.filter((item) => item.health === "starting").length,
    stopped: services.length - running,
  };
}

function blankAction(action: string, composeFile: string): V8DockerAction {
  return { action, composeFile, confirm: true, containerId: "", containerName: "", imageRef: "", commandProfile: "", cpuMilli: 0, memoryMiB: 0, imageId: "", volumeName: "", networkId: "", networkName: "", networkDriver: "", tail: 100 };
}

async function runTask(hostId: string, action: string, file: string, fallback: string) {
  const result = await v8Api.dockerAction(hostId, blankAction(action, file));
  const taskId = String((result.task as { id?: unknown } | undefined)?.id || "");
  if (!result.success || !taskId) throw new Error(fallback);
  for (let attempt = 0; attempt < 300; attempt += 1) {
    const state = await v8Api.getTask(taskId);
    const status = String(state.task?.status || "").toLowerCase();
    if (status === "success") return;
    if (["failed", "cancelled", "interrupted"].includes(status)) throw new Error(String(state.task?.errorMessage || state.task?.message || fallback));
    await new Promise((resolve) => window.setTimeout(resolve, 2000));
  }
  throw new Error(fallback);
}

export function ComposeManageDialog({ hostId, file, name, onClose }: { hostId: string; file: string; name: string; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [tab, setTab] = useState<"services" | "file" | "env" | "history">("services");
  const project = useV8Query((signal) => v8Api.call<{ project: Project }>("GET", `${base(hostId)}/project?file=${encodeURIComponent(file)}`, undefined, { signal }).then((response) => response.project), [hostId, file], { passSignal: true, timeoutMs: 60000, dedupKey: `compose-project-${hostId}-${file}` });
  const [content, setContent] = useState<string | null>(null);
  const [env, setEnv] = useState<EnvEntry[] | null>(null);
  const [busy, setBusy] = useState("");
  const [trial, setTrial] = useState(trialDefault);
  const trialLine = useTrialLine();
  const [history, setHistory] = useState(false);
  const [output, setOutput] = useState("");
  const data = project.data;
  // Masked secrets start as "keep": the host keeps its value unless changed.
  const initialEnv = useMemo(() => (data?.env || []).map((entry) => (entry.secret ? { ...entry, keep: true } : entry)), [data]);
  useEffect(() => { if (data) { setContent((current) => current ?? data.content); setEnv((current) => current ?? initialEnv); } }, [data, initialEnv]);
  const fileDirty = data !== undefined && content !== null && content !== data.content;
  const envDirty = data !== undefined && env !== null && JSON.stringify(env) !== JSON.stringify(initialEnv);
  const summary = healthSummary(data?.services || []);

  async function saveFile(up: boolean) {
    if (!data || content === null) return;
    if (up && !await confirm(t("composeManage.savesThenRunsDocker"), { title: t("composeManage.saveAndDeploy"), confirmLabel: t("composeManage.saveAndDeploy") })) return;
    setBusy(up ? "file-up" : "file");
    setOutput("");
    try {
      // The previous content goes into the panel's file history first.
      await keepVersion(hostId, data.file, data.content);
      const response = await v8Api.call<{ output?: string; trial?: TrialRecord | null }>("PUT", `${base(hostId)}/project`, { file: data.file, content, up, trial: trialPayload(trial, up) });
      setOutput(response.output || "");
      toast(up ? t("composeManage.savedAndDeployed") : t("composeManage.savedDockerComposeAccepted"), trialLine(response.trial, trial.minutes) || name);
      setContent(null);
      setEnv(null);
      project.reload();
    } catch (error) {
      toast(t("composeManage.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function saveEnv(up: boolean) {
    if (!data || env === null) return;
    if (up && !await confirm(t("composeManage.savesEnvThenRuns"), { title: t("composeManage.saveAndDeploy"), confirmLabel: t("composeManage.saveAndDeploy") })) return;
    setBusy(up ? "env-up" : "env");
    setOutput("");
    try {
      const entries = env.filter((entry) => entry.key.trim()).map((entry) => ({ key: entry.key.trim(), value: entry.keep ? "" : entry.value, keep: Boolean(entry.keep), secret: entry.secret }));
      const response = await v8Api.call<{ output?: string; trial?: TrialRecord | null }>("PUT", `${base(hostId)}/env`, { file: data.file, entries, up, trial: trialPayload(trial, up) });
      setOutput(response.output || "");
      toast(up ? t("composeManage.envSavedAndDeployed") : t("composeManage.envSavedTheOld"), trialLine(response.trial, trial.minutes) || name);
      setContent(null);
      setEnv(null);
      project.reload();
    } catch (error) {
      toast(t("composeManage.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function pullRecreate() {
    if (!data) return;
    if (!await confirm(t("composeManage.pullTheLatestImages"), { title: t("composeManage.pullAndRecreate"), confirmLabel: t("composeManage.pullAndRecreate") })) return;
    setBusy("pull");
    try {
      await runTask(hostId, "compose_pull", data.file, t("composeManage.pullingImagesFailed"));
      await runTask(hostId, "compose_up", data.file, t("composeManage.recreatingFailed"));
      toast(t("composeManage.pulledAndRecreated"), name);
      project.reload();
    } catch (error) {
      toast(t("composeManage.pullAndRecreateFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  const setEntry = (index: number, patch: Partial<EnvEntry>) => setEnv((current) => (current || []).map((entry, at) => at === index ? { ...entry, ...patch } : entry));
  const duplicate = useMemo(() => { const seen = new Set<string>(); for (const entry of env || []) { const key = entry.key.trim(); if (key && seen.has(key)) return key; seen.add(key); } return ""; }, [env]);
  const badKey = (env || []).find((entry) => entry.key.trim() && !/^[A-Za-z_][A-Za-z0-9_.-]*$/.test(entry.key.trim()))?.key;
  const tabs: Array<[typeof tab, string]> = [["services", t("composeManage.services", { n: summary.total })], ["file", t("composeManage.composeFile") + (fileDirty ? " •" : "")], ["env", t("composeManage.env", { n: (env || data?.env || []).length }) + (envDirty ? " •" : "")], ["history", t("composeManage.history")]];
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-4xl grid-cols-[minmax(0,1fr)] overflow-y-auto">
        {confirmDialog}
        <DialogHeader>
          <DialogTitle>{name}</DialogTitle>
          <DialogDescription className="break-all font-mono text-xs">{file}</DialogDescription>
        </DialogHeader>
        {project.error && !data ? <ErrorNotice error={project.error} onRetry={project.reload} compact /> : !data ? <LoadingState className="py-8" /> : (
          <div className="space-y-3">
            <TabBar className="flex-wrap">
              {tabs.map(([value, label]) => <TabBarItem key={value} active={tab === value} onClick={() => setTab(value)}>{label}</TabBarItem>)}
            </TabBar>

            {tab === "services" && (
              <div className="space-y-3">
                <div className="flex flex-wrap items-center gap-2 text-sm">
                  <Badge variant={summary.stopped ? "warning" : "success"}>{t("composeManage.running", { r: summary.running, n: summary.total })}</Badge>
                  {summary.healthy > 0 && <Badge variant="success">{t("composeManage.healthy", { n: summary.healthy })}</Badge>}
                  {summary.unhealthy > 0 && <Badge variant="danger">{t("composeManage.unhealthy", { n: summary.unhealthy })}</Badge>}
                  {summary.starting > 0 && <Badge variant="secondary">{t("composeManage.starting", { n: summary.starting })}</Badge>}
                  <div className="ml-auto flex gap-2">
                    <Button size="sm" variant="outline" onClick={project.reload} disabled={Boolean(busy)}><RefreshCw className="h-4 w-4" />{t("common.refresh")}</Button>
                    <Button size="sm" onClick={() => void pullRecreate()} disabled={Boolean(busy)}>{busy === "pull" ? <Loader2 className="h-4 w-4 animate-spin" /> : <RotateCw className="h-4 w-4" />}{t("composeManage.pullAndRecreate")}</Button>
                  </div>
                </div>
                {data.psError ? <p className="text-sm text-destructive">{data.psError}</p> : !data.services.length ? <p className="text-sm text-muted-foreground">{t("composeManage.noContainersYetEach")}</p> : (
                  <div className="overflow-auto">
                    <Table>
                      <TableHeader><TableRow><TableHead>{t("composeManage.service")}</TableHead><TableHead>{t("composeManage.state")}</TableHead><TableHead>{t("composeManage.image")}</TableHead><TableHead>{t("composeManage.ports")}</TableHead></TableRow></TableHeader>
                      <TableBody>
                        {data.services.map((item) => (
                          <TableRow key={item.name}>
                            <TableCell><p className="font-medium">{item.service}</p><p className="font-mono text-xs text-muted-foreground">{item.name}</p></TableCell>
                            <TableCell><div className="flex flex-wrap items-center gap-1"><Badge variant={item.state === "running" ? "success" : item.state === "restarting" ? "warning" : "secondary"}>{statusText(item.state, t)}</Badge>{item.health && <Badge variant={item.health === "healthy" ? "success" : item.health === "unhealthy" ? "danger" : "outline"}>{statusText(item.health, t)}</Badge>}</div><p className="text-xs text-muted-foreground">{item.status}</p></TableCell>
                            <TableCell className="break-all font-mono text-xs">{item.image}</TableCell>
                            <TableCell className="break-all font-mono text-xs">{item.ports || "—"}</TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  </div>
                )}
              </div>
            )}

            {tab === "file" && (
              <div className="space-y-2">
                <Textarea value={content ?? ""} onChange={(event) => setContent(event.target.value)} spellCheck={false} rows={20} className="w-full rounded-lg border bg-background p-3 font-mono text-xs leading-5" aria-label={t("composeManage.composeFileContent")} />
                <div className="flex flex-wrap items-center gap-2">
                  <Button size="sm" variant="outline" onClick={() => setHistory(true)}><History className="h-4 w-4" />{t("composeManage.historyAndDiff")}</Button>
                  {fileDirty && <Button size="sm" variant="ghost" onClick={() => setContent(data.content)}>{t("composeManage.discardChanges")}</Button>}
                  <span className="ml-auto text-xs text-muted-foreground">{t("composeManage.dockerComposeConfigChecks")}</span>
                  <Button size="sm" variant="outline" disabled={!fileDirty || Boolean(busy)} onClick={() => void saveFile(false)}>{busy === "file" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{t("composeManage.save")}</Button>
                  <TrialOption value={trial} onChange={setTrial} takesEffect />
                  <Button size="sm" disabled={!fileDirty || Boolean(busy)} onClick={() => void saveFile(true)}>{busy === "file-up" && <Loader2 className="h-4 w-4 animate-spin" />}{t("composeManage.saveAndDeploy")}</Button>
                </div>
              </div>
            )}

            {tab === "history" && <div className="max-h-[55vh] overflow-y-auto pr-1"><ObjectHistory hostId={hostId} names={[file, name]} /></div>}
            {tab === "env" && env && (
              <div className="space-y-2">
                {!data.envExists && <p className="text-xs text-muted-foreground">{t("composeManage.theProjectHasNo")}</p>}
                <div className="space-y-1.5">
                  {env.map((entry, index) => (
                    <div key={index} className="flex items-center gap-1.5">
                      <Input className="h-8 w-56 rounded-md border bg-background px-2 font-mono text-xs" value={entry.key} onChange={(event) => setEntry(index, { key: event.target.value })} placeholder="KEY" aria-label={t("composeManage.name")} />
                      {entry.keep ? (
                        <div className="flex h-8 min-w-0 flex-1 items-center gap-2 rounded-md border bg-muted/30 px-2 text-xs"><span className="font-mono">{MASK}</span><span className="text-muted-foreground">{t("composeManage.hiddenUnchanged")}</span><PlainButton type="button" className="ml-auto text-primary hover:underline" onClick={() => setEntry(index, { keep: false, value: "" })}>{t("composeManage.change")}</PlainButton></div>
                      ) : <Input className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 font-mono text-xs" type={entry.secret ? "password" : "text"} autoComplete="off" value={entry.value} onChange={(event) => setEntry(index, { value: event.target.value })} placeholder={entry.secret ? t("composeManage.newValue") : "value"} aria-label={t("composeManage.value")} />}
                      <Button size="icon" variant="ghost" onClick={() => setEnv(env.filter((_, at) => at !== index))} aria-label={t("composeManage.deleteVariable")}><Trash2 className="h-4 w-4" /></Button>
                    </div>
                  ))}
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Button size="sm" variant="outline" onClick={() => setEnv([...env, { key: "", value: "", secret: false }])} disabled={env.length >= 500}><Plus className="h-4 w-4" />{t("composeManage.addVariable")}</Button>
                  {envDirty && <Button size="sm" variant="ghost" onClick={() => setEnv(initialEnv)}>{t("composeManage.discardChanges")}</Button>}
                  <span className="flex items-center gap-1 text-xs text-muted-foreground"><Eye className="h-3.5 w-3.5" />{t("composeManage.valuesWhoseNamesLook")}</span>
                </div>
                {(duplicate || badKey) && <p className="text-xs text-destructive">{duplicate ? t("composeManage.variableIsListedTwice", { k: duplicate }) : t("composeManage.invalidVariableName", { k: badKey || "" })}</p>}
                <div className="flex flex-wrap items-center justify-end gap-2">
                  <TrialOption value={trial} onChange={setTrial} takesEffect />
                  <Button size="sm" variant="outline" disabled={!envDirty || Boolean(busy) || Boolean(duplicate || badKey)} onClick={() => void saveEnv(false)}>{busy === "env" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{t("composeManage.save")}</Button>
                  <Button size="sm" disabled={!envDirty || Boolean(busy) || Boolean(duplicate || badKey)} onClick={() => void saveEnv(true)}>{busy === "env-up" && <Loader2 className="h-4 w-4 animate-spin" />}{t("composeManage.saveAndDeploy")}</Button>
                </div>
              </div>
            )}
            {output && <pre className="max-h-60 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-3 font-mono text-xs">{output}</pre>}
          </div>
        )}
        {history && data && <VersionsDialog hostId={hostId} path={data.file} current={content ?? data.content} open onOpenChange={(open) => !open && setHistory(false)} onRestore={(value) => { setContent(value); setTab("file"); }} />}
      </DialogContent>
    </Dialog>
  );
}
