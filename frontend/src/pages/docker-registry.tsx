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
import "@/i18n/pages/docker-registry";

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
  const { t } = useI18n();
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
    if (invalid) { toast(t("dockerRegistry.invalidMirror"), invalid); return; }
    const message = restart
      ? t("dockerRegistry.registryMirrorsInEtc")
      : t("dockerRegistry.registryMirrorsInEtc2");
    if (!(await confirm(message, { title: t("dockerRegistry.saveRegistryMirrors"), confirmLabel: restart ? t("dockerRegistry.saveAndRestart") : t("dockerRegistry.save"), destructive: restart }))) return;
    setBusy(restart ? "restart" : "save");
    try {
      const result = await v8Api.dockerAction(hostId, { ...emptyAction("registry_mirrors_set"), mirrors, restart, confirm: true });
      const taskId = String((result.task as { id?: unknown } | undefined)?.id || "");
      if (taskId) {
        const done = await waitTask(taskId, 200_000);
        if (done.status !== "success") throw new Error(dockerFailure(done.message || done.status));
      }
      toast(t("dockerRegistry.registryMirrorsSaved"), restart ? t("dockerRegistry.dockerIsRestarting") : t("dockerRegistry.reloaded"));
      if (restart) await new Promise((resolve) => window.setTimeout(resolve, 6000));
      await load();
      onChanged();
    } catch (failure) {
      toast(t("dockerRegistry.savingFailed"), errorMessage(failure, t));
    } finally {
      setBusy("");
    }
  }

  async function pull() {
    const ref = imageRef.trim();
    if (!ref) return;
    setBusy("pull");
    setPullLog(t("dockerRegistry.pulling", { ref }));
    try {
      const result = await v8Api.dockerAction(hostId, { ...emptyAction("image_pull"), imageRef: ref.includes(":") || ref.includes("@") ? ref : `${ref}:latest`, confirm: true });
      const taskId = String((result.task as { id?: unknown } | undefined)?.id || "");
      if (taskId) {
        const done = await waitTask(taskId, 11 * 60_000);
        if (done.status === "pending") { setPullLog(t("dockerRegistry.stillPullingCheckThe")); return; }
        if (done.status !== "success") throw new Error(done.message || done.status);
      }
      setPullLog(t("dockerRegistry.pulled", { ref }));
      toast(t("dockerRegistry.imagePulled"), ref);
      onChanged();
    } catch (failure) {
      const message = errorMessage(failure, t);
      setPullLog(message);
      toast(t("dockerRegistry.pullFailed"), message);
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
        <CardTitle className="flex items-center gap-2"><Gauge className="h-4 w-4 text-primary" />{t("dockerRegistry.registryMirrorsPulls")}</CardTitle>
        <CardDescription>{t("dockerRegistry.configureDockerHubMirrors")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-6 lg:grid-cols-2">
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <span className="text-muted-foreground">{t("dockerRegistry.active")}</span>
            {loading ? <span className="text-muted-foreground">{t("dockerRegistry.loading")}</span> : state?.activeMirrors.length ? state.activeMirrors.map((item) => <Badge key={item} variant="success">{item}</Badge>) : <Badge variant="secondary">{t("dockerRegistry.noneDirectToDocker")}</Badge>}
            {state?.restartRequired ? <Badge variant="warning">{t("dockerRegistry.configDiffersFromThe")}</Badge> : null}
          </div>
          {state?.note ? <p className="text-xs text-amber-700 dark:text-amber-300">{state.note}</p> : null}
          {error ? <p className="text-xs text-red-600 dark:text-red-400">{error}</p> : null}
          <Textarea aria-label={t("dockerRegistry.mirrorUrls")} value={draft} onChange={(event) => setDraft(event.target.value)} rows={5} placeholder={"https://docker.m.daocloud.io\nhttps://docker.1ms.run"} className="w-full rounded-md border bg-background p-3 font-mono text-xs outline-none focus:ring-2 focus:ring-ring" disabled={!enabled} />
          <div className="flex flex-wrap gap-1">
            {MIRROR_PRESETS.map((preset) => <Button key={preset} size="sm" variant="outline" disabled={!enabled || draftMirrors.includes(preset)} onClick={() => setDraft((value) => parseMirrorList(`${value}\n${preset}`).join("\n"))}>+ {preset.replace("https://", "")}</Button>)}
          </div>
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => void save(false)} disabled={!enabled || Boolean(busy) || !dirty} loading={busy === "save"}>{t("dockerRegistry.saveReload")}</Button>
            <Button variant="outline" onClick={() => void save(true)} disabled={!enabled || Boolean(busy) || (!dirty && !state?.restartRequired)} loading={busy === "restart"}><RotateCcw className="h-4 w-4" />{t("dockerRegistry.saveRestartDocker")}</Button>
            <Button variant="ghost" onClick={() => void load()} disabled={!enabled || loading}>{t("dockerRegistry.reload")}</Button>
          </div>
          <p className="text-xs text-muted-foreground">{t("dockerRegistry.mirrorAvailabilityChangesOver")}</p>
        </div>
        <div className="space-y-3">
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{t("dockerRegistry.imageReference")}</span>
            <Input className={inputClass} value={imageRef} onChange={(event) => setImageRef(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") void pull(); }} placeholder="nginx:1.25-alpine / redis:7 / ghcr.io/org/app:1.0" disabled={!enabled} />
          </label>
          <Button onClick={() => void pull()} disabled={!enabled || Boolean(busy) || !imageRef.trim()} loading={busy === "pull"}><CloudDownload className="h-4 w-4" />{t("dockerRegistry.pullImage")}</Button>
          {pullLog ? <pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded-md bg-muted p-3 text-xs">{pullLog}</pre> : null}
          <p className="text-xs text-muted-foreground">{t("dockerRegistry.withoutATagLatest")}</p>
        </div>
      </CardContent>
    </Card>
  );
}
