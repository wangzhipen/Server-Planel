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
    if (!/^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/.test(value)) { setError(localize("卷名只能用字母、数字、_ . -，且以字母或数字开头", "Use letters, digits, _ . - and start with a letter or digit")); return; }
    setWorking("create");
    setError("");
    try {
      await v8Api.call("POST", `${base(hostId)}/volumes`, { name: value });
      setName("");
      toast(localize("已创建卷 {name}", "Volume {name} created", { name: value }));
      await load();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setWorking("");
    }
  }
  async function remove(volume: Volume) {
    if (!(await confirm(localize("删除卷 {name} 会永久删除其中的数据，不能恢复。", "Deleting volume {name} removes its data for good.", { name: volume.name }), { title: localize("删除卷？", "Delete the volume?"), confirmLabel: localize("删除", "Delete") }))) return;
    setWorking(volume.name);
    setError("");
    try {
      await v8Api.call("DELETE", `${base(hostId)}/volumes/${encodeURIComponent(volume.name)}`);
      toast(localize("已删除卷 {name}", "Volume {name} deleted", { name: volume.name }));
      await load();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setWorking("");
    }
  }
  const columns: DataColumn<Volume>[] = [
    { key: "name", header: localize("名称", "Name"), value: (volume) => volume.name, className: "max-w-56 truncate font-mono text-xs", required: true, cell: (volume) => <span title={volume.name}>{volume.name}{volume.driver !== "local" && <Badge variant="secondary" className="ml-1">{volume.driver}</Badge>}</span> },
    { key: "size", header: localize("大小", "Size"), value: (volume) => sizeBytes(volume.size), className: "text-muted-foreground", cell: (volume) => <span title={volume.size || ""}>{volume.size || "—"}</span> },
    { key: "usedBy", header: localize("使用它的容器", "Used by"), value: (volume) => volume.usedBy.join(", "), cell: (volume) => <span title={volume.usedBy.join(", ")}>{volume.usedBy.length ? volume.usedBy.join(", ") : <span className="text-muted-foreground">{localize("未使用", "Unused")}</span>}</span> },
    { key: "path", header: localize("位置", "Location"), value: (volume) => volume.mountpoint || "", className: "max-w-64 truncate font-mono text-xs text-muted-foreground", cell: (volume) => <span title={volume.mountpoint || ""}>{volume.mountpoint ? <PlainButton type="button" className="hover:text-foreground hover:underline" onClick={() => openHostFolder(hostId, volume.mountpoint)}>{volume.mountpoint}</PlainButton> : "—"}</span> },
    { key: "actions", header: t("core.actions"), required: true, align: "right", cell: (volume) => <><Button size="sm" variant="ghost" disabled={Boolean(working) || volume.usedBy.length > 0} title={volume.usedBy.length ? localize("先删除使用它的容器", "Remove the containers using it first") : undefined} loading={working === volume.name} onClick={() => void remove(volume)}><Trash2 className="h-4 w-4" /></Button></> },
  ];
  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <CardTitle>{t("docker.volumes")}</CardTitle>
            <CardDescription>{localize("卷保存容器的持久数据。正在被容器使用的卷不能删除。", "Volumes keep containers' data. A volume in use cannot be deleted.")}</CardDescription>
          </div>
          <Button variant="outline" size="sm" onClick={() => void load()} disabled={!ready || loading}><RefreshCw className={cn("h-4 w-4", loading && "animate-spin")} />{t("common.refresh")}</Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        <form className="flex flex-wrap gap-2" onSubmit={(event) => { event.preventDefault(); void create(); }}>
          <Input aria-label={localize("新卷名称", "New volume name")} value={name} onChange={(event) => setName(event.target.value)} placeholder="app-data" className="h-9 w-56 rounded-md border bg-background px-3 text-sm" />
          <Button type="submit" size="sm" variant="outline" loading={working === "create"} disabled={!ready || !name.trim() || Boolean(working)}><Plus className="h-4 w-4" />{localize("新建卷", "New volume")}</Button>
        </form>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        {volumes === null ? (loading ? <Loader2 className="mx-auto h-5 w-5 animate-spin" /> : null) : volumes.length === 0 ? <p className="text-sm text-muted-foreground">{t("docker.noVolumes")}</p> : (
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
  { id: "containers", label: () => localize("已停止的容器", "Stopped containers"), usage: "Containers" },
  { id: "images", label: () => localize("悬空镜像（无标签）", "Dangling images (no tag)"), usage: "Images" },
  { id: "volumes", label: () => localize("未被使用的卷（数据会丢失）", "Unused volumes (their data is lost)"), usage: "Local Volumes" },
  { id: "cache", label: () => localize("构建缓存", "Build cache"), usage: "Build Cache" },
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
      toast(localize("清理完成", "Cleanup finished"), (response.reclaimed || []).length ? localize("释放 {n}", "Freed {n}", { n: response.reclaimed.join(" + ") }) : undefined);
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
          <DialogTitle>{localize("Docker 清理向导", "Docker cleanup")}</DialogTitle>
          <DialogDescription>{localize("先看可释放多少空间，再选择要清理的内容。运行中的容器和它们用到的镜像、卷不会被删除。", "See how much can be freed, then pick what to clean. Running containers and the images and volumes they use are never removed.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          {error && <p role="alert" className="text-destructive">{error}</p>}
          {!preview && !error ? <Loader2 className="mx-auto h-5 w-5 animate-spin" /> : preview && (
            <>
              <Table dense>
                <TableHeader><TableRow><TableHead>{localize("类型", "Type")}</TableHead><TableHead>{localize("总数 / 使用中", "Total / active")}</TableHead><TableHead>{localize("占用", "Size")}</TableHead><TableHead>{localize("可释放", "Reclaimable")}</TableHead></TableRow></TableHeader>
                <TableBody>{preview.usage.map((row) => <TableRow key={row.type}><TableCell>{row.type}</TableCell><TableCell>{row.total} / {row.active}</TableCell><TableCell>{row.size}</TableCell><TableCell className="font-medium">{row.reclaimable}</TableCell></TableRow>)}</TableBody>
              </Table>
              <div className="space-y-2">
                {KINDS.map((kind) => (
                  <label key={kind.id} className="flex items-start gap-2">
                    <Checkbox className="mt-1" checked={kinds.includes(kind.id)} onChange={(event) => setKinds((value) => event.target.checked ? [...value, kind.id] : value.filter((item) => item !== kind.id))} />
                    <span>{kind.label()}{kind.id in counts && <span className="text-muted-foreground"> · {counts[kind.id]}</span>}</span>
                  </label>
                ))}
                {kinds.includes("images") && <label className="ml-6 flex items-center gap-2 text-xs"><Checkbox checked={allImages} onChange={(event) => setAllImages(event.target.checked)} />{localize("同时删除所有没有容器使用的镜像（下次创建要重新拉取）", "Also delete every image no container uses (they are pulled again when needed)")}</label>}
              </div>
              {kinds.includes("containers") && preview.containers.length > 0 && <details><summary className="cursor-pointer text-xs text-muted-foreground">{localize("将删除的容器", "Containers to delete")}</summary><ul className="mt-1 space-y-0.5 text-xs">{preview.containers.map((item) => <li key={item.id} className="font-mono">{item.name} <span className="text-muted-foreground">· {item.status}</span></li>)}</ul></details>}
              {kinds.includes("volumes") && preview.volumes.length > 0 && <details open><summary className="cursor-pointer text-xs text-destructive">{localize("将删除的卷（其中数据不能恢复）", "Volumes to delete (their data cannot be recovered)")}</summary><ul className="mt-1 space-y-0.5 font-mono text-xs">{preview.volumes.map((item) => <li key={item.id} className="truncate">{item.name}</li>)}</ul></details>}
            </>
          )}
          {result && <div className="rounded-md border bg-muted/40 p-2"><p className="font-medium">{(result.reclaimed || []).length ? localize("共释放：{n}", "Freed: {n}", { n: result.reclaimed.join(" + ") }) : localize("没有可释放的空间", "Nothing was freed")}</p><pre className="mt-1 max-h-40 overflow-auto whitespace-pre-wrap text-xs text-muted-foreground">{result.output}</pre></div>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={running} onClick={() => onOpenChange(false)}>{localize("关闭", "Close")}</Button>
          <Button variant={kinds.includes("volumes") ? "destructive" : "default"} loading={running} disabled={!preview || kinds.length === 0} onClick={() => void run()}><Brush className="h-4 w-4" />{localize("开始清理", "Clean up")}</Button>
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
            <CardTitle>{localize("事件流", "Events")}</CardTitle>
            <CardDescription>{localize("最近 24 小时 Docker 引擎发生的事：容器启停、退出码、OOM、镜像拉取、网络连接等。", "What the Docker engine did in the last 24 hours: starts, stops, exit codes, OOM kills, pulls, network changes.")}</CardDescription>
          </div>
          <div className="flex items-center gap-2 text-xs">
            <Select aria-label={localize("事件类型", "Event type")} value={filter} onChange={(event) => setFilter(event.target.value)} className="w-auto h-8 rounded-md border bg-background px-2"><option value="all">{localize("全部", "All")}</option>{types.map((type) => <option key={type} value={type}>{type}</option>)}</Select>
            <label className="flex items-center gap-1"><Checkbox checked={live} onChange={(event) => setLive(event.target.checked)} />{localize("自动刷新", "Live")}</label>
            <Button size="sm" variant="outline" disabled={!ready} onClick={() => void load(false)}><RefreshCw className="h-4 w-4" /></Button>
          </div>
        </div>
      </CardHeader>
      <CardContent>
        {error && <p role="alert" className="mb-2 text-sm text-destructive">{error}</p>}
        {events === null ? (ready ? <Loader2 className="mx-auto h-5 w-5 animate-spin" /> : null) : shown.length === 0 ? <p className="text-sm text-muted-foreground">{localize("没有事件", "No events")}</p> : (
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
    if (!Number.isFinite(cpuValue) || (cpuValue !== -1 && (cpuValue < 0 || cpuValue > 256))) { setError(localize("CPU 填 0.1–256 的核数，留空表示不限制", "CPU is 0.1–256 cores; leave empty for no limit")); return; }
    if (!Number.isInteger(memoryValue) || (memoryValue !== 0 && memoryValue < 6)) { setError(localize("内存至少 6 MiB", "Memory must be at least 6 MiB")); return; }
    if (memory.trim() === "" && current.memoryMiB) { setError(localize("Docker 不能在运行中取消内存限制，可以改成更大的值", "Docker cannot drop a memory limit on a container; set a larger one instead")); return; }
    const restartPolicy = policy === "on-failure" ? `on-failure:${Math.max(0, Math.min(999, Number(retries) || 0))}` : policy;
    const body = { cpus: cpuValue === current.cpus ? 0 : cpuValue, memoryMiB: memoryValue === current.memoryMiB ? 0 : memoryValue, restartPolicy: restartPolicy === current.restartPolicy ? "" : restartPolicy };
    if (!body.cpus && !body.memoryMiB && !body.restartPolicy) { onClose(); return; }
    setSaving(true);
    setError("");
    try {
      await v8Api.call("PUT", `${base(hostId)}/containers/${encodeURIComponent(container.id)}/limits`, body);
      toast(localize("已更新 {name}，立即生效、无需重启", "{name} updated; in effect now, no restart needed", { name: container.name }));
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
          <DialogTitle>{localize("资源限制与重启策略 · {name}", "Limits and restart · {name}", { name: container?.name || "" })}</DialogTitle>
          <DialogDescription>{localize("通过 docker update 在线修改，容器不会重启。", "Changed in place with docker update; the container keeps running.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          {!current && !error ? <Loader2 className="mx-auto h-5 w-5 animate-spin" /> : (
            <>
              <div className="grid grid-cols-2 gap-2">
                <label className="space-y-1"><span className="text-muted-foreground">{localize("CPU（核）", "CPU (cores)")}</span><Input inputMode="decimal" value={cpus} onChange={(event) => setCpus(event.target.value)} placeholder={localize("不限制", "No limit")} className="h-9 w-full rounded-md border bg-background px-3" /></label>
                <label className="space-y-1"><span className="text-muted-foreground">{localize("内存（MiB）", "Memory (MiB)")}</span><Input inputMode="numeric" value={memory} onChange={(event) => setMemory(event.target.value)} placeholder={localize("不限制", "No limit")} className="h-9 w-full rounded-md border bg-background px-3" /></label>
              </div>
              <label className="block space-y-1"><span className="text-muted-foreground">{localize("重启策略", "Restart policy")}</span>
                <Select value={policy} onChange={(event) => setPolicy(event.target.value)} className="h-9 w-full rounded-md border bg-background px-2">
                  <option value="no">{localize("不自动重启（no）", "Never (no)")}</option>
                  <option value="always">{localize("总是重启（always）", "Always")}</option>
                  <option value="unless-stopped">{localize("除非手动停止（unless-stopped）", "Unless stopped")}</option>
                  <option value="on-failure">{localize("出错时重启（on-failure）", "On failure")}</option>
                </Select>
              </label>
              {policy === "on-failure" && <label className="block space-y-1"><span className="text-muted-foreground">{localize("最多重试次数（0 为不限）", "Max retries (0 = unlimited)")}</span><Input inputMode="numeric" value={retries} onChange={(event) => setRetries(event.target.value)} className="h-9 w-32 rounded-md border bg-background px-3" /></label>}
              <p className="text-xs text-muted-foreground">{localize("内存会同时把 swap 上限设为两倍。", "Memory also sets the swap limit to twice the value.")}</p>
            </>
          )}
          {error && <p role="alert" className="text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={saving} onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button loading={saving} disabled={!current} onClick={() => void save()}><Gauge className="h-4 w-4" />{localize("应用", "Apply")}</Button>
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
      toast(localize("已复制到主机 {path}", "Copied to {path} on the host", { path: response.hostPath }));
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
          <DialogTitle>{localize("容器文件 · {name}", "Container files · {name}", { name: container?.name || "" })}</DialogTitle>
          <DialogDescription>{localize("浏览容器内的文件（需要容器在运行，且镜像里有 ls）。要下载或编辑，可复制到主机后在文件管理里操作。", "Browse files inside the running container (the image needs ls). To download or edit, copy to the host and use the file manager.")}</DialogDescription>
        </DialogHeader>
        <form className="flex gap-2" onSubmit={(event) => { event.preventDefault(); void list(draft); }}>
          <Button type="button" size="sm" variant="outline" disabled={dir === "/"} onClick={() => void list(parent)}><ArrowLeft className="h-4 w-4" /></Button>
          <Input aria-label={localize("容器内路径", "Path in the container")} value={draft} onChange={(event) => setDraft(event.target.value)} className="h-9 min-w-0 flex-1 rounded-md border bg-background px-3 font-mono text-sm" />
          <Button type="submit" size="sm" variant="outline">{localize("前往", "Go")}</Button>
          <Button type="button" size="sm" variant="outline" disabled={Boolean(busy) || dir === "/"} loading={busy === dir} onClick={() => void copyOut(dir)} title={localize("把当前文件夹复制到主机", "Copy this folder to the host")}><Copy className="h-4 w-4" />{localize("复制到主机", "Copy to host")}</Button>
        </form>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        <div className="min-h-0 flex-1 overflow-auto rounded-md border">
          {viewing ? (
            <div className="flex h-full flex-col">
              <div className="flex items-center justify-between gap-2 border-b px-3 py-1.5 text-xs"><span className="truncate font-mono">{viewing.path}{viewing.truncated && localize("（只显示前 256 KiB）", " (first 256 KiB)")}</span><span className="flex gap-1"><Button size="sm" variant="ghost" onClick={() => void copyOut(viewing.path)} loading={busy === viewing.path}><Copy className="h-4 w-4" />{localize("复制到主机", "Copy to host")}</Button><Button size="sm" variant="ghost" onClick={() => setViewing(null)}>{localize("返回列表", "Back")}</Button></span></div>
              <pre className="min-h-0 flex-1 overflow-auto whitespace-pre-wrap break-all p-3 font-mono text-xs">{viewing.content}</pre>
            </div>
          ) : entries === null ? <Loader2 className="m-6 mx-auto h-5 w-5 animate-spin" /> : entries.length === 0 ? <p className="p-4 text-sm text-muted-foreground">{localize("空文件夹", "Empty folder")}</p> : (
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
      toast(connect ? localize("{c} 已连接到 {n}", "{c} joined {n}", { c: container.name, n: network }) : localize("{c} 已从 {n} 断开", "{c} left {n}", { c: container.name, n: network }));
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
          <DialogTitle>{localize("网络 · {name}", "Networks · {name}", { name: container?.name || "" })}</DialogTitle>
          <DialogDescription>{localize("把容器接入或移出一个网络，同一网络里的容器可以用名字互相访问。", "Join or leave a network; containers on the same network reach each other by name.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-2 text-sm">
          <Select aria-label={localize("网络", "Network")} value={network} onChange={(event) => setNetwork(event.target.value)} className="h-9 w-full rounded-md border bg-background px-2">{networks.map((item) => <option key={item.id || item.name} value={item.name}>{item.name}</option>)}</Select>
          {error && <p role="alert" className="text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={Boolean(working)} onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button variant="outline" loading={working === "disconnect"} disabled={!network || Boolean(working)} onClick={() => void run(false)}>{localize("断开", "Disconnect")}</Button>
          <Button loading={working === "connect"} disabled={!network || Boolean(working)} onClick={() => void run(true)}><Network className="h-4 w-4" />{localize("连接", "Connect")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export { FolderOpen as ContainerFilesIcon, Gauge as ContainerLimitsIcon, Network as ContainerNetworkIcon, HardDrive as DockerCleanupIcon };
