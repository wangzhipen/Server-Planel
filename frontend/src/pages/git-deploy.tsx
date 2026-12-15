import { ErrorNotice } from "@/components/error-notice";
import { hostDisplayName } from "@/lib/host-name";
import { useEffect, useRef, useState } from "react";
import { GitBranch, GitPullRequest, History, KeyRound, Loader2, Pencil, Play, Plus, RotateCcw, Save, Trash2, Undo2, Webhook } from "lucide-react";
import { v8Api, type V8Host } from "@/api/v8";
import { localize, useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { WizardAssist } from "@/components/ai-entry/wizard-assist";
import { fillDeploy } from "@/lib/wizard-fill";
import "@/i18n/pages/git-deploy-extra";
import "@/i18n/pages/secret-stores";
import { PreviewSettings, PreviewsDialog, type PreviewSettingsFields } from "./git-deploy-preview";
import "@/i18n/pages/git-deploy";

/* Deploy from Git: clone → build → switch "current" → deploy → health
   check, rolling back on failure; push webhooks; versioned variables. */

export type DeployRun = { id: string; appId: string; hostId: string; trigger: string; user: string; status: string; commit?: string; message?: string; release?: string; rolledTo?: string; envVersion: number; started: number; finished?: number; error?: string; log?: string; appName?: string; needs?: string };
export type DeployApp = PreviewSettingsFields & { id: string; name: string; hostId: string; repo: string; branch: string; dir: string; build: string; preDeploy?: string; deploy: string; mode?: string; composeFile?: string; healthUrl: string; healthSeconds: number; keep: number; envVersion: number; webhookPath: string; lastRun?: DeployRun };
type Release = { name: string; current: boolean; commit?: string };
type MaskedVar = { key: string; value: string; secret: boolean };
type EnvRow = { key: string; value: string; secret: boolean; keep: boolean };
type Version = { version: number; at: number; user: string; note?: string; vars: MaskedVar[]; added: string[]; removed: string[]; changed: string[] };

const MASK = "••••••";
const API = "/api/v8/git-deploy";
const field = "h-9 w-full rounded-md border bg-background px-3 text-sm";
const mono = "h-9 w-full rounded-md border bg-background px-3 font-mono text-xs";

/** Badge colours for a run status. */
export function runTone(status: string) {
  if (status === "success") return "border-emerald-500/40 text-emerald-600 dark:text-emerald-400";
  if (status === "running") return "border-sky-500/40 text-sky-600 dark:text-sky-400";
  if (status === "rolled_back") return "border-amber-500/40 text-amber-600 dark:text-amber-400";
  return "border-destructive/40 text-destructive";
}

/** The full webhook address for this panel. */
export function webhookUrl(origin: string, path: string) {
  return origin.replace(/\/+$/, "") + path;
}

/** The variables to send: masked secrets the user left alone are kept. */
export function envPayload(rows: EnvRow[]) {
  return rows.filter((row) => row.key.trim()).map((row) => (row.keep ? { key: row.key.trim(), value: "", keep: true } : { key: row.key.trim(), value: row.value, keep: false }));
}

export function rowsFromVars(vars: MaskedVar[]): EnvRow[] {
  return vars.map((item) => ({ key: item.key, value: item.secret ? MASK : item.value, secret: item.secret, keep: item.secret }));
}

/** The deploy that finished on the alert's host within the 10 minutes
    before the alert first fired, if any (the most recent one). */
export function releaseBefore(alert: { hostId?: string; firstAt: string; source: string }, runs: DeployRun[]): DeployRun | undefined {
  if (!alert.hostId || alert.source === "deploy") return undefined;
  const fired = Date.parse(alert.firstAt) / 1000;
  if (!Number.isFinite(fired)) return undefined;
  return runs
    .filter((run) => run.hostId === alert.hostId && run.finished && run.finished <= fired && fired - run.finished <= 600)
    .sort((a, b) => (b.finished || 0) - (a.finished || 0))[0];
}

/** A Unix time in seconds, formatted. */
export function when(seconds: number) {
  return seconds > 0 ? formatTimestamp(new Date(seconds * 1000).toISOString()) : "—";
}

/** What the app form sends: every editable field, the pre-deploy hook and
    the preview settings included, so saving never drops one. */
export function appBody(draft: DeployApp) {
  return { name: draft.name, hostId: draft.hostId, repo: draft.repo, branch: draft.branch, dir: draft.dir, build: draft.build, preDeploy: draft.preDeploy || "", deploy: draft.deploy, healthUrl: draft.healthUrl, healthSeconds: Number(draft.healthSeconds) || 60, keep: Number(draft.keep) || 5, previews: Boolean(draft.previews), previewDeploy: draft.previewDeploy || "", previewStop: draft.previewStop || "", previewPort: Number(draft.previewPort) || 20000, previewUrl: draft.previewUrl || "" };
}

const blankApp = (hostId: string): DeployApp => ({ id: "", name: "", hostId, repo: "", branch: "main", dir: "", build: "", deploy: "", healthUrl: "", healthSeconds: 60, keep: 5, envVersion: 0, webhookPath: "" });

export function GitDeploySection({ hosts }: { hosts: V8Host[] }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const apps = useV8Query((signal) => v8Api.call<{ apps: DeployApp[] }>("GET", `${API}/apps`, undefined, { signal }).then((response) => response.apps ?? []), [], { passSignal: true, dedupKey: "git-deploy-apps" });
  const [editing, setEditing] = useState<DeployApp | null>(null);
  const [secret, setSecret] = useState<{ app: DeployApp; secret: string } | null>(null);
  const [runsFor, setRunsFor] = useState<DeployApp | null>(null);
  const [envFor, setEnvFor] = useState<DeployApp | null>(null);
  const [previewsFor, setPreviewsFor] = useState<DeployApp | null>(null);
  const hostName = (id: string) => hostDisplayName(id, hosts.length ? hosts : undefined, t);
  const message = serverText;
  const anyRunning = (apps.data ?? []).some((app) => app.lastRun?.status === "running");
  useEffect(() => {
    if (!anyRunning) return;
    const timer = window.setInterval(() => apps.reload(), 4000);
    return () => window.clearInterval(timer);
  }, [anyRunning, apps]);

  const deploy = async (app: DeployApp) => {
    if (!await confirm(tx(`从 ${app.repo}（${app.branch}）拉取最新代码并部署到 ${hostName(app.hostId)}。失败时自动回滚到上一版本。`, `Fetches ${app.repo} (${app.branch}) and deploys it to ${hostName(app.hostId)}; a failure rolls back to the previous release.`), { title: t("gitDeploy.deploy") + " " + app.name, confirmLabel: t("gitDeploy.deploy2") })) return;
    try {
      await v8Api.call("POST", `${API}/apps/${app.id}/deploy`, {});
      toast(t("gitDeploy.deployStarted"), app.name);
      apps.reload();
      setRunsFor(app);
    } catch (error) {
      toast(t("gitDeploy.couldNotStartThe"), errorMessage(error, t));
    }
  };
  const remove = async (app: DeployApp) => {
    if (!await confirm(t("gitDeploy.removesTheAppIts"), { title: t("gitDeploy.deleteApp"), confirmLabel: t("gitDeploy.delete"), destructive: true, requireText: app.name })) return;
    try {
      await v8Api.call("DELETE", `${API}/apps/${app.id}`);
      apps.reload();
    } catch (error) {
      toast(t("gitDeploy.deleteFailed"), errorMessage(error, t));
    }
  };
  const rotate = async (app: DeployApp) => {
    if (!await confirm(t("gitDeploy.createsANewWebhook"), { title: t("gitDeploy.newSecret"), confirmLabel: t("gitDeploy.replace") })) return;
    try {
      const response = await v8Api.call<{ secret: string }>("POST", `${API}/apps/${app.id}/secret`);
      setSecret({ app, secret: response.secret });
    } catch (error) {
      toast(t("gitDeploy.couldNotReplaceIt"), errorMessage(error, t));
    }
  };

  return (
    <Card>
      <CardHeader className="flex flex-row items-start justify-between gap-3 space-y-0">
        <div>
          <CardTitle className="flex items-center gap-2"><GitBranch className="h-4 w-4 text-primary" />{t("gitDeploy.gitDeploy")}</CardTitle>
          <CardDescription>{t("gitDeploy.buildFromAGit")}</CardDescription>
        </div>
        <Button size="sm" onClick={() => setEditing(blankApp(hosts[0]?.id || ""))} disabled={!hosts.length}><Plus className="h-4 w-4" />{t("gitDeploy.addApp")}</Button>
      </CardHeader>
      <CardContent className="space-y-2">
        {apps.loading && !apps.data && <p className="text-sm text-muted-foreground"><Loader2 className="mr-1 inline h-4 w-4 animate-spin" />{t("common.loading")}</p>}
        {apps.error && <ErrorNotice error={apps.error} onRetry={apps.reload} compact />}
        {apps.data?.length === 0 && <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">{t("gitDeploy.noAppsYetAdd")}</p>}
        {apps.data?.map((app) => (
          <div key={app.id} className="flex flex-col gap-2 rounded-lg border p-3 md:flex-row md:items-center">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{app.name}</span>
                <Badge variant="outline">{hostName(app.hostId)}</Badge>
                {app.lastRun && <Badge variant="outline" className={runTone(app.lastRun.status)}>{app.lastRun.status === "running" && <Loader2 className="mr-1 h-3 w-3 animate-spin" />}{statusText(app.lastRun.status, tx)}</Badge>}
                {app.envVersion > 0 && <Badge variant="outline">{t("gitDeploy.vars")} v{app.envVersion}</Badge>}
                {app.mode === "compose" && <Badge variant="outline">{t("gitDeployExtra.composeBadge")}</Badge>}
              </div>
              <p className="mt-1 truncate font-mono text-xs text-muted-foreground" title={app.repo}>{app.repo} · {app.branch} → {app.dir}</p>
              {app.lastRun && <p className="mt-0.5 truncate text-xs text-muted-foreground">{when(app.lastRun.started)}{app.lastRun.commit ? ` · ${app.lastRun.commit} ${app.lastRun.message || ""}` : ""}{app.lastRun.error ? ` · ${message(app.lastRun.error)}` : ""}</p>}
            </div>
            <div className="flex flex-wrap gap-1">
              <Button size="sm" onClick={() => void deploy(app)} disabled={app.lastRun?.status === "running"}><Play className="h-4 w-4" />{t("gitDeploy.deploy")}</Button>
              <Button size="sm" variant="outline" onClick={() => setRunsFor(app)}><History className="h-4 w-4" />{t("gitDeploy.runs")}</Button>
              <Button size="sm" variant="outline" onClick={() => setEnvFor(app)}><KeyRound className="h-4 w-4" />{t("gitDeploy.variables")}</Button>
              {app.previews ? <Button size="sm" variant="outline" onClick={() => setPreviewsFor(app)}><GitPullRequest className="h-4 w-4" />{t("gitDeployPreview.button")}</Button> : <Button size="sm" variant="ghost" onClick={() => setEditing(app)} title={t("gitDeployPreview.enableHint")}><GitPullRequest className="h-4 w-4" />{t("gitDeployPreview.enableButton")}</Button>}
              <Button size="sm" variant="ghost" onClick={() => setEditing(app)} aria-label={t("gitDeploy.edit")}><Pencil className="h-4 w-4" /></Button>
              <Button size="sm" variant="ghost" onClick={() => void rotate(app)} aria-label="Webhook" title="Webhook"><Webhook className="h-4 w-4" /></Button>
              <Button size="sm" variant="ghost" onClick={() => void remove(app)} aria-label={t("gitDeploy.delete")}><Trash2 className="h-4 w-4" /></Button>
            </div>
          </div>
        ))}
      </CardContent>
      {editing && <AppDialog app={editing} hosts={hosts} onClose={() => setEditing(null)} onSaved={(app, created) => { setEditing(null); apps.reload(); if (created) setSecret({ app, secret: created }); }} />}
      {secret && <SecretDialog app={secret.app} secret={secret.secret} onClose={() => setSecret(null)} />}
      {runsFor && <RunsDialog app={runsFor} message={message} onClose={() => { setRunsFor(null); apps.reload(); }} />}
      {envFor && <EnvDialog app={envFor} onClose={() => { setEnvFor(null); apps.reload(); }} />}
      {previewsFor && <PreviewsDialog app={previewsFor} message={message} onClose={() => setPreviewsFor(null)} />}
      {confirmDialog}
    </Card>
  );
}

/** A Chinese server message in the reader's language. */
function serverText(text?: string) {
  return text ? localize(text, englishServerMessage(text) || text) : "";
}

function statusText(status: string, tx: (zh: string, en: string) => string) {
  if (status === "success") return tx("成功", "Succeeded");
  if (status === "running") return tx("部署中", "Deploying");
  if (status === "rolled_back") return tx("失败已回滚", "Rolled back");
  return tx("失败", "Failed");
}

function AppDialog({ app, hosts, onClose, onSaved }: { app: DeployApp; hosts: V8Host[]; onClose: () => void; onSaved: (app: DeployApp, secret?: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [draft, setDraft] = useState(app);
  const [busy, setBusy] = useState(false);
  const set = (patch: Partial<DeployApp>) => setDraft((current) => ({ ...current, ...patch }));
  const save = async () => {
    setBusy(true);
    try {
      const body = appBody(draft);
      if (app.id) {
        const response = await v8Api.call<{ app: DeployApp }>("PUT", `${API}/apps/${app.id}`, body);
        onSaved(response.app);
      } else {
        const response = await v8Api.call<{ app: DeployApp; secret: string }>("POST", `${API}/apps`, body);
        onSaved(response.app, response.secret);
      }
    } catch (error) {
      toast(t("gitDeploy.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const compose = draft.mode === "compose";
  const label = (text: string, hint?: string) => <span className="text-xs font-medium">{text}{hint && <span className="ml-1 font-normal text-muted-foreground">{hint}</span>}</span>;
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-2xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{app.id ? t("gitDeploy.editApp") : t("gitDeploy.addApp")}</DialogTitle>
          <DialogDescription>{t("gitDeploy.buildAndDeployCommands")}</DialogDescription>
        </DialogHeader>
        <WizardAssist kind="deploy" hostId={draft.hostId} hint={`Host: ${hosts.find((host) => host.id === draft.hostId)?.name || draft.hostId}. Commands run as root in the release directory.`} onFill={(fields) => setDraft((current) => fillDeploy(current, fields, Boolean(app.id)))} />
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="space-y-1">{label(t("gitDeploy.name"))}<Input className={`w-auto ${field}`} value={draft.name} disabled={Boolean(app.id)} onChange={(event) => set({ name: event.target.value })} placeholder="web" /></label>
          <label className="space-y-1">{label(t("gitDeploy.host"))}<Select className={`w-auto ${field}`} value={draft.hostId} onChange={(event) => set({ hostId: event.target.value })}>{hosts.map((host) => <option key={host.id} value={host.id}>{host.name}</option>)}</Select></label>
          <label className="space-y-1 sm:col-span-2">{label(t("gitDeploy.repository"))}<Input className={`w-auto ${mono}`} value={draft.repo} onChange={(event) => set({ repo: event.target.value })} placeholder="https://github.com/team/web.git" /></label>
          <label className="space-y-1">{label(t("gitDeploy.branch"))}<Input className={`w-auto ${mono}`} value={draft.branch} onChange={(event) => set({ branch: event.target.value })} /></label>
          <label className="space-y-1">{label(t("gitDeploy.directory"), t("gitDeploy.blankOptAppsName"))}<Input className={`w-auto ${mono}`} value={draft.dir} onChange={(event) => set({ dir: event.target.value })} placeholder="/opt/apps/web" /></label>
          <label className="space-y-1">{label(t("gitDeployExtra.mode"))}<Select className={`w-auto ${field}`} value={draft.mode || ""} onChange={(event) => set({ mode: event.target.value })}><option value="">{t("gitDeployExtra.modeCommands")}</option><option value="compose">{t("gitDeployExtra.modeCompose")}</option></Select></label>
          {compose ? <label className="space-y-1">{label(t("gitDeployExtra.composeFile"))}<Input className={`w-auto ${mono}`} value={draft.composeFile || ""} onChange={(event) => set({ composeFile: event.target.value })} placeholder="compose.yaml" /></label> : <span className="hidden sm:block" />}
          {compose && <p className="text-xs text-muted-foreground sm:col-span-2">{t("gitDeployExtra.modeComposeHint")} {t("gitDeployExtra.composeFileHint")}</p>}
          <label className="space-y-1 sm:col-span-2">{label(compose ? t("gitDeployExtra.beforeBuild") : t("gitDeploy.buildCommand"), t("gitDeploy.optional"))}<Textarea className="min-h-16 w-full rounded-md border bg-background p-2 font-mono text-xs" value={draft.build} onChange={(event) => set({ build: event.target.value })} placeholder="npm ci && npm run build" /></label>
          <label className="space-y-1 sm:col-span-2">{label(t("gitDeployExtra.preDeployLabel"), t("gitDeployExtra.preDeployHint"))}<Textarea className="min-h-14 w-full rounded-md border bg-background p-2 font-mono text-xs" value={draft.preDeploy || ""} onChange={(event) => set({ preDeploy: event.target.value })} placeholder={t("gitDeployExtra.preDeployPlaceholder")} /></label>
          <label className="space-y-1 sm:col-span-2">{label(compose ? t("gitDeployExtra.afterStart") : t("gitDeploy.deployCommand"), compose ? t("gitDeploy.optional") : undefined)}<Textarea className="min-h-16 w-full rounded-md border bg-background p-2 font-mono text-xs" value={draft.deploy} onChange={(event) => set({ deploy: event.target.value })} placeholder={compose ? "curl -fsS http://127.0.0.1:8080/warmup" : "docker compose up -d --build   # systemctl restart web"} /></label>
          <label className="space-y-1 sm:col-span-2">{label(t("gitDeploy.healthCheckUrl"), t("gitDeploy.optionalFetchedOnThe"))}<Input className={`w-auto ${mono}`} value={draft.healthUrl} onChange={(event) => set({ healthUrl: event.target.value })} placeholder="http://127.0.0.1:3000/health" /></label>
          <label className="space-y-1">{label(t("gitDeploy.healthCheckWaitS"))}<Input className={`w-auto ${field}`} type="number" min={5} max={600} value={draft.healthSeconds} onChange={(event) => set({ healthSeconds: Number(event.target.value) })} /></label>
          <label className="space-y-1">{label(t("gitDeploy.releasesKept"))}<Input className={`w-auto ${field}`} type="number" min={1} max={20} value={draft.keep} onChange={(event) => set({ keep: Number(event.target.value) })} /></label>
          <PreviewSettings draft={draft} set={set} />
        </div>
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>{t("common.cancel")}</Button>
          <Button onClick={() => void save()} disabled={busy || !draft.name || !draft.repo || (!compose && !draft.deploy) || !draft.hostId}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{t("gitDeploy.save")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function SecretDialog({ app, secret, onClose }: { app: DeployApp; secret: string; onClose: () => void }) {
  const { t, tx } = useI18n();
  const url = webhookUrl(window.location.origin, app.webhookPath);
  const rows: [string, string][] = [
    ["GitHub / Gitea", t("gitDeploy.payloadUrlTheAddress")],
    ["GitLab", t("gitDeploy.urlTheAddressAbove")],
    ["Gitee", t("gitDeploy.urlTheAddressAbove2")],
    ["curl / CI", `curl -X POST -H 'X-Deploy-Token: <${t("gitDeploy.secret")}>' ${url}`],
  ];
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>Webhook · {app.name}</DialogTitle>
          <DialogDescription>{t("gitDeploy.theSecretIsShown")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-2 text-sm">
          <div><p className="text-xs text-muted-foreground">{t("gitDeploy.url")}</p><code className="block break-all rounded-md bg-muted p-2 text-xs">{url}</code></div>
          <div><p className="text-xs text-muted-foreground">{t("gitDeploy.secret2")}</p><code className="block break-all rounded-md bg-muted p-2 text-xs">{secret}</code></div>
          <p className="text-xs text-muted-foreground">{tx(`只有推送到 ${app.branch} 分支才会部署，其他分支和 ping 事件会被忽略。代码仓库需要能访问到这个面板地址。`, `Only pushes to ${app.branch} deploy; other branches and ping events are ignored. The repository service must be able to reach this panel address.`)}</p>
          {app.previews && <p className="text-xs text-muted-foreground">{t("gitDeployPreview.webhookNote")}</p>}
          <div className="space-y-1">{rows.map(([name, text]) => <p key={name} className="text-xs"><span className="font-medium">{name}：</span><span className="break-all text-muted-foreground">{text}</span></p>)}</div>
        </div>
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={() => void navigator.clipboard?.writeText(secret)}>{t("gitDeploy.copySecret")}</Button>
          <Button onClick={onClose}>{t("gitDeploy.done")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function RunsDialog({ app, message, onClose }: { app: DeployApp; message: (text?: string) => string; onClose: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const runs = useV8Query((signal) => v8Api.call<{ runs: DeployRun[] }>("GET", `${API}/apps/${app.id}/runs`, undefined, { signal }).then((response) => response.runs ?? []), [app.id], { passSignal: true, dedupKey: `git-deploy-runs-${app.id}` });
  const releases = useV8Query((signal) => v8Api.call<{ releases: Release[] }>("GET", `${API}/apps/${app.id}/releases`, undefined, { signal }).then((response) => response.releases ?? []), [app.id], { passSignal: true, timeoutMs: 45000, dedupKey: `git-deploy-releases-${app.id}` });
  const [selected, setSelected] = useState("");
  const running = (runs.data ?? []).some((run) => run.status === "running");
  useEffect(() => {
    if (!running) return;
    const timer = window.setInterval(() => runs.reload(), 3000);
    return () => window.clearInterval(timer);
  }, [running, runs]);
  const wasRunning = useRef(false);
  useEffect(() => {
    if (wasRunning.current && !running) releases.reload();
    wasRunning.current = running;
  }, [running, releases]);
  const current = runs.data?.find((run) => run.id === selected) ?? runs.data?.[0];
  const rollback = async (release: string) => {
    if (!await confirm(tx(`把 current 切回版本 ${release} 并重新执行部署命令（使用该版本目录里当时的变量）。`, `Points current back at ${release} and runs the deploy command again (with the variables saved in that release).`), { title: t("gitDeploy.rollBack"), confirmLabel: t("gitDeploy.rollBack") })) return;
    try {
      await v8Api.call("POST", `${API}/apps/${app.id}/deploy`, { release });
      setSelected("");
      runs.reload();
    } catch (error) {
      toast(t("gitDeploy.rollbackFailed"), errorMessage(error, t));
    }
  };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-5xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t("gitDeploy.runs2")} · {app.name}</DialogTitle>
          <DialogDescription>{t("gitDeploy.theLast30Deploys")}</DialogDescription>
        </DialogHeader>
        <div className="grid gap-4 md:grid-cols-[260px_1fr]">
          <div className="space-y-3">
            <div className="space-y-1">
              {runs.data?.length === 0 && <p className="text-sm text-muted-foreground">{t("gitDeploy.notDeployedYet")}</p>}
              {runs.data?.map((run) => (
                <PlainButton key={run.id} type="button" onClick={() => setSelected(run.id)} className={cn("w-full rounded-md border p-2 text-left text-xs hover:bg-muted/60", current?.id === run.id && "border-primary bg-primary/5")}>
                  <div className="flex items-center justify-between gap-2"><Badge variant="outline" className={runTone(run.status)}>{statusText(run.status, tx)}</Badge><span className="text-muted-foreground">{run.trigger === "webhook" ? "Webhook" : run.trigger === "rollback" ? t("gitDeploy.rollback") : run.user}</span></div>
                  <p className="mt-1 text-muted-foreground">{when(run.started)}{run.finished ? ` · ${run.finished - run.started}s` : ""}</p>
                  {run.commit && <p className="truncate font-mono">{run.commit} {run.message}</p>}
                </PlainButton>
              ))}
            </div>
            <div className="space-y-1">
              <p className="text-xs font-medium">{t("gitDeploy.releasesOnTheHost")}</p>
              {releases.loading && !releases.data && <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />}
              {releases.error && <ErrorNotice error={releases.error} onRetry={releases.reload} compact />}
              {releases.data?.length === 0 && <p className="text-xs text-muted-foreground">{t("gitDeploy.noReleases")}</p>}
              {releases.data?.map((release) => (
                <div key={release.name} className="flex items-center justify-between gap-2 rounded-md border px-2 py-1 text-xs">
                  <span className="font-mono">{release.name}{release.commit ? ` · ${release.commit}` : ""}</span>
                  {release.current ? <Badge variant="outline">current</Badge> : <Button size="sm" variant="ghost" className="h-7 px-2" disabled={running} onClick={() => void rollback(release.name)}><Undo2 className="h-3.5 w-3.5" />{t("gitDeploy.rollBack")}</Button>}
                </div>
              ))}
            </div>
          </div>
          <div className="min-w-0 space-y-2">
            {current ? <>
              <div className="flex flex-wrap items-center gap-2 text-sm">
                <Badge variant="outline" className={runTone(current.status)}>{statusText(current.status, tx)}</Badge>
                {current.release && <span className="font-mono text-xs">{t("gitDeploy.release")} {current.release}</span>}
                {current.rolledTo && <span className="text-xs text-amber-600 dark:text-amber-400">{t("gitDeploy.rolledBackTo")} {current.rolledTo}</span>}
                {current.envVersion > 0 && <span className="text-xs text-muted-foreground">{t("gitDeploy.vars")} v{current.envVersion}</span>}
              </div>
              {current.error && <p className="text-sm text-destructive">{message(current.error)}</p>}
              {current.needs && <p className="text-sm">{t(current.needs === "docker-start" ? "gitDeployExtra.needsDockerStart" : current.needs === "compose" ? "gitDeployExtra.needsCompose" : "gitDeployExtra.needsDocker")} <a className="text-primary underline-offset-2 hover:underline" href={`/app/hosts/${encodeURIComponent(current.hostId)}/docker`}>{t("gitDeployExtra.openDocker")}</a></p>}
              <pre className="max-h-[60vh] overflow-auto whitespace-pre-wrap rounded-md bg-muted p-3 font-mono text-xs">{current.log || (current.status === "running" ? t("gitDeploy.deploying") : "—")}</pre>
            </> : <p className="text-sm text-muted-foreground">—</p>}
          </div>
        </div>
        <div className="flex justify-end"><Button variant="outline" onClick={() => { runs.reload(); releases.reload(); }}><RotateCcw className="h-4 w-4" />{t("common.refresh")}</Button></div>
        {confirmDialog}
      </DialogContent>
    </Dialog>
  );
}

function EnvDialog({ app, onClose }: { app: DeployApp; onClose: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const env = useV8Query((signal) => v8Api.call<{ version: number; vars: MaskedVar[]; versions: Version[] }>("GET", `${API}/apps/${app.id}/env`, undefined, { signal }), [app.id], { passSignal: true, dedupKey: `git-deploy-env-${app.id}` });
  const [rows, setRows] = useState<EnvRow[]>([]);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => { if (env.data) setRows(rowsFromVars(env.data.vars)); }, [env.data]);
  const setRow = (index: number, patch: Partial<EnvRow>) => setRows((current) => current.map((row, i) => (i === index ? { ...row, ...patch } : row)));
  const save = async () => {
    setBusy(true);
    try {
      const response = await v8Api.call<{ version: number }>("PUT", `${API}/apps/${app.id}/env`, { vars: envPayload(rows), note });
      toast(t("gitDeploy.savedUsedFromThe"), `v${response.version}`);
      setNote("");
      env.reload();
    } catch (error) {
      toast(t("gitDeploy.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const restore = async (version: number) => {
    if (!await confirm(tx(`把版本 ${version} 的变量另存为最新版本，下次部署生效。`, `Saves version ${version} again as the newest one; used from the next deploy.`), { title: t("gitDeploy.restoreVariables"), confirmLabel: t("gitDeploy.restore") })) return;
    try {
      await v8Api.call("POST", `${API}/apps/${app.id}/env/restore`, { version });
      env.reload();
    } catch (error) {
      toast(t("gitDeploy.restoreFailed"), errorMessage(error, t));
    }
  };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-4xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t("gitDeploy.variables2")} · {app.name}</DialogTitle>
          <DialogDescription>{t("gitDeploy.storedEncryptedInThe")}</DialogDescription>
        </DialogHeader>
        <p className="text-xs text-muted-foreground">{t("secretStores.envHint")}</p>
        {env.loading && !env.data && <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />}
        {env.error && <ErrorNotice error={env.error} onRetry={env.reload} compact />}
        <div className="space-y-1.5">
          {rows.map((row, index) => (
            <div key={index} className="flex items-center gap-2">
              <Input className="h-8 w-56 rounded-md border bg-background px-2 font-mono text-xs" value={row.key} onChange={(event) => setRow(index, { key: event.target.value })} placeholder="KEY" aria-label={t("gitDeploy.name2")} />
              {row.keep ? <PlainButton type="button" className="h-8 flex-1 rounded-md border border-dashed px-2 text-left font-mono text-xs text-muted-foreground" onClick={() => setRow(index, { keep: false, value: "" })}>{MASK} <span className="ml-2 font-sans">{t("gitDeploy.hiddenClickToChange")}</span></PlainButton>
                : <Input className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 font-mono text-xs" type={row.secret ? "password" : "text"} autoComplete="off" value={row.value} onChange={(event) => setRow(index, { value: event.target.value })} placeholder="value" aria-label={t("gitDeploy.value")} />}
              <Button size="sm" variant="ghost" onClick={() => setRows((current) => current.filter((_, i) => i !== index))} aria-label={t("gitDeploy.delete")}><Trash2 className="h-4 w-4" /></Button>
            </div>
          ))}
          <Button size="sm" variant="outline" onClick={() => setRows((current) => [...current, { key: "", value: "", secret: false, keep: false }])}><Plus className="h-4 w-4" />{t("gitDeploy.addVariable")}</Button>
        </div>
        <div className="flex items-center gap-2">
          <Input className={`w-auto ${field}`} value={note} onChange={(event) => setNote(event.target.value)} placeholder={t("gitDeploy.whatChangedOptional")} />
          <Button onClick={() => void save()} disabled={busy}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{t("gitDeploy.saveAsNewVersion")}</Button>
        </div>
        {(env.data?.versions.length ?? 0) > 0 && <div className="space-y-1">
          <p className="text-xs font-medium">{t("gitDeploy.history")}</p>
          {env.data?.versions.map((version) => (
            <div key={version.version} className="flex flex-wrap items-center gap-2 rounded-md border px-2 py-1.5 text-xs">
              <Badge variant="outline">v{version.version}</Badge>
              <span className="text-muted-foreground">{when(version.at)} · {version.user}</span>
              {version.note && <span>{serverText(version.note)}</span>}
              {version.added.length > 0 && <span className="text-emerald-600 dark:text-emerald-400">+{version.added.join(", ")}</span>}
              {version.changed.length > 0 && <span className="text-sky-600 dark:text-sky-400">~{version.changed.join(", ")}</span>}
              {version.removed.length > 0 && <span className="text-destructive">−{version.removed.join(", ")}</span>}
              {version.version !== env.data?.version && <Button size="sm" variant="ghost" className="ml-auto h-7 px-2" onClick={() => void restore(version.version)}><Undo2 className="h-3.5 w-3.5" />{t("gitDeploy.restore")}</Button>}
            </div>
          ))}
        </div>}
        {confirmDialog}
      </DialogContent>
    </Dialog>
  );
}
