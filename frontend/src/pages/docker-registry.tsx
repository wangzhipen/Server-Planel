import { useCallback, useEffect, useState } from "react";
import { CloudDownload, Gauge, RotateCcw } from "lucide-react";
import { v8Api, type V8DockerAction } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { dockerFailure } from "@/pages/docker-failures";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";

/** Commonly used public Docker Hub mirrors reachable from mainland China. Availability changes over time; every entry is editable. */
export const MIRROR_PRESETS = [
  "https://docker.m.daocloud.io",
  "https://docker.1ms.run",
  "https://docker.xuanyuan.me",
];

const inputClass = "h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring";

function emptyAction(action: string): V8DockerAction {
  return { action, containerId: "", containerName: "", imageRef: "", commandProfile: "", cpuMilli: 0, memoryMiB: 0, imageId: "", volumeName: "", networkId: "", networkName: "", networkDriver: "", composeFile: "", tail: 0, confirm: false };
}

/** Parses one mirror per line (or comma separated), keeping order and dropping duplicates. */
export function parseMirrorList(value: string) {
  const seen = new Set<string>();
  return value.split(/[\n,]/).map((item) => item.trim().replace(/\/+$/, "")).filter((item) => item && !seen.has(item) && seen.add(item));
}

type MirrorState = { mirrors: string[]; activeMirrors: string[]; restartRequired: boolean; note: string };

async function waitTask(taskId: string, timeoutMs: number) {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const result = await v8Api.getTask(taskId);
    const task = (result.task || {}) as { status?: string; message?: string; errorMessage?: string };
    const status = String(task.status || "").toLowerCase();
    if (["success", "failed", "cancelled", "interrupted"].includes(status)) return { status, message: String(task.errorMessage || task.message || "") };
    if (Date.now() > deadline) return { status: "pending", message: "" };
    await new Promise((resolve) => window.setTimeout(resolve, 1500));
  }
}

/**
 * DockerRegistryPanel configures registry mirrors (daemon.json
 * "registry-mirrors", applied by reload or restart) and pulls images by
 * reference on the selected host. Both go through the host's restricted
 * broker or SSH identity and run as tracked Docker tasks.
 */
