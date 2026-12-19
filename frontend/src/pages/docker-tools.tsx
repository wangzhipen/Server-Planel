import { LoadingState } from "@/components/ui/states";
import { sizeBytes } from "@/pages/docker/shared";
import { DataTable, type DataColumn } from "@/components/data-table";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ArrowLeft, Brush, Copy, File, Folder, FolderOpen, Gauge, HardDrive, Loader2, Network, Plus, RefreshCw, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { localize, useI18n } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/docker-tools";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-docker";

const base = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/docker`;

function openHostFolder(hostId: string, path: string) {
  window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/hosts/${encodeURIComponent(hostId)}/files?path=${encodeURIComponent(path)}` } }));
}

type Volume = { name: string; driver: string; mountpoint: string; createdAt: string; size: string; usedBy: string[] };

export function DockerVolumesCard({ hostId, ready, confirm }: { hostId: string; ready: boolean; confirm: (message: string, options?: { title?: string; confirmLabel?: string }) => Promise<boolean> }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [volumes, setVolumes] = useState<Volume[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [name, setName] = useState("");
  const [working, setWorking] = useState("");
  const load = useCallback(async () => {
    if (!hostId) return;
    setLoading(true);
    setError("");
    try {
      const response = await v8Api.call<{ volumes: Volume[] }>("GET", `${base(hostId)}/volumes`);
      setVolumes(response.volumes || []);
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setLoading(false);
    }
  }, [hostId, t]);
  useEffect(() => { setVolumes(null); if (ready) void load(); }, [load, ready]);
  async function create() {
    const value = name.trim();
    if (!/^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/.test(value)) { setError(translate("dockerTools.useLettersDigitsAnd")); return; }
    setWorking("create");
    setError("");
    try {
      await v8Api.call("POST", `${base(hostId)}/volumes`, { name: value });
      setName("");
      toast(translate("dockerTools.volumeCreated", { name: value }));
      await load();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setWorking("");
    }
  }
  async function remove(volume: Volume) {
    if (!(await confirm(translate("dockerTools.deletingVolumeRemovesIts", { name: volume.name }), { title: translate("dockerTools.deleteTheVolume"), confirmLabel: translate("dockerTools.delete") }))) return;
    setWorking(volume.name);
    setError("");
    try {
      await v8Api.call("DELETE", `${base(hostId)}/volumes/${encodeURIComponent(volume.name)}`);
      toast(translate("dockerTools.volumeDeleted", { name: volume.name }));
      await load();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setWorking("");
    }
  }
  const columns: DataColumn<Volume>[] = [
    { key: "name", header: translate("dockerTools.name"), value: (volume) => volume.name, className: "max-w-56 truncate font-mono text-xs", required: true, cell: (volume) => <span title={volume.name}>{volume.name}{volume.driver !== "local" && <Badge variant="secondary" className="ml-1">{volume.driver}</Badge>}</span> },
    { key: "size", header: translate("dockerTools.size"), value: (volume) => sizeBytes(volume.size), className: "text-muted-foreground", cell: (volume) => <span title={volume.size || ""}>{volume.size || "—"}</span> },
    { key: "usedBy", header: translate("dockerTools.usedBy"), value: (volume) => volume.usedBy.join(", "), cell: (volume) => <span title={volume.usedBy.join(", ")}>{volume.usedBy.length ? volume.usedBy.join(", ") : <span className="text-muted-foreground">{translate("dockerTools.unused")}</span>}</span> },
    { key: "path", header: translate("dockerTools.location"), value: (volume) => volume.mountpoint || "", className: "max-w-64 truncate font-mono text-xs text-muted-foreground", cell: (volume) => <span title={volume.mountpoint || ""}>{volume.mountpoint ? <PlainButton type="button" className="hover:text-foreground hover:underline" onClick={() => openHostFolder(hostId, volume.mountpoint)}>{volume.mountpoint}</PlainButton> : "—"}</span> },
    { key: "actions", header: t("core.actions"), required: true, align: "right", cell: (volume) => <><Button size="sm" variant="ghost" disabled={Boolean(working) || volume.usedBy.length > 0} title={volume.usedBy.length ? translate("dockerTools.removeTheContainersUsing") : undefined} loading={working === volume.name} onClick={() => void remove(volume)}><Trash2 className="h-4 w-4" /></Button></> },
  ];
  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <CardTitle>{t("docker.volumes")}</CardTitle>
            <CardDescription>{translate("dockerTools.volumesKeepContainersData")}</CardDescription>
          </div>
          <Button variant="outline" size="sm" onClick={() => void load()} disabled={!ready || loading}><RefreshCw className={cn("h-4 w-4", loading && "animate-spin")} />{t("common.refresh")}</Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        <form className="flex flex-wrap gap-2" onSubmit={(event) => { event.preventDefault(); void create(); }}>
          <Input aria-label={translate("dockerTools.newVolumeName")} value={name} onChange={(event) => setName(event.target.value)} placeholder="app-data" className="h-9 w-56 rounded-md border bg-background px-3 text-sm" />
          <Button type="submit" size="sm" variant="outline" loading={working === "create"} disabled={!ready || !name.trim() || Boolean(working)}><Plus className="h-4 w-4" />{translate("dockerTools.newVolume")}</Button>
        </form>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        {volumes === null ? (loading ? <LoadingState className="py-4" /> : null) : volumes.length === 0 ? <p className="text-sm text-muted-foreground">{t("docker.noVolumes")}</p> : (
          <DataTable id="docker-volumes" columns={columns} rows={volumes} rowKey={(volume) => volume.name} exportName="volumes" />
        )}
      </CardContent>
    </Card>
  );
}

