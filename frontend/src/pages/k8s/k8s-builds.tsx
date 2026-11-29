import { ErrorNotice } from "@/components/error-notice";
import "@/i18n/pages/k8s-delivery";
import { useEffect, useRef, useState } from "react";
import { Hammer, Play, Plus, ScrollText, Square, Trash2, Webhook } from "lucide-react";

import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { age, type K8sCluster } from "./k8s-format";

type Target = { namespace: string; kind: string; name: string; container: string };
type Source = { id: string; name: string; repo: string; ref: string; context?: string; dockerfile?: string; template: string; image: string; push: string; target?: Target; hasToken: boolean };
type Build = { id: string; sourceId?: string; repo: string; ref: string; commit?: string; image?: string; state: string; trigger: string; template?: string; deployed?: string; error?: string; startedAt: string; finishedAt?: string };
type Settings = { concurrency: number; cpu: string; memory: string; timeoutMinutes: number; direct?: boolean };
type Registry = { state: string; address: string; storage?: string; memoryMb: number; problem?: string };
type View = { sources: Source[]; builds: Build[]; settings: Settings; builder: { state: string; reason?: string }; registry: Registry; templates: Record<string, number> };

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";
const stateTone: Record<string, "success" | "warning" | "danger" | "secondary" | "default"> = { succeeded: "success", running: "default", queued: "secondary", failed: "danger", unsupported: "danger", cancelled: "secondary" };

const base = (cluster: K8sCluster) => `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/builds`;

function Field({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <label className="block space-y-1 text-sm">
      <span className="font-medium">{label}</span>
      {children}
      {hint && <span className="block text-xs text-muted-foreground">{hint}</span>}
    </label>
  );
}

