// The services page's managed apps: projects and commands the panel runs as
// sp-app-<name> systemd services (internal/hostapps), with a wizard that
// inspects the project folder and can put an Nginx site in front of the app.
import "@/i18n/pages/hostapps";
import { useState, type FormEvent } from "react";
import { Boxes, FileText, Pencil, Play, Plus, RefreshCw, RotateCcw, Square, Trash2 } from "lucide-react";
import { v8Api, type V8HostOperationRequest } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { useConfirm } from "@/components/confirm-dialog";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { operationResponseSucceeded, record, type JsonRecord } from "@/pages/operations/shared";
import { websiteFailure } from "@/pages/operations/website-parsers";

export type AppKind = "java" | "node" | "python" | "go" | "command";
export type AppSpec = { name: string; kind: AppKind; dir: string; entry: string; args: string; options: string; command: string; user: string; env: string; port: number; description: string };
export type ManagedApp = {
  name: string;
  unit: string;
  kind: AppKind;
  dir: string;
  port?: number;
  user: string;
  description?: string;
  command: string;
  active: string;
  sub: string;
  enabled: boolean;
  pid?: number;
  since?: string;
  restarts: number;
  listening: boolean;
  spec: AppSpec;
};
type Project = { dir: string; exists: boolean; owner?: string; jars: string[] | null; node: string[] | null; python: string[] | null; binaries: string[] | null; venv: boolean; runtimes: Record<string, string> | null; suggested?: AppKind };