type Cleanup = {
  usage: { type: string; total: string; active: string; size: string; reclaimable: string }[];
  images: { id: string; name: string; size?: string; status?: string }[];
  containers: { id: string; name: string; size?: string; status?: string }[];
  volumes: { id: string; name: string }[];
};

const KINDS = [
  { id: "containers", label: () => translate("dockerTools.stoppedContainers"), usage: "Containers" },
  { id: "images", label: () => translate("dockerTools.danglingImagesNoTag"), usage: "Images" },
  { id: "volumes", label: () => translate("dockerTools.unusedVolumesTheirData"), usage: "Local Volumes" },
  { id: "cache", label: () => translate("dockerTools.buildCache"), usage: "Build Cache" },
] as const;

export function DockerCleanupDialog({ hostId, open, onOpenChange, onDone }: { hostId: string; open: boolean; onOpenChange: (open: boolean) => void; onDone: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [preview, setPreview] = useState<Cleanup | null>(null);
  const [kinds, setKinds] = useState<string[]>(["containers", "images", "cache"]);
  const [allImages, setAllImages] = useState(false);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<{ reclaimed: string[]; output: string } | null>(null);
  useEffect(() => {
    if (!open || !hostId) return;
    setPreview(null); setResult(null); setError("");
    v8Api.call<{ cleanup: Cleanup }>("GET", `${base(hostId)}/cleanup`).then((response) => setPreview(response.cleanup)).catch((value) => setError(errorMessage(value, t)));
  }, [open, hostId, t]);
  const counts: Record<string, number> = { containers: preview?.containers.length || 0, images: preview?.images.length || 0, volumes: preview?.volumes.length || 0 };
  async function run() {
    setRunning(true);
    setError("");
    try {
      const response = await v8Api.call<{ reclaimed: string[]; output: string }>("POST", `${base(hostId)}/cleanup`, { kinds, allImages: kinds.includes("images") && allImages });
      setResult(response);
      toast(translate("dockerTools.cleanupFinished"), (response.reclaimed || []).length ? translate("dockerTools.freed", { n: response.reclaimed.join(" + ") }) : undefined);
      onDone();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setRunning(false);
    }
  }
  return (
    <Dialog open={open} onOpenChange={(value) => { if (!running) onOpenChange(value); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{translate("dockerTools.dockerCleanup")}</DialogTitle>
          <DialogDescription>{translate("dockerTools.seeHowMuchCan")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          {error && <p role="alert" className="text-destructive">{error}</p>}
          {!preview && !error ? <LoadingState className="py-4" /> : preview && (
            <>
              <Table dense>
                <TableHeader><TableRow><TableHead>{translate("dockerTools.type")}</TableHead><TableHead>{translate("dockerTools.totalActive")}</TableHead><TableHead>{translate("dockerTools.size2")}</TableHead><TableHead>{translate("dockerTools.reclaimable")}</TableHead></TableRow></TableHeader>
                <TableBody>{preview.usage.map((row) => <TableRow key={row.type}><TableCell>{row.type}</TableCell><TableCell>{row.total} / {row.active}</TableCell><TableCell>{row.size}</TableCell><TableCell className="font-medium">{row.reclaimable}</TableCell></TableRow>)}</TableBody>
              </Table>
              <div className="space-y-2">
                {KINDS.map((kind) => (
                  <label key={kind.id} className="flex items-start gap-2">
                    <Checkbox className="mt-1" checked={kinds.includes(kind.id)} onChange={(event) => setKinds((value) => event.target.checked ? [...value, kind.id] : value.filter((item) => item !== kind.id))} />
                    <span>{kind.label()}{kind.id in counts && <span className="text-muted-foreground"> · {counts[kind.id]}</span>}</span>
                  </label>
                ))}
                {kinds.includes("images") && <label className="ml-6 flex items-center gap-2 text-xs"><Checkbox checked={allImages} onChange={(event) => setAllImages(event.target.checked)} />{translate("dockerTools.alsoDeleteEveryImage")}</label>}
              </div>
              {kinds.includes("containers") && preview.containers.length > 0 && <details><summary className="cursor-pointer text-xs text-muted-foreground">{translate("dockerTools.containersToDelete")}</summary><ul className="mt-1 space-y-0.5 text-xs">{preview.containers.map((item) => <li key={item.id} className="font-mono">{item.name} <span className="text-muted-foreground">· {item.status}</span></li>)}</ul></details>}
              {kinds.includes("volumes") && preview.volumes.length > 0 && <details open><summary className="cursor-pointer text-xs text-destructive">{translate("dockerTools.volumesToDeleteTheir")}</summary><ul className="mt-1 space-y-0.5 font-mono text-xs">{preview.volumes.map((item) => <li key={item.id} className="truncate">{item.name}</li>)}</ul></details>}
            </>
          )}
          {result && <div className="rounded-md border bg-muted/40 p-2"><p className="font-medium">{(result.reclaimed || []).length ? translate("dockerTools.freed2", { n: result.reclaimed.join(" + ") }) : translate("dockerTools.nothingWasFreed")}</p><pre className="mt-1 max-h-40 overflow-auto whitespace-pre-wrap text-xs text-muted-foreground">{result.output}</pre></div>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={running} onClick={() => onOpenChange(false)}>{translate("dockerTools.close")}</Button>
          <Button variant={kinds.includes("volumes") ? "destructive" : "default"} loading={running} disabled={!preview || kinds.length === 0} onClick={() => void run()}><Brush className="h-4 w-4" />{translate("dockerTools.cleanUp")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type DockerEvent = { time: string; type: string; action: string; name: string; id: string; attrs?: Record<string, string> };

const EVENT_TONE: Record<string, string> = { die: "text-destructive", oom: "text-destructive", kill: "text-destructive", destroy: "text-amber-600", stop: "text-amber-600", start: "text-emerald-600", create: "text-emerald-600", pull: "text-primary" };

export function DockerEventsCard({ hostId, ready }: { hostId: string; ready: boolean }) {
  const { t } = useI18n();
  const [events, setEvents] = useState<DockerEvent[] | null>(null);
  const [error, setError] = useState("");
  const [filter, setFilter] = useState("all");
  const [live, setLive] = useState(true);
  const sinceRef = useRef(0);
  const load = useCallback(async (more: boolean) => {
    try {
      const since = more && sinceRef.current ? `?since=${sinceRef.current}` : "";
      const response = await v8Api.call<{ events: DockerEvent[]; until: string }>("GET", `${base(hostId)}/events${since}`);
      sinceRef.current = Math.floor(Date.parse(response.until) / 1000) || Math.floor(Date.now() / 1000);
      setEvents((value) => {
        const next = more && value ? [...(response.events || []).slice().reverse(), ...value] : (response.events || []).slice().reverse();
        return next.slice(0, 500);
      });
      setError("");
    } catch (value) {
      setError(errorMessage(value, t));
    }
  }, [hostId, t]);
  useEffect(() => { sinceRef.current = 0; setEvents(null); if (ready && hostId) void load(false); }, [hostId, ready, load]);
  useEffect(() => {
    if (!live || !ready || !hostId) return;
    const timer = window.setInterval(() => { if (document.visibilityState === "visible") void load(true); }, 15_000);
    return () => window.clearInterval(timer);
  }, [live, ready, hostId, load]);
  const types = useMemo(() => [...new Set((events || []).map((event) => event.type))].sort(), [events]);
  const shown = (events || []).filter((event) => filter === "all" || event.type === filter);
  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <CardTitle>{translate("dockerTools.events")}</CardTitle>
            <CardDescription>{translate("dockerTools.whatTheDockerEngine")}</CardDescription>
          </div>
          <div className="flex items-center gap-2 text-xs">
            <Select aria-label={translate("dockerTools.eventType")} value={filter} onChange={(event) => setFilter(event.target.value)} className="w-auto h-8 rounded-md border bg-background px-2"><option value="all">{translate("dockerTools.all")}</option>{types.map((type) => <option key={type} value={type}>{type}</option>)}</Select>
            <label className="flex items-center gap-1"><Checkbox checked={live} onChange={(event) => setLive(event.target.checked)} />{translate("dockerTools.live")}</label>
            <Button size="sm" variant="outline" disabled={!ready} onClick={() => void load(false)}><RefreshCw className="h-4 w-4" /></Button>
          </div>
        </div>
      </CardHeader>
      <CardContent>
        {error && <p role="alert" className="mb-2 text-sm text-destructive">{error}</p>}
        {events === null ? (ready ? <LoadingState className="py-4" /> : null) : shown.length === 0 ? <p className="text-sm text-muted-foreground">{translate("dockerTools.noEvents")}</p> : (
          <div className="max-h-80 overflow-auto font-mono text-xs">
            {shown.map((event, index) => (
              <p key={`${event.time}-${event.id}-${event.action}-${index}`} className="flex gap-2 py-0.5">
                <span className="shrink-0 text-muted-foreground">{formatTimestamp(event.time)}</span>
                <span className="w-16 shrink-0 text-muted-foreground">{event.type}</span>
                <span className={cn("w-24 shrink-0 font-medium", EVENT_TONE[event.action])}>{event.action}</span>
                <span className="min-w-0 truncate">{event.name}{event.attrs?.exitCode ? ` · exit ${event.attrs.exitCode}` : ""}{event.attrs?.image && event.type === "container" ? ` · ${event.attrs.image}` : ""}</span>
              </p>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

type Limits = { cpus: number; memoryMiB: number; restartPolicy: string };

export function ContainerLimitsDialog({ hostId, container, onClose }: { hostId: string; container: { id: string; name: string } | null; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [current, setCurrent] = useState<Limits | null>(null);
  const [cpus, setCpus] = useState("");
  const [memory, setMemory] = useState("");
  const [policy, setPolicy] = useState("no");
  const [retries, setRetries] = useState("3");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!container) return;
    setCurrent(null); setError("");
    v8Api.call<{ limits: Limits }>("GET", `${base(hostId)}/containers/${encodeURIComponent(container.id)}/limits`).then((response) => {
      const limits = response.limits;
      setCurrent(limits);
      setCpus(limits.cpus ? String(limits.cpus) : "");
      setMemory(limits.memoryMiB ? String(limits.memoryMiB) : "");
      const [name, count] = (limits.restartPolicy || "no").split(":");
      setPolicy(name);
      setRetries(count || "3");
    }).catch((value) => setError(errorMessage(value, t)));
  }, [container, hostId, t]);
  async function save() {
    if (!container || !current) return;
    const cpuValue = cpus.trim() === "" ? (current.cpus ? -1 : 0) : Number(cpus);
    const memoryValue = memory.trim() === "" ? 0 : Number(memory);
    if (!Number.isFinite(cpuValue) || (cpuValue !== -1 && (cpuValue < 0 || cpuValue > 256))) { setError(translate("dockerTools.cpuIs01")); return; }
    if (!Number.isInteger(memoryValue) || (memoryValue !== 0 && memoryValue < 6)) { setError(translate("dockerTools.memoryMustBeAt")); return; }
    if (memory.trim() === "" && current.memoryMiB) { setError(translate("dockerTools.dockerCannotDropA")); return; }
    const restartPolicy = policy === "on-failure" ? `on-failure:${Math.max(0, Math.min(999, Number(retries) || 0))}` : policy;
    const body = { cpus: cpuValue === current.cpus ? 0 : cpuValue, memoryMiB: memoryValue === current.memoryMiB ? 0 : memoryValue, restartPolicy: restartPolicy === current.restartPolicy ? "" : restartPolicy };
    if (!body.cpus && !body.memoryMiB && !body.restartPolicy) { onClose(); return; }
    setSaving(true);
    setError("");
    try {
      await v8Api.call("PUT", `${base(hostId)}/containers/${encodeURIComponent(container.id)}/limits`, body);
      toast(translate("dockerTools.updatedInEffectNow", { name: container.name }));
      onClose();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setSaving(false);
    }
  }
  return (
    <Dialog open={Boolean(container)} onOpenChange={(open) => { if (!open && !saving) onClose(); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{translate("dockerTools.limitsAndRestart", { name: container?.name || "" })}</DialogTitle>
          <DialogDescription>{translate("dockerTools.changedInPlaceWith")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          {!current && !error ? <LoadingState className="py-4" /> : (
            <>
              <div className="grid grid-cols-2 gap-2">
                <label className="space-y-1"><span className="text-muted-foreground">{translate("dockerTools.cpuCores")}</span><Input inputMode="decimal" value={cpus} onChange={(event) => setCpus(event.target.value)} placeholder={translate("dockerTools.noLimit")} className="h-9 w-full rounded-md border bg-background px-3" /></label>
                <label className="space-y-1"><span className="text-muted-foreground">{translate("dockerTools.memoryMib")}</span><Input inputMode="numeric" value={memory} onChange={(event) => setMemory(event.target.value)} placeholder={translate("dockerTools.noLimit")} className="h-9 w-full rounded-md border bg-background px-3" /></label>
              </div>
              <label className="block space-y-1"><span className="text-muted-foreground">{translate("dockerTools.restartPolicy")}</span>
                <Select value={policy} onChange={(event) => setPolicy(event.target.value)} className="h-9 w-full rounded-md border bg-background px-2">
                  <option value="no">{translate("dockerTools.neverNo")}</option>
                  <option value="always">{translate("dockerTools.always")}</option>
                  <option value="unless-stopped">{translate("dockerTools.unlessStopped")}</option>
                  <option value="on-failure">{translate("dockerTools.onFailure")}</option>
                </Select>
              </label>
              {policy === "on-failure" && <label className="block space-y-1"><span className="text-muted-foreground">{translate("dockerTools.maxRetries0Unlimited")}</span><Input inputMode="numeric" value={retries} onChange={(event) => setRetries(event.target.value)} className="h-9 w-32 rounded-md border bg-background px-3" /></label>}
              <p className="text-xs text-muted-foreground">{translate("dockerTools.memoryAlsoSetsThe")}</p>
            </>
          )}
          {error && <p role="alert" className="text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={saving} onClick={onClose}>{translate("dockerTools.cancel")}</Button>
          <Button loading={saving} disabled={!current} onClick={() => void save()}><Gauge className="h-4 w-4" />{translate("dockerTools.apply")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type ContainerEntry = { name: string; path: string; dir: boolean; link?: string; size: number; mode: string; owner: string; modified: string };

export function ContainerFilesDialog({ hostId, container, onClose }: { hostId: string; container: { id: string; name: string } | null; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [dir, setDir] = useState("/");
  const [entries, setEntries] = useState<ContainerEntry[] | null>(null);
  const [error, setError] = useState("");
  const [viewing, setViewing] = useState<{ path: string; content: string; truncated: boolean } | null>(null);
  const [busy, setBusy] = useState("");
  const [draft, setDraft] = useState("/");
  const list = useCallback(async (path: string) => {
    if (!container) return;
    setEntries(null); setError(""); setViewing(null);
    try {
      const response = await v8Api.call<{ path: string; entries: ContainerEntry[] }>("GET", `${base(hostId)}/containers/${encodeURIComponent(container.id)}/files?path=${encodeURIComponent(path)}`);
      setDir(response.path); setDraft(response.path);
      setEntries((response.entries || []).sort((a, b) => Number(b.dir) - Number(a.dir) || a.name.localeCompare(b.name)));
    } catch (value) {
      setEntries([]);
      setError(errorMessage(value, t));
    }
  }, [container, hostId, t]);
  useEffect(() => { if (container) void list("/"); }, [container, list]);
  async function view(entry: ContainerEntry) {
    if (!container) return;
    setBusy(entry.path); setError("");
    try {
      const response = await v8Api.call<{ content: string; truncated: boolean }>("GET", `${base(hostId)}/containers/${encodeURIComponent(container.id)}/files/content?path=${encodeURIComponent(entry.path)}`);
      setViewing({ path: entry.path, content: response.content, truncated: response.truncated });
    } catch (value) {
      // A link to a folder cannot be read as a file: open it instead.
      if (entry.link && /directory/i.test(errorMessage(value, t))) { void list(entry.path); return; }
      setError(errorMessage(value, t));
    } finally {
      setBusy("");
    }
  }
  async function copyOut(path: string) {
    if (!container) return;
    setBusy(path); setError("");
    try {
      const response = await v8Api.call<{ hostPath: string }>("POST", `${base(hostId)}/containers/${encodeURIComponent(container.id)}/files/copy-out`, { path });
      toast(translate("dockerTools.copiedToOnThe", { path: response.hostPath }));
      onClose();
      openHostFolder(hostId, response.hostPath);
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setBusy("");
    }
  }
  const parent = dir === "/" ? "/" : dir.replace(/\/[^/]+$/, "") || "/";
  return (
    <Dialog open={Boolean(container)} onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="flex h-[min(42rem,calc(100dvh-2rem))] max-w-3xl flex-col">
        <DialogHeader>
          <DialogTitle>{translate("dockerTools.containerFiles", { name: container?.name || "" })}</DialogTitle>
          <DialogDescription>{translate("dockerTools.browseFilesInsideThe")}</DialogDescription>
        </DialogHeader>
        <form className="flex gap-2" onSubmit={(event) => { event.preventDefault(); void list(draft); }}>
          <Button type="button" size="sm" variant="outline" disabled={dir === "/"} onClick={() => void list(parent)}><ArrowLeft className="h-4 w-4" /></Button>
          <Input aria-label={translate("dockerTools.pathInTheContainer")} value={draft} onChange={(event) => setDraft(event.target.value)} className="h-9 min-w-0 flex-1 rounded-md border bg-background px-3 font-mono text-sm" />
          <Button type="submit" size="sm" variant="outline">{translate("dockerTools.go")}</Button>
          <Button type="button" size="sm" variant="outline" disabled={Boolean(busy) || dir === "/"} loading={busy === dir} onClick={() => void copyOut(dir)} title={translate("dockerTools.copyThisFolderTo")}><Copy className="h-4 w-4" />{translate("dockerTools.copyToHost")}</Button>
        </form>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        <div className="min-h-0 flex-1 overflow-auto rounded-md border">
          {viewing ? (
            <div className="flex h-full flex-col">
              <div className="flex items-center justify-between gap-2 border-b px-3 py-1.5 text-xs"><span className="truncate font-mono">{viewing.path}{viewing.truncated && translate("dockerTools.first256Kib")}</span><span className="flex gap-1"><Button size="sm" variant="ghost" onClick={() => void copyOut(viewing.path)} loading={busy === viewing.path}><Copy className="h-4 w-4" />{translate("dockerTools.copyToHost")}</Button><Button size="sm" variant="ghost" onClick={() => setViewing(null)}>{translate("dockerTools.back")}</Button></span></div>
              <pre className="min-h-0 flex-1 overflow-auto whitespace-pre-wrap break-all p-3 font-mono text-xs">{viewing.content}</pre>
            </div>
          ) : entries === null ? <LoadingState className="py-4" /> : entries.length === 0 ? <p className="p-4 text-sm text-muted-foreground">{translate("dockerTools.emptyFolder")}</p> : (
            <Table>
              <TableBody>
                {entries.map((entry) => (
                  <TableRow key={entry.path}>
                    <TableCell>
                      <PlainButton type="button" disabled={Boolean(busy)} className="flex min-w-0 items-center gap-2 text-left" onClick={() => entry.dir ? void list(entry.path) : void view(entry)}>
                        {entry.dir ? <Folder className="h-4 w-4 shrink-0 text-primary" /> : <File className="h-4 w-4 shrink-0 text-muted-foreground" />}
                        <span className="truncate font-mono text-xs">{entry.name}{entry.link ? <span className="text-muted-foreground"> → {entry.link}</span> : null}</span>
                        {busy === entry.path && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                      </PlainButton>
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-right text-xs text-muted-foreground">{entry.dir ? "" : formatBytes(entry.size)}</TableCell>
                    <TableCell className="whitespace-nowrap font-mono text-xs text-muted-foreground">{entry.mode}</TableCell>
                    <TableCell className="whitespace-nowrap text-xs text-muted-foreground">{entry.owner}</TableCell>
                    <TableCell className="whitespace-nowrap text-xs text-muted-foreground">{entry.modified}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

export function ContainerNetworkDialog({ hostId, container, networks, onClose }: { hostId: string; container: { id: string; name: string } | null; networks: { id: string; name: string }[]; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [network, setNetwork] = useState("");
  const [working, setWorking] = useState<"" | "connect" | "disconnect">("");
  const [error, setError] = useState("");
  useEffect(() => { if (container) { setError(""); setNetwork((value) => value || networks.find((item) => !["host", "none"].includes(item.name))?.name || ""); } }, [container, networks]);
  async function run(connect: boolean) {
    if (!container || !network) return;
    setWorking(connect ? "connect" : "disconnect");
    setError("");
    try {
      await v8Api.call("POST", `${base(hostId)}/network-attach`, { network, container: container.id, connect });
      toast(connect ? translate("dockerTools.joined", { c: container.name, n: network }) : translate("dockerTools.left", { c: container.name, n: network }));
      onClose();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setWorking("");
    }
  }
  return (
    <Dialog open={Boolean(container)} onOpenChange={(open) => { if (!open && !working) onClose(); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{translate("dockerTools.networks", { name: container?.name || "" })}</DialogTitle>
          <DialogDescription>{translate("dockerTools.joinOrLeaveA")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-2 text-sm">
          <Select aria-label={translate("dockerTools.network")} value={network} onChange={(event) => setNetwork(event.target.value)} className="h-9 w-full rounded-md border bg-background px-2">{networks.map((item) => <option key={item.id || item.name} value={item.name}>{item.name}</option>)}</Select>
          {error && <p role="alert" className="text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={Boolean(working)} onClick={onClose}>{translate("dockerTools.cancel")}</Button>
          <Button variant="outline" loading={working === "disconnect"} disabled={!network || Boolean(working)} onClick={() => void run(false)}>{translate("dockerTools.disconnect")}</Button>
          <Button loading={working === "connect"} disabled={!network || Boolean(working)} onClick={() => void run(true)}><Network className="h-4 w-4" />{translate("dockerTools.connect")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export { FolderOpen as ContainerFilesIcon, Gauge as ContainerLimitsIcon, Network as ContainerNetworkIcon, HardDrive as DockerCleanupIcon };