/** Code to image: sources, builds, settings and the optional registry (administrators). */
export function K8sBuilds({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const view = useV8Query(`k8s-builds:${cluster.id}`, async (signal) => (await v8Api.call<{ builds: View }>("GET", base(cluster), undefined, { signal })).builds, [cluster.id], { timeoutMs: 30_000 });
  const [editing, setEditing] = useState<Source | "new" | null>(null);
  const [secret, setSecret] = useState<{ secret: string; path: string } | null>(null);
  const [logOf, setLogOf] = useState<Build | null>(null);
  const data = view.data;
  const running = data?.builds.some((build) => build.state === "running" || build.state === "queued");
  useEffect(() => {
    if (!running) return;
    const timer = window.setInterval(view.reload, 5000);
    return () => window.clearInterval(timer);
  }, [running, view.reload]);
  const act = async (work: () => Promise<unknown>, done?: string) => {
    try {
      await work();
      if (done) toast(done);
      view.reload();
    } catch (reason) {
      toast(errorMessage(reason, t));
    }
  };
  const sourceName = (id?: string) => data?.sources.find((source) => source.id === id)?.name || "";
  return (
    <Card>
      <CardContent className="space-y-4 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <Hammer className="h-4 w-4 text-primary" />
          <h3 className="text-base font-semibold">{t("k8sDelivery.builds.title")}</h3>
          <Button size="sm" className="ml-auto" onClick={() => setEditing("new")}><Plus className="mr-1 h-4 w-4" />{t("k8sDelivery.builds.add")}</Button>
        </div>
        <p className="text-sm text-muted-foreground">{t("k8sDelivery.builds.intro")}</p>
        {view.error && !data && <ErrorNotice error={view.error} onRetry={view.reload} compact />}
        {data && <BuilderNotice builder={data.builder} />}
        {data && (
          <section className="space-y-2">
            <h4 className="text-sm font-medium">{t("k8sDelivery.builds.sources")}</h4>
            {data.sources.length === 0 && <p className="text-sm text-muted-foreground">{t("k8sDelivery.builds.noSources")}</p>}
            <ul className="divide-y rounded-md border">
              {data.sources.map((source) => (
                <li key={source.id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
                  <div className="min-w-0 basis-full sm:basis-0 sm:flex-1">
                    <p className="font-medium">{source.name} <span className="font-normal text-muted-foreground">· {source.ref}</span></p>
                    <p className="truncate text-xs text-muted-foreground">{source.repo}</p>
                    <p className="truncate text-xs text-muted-foreground">
                      {t("k8sDelivery.builds.target")}: {source.target ? `${source.target.kind}/${source.target.namespace}/${source.target.name} · ${source.target.container}` : t("k8sDelivery.builds.noTarget")}
                    </p>
                  </div>
                  <Button size="sm" onClick={() => act(async () => {
                    const response = await v8Api.call<{ build: Build }>("POST", `${base(cluster)}/sources/${encodeURIComponent(source.id)}/run`, {});
                    setLogOf(response.build);
                  }, t("k8sDelivery.builds.started", { id: "" }))}><Play className="mr-1 h-3.5 w-3.5" />{t("k8sDelivery.builds.run")}</Button>
                  <Button size="sm" variant="outline" onClick={() => setEditing(source)}>{t("k8sDelivery.builds.edit")}</Button>
                  <Button size="sm" variant="outline" aria-label={t("k8sDelivery.builds.rotate")} title={t("k8sDelivery.builds.rotate")} onClick={() => act(async () => {
                    const response = await v8Api.call<{ secret: string; webhookPath: string }>("POST", `${base(cluster)}/sources/${encodeURIComponent(source.id)}/secret`, {});
                    setSecret({ secret: response.secret, path: response.webhookPath });
                  })}><Webhook className="h-3.5 w-3.5" /></Button>
                  <Button size="sm" variant="ghost" aria-label={t("k8sDelivery.builds.remove")} onClick={async () => {
                    if (await confirm(t("k8sDelivery.builds.removeConfirm", { name: source.name }))) await act(() => v8Api.call("DELETE", `${base(cluster)}/sources/${encodeURIComponent(source.id)}`));
                  }}><Trash2 className="h-3.5 w-3.5" /></Button>
                </li>
              ))}
            </ul>
          </section>
        )}
        {data && (
          <section className="space-y-2">
            <h4 className="text-sm font-medium">{t("k8sDelivery.builds.history")}</h4>
            {data.builds.length === 0 && <p className="text-sm text-muted-foreground">{t("k8sDelivery.builds.noBuilds")}</p>}
            <ul className="divide-y rounded-md border">
              {data.builds.map((build) => (
                <li key={build.id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
                  <Badge variant={stateTone[build.state] || "secondary"}>{t(`k8sDelivery.builds.states.${build.state}`)}</Badge>
                  <div className="min-w-0 basis-full sm:basis-0 sm:flex-1">
                    <p className="truncate">
                      <span className="font-medium">{sourceName(build.sourceId) || build.repo}</span>
                      <span className="text-muted-foreground"> · #{build.id} · {t(`k8sDelivery.builds.triggers.${build.trigger}`)} · {age(build.startedAt)}{build.commit ? ` · ${build.commit.slice(0, 8)}` : ""}{build.template ? ` · ${build.template}` : ""}</span>
                    </p>
                    {build.image && <p className="truncate font-mono text-xs text-muted-foreground">{build.image}{build.deployed ? ` → ${build.deployed}` : ""}</p>}
                    {build.error && <p className="break-words text-xs text-destructive">{build.error}</p>}
                  </div>
                  <Button size="sm" variant="outline" onClick={() => setLogOf(build)}><ScrollText className="mr-1 h-3.5 w-3.5" />{t("k8sDelivery.builds.log")}</Button>
                  {(build.state === "running" || build.state === "queued") && (
                    <Button size="sm" variant="ghost" onClick={() => act(() => v8Api.call("POST", `${base(cluster)}/${encodeURIComponent(build.id)}/cancel`, {}))}><Square className="mr-1 h-3.5 w-3.5" />{t("k8sDelivery.builds.cancel")}</Button>
                  )}
                </li>
              ))}
            </ul>
          </section>
        )}
        {data && <SettingsForm cluster={cluster} settings={data.settings} onSaved={view.reload} />}
        {data && <RegistryBox cluster={cluster} registry={data.registry} onChanged={view.reload} />}
      </CardContent>
      {editing && data && (
        <SourceDialog cluster={cluster} source={editing === "new" ? null : editing} templates={Object.keys(data.templates).filter((name) => name !== "dockerfile").sort()} registryReady={data.registry.state !== "missing"}
          onClose={() => setEditing(null)}
          onSaved={(result) => { setEditing(null); if (result.secret) setSecret({ secret: result.secret, path: result.webhookPath }); view.reload(); }} />
      )}
      {secret && <SecretDialog secret={secret.secret} path={secret.path} onClose={() => setSecret(null)} />}
      {logOf && <BuildLog cluster={cluster} build={logOf} onClose={() => { setLogOf(null); view.reload(); }} />}
      {confirmDialog}
    </Card>
  );
}

function BuilderNotice({ builder }: { builder: View["builder"] }) {
  const { t } = useI18n();
  const tone = builder.state === "ready" ? "text-success" : builder.state === "unknown" ? "text-muted-foreground" : builder.state === "limited" ? "text-warning" : "text-destructive";
  return <p className={cn("rounded-md bg-muted/50 px-3 py-2 text-xs", tone)}>{t(`k8sDelivery.builds.builder.${builder.state}`, { reason: builder.reason || "" })}</p>;
}

function SourceDialog({ cluster, source, templates, registryReady, onClose, onSaved }: {
  cluster: K8sCluster; source: Source | null; templates: string[]; registryReady: boolean; onClose: () => void; onSaved: (result: { secret?: string; webhookPath: string }) => void;
}) {
  const { t } = useI18n();
  const [form, setForm] = useState({
    name: source?.name || "", repo: source?.repo || "", ref: source?.ref || "main", context: source?.context || "", dockerfile: source?.dockerfile || "",
    template: source?.template || "auto", push: source?.push || (registryReady ? "incluster" : ""), image: source?.image || "",
    namespace: source?.target?.namespace || "", kind: source?.target?.kind || "deployments", target: source?.target?.name || "", container: source?.target?.container || "",
    gitToken: "", clearToken: false,
  });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const set = (patch: Partial<typeof form>) => setForm((current) => ({ ...current, ...patch }));
  const registries = useV8Query(`k8s-registries:${cluster.id}:`, async (signal) => ((await v8Api.listK8sRegistries(cluster.id, { signal })).registries || []) as Array<{ namespace: string; name: string; servers: string[] }>, [cluster.id]);
  const save = async () => {
    setBusy(true);
    setError("");
    try {
      const target = form.target.trim() ? { namespace: form.namespace.trim(), kind: form.kind, name: form.target.trim(), container: form.container.trim() || form.target.trim() } : undefined;
      const response = await v8Api.call<{ secret?: string; webhookPath: string }>("POST", `${base(cluster)}/sources`, {
        id: source?.id, name: form.name.trim(), repo: form.repo.trim(), ref: form.ref.trim(), context: form.context.trim(), dockerfile: form.dockerfile.trim(),
        template: form.template, push: form.push, image: form.image.trim(), target, gitToken: form.gitToken.trim(), clearToken: form.clearToken,
      });
      onSaved(response);
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const incluster = form.push === "incluster";
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{source ? source.name : t("k8sDelivery.builds.add")}</DialogTitle>
          <DialogDescription>{t("k8sDelivery.builds.intro")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-3 sm:grid-cols-2">
          <Field label={t("k8sDelivery.builds.form.name")}><Input value={form.name} disabled={Boolean(source)} onChange={(event) => set({ name: event.target.value })} placeholder="shop" /></Field>
          <Field label={t("k8sDelivery.builds.form.ref")}><Input value={form.ref} onChange={(event) => set({ ref: event.target.value })} /></Field>
          <div className="sm:col-span-2"><Field label={t("k8sDelivery.builds.form.repo")}><Input value={form.repo} onChange={(event) => set({ repo: event.target.value })} placeholder="https://github.com/acme/shop.git" /></Field></div>
          <Field label={t("k8sDelivery.builds.form.context")}><Input value={form.context} onChange={(event) => set({ context: event.target.value })} placeholder="web" /></Field>
          <Field label={t("k8sDelivery.builds.form.dockerfile")}><Input value={form.dockerfile} onChange={(event) => set({ dockerfile: event.target.value })} placeholder="Dockerfile" /></Field>
          <Field label={t("k8sDelivery.builds.form.template")}>
            <Select className={field} value={form.template} onChange={(event) => set({ template: event.target.value })}>
              <option value="auto">{t("k8sDelivery.builds.form.auto")}</option>
              {templates.map((name) => <option key={name} value={name}>{name}</option>)}
            </Select>
          </Field>
          <Field label={t("k8sDelivery.builds.form.push")} hint={!registryReady && (registries.data || []).length === 0 ? t("k8sDelivery.builds.form.noCredentials") : undefined}>
            <Select className={field} value={form.push} onChange={(event) => set({ push: event.target.value })}>
              <option value="" disabled>—</option>
              <option value="incluster">{t("k8sDelivery.builds.pushIncluster")}</option>
              {(registries.data || []).map((item) => <option key={`${item.namespace}/${item.name}`} value={`secret:${item.namespace}/${item.name}`}>{t("k8sDelivery.builds.form.pushSecret", { name: `${item.namespace}/${item.name}`, servers: item.servers.join(", ") })}</option>)}
            </Select>
          </Field>
          <div className="sm:col-span-2">
            <Field label={incluster ? t("k8sDelivery.builds.form.imageIncluster") : t("k8sDelivery.builds.form.image")}>
              <Input value={form.image} onChange={(event) => set({ image: event.target.value })} placeholder={incluster ? form.name || "shop" : "registry.example.com/team/shop"} />
            </Field>
          </div>
          <div className="sm:col-span-2">
            <Field label={t("k8sDelivery.builds.form.token")} hint={source?.hasToken ? t("k8sDelivery.builds.form.tokenKept") : undefined}>
              <Input type="password" autoComplete="off" value={form.gitToken} onChange={(event) => set({ gitToken: event.target.value })} />
            </Field>
            {source?.hasToken && (
              <label className="mt-1 flex items-center gap-2 text-xs"><Checkbox checked={form.clearToken} onChange={(event) => set({ clearToken: event.target.checked })} />{t("k8sDelivery.builds.form.clearToken")}</label>
            )}
          </div>
          <Field label={t("k8sDelivery.builds.form.targetNamespace")} hint={t("k8sDelivery.builds.form.targetHint")}><Input value={form.namespace} onChange={(event) => set({ namespace: event.target.value })} placeholder="shop" /></Field>
          <Field label={t("k8sDelivery.builds.form.targetKind")}>
            <Select className={field} value={form.kind} onChange={(event) => set({ kind: event.target.value })}>
              {["deployments", "statefulsets", "daemonsets", "cronjobs"].map((kind) => <option key={kind} value={kind}>{kind}</option>)}
            </Select>
          </Field>
          <Field label={t("k8sDelivery.builds.form.targetName")}><Input value={form.target} onChange={(event) => set({ target: event.target.value })} /></Field>
          <Field label={t("k8sDelivery.builds.form.targetContainer")}><Input value={form.container} onChange={(event) => set({ container: event.target.value })} placeholder={form.target} /></Field>
          {error && <p className="text-sm text-destructive sm:col-span-2">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{t("k8sDelivery.blueprints.back")}</Button>
          <Button onClick={save} disabled={busy || !form.name.trim() || !form.repo.trim() || !form.push}>{t("k8sDelivery.builds.form.save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function SecretDialog({ secret, path, onClose }: { secret: string; path: string; onClose: () => void }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState("");
  const url = `${window.location.origin}${path}`;
  const copy = (value: string) => { void navigator.clipboard?.writeText(value).then(() => setCopied(value)); };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{t("k8sDelivery.builds.webhook")}</DialogTitle>
          <DialogDescription>{t("k8sDelivery.builds.webhookHint")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-2">
          {[url, secret].map((value) => (
            <div key={value} className="flex items-center gap-2">
              <code className="min-w-0 flex-1 break-all rounded bg-muted px-2 py-1 text-xs">{value}</code>
              <Button size="sm" variant="outline" onClick={() => copy(value)}>{copied === value ? t("k8sDelivery.builds.copied") : t("k8sDelivery.builds.copy")}</Button>
            </div>
          ))}
        </DialogBody>
        <DialogFooter><Button onClick={onClose}>OK</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** The build log, live while the build runs. */
function BuildLog({ cluster, build, onClose }: { cluster: K8sCluster; build: Build; onClose: () => void }) {
  const { t } = useI18n();
  const [lines, setLines] = useState<string[]>([]);
  const [ended, setEnded] = useState(false);
  const box = useRef<HTMLPreElement>(null);
  useEffect(() => {
    const source = new EventSource(`${base(cluster)}/${encodeURIComponent(build.id)}/log`, { withCredentials: true });
    source.onmessage = (event) => {
      let data: { lines?: unknown; end?: boolean; error?: string };
      try {
        data = JSON.parse(event.data) as { lines?: unknown; end?: boolean; error?: string };
      } catch {
        return;
      }
      if (Array.isArray(data.lines)) {
        const batch = data.lines.map(String);
        setLines((current) => [...current, ...batch].slice(-5000));
      }
      if (data.error) setLines((current) => [...current, String(data.error)]);
      if (data.end) { setEnded(true); source.close(); }
    };
    source.onerror = () => { setEnded(true); source.close(); };
    return () => source.close();
  }, [cluster, build.id]);
  useEffect(() => { box.current?.scrollTo({ top: box.current.scrollHeight }); }, [lines]);
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-4xl">
        <DialogHeader>
          <DialogTitle>{t("k8sDelivery.builds.log")} #{build.id}</DialogTitle>
          <DialogDescription>{build.repo} · {build.ref}{ended ? "" : " · …"}</DialogDescription>
        </DialogHeader>
        <DialogBody>
          <pre ref={box} className="h-[60vh] overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted/50 p-2 font-mono text-micro leading-5">{lines.join("\n")}</pre>
        </DialogBody>
        <DialogFooter><Button onClick={onClose}>OK</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function SettingsForm({ cluster, settings, onSaved }: { cluster: K8sCluster; settings: Settings; onSaved: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [form, setForm] = useState(settings);
  useEffect(() => setForm(settings), [settings]);
  const save = async () => {
    try {
      await v8Api.call("PUT", `${base(cluster)}/settings`, form);
      toast(t("k8sDelivery.builds.settings.saved"));
      onSaved();
    } catch (reason) {
      toast(errorMessage(reason, t));
    }
  };
  return (
    <section className="space-y-2">
      <h4 className="text-sm font-medium">{t("k8sDelivery.builds.settings.title")}</h4>
      <div className="grid gap-3 sm:grid-cols-4">
        <Field label={t("k8sDelivery.builds.settings.concurrency")}>
          <Select className={field} value={String(form.concurrency)} onChange={(event) => setForm({ ...form, concurrency: Number(event.target.value) })}>
            {[1, 2, 3, 4].map((count) => <option key={count} value={count}>{count}</option>)}
          </Select>
        </Field>
        <Field label={t("k8sDelivery.builds.settings.cpu")}><Input value={form.cpu} onChange={(event) => setForm({ ...form, cpu: event.target.value })} /></Field>
        <Field label={t("k8sDelivery.builds.settings.memory")}><Input value={form.memory} onChange={(event) => setForm({ ...form, memory: event.target.value })} /></Field>
        <Field label={t("k8sDelivery.builds.settings.timeout")}><Input type="number" min={1} max={180} value={form.timeoutMinutes} onChange={(event) => setForm({ ...form, timeoutMinutes: Number(event.target.value) })} /></Field>
      </div>
      <label className="flex items-center gap-2 text-sm"><Checkbox checked={Boolean(form.direct)} onChange={(event) => setForm({ ...form, direct: event.target.checked })} />{t("k8sDelivery.builds.settings.direct")}</label>
      <Button size="sm" variant="outline" onClick={save}>{t("k8sDelivery.builds.settings.save")}</Button>
    </section>
  );
}

function RegistryBox({ cluster, registry, onChanged }: { cluster: K8sCluster; registry: Registry; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState(false);
  const change = async (install: boolean) => {
    if (!install && !(await confirm(t("k8sDelivery.builds.registry.removeConfirm")))) return;
    setBusy(true);
    try {
      await v8Api.call("POST", `${base(cluster)}/registry`, { install });
      onChanged();
    } catch (reason) {
      toast(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const text = registry.state === "missing" ? t("k8sDelivery.builds.registry.missing", { address: registry.address })
    : registry.state === "ready" ? t("k8sDelivery.builds.registry.ready", { address: registry.address, storage: registry.storage || t("k8sDelivery.builds.registry.podStorage") })
      : registry.state === "broken" ? t("k8sDelivery.builds.registry.broken", { problem: registry.problem || "" }) : t("k8sDelivery.builds.registry.installing");
  return (
    <section className="space-y-2">
      <h4 className="text-sm font-medium">{t("k8sDelivery.builds.registry.title")}</h4>
      <div className="flex flex-wrap items-center gap-2">
        <p className={cn("min-w-0 flex-1 text-sm", registry.state === "broken" ? "text-destructive" : "text-muted-foreground")}>{text}</p>
        {registry.state === "missing"
          ? <Button size="sm" variant="outline" disabled={busy} onClick={() => change(true)}>{t("k8sDelivery.builds.registry.install")}</Button>
          : <Button size="sm" variant="ghost" disabled={busy} onClick={() => change(false)}>{t("k8sDelivery.builds.registry.remove")}</Button>}
      </div>
      {confirmDialog}
    </section>
  );
}
