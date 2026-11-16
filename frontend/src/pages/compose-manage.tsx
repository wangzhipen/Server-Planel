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
import { cn } from "@/lib/utils";
import { VersionsDialog, keepVersion } from "@/pages/file-tools";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
import { TrialOption, trialDefault, trialPayload, useTrialLine, type TrialRecord } from "@/components/trial/trial-option";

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
  const { t, tx } = useI18n();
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
    if (up && !await confirm(tx("保存后执行 docker compose up -d，有变化的服务会被重建。", "Saves, then runs docker compose up -d; changed services are recreated."), { title: tx("保存并部署", "Save and deploy"), confirmLabel: tx("保存并部署", "Save and deploy") })) return;
    setBusy(up ? "file-up" : "file");
    setOutput("");
    try {
      // The previous content goes into the panel's file history first.
      await keepVersion(hostId, data.file, data.content);
      const response = await v8Api.call<{ output?: string; trial?: TrialRecord | null }>("PUT", `${base(hostId)}/project`, { file: data.file, content, up, trial: trialPayload(trial, up) });
      setOutput(response.output || "");
      toast(up ? tx("已保存并部署", "Saved and deployed") : tx("已保存（已通过 docker compose 校验）", "Saved (docker compose accepted it)"), trialLine(response.trial, trial.minutes) || name);
      setContent(null);
      setEnv(null);
      project.reload();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function saveEnv(up: boolean) {
    if (!data || env === null) return;
    if (up && !await confirm(tx("保存 .env 后执行 docker compose up -d，用到这些变量的服务会被重建。", "Saves .env, then runs docker compose up -d; services using these variables are recreated."), { title: tx("保存并部署", "Save and deploy"), confirmLabel: tx("保存并部署", "Save and deploy") })) return;
    setBusy(up ? "env-up" : "env");
    setOutput("");
    try {
      const entries = env.filter((entry) => entry.key.trim()).map((entry) => ({ key: entry.key.trim(), value: entry.keep ? "" : entry.value, keep: Boolean(entry.keep), secret: entry.secret }));
      const response = await v8Api.call<{ output?: string; trial?: TrialRecord | null }>("PUT", `${base(hostId)}/env`, { file: data.file, entries, up, trial: trialPayload(trial, up) });
      setOutput(response.output || "");
      toast(up ? tx(".env 已保存并部署", ".env saved and deployed") : tx(".env 已保存，旧文件已备份", ".env saved; the old file was backed up"), trialLine(response.trial, trial.minutes) || name);
      setContent(null);
      setEnv(null);
      project.reload();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function pullRecreate() {
    if (!data) return;
    if (!await confirm(tx("拉取项目用到的最新镜像，然后执行 up -d：镜像有更新的服务会被重建，期间会短暂中断。", "Pull the latest images, then run up -d: services with a newer image are recreated, with a short interruption."), { title: tx("拉取并重建", "Pull and recreate"), confirmLabel: tx("拉取并重建", "Pull and recreate") })) return;
    setBusy("pull");
    try {
      await runTask(hostId, "compose_pull", data.file, tx("拉取镜像失败", "Pulling images failed"));
      await runTask(hostId, "compose_up", data.file, tx("重建失败", "Recreating failed"));
      toast(tx("已拉取并重建", "Pulled and recreated"), name);
      project.reload();
    } catch (error) {
      toast(tx("拉取并重建失败", "Pull and recreate failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  const setEntry = (index: number, patch: Partial<EnvEntry>) => setEnv((current) => (current || []).map((entry, at) => at === index ? { ...entry, ...patch } : entry));
  const duplicate = useMemo(() => { const seen = new Set<string>(); for (const entry of env || []) { const key = entry.key.trim(); if (key && seen.has(key)) return key; seen.add(key); } return ""; }, [env]);
  const badKey = (env || []).find((entry) => entry.key.trim() && !/^[A-Za-z_][A-Za-z0-9_.-]*$/.test(entry.key.trim()))?.key;
  const tabs: Array<[typeof tab, string]> = [["services", tx("服务状态 ({n})", "Services ({n})", { n: summary.total })], ["file", tx("Compose 文件", "Compose file") + (fileDirty ? " •" : "")], ["env", tx(".env 变量 ({n})", ".env ({n})", { n: (env || data?.env || []).length }) + (envDirty ? " •" : "")], ["history", tx("变更记录", "History")]];
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-4xl grid-cols-[minmax(0,1fr)] overflow-y-auto">
        {confirmDialog}
        <DialogHeader>
          <DialogTitle>{name}</DialogTitle>
          <DialogDescription className="break-all font-mono text-xs">{file}</DialogDescription>
        </DialogHeader>
        {project.error && !data ? <ErrorNotice error={project.error} onRetry={project.reload} compact /> : !data ? <Loader2 className="mx-auto my-8 h-5 w-5 animate-spin" /> : (
          <div className="space-y-3">
            <div role="tablist" className="flex flex-wrap gap-0.5 rounded-lg bg-muted p-0.5">
              {tabs.map(([value, label]) => <PlainButton key={value} type="button" role="tab" aria-selected={tab === value} onClick={() => setTab(value)} className={cn("h-8 rounded-md px-3 text-sm", tab === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{label}</PlainButton>)}
            </div>

            {tab === "services" && (
              <div className="space-y-3">
                <div className="flex flex-wrap items-center gap-2 text-sm">
                  <Badge variant={summary.stopped ? "warning" : "success"}>{tx("运行 {r}/{n}", "Running {r}/{n}", { r: summary.running, n: summary.total })}</Badge>
                  {summary.healthy > 0 && <Badge variant="success">{tx("健康 {n}", "Healthy {n}", { n: summary.healthy })}</Badge>}
                  {summary.unhealthy > 0 && <Badge variant="danger">{tx("不健康 {n}", "Unhealthy {n}", { n: summary.unhealthy })}</Badge>}
                  {summary.starting > 0 && <Badge variant="secondary">{tx("启动中 {n}", "Starting {n}", { n: summary.starting })}</Badge>}
                  <div className="ml-auto flex gap-2">
                    <Button size="sm" variant="outline" onClick={project.reload} disabled={Boolean(busy)}><RefreshCw className="h-4 w-4" />{t("common.refresh")}</Button>
                    <Button size="sm" onClick={() => void pullRecreate()} disabled={Boolean(busy)}>{busy === "pull" ? <Loader2 className="h-4 w-4 animate-spin" /> : <RotateCw className="h-4 w-4" />}{tx("拉取并重建", "Pull and recreate")}</Button>
                  </div>
                </div>
                {data.psError ? <p className="text-sm text-destructive">{data.psError}</p> : !data.services.length ? <p className="text-sm text-muted-foreground">{tx("还没有容器，部署后这里会显示每个服务的状态。", "No containers yet; each service shows here once deployed.")}</p> : (
                  <div className="overflow-auto rounded-lg border">
                    <table className="w-full text-sm">
                      <thead className="bg-muted text-left text-xs"><tr><th className="px-2 py-1.5">{tx("服务", "Service")}</th><th className="px-2">{tx("状态", "State")}</th><th className="px-2">{tx("镜像", "Image")}</th><th className="px-2">{tx("端口", "Ports")}</th></tr></thead>
                      <tbody>
                        {data.services.map((item) => (
                          <tr key={item.name} className="border-t">
                            <td className="px-2 py-1.5"><p className="font-medium">{item.service}</p><p className="font-mono text-xs text-muted-foreground">{item.name}</p></td>
                            <td className="px-2"><div className="flex flex-wrap items-center gap-1"><Badge variant={item.state === "running" ? "success" : item.state === "restarting" ? "warning" : "secondary"}>{statusText(item.state, t)}</Badge>{item.health && <Badge variant={item.health === "healthy" ? "success" : item.health === "unhealthy" ? "danger" : "outline"}>{statusText(item.health, t)}</Badge>}</div><p className="text-xs text-muted-foreground">{item.status}</p></td>
                            <td className="break-all px-2 font-mono text-xs">{item.image}</td>
                            <td className="break-all px-2 font-mono text-xs">{item.ports || "—"}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </div>
            )}

            {tab === "file" && (
              <div className="space-y-2">
                <Textarea value={content ?? ""} onChange={(event) => setContent(event.target.value)} spellCheck={false} rows={20} className="w-full rounded-lg border bg-background p-3 font-mono text-xs leading-5" aria-label={tx("Compose 文件内容", "Compose file content")} />
                <div className="flex flex-wrap items-center gap-2">
                  <Button size="sm" variant="outline" onClick={() => setHistory(true)}><History className="h-4 w-4" />{tx("历史版本与对比", "History and diff")}</Button>
                  {fileDirty && <Button size="sm" variant="ghost" onClick={() => setContent(data.content)}>{tx("放弃修改", "Discard changes")}</Button>}
                  <span className="ml-auto text-xs text-muted-foreground">{tx("保存前先用 docker compose config 校验，不通过会自动恢复原文件。", "docker compose config checks it first; a rejected file is put back.")}</span>
                  <Button size="sm" variant="outline" disabled={!fileDirty || Boolean(busy)} onClick={() => void saveFile(false)}>{busy === "file" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{tx("保存", "Save")}</Button>
                  <TrialOption value={trial} onChange={setTrial} takesEffect />
                  <Button size="sm" disabled={!fileDirty || Boolean(busy)} onClick={() => void saveFile(true)}>{busy === "file-up" && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存并部署", "Save and deploy")}</Button>
                </div>
              </div>
            )}

            {tab === "history" && <div className="max-h-[55vh] overflow-y-auto pr-1"><ObjectHistory hostId={hostId} names={[file, name]} /></div>}
            {tab === "env" && env && (
              <div className="space-y-2">
                {!data.envExists && <p className="text-xs text-muted-foreground">{tx("项目目录里还没有 .env，添加变量后保存会新建（权限 600）。", "The project has no .env yet; saving creates one (mode 600).")}</p>}
                <div className="space-y-1.5">
                  {env.map((entry, index) => (
                    <div key={index} className="flex items-center gap-1.5">
                      <Input className="h-8 w-56 rounded-md border bg-background px-2 font-mono text-xs" value={entry.key} onChange={(event) => setEntry(index, { key: event.target.value })} placeholder="KEY" aria-label={tx("变量名", "Name")} />
                      {entry.keep ? (
                        <div className="flex h-8 min-w-0 flex-1 items-center gap-2 rounded-md border bg-muted/30 px-2 text-xs"><span className="font-mono">{MASK}</span><span className="text-muted-foreground">{tx("已隐藏，保持不变", "Hidden, unchanged")}</span><PlainButton type="button" className="ml-auto text-primary hover:underline" onClick={() => setEntry(index, { keep: false, value: "" })}>{tx("修改", "Change")}</PlainButton></div>
                      ) : <Input className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 font-mono text-xs" type={entry.secret ? "password" : "text"} autoComplete="off" value={entry.value} onChange={(event) => setEntry(index, { value: event.target.value })} placeholder={entry.secret ? tx("输入新值", "New value") : "value"} aria-label={tx("值", "Value")} />}
                      <Button size="icon" variant="ghost" onClick={() => setEnv(env.filter((_, at) => at !== index))} aria-label={tx("删除变量", "Delete variable")}><Trash2 className="h-4 w-4" /></Button>
                    </div>
                  ))}
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Button size="sm" variant="outline" onClick={() => setEnv([...env, { key: "", value: "", secret: false }])} disabled={env.length >= 500}><Plus className="h-4 w-4" />{tx("添加变量", "Add variable")}</Button>
                  {envDirty && <Button size="sm" variant="ghost" onClick={() => setEnv(initialEnv)}>{tx("放弃修改", "Discard changes")}</Button>}
                  <span className="flex items-center gap-1 text-xs text-muted-foreground"><Eye className="h-3.5 w-3.5" />{tx("名称像密码、密钥、令牌的值不会发到浏览器；保存时旧 .env 会在主机上备份（保留 10 份，仅 root 可读）。", "Values whose names look like passwords, keys or tokens never reach the browser; saving backs up the old .env on the host (10 kept, root only).")}</span>
                </div>
                {(duplicate || badKey) && <p className="text-xs text-destructive">{duplicate ? tx("变量 {k} 重复", "Variable {k} is listed twice", { k: duplicate }) : tx("变量名无效：{k}", "Invalid variable name: {k}", { k: badKey || "" })}</p>}
                <div className="flex flex-wrap items-center justify-end gap-2">
                  <TrialOption value={trial} onChange={setTrial} takesEffect />
                  <Button size="sm" variant="outline" disabled={!envDirty || Boolean(busy) || Boolean(duplicate || badKey)} onClick={() => void saveEnv(false)}>{busy === "env" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{tx("保存", "Save")}</Button>
                  <Button size="sm" disabled={!envDirty || Boolean(busy) || Boolean(duplicate || badKey)} onClick={() => void saveEnv(true)}>{busy === "env-up" && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存并部署", "Save and deploy")}</Button>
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