const kinds: AppKind[] = ["java", "node", "python", "go", "command"];
const runtimeOf: Partial<Record<AppKind, string>> = { java: "java", node: "node", python: "python" };
const base = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/managed-apps`;

/** The files a project inspection found for a kind, as entry suggestions. */
export function candidates(project: Project | undefined, kind: AppKind) {
  if (!project) return [];
  const list = kind === "java" ? project.jars : kind === "node" ? project.node : kind === "python" ? project.python : kind === "go" ? project.binaries : [];
  return list || [];
}

/** A service name from a folder: its last part in lowercase letters, digits and -. */
export function nameFromDir(dir: string) {
  const last = dir.replace(/\/+$/, "").split("/").pop() || "";
  return last.toLowerCase().replace(/[^a-z0-9-]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40);
}

function stateVariant(app: ManagedApp) {
  if (app.active === "active") return "success" as const;
  if (app.active === "failed") return "danger" as const;
  if (app.active === "activating" || app.active === "deactivating") return "warning" as const;
  return "secondary" as const;
}

export function ManagedApps({ hostId, disabled }: { hostId: string; disabled?: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [editing, setEditing] = useState<ManagedApp | null | undefined>(undefined);
  const [logsOf, setLogsOf] = useState("");
  const [busy, setBusy] = useState("");
  const apps = useV8Query(
    (signal) => v8Api.call<{ success: boolean; apps: ManagedApp[] | null }>("GET", base(hostId), undefined, { signal }).then((response) => response.apps || []),
    [hostId],
    { enabled: Boolean(hostId) && !disabled, passSignal: true },
  );

  async function control(app: ManagedApp, action: "start" | "stop" | "restart" | "enable" | "disable") {
    setBusy(`${app.name}:${action}`);
    try {
      await v8Api.call("POST", `${base(hostId)}/${encodeURIComponent(app.name)}/control`, { action });
      toast(t(`hostapps.done.${action}`), app.name);
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
      apps.reload();
    }
  }

  async function remove(app: ManagedApp) {
    const ok = await confirm(t("hostapps.deleteConfirm", { name: app.name }), {
      requireText: app.name,
      confirmLabel: t("hostapps.actions.delete"),
      consequences: [t("hostapps.deleteConsequences.stop"), t("hostapps.deleteConsequences.files")],
    });
    if (!ok) return;
    try {
      await v8Api.call("POST", `${base(hostId)}/${encodeURIComponent(app.name)}/delete`, { confirm: app.name });
      toast(t("hostapps.deleted"), app.name);
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      apps.reload();
    }
  }

  const list = apps.data || [];
  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-2 space-y-0">
        <div className="min-w-0 space-y-1">
          <CardTitle className="flex items-center gap-2 text-base"><Boxes className="h-4 w-4" />{t("hostapps.title")}</CardTitle>
          <CardDescription>{t("hostapps.description")}</CardDescription>
        </div>
        <div className="flex gap-2">
          <Button size="sm" variant="outline" onClick={apps.reload} disabled={disabled || apps.loading} aria-label={t("hostapps.refresh")}><RefreshCw className="h-4 w-4" /></Button>
          <Button size="sm" onClick={() => setEditing(null)} disabled={disabled}><Plus className="h-4 w-4" />{t("hostapps.add")}</Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-2">
        {apps.error && !apps.data ? <Alert tone="destructive">{errorMessage(apps.error, t)}</Alert> : null}
        {apps.data && !list.length ? <p className="text-sm text-muted-foreground">{t("hostapps.empty")}</p> : null}
        {list.map((app) => {
          const running = app.active === "active" || app.active === "activating";
          return (
            <div key={app.name} className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border p-3">
              <div className="min-w-0 flex-1 basis-60">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-semibold">{app.name}</span>
                  <Badge variant="outline">{t(`hostapps.kinds.${app.kind}`)}</Badge>
                  <Badge variant={stateVariant(app)}>{app.sub ? `${app.active} · ${app.sub}` : app.active}</Badge>
                  {app.port ? <Badge variant={app.listening ? "success" : "warning"}>:{app.port} {app.listening ? t("hostapps.listening") : t("hostapps.notListening")}</Badge> : null}
                </div>
                <p className="mt-1 truncate font-mono text-xs text-muted-foreground" title={app.command}>{app.description ? `${app.description} · ` : ""}{app.dir} · {app.user || "root"}{app.restarts ? ` · ${t("hostapps.columns.restarts")} ${app.restarts}` : ""}</p>
              </div>
              <div className="flex flex-wrap items-center gap-1">
                <label className="mr-2 flex items-center gap-2 text-xs text-muted-foreground">
                  <Switch checked={app.enabled} disabled={Boolean(busy)} aria-label={t("hostapps.enabled")} onCheckedChange={(value) => void control(app, value ? "enable" : "disable")} />
                  {app.enabled ? t("hostapps.enabled") : t("hostapps.disabled")}
                </label>
                {running
                  ? <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => void control(app, "stop")}><Square className="h-4 w-4" />{t("hostapps.actions.stop")}</Button>
                  : <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => void control(app, "start")}><Play className="h-4 w-4" />{t("hostapps.actions.start")}</Button>}
                <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => void control(app, "restart")}><RotateCcw className="h-4 w-4" />{t("hostapps.actions.restart")}</Button>
                <Button size="sm" variant="ghost" onClick={() => setLogsOf(app.name)}><FileText className="h-4 w-4" />{t("hostapps.actions.logs")}</Button>
                <Button size="sm" variant="ghost" onClick={() => setEditing(app)}><Pencil className="h-4 w-4" />{t("hostapps.actions.edit")}</Button>
                <Button size="sm" variant="ghost" className="text-destructive" onClick={() => void remove(app)} aria-label={t("hostapps.actions.delete")}><Trash2 className="h-4 w-4" /></Button>
              </div>
            </div>
          );
        })}
      </CardContent>
      {editing !== undefined && <AppWizard hostId={hostId} app={editing} onClose={() => setEditing(undefined)} onSaved={apps.reload} />}
      {logsOf && <AppLogs hostId={hostId} name={logsOf} onClose={() => setLogsOf("")} />}
      {confirmDialog}
    </Card>
  );
}

function AppLogs({ hostId, name, onClose }: { hostId: string; name: string; onClose: () => void }) {
  const { t } = useI18n();
  const logs = useV8Query(
    (signal) => v8Api.call<{ log: string }>("GET", `${base(hostId)}/${encodeURIComponent(name)}/logs?lines=300`, undefined, { signal }).then((response) => response.log),
    [hostId, name],
    { passSignal: true },
  );
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-4xl">
        <DialogHeader>
          <DialogTitle>{t("hostapps.logs", { name })}</DialogTitle>
          <DialogDescription>sp-app-{name}.service</DialogDescription>
        </DialogHeader>
        <DialogBody>
          <pre className="max-h-[60vh] overflow-auto whitespace-pre-wrap rounded-lg border bg-muted/40 p-3 text-xs leading-5">
            {logs.loading && !logs.data ? t("common.loading") : logs.error ? errorMessage(logs.error, t) : logs.data || "—"}
          </pre>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={logs.reload}><RefreshCw className="h-4 w-4" />{t("hostapps.refresh")}</Button>
          <Button variant="outline" onClick={onClose}>{t("hostapps.wizard.close")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

const emptySpec: AppSpec = { name: "", kind: "java", dir: "", entry: "", args: "", options: "", command: "", user: "", env: "", port: 0, description: "" };

export function AppWizard({ hostId, app, initial, onClose, onSaved }: { hostId: string; app: ManagedApp | null; initial?: Partial<AppSpec>; onClose: () => void; onSaved: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const editing = Boolean(app);
  const [spec, setSpec] = useState<AppSpec>(() => ({ ...emptySpec, ...(app?.spec || {}), ...(initial || {}) }));
  const [nameTouched, setNameTouched] = useState(editing);
  const [project, setProject] = useState<Project>();
  const [inspecting, setInspecting] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<{ log: string; active: boolean } | null>(null);
  const [site, setSite] = useState(false);
  const [domain, setDomain] = useState("");
  const set = (patch: Partial<AppSpec>) => setSpec((current) => ({ ...current, ...patch }));

  // Editing shows the stored environment, which the list leaves out.
  useV8Query(
    (signal) => v8Api.call<{ env: string }>("GET", `${base(hostId)}/${encodeURIComponent(app?.name || "")}/env`, undefined, { signal }).then((response) => {
      set({ env: response.env });
      return response.env;
    }).catch((reason) => {
      setError(`${t("hostapps.wizard.loadEnvFailed")}: ${errorMessage(reason, t)}`);
      return "";
    }),
    [hostId, app?.name],
    { enabled: editing, passSignal: true },
  );

  async function inspect() {
    if (!spec.dir.trim()) return;
    setInspecting(true);
    setError("");
    try {
      const response = await v8Api.call<{ project: Project }>("POST", `${base(hostId)}-inspect`, { dir: spec.dir.trim() });
      const found = response.project;
      setProject(found);
      if (found.exists && !editing) {
        const kind = found.suggested || spec.kind;
        setSpec((current) => ({
          ...current,
          kind,
          entry: current.entry || candidates(found, kind)[0] || "",
          name: nameTouched ? current.name : nameFromDir(found.dir),
        }));
      }
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setInspecting(false);
    }
  }

  async function createSite(port: number) {
    const response = await v8Api.runHostOperation(hostId, "website", { area: "website", action: "create", domain: domain.trim().toLowerCase(), root: `/var/www/${domain.trim().toLowerCase()}`, proxy: `http://127.0.0.1:${port}`, port: 80, confirm: true } as V8HostOperationRequest);
    if (!operationResponseSucceeded(response as unknown as JsonRecord, "website", "create")) {
      const output = record(response.result);
      const failure = String(output.error || output.output || (response as unknown as JsonRecord).message || "").trim();
      throw new Error(websiteFailure(failure, localize) || t("core.operationFailed"));
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    setSaving(true);
    setError("");
    try {
      const body = { ...spec, port: Number(spec.port) || 0 };
      const response = editing
        ? await v8Api.call<{ app: ManagedApp; log: string }>("PUT", `${base(hostId)}/${encodeURIComponent(spec.name)}`, body)
        : await v8Api.call<{ app: ManagedApp; log: string }>("POST", base(hostId), body);
      const active = response.app?.active === "active";
      setResult({ log: response.log || "", active });
      onSaved();
      if (active) toast(t("hostapps.wizard.saved", { name: spec.name }));
      if (site && domain.trim() && body.port) {
        try {
          await createSite(body.port);
          toast(t("hostapps.wizard.siteCreated", { domain: domain.trim() }));
        } catch (reason) {
          toast(t("hostapps.wizard.siteFailed"), errorMessage(reason, t));
        }
      }
      if (active) onClose();
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setSaving(false);
    }
  }

  const runtime = runtimeOf[spec.kind];
  const runtimeVersion = runtime && project?.runtimes ? project.runtimes[runtime] : undefined;
  const found = candidates(project, spec.kind);
  const entryKind = spec.kind === "command" ? null : spec.kind;
  return (
    <Dialog open onOpenChange={(open) => !open && !saving && onClose()}>
      <DialogContent className="max-w-2xl">
        <form onSubmit={submit} className="flex min-h-0 flex-1 flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{editing ? t("hostapps.wizard.editTitle", { name: spec.name }) : t("hostapps.wizard.title")}</DialogTitle>
            <DialogDescription>{t("hostapps.description")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-4">
            <Field label={t("hostapps.wizard.dir")} hint={t("hostapps.wizard.dirHint")} required>
              <div className="flex gap-2">
                <Input value={spec.dir} onChange={(event) => set({ dir: event.target.value })} onBlur={() => { if (!project && spec.dir.trim()) void inspect(); }} placeholder="/opt/myapp" className="font-mono" required />
                <Button type="button" variant="outline" onClick={() => void inspect()} disabled={inspecting || !spec.dir.trim()}>{inspecting ? t("hostapps.wizard.inspecting") : t("hostapps.wizard.inspect")}</Button>
              </div>
            </Field>
            {project && !project.exists ? <Alert tone="warning">{t("hostapps.wizard.missing")}</Alert> : null}
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t("hostapps.wizard.kind")} required>
                <Select value={spec.kind} disabled={editing} onChange={(event) => { const kind = event.target.value as AppKind; set({ kind, entry: candidates(project, kind)[0] || "" }); }}>
                  {kinds.map((kind) => <option key={kind} value={kind}>{t(`hostapps.kinds.${kind}`)}</option>)}
                </Select>
              </Field>
              <Field label={t("hostapps.wizard.name")} hint={t("hostapps.wizard.nameHint")} required>
                <Input value={spec.name} disabled={editing} onChange={(event) => { setNameTouched(true); set({ name: event.target.value }); }} placeholder="my-app" pattern="[a-z0-9][a-z0-9-]{0,39}" required />
              </Field>
            </div>
            {runtime && project ? (
              runtimeVersion
                ? <p className="text-xs text-muted-foreground">{t("hostapps.wizard.runtime", { name: t(`hostapps.kinds.${spec.kind}`) })}: <span className="font-mono">{runtimeVersion}</span>{spec.kind === "python" && project.venv ? " · venv" : ""}</p>
                : <Alert tone="warning">{t("hostapps.wizard.runtimeMissing", { name: t(`hostapps.kinds.${spec.kind}`) })}</Alert>
            ) : null}
            {entryKind ? (
              <Field label={t(`hostapps.wizard.entry.${entryKind}`)} hint={found.length ? t("hostapps.wizard.found", { items: found.slice(0, 5).join(listSep()) }) : t("hostapps.wizard.entryHint")} required>
                <Input value={spec.entry} onChange={(event) => set({ entry: event.target.value })} list="managed-app-entries" className="font-mono" required />
              </Field>
            ) : (
              <Field label={t("hostapps.wizard.command")} hint={t("hostapps.wizard.commandHint")} required>
                <Input value={spec.command} onChange={(event) => set({ command: event.target.value })} className="font-mono" required />
              </Field>
            )}
            <datalist id="managed-app-entries">{found.map((item) => <option key={item} value={item} />)}</datalist>
            {spec.kind === "java" || spec.kind === "node" || spec.kind === "python" ? (
              <Field label={t(`hostapps.wizard.options.${spec.kind}`)} hint={t("hostapps.wizard.optionsHint")} optional={t("hostapps.wizard.optional")}>
                <Input value={spec.options} onChange={(event) => set({ options: event.target.value })} placeholder={spec.kind === "java" ? "-Xmx512m" : ""} className="font-mono" />
              </Field>
            ) : null}
            {entryKind ? (
              <Field label={t("hostapps.wizard.args")} optional={t("hostapps.wizard.optional")}>
                <Input value={spec.args} onChange={(event) => set({ args: event.target.value })} className="font-mono" />
              </Field>
            ) : null}
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t("hostapps.wizard.port")} hint={t("hostapps.wizard.portHint")} optional={t("hostapps.wizard.optional")}>
                <Input type="number" min={1} max={65535} value={spec.port || ""} onChange={(event) => set({ port: Number(event.target.value) || 0 })} />
              </Field>
              <Field label={t("hostapps.wizard.user")} hint={t("hostapps.wizard.userHint")} optional={t("hostapps.wizard.optional")}>
                <Input value={spec.user} onChange={(event) => set({ user: event.target.value })} placeholder={project?.owner || ""} />
              </Field>
            </div>
            <Field label={t("hostapps.wizard.env")} hint={t("hostapps.wizard.envHint")} optional={t("hostapps.wizard.optional")}>
              <Textarea value={spec.env} onChange={(event) => set({ env: event.target.value })} rows={4} className="font-mono text-xs" placeholder="SPRING_PROFILES_ACTIVE=prod" />
            </Field>
            <Field label={t("hostapps.wizard.description")} optional={t("hostapps.wizard.optional")}>
              <Input value={spec.description} onChange={(event) => set({ description: event.target.value })} maxLength={200} />
            </Field>
            {!editing && spec.port ? (
              <div className="space-y-2 rounded-lg border p-3">
                <label className="flex items-center gap-2 text-sm">
                  <Switch checked={site} onCheckedChange={setSite} aria-label={t("hostapps.wizard.website")} />
                  {t("hostapps.wizard.website")}
                </label>
                <p className="text-xs text-muted-foreground">{t("hostapps.wizard.websiteHint")}</p>
                {site ? (
                  <Field label={t("hostapps.wizard.domain")} required>
                    <Input value={domain} onChange={(event) => setDomain(event.target.value)} placeholder="app.example.com" required />
                  </Field>
                ) : null}
              </div>
            ) : null}
            {error ? <Alert tone="destructive">{error}</Alert> : null}
            {result ? (
              <div className="space-y-2">
                {!result.active ? <Alert tone="warning">{t("hostapps.wizard.savedNotActive", { name: spec.name })}</Alert> : null}
                <p className="text-sm font-medium">{t("hostapps.wizard.startLog")}</p>
                <pre className="max-h-60 overflow-auto whitespace-pre-wrap rounded-lg border bg-muted/40 p-3 text-xs leading-5">{result.log || "—"}</pre>
              </div>
            ) : null}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose} disabled={saving}>{result ? t("hostapps.wizard.close") : t("hostapps.wizard.cancel")}</Button>
            <Button type="submit" disabled={saving || (project ? !project.exists : false)}>{saving ? t("common.loading") : t("hostapps.wizard.save")}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