export function DockerRegistryPanel({ hostId, enabled, onChanged }: { hostId: string; enabled: boolean; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [state, setState] = useState<MirrorState>();
  const [draft, setDraft] = useState("");
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [imageRef, setImageRef] = useState("");
  const [pullLog, setPullLog] = useState("");

  const load = useCallback(async () => {
    if (!hostId || !enabled) return;
    setLoading(true);
    try {
      const result = await v8Api.dockerAction(hostId, emptyAction("registry_mirrors"));
      const docker = ((result.response || {}) as { docker?: Record<string, unknown> }).docker || {};
      if (docker.success === false) throw new Error(String(docker.error || "registry mirrors unavailable"));
      const next: MirrorState = { mirrors: Array.isArray(docker.mirrors) ? docker.mirrors.map(String) : [], activeMirrors: Array.isArray(docker.activeMirrors) ? docker.activeMirrors.map(String) : [], restartRequired: docker.restartRequired === true, note: String(docker.output || "") };
      setState(next);
      setDraft(next.mirrors.join("\n"));
      setError("");
    } catch (failure) {
      setError(errorMessage(failure, t));
    } finally {
      setLoading(false);
    }
  }, [enabled, hostId, t]);

  useEffect(() => { setState(undefined); setDraft(""); setError(""); setPullLog(""); void load(); }, [load]);

  async function save(restart: boolean) {
    const mirrors = parseMirrorList(draft);
    const invalid = mirrors.find((item) => !/^https?:\/\/[^\s/]+/i.test(item));
    if (invalid) { toast(tx("镜像地址无效", "Invalid mirror"), invalid); return; }
    const message = restart
      ? tx("将写入 /etc/docker/daemon.json 的 registry-mirrors 并重启 Docker。没有自动重启策略的容器会在重启后保持停止。", "registry-mirrors in /etc/docker/daemon.json will be updated and Docker restarted. Containers without a restart policy stay stopped afterwards.")
      : tx("将写入 /etc/docker/daemon.json 的 registry-mirrors（保留其他配置并自动备份），然后热加载 Docker。", "registry-mirrors in /etc/docker/daemon.json will be updated (other keys kept, a backup is made) and Docker reloaded.");
    if (!(await confirm(message, { title: tx("保存镜像加速", "Save registry mirrors"), confirmLabel: restart ? tx("保存并重启", "Save and restart") : tx("保存", "Save"), destructive: restart }))) return;
    setBusy(restart ? "restart" : "save");
    try {
      const result = await v8Api.dockerAction(hostId, { ...emptyAction("registry_mirrors_set"), mirrors, restart, confirm: true });
      const taskId = String((result.task as { id?: unknown } | undefined)?.id || "");
      if (taskId) {
        const done = await waitTask(taskId, 200_000);
        if (done.status !== "success") throw new Error(dockerFailure(done.message || done.status));
      }
      toast(tx("镜像加速已保存", "Registry mirrors saved"), restart ? tx("Docker 正在重启", "Docker is restarting") : tx("已热加载", "Reloaded"));
      if (restart) await new Promise((resolve) => window.setTimeout(resolve, 6000));
      await load();
      onChanged();
    } catch (failure) {
      toast(tx("保存失败", "Saving failed"), errorMessage(failure, t));
    } finally {
      setBusy("");
    }
  }

  async function pull() {
    const ref = imageRef.trim();
    if (!ref) return;
    setBusy("pull");
    setPullLog(tx("正在拉取 {ref}…", "Pulling {ref}…", { ref }));
    try {
      const result = await v8Api.dockerAction(hostId, { ...emptyAction("image_pull"), imageRef: ref.includes(":") || ref.includes("@") ? ref : `${ref}:latest`, confirm: true });
      const taskId = String((result.task as { id?: unknown } | undefined)?.id || "");
      if (taskId) {
        const done = await waitTask(taskId, 11 * 60_000);
        if (done.status === "pending") { setPullLog(tx("拉取仍在进行，可稍后在任务中心查看。", "Still pulling; check the task center later.")); return; }
        if (done.status !== "success") throw new Error(done.message || done.status);
      }
      setPullLog(tx("{ref} 拉取完成。", "{ref} pulled.", { ref }));
      toast(tx("镜像拉取完成", "Image pulled"), ref);
      onChanged();
    } catch (failure) {
      const message = errorMessage(failure, t);
      setPullLog(message);
      toast(tx("镜像拉取失败", "Pull failed"), message);
    } finally {
      setBusy("");
    }
  }

  const draftMirrors = parseMirrorList(draft);
  const dirty = state ? draftMirrors.join("\n") !== state.mirrors.join("\n") : false;
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Gauge className="h-4 w-4 text-primary" />{tx("镜像加速与拉取", "Registry mirrors & pulls")}</CardTitle>
        <CardDescription>{tx("为 Docker Hub 配置国内镜像加速（写入 daemon.json 的 registry-mirrors），并按名称拉取镜像。", "Configure Docker Hub mirrors (registry-mirrors in daemon.json) and pull images by reference.")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-6 lg:grid-cols-2">
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <span className="text-muted-foreground">{tx("当前生效", "Active")}</span>
            {loading ? <span className="text-muted-foreground">{tx("读取中…", "Loading…")}</span> : state?.activeMirrors.length ? state.activeMirrors.map((item) => <Badge key={item} variant="success">{item}</Badge>) : <Badge variant="secondary">{tx("未配置（直连 Docker Hub）", "None (direct to Docker Hub)")}</Badge>}
            {state?.restartRequired ? <Badge variant="warning">{tx("配置与运行中不一致，需要重启 Docker", "Config differs from the running daemon; restart Docker")}</Badge> : null}
          </div>
          {state?.note ? <p className="text-xs text-amber-700 dark:text-amber-300">{state.note}</p> : null}
          {error ? <p className="text-xs text-red-600 dark:text-red-400">{error}</p> : null}
          <Textarea aria-label={tx("镜像加速地址", "Mirror URLs")} value={draft} onChange={(event) => setDraft(event.target.value)} rows={5} placeholder={"https://docker.m.daocloud.io\nhttps://docker.1ms.run"} className="w-full rounded-md border bg-background p-3 font-mono text-xs outline-none focus:ring-2 focus:ring-ring" disabled={!enabled} />
          <div className="flex flex-wrap gap-1">
            {MIRROR_PRESETS.map((preset) => <Button key={preset} size="sm" variant="outline" disabled={!enabled || draftMirrors.includes(preset)} onClick={() => setDraft((value) => parseMirrorList(`${value}\n${preset}`).join("\n"))}>+ {preset.replace("https://", "")}</Button>)}
          </div>
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => void save(false)} disabled={!enabled || Boolean(busy) || !dirty} loading={busy === "save"}>{tx("保存并热加载", "Save & reload")}</Button>
            <Button variant="outline" onClick={() => void save(true)} disabled={!enabled || Boolean(busy) || (!dirty && !state?.restartRequired)} loading={busy === "restart"}><RotateCcw className="h-4 w-4" />{tx("保存并重启 Docker", "Save & restart Docker")}</Button>
            <Button variant="ghost" onClick={() => void load()} disabled={!enabled || loading}>{tx("重新读取", "Reload")}</Button>
          </div>
          <p className="text-xs text-muted-foreground">{tx("镜像站可用性会变化，保存后可用下方“拉取镜像”验证。", "Mirror availability changes over time; verify with a pull below.")}</p>
        </div>
        <div className="space-y-3">
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("镜像名称", "Image reference")}</span>
            <Input className={inputClass} value={imageRef} onChange={(event) => setImageRef(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") void pull(); }} placeholder="nginx:1.25-alpine / redis:7 / ghcr.io/org/app:1.0" disabled={!enabled} />
          </label>
          <Button onClick={() => void pull()} disabled={!enabled || Boolean(busy) || !imageRef.trim()} loading={busy === "pull"}><CloudDownload className="h-4 w-4" />{tx("拉取镜像", "Pull image")}</Button>
          {pullLog ? <pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded-md bg-muted p-3 text-xs">{pullLog}</pre> : null}
          <p className="text-xs text-muted-foreground">{tx("未写标签时默认 :latest。Docker 1.13 等旧版本无法读取新镜像的 OCI 清单，拉取失败时会给出明确原因，可改用旧标签或升级 Docker。", "Without a tag :latest is used. Old daemons such as Docker 1.13 cannot read OCI manifests of current images; a failed pull explains why — use an older tag or upgrade Docker.")}</p>
        </div>
      </CardContent>
    </Card>
  );
}
