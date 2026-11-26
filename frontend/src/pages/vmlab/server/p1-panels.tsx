import "@/i18n/pages/alert-vmlab";
import { useState } from "react";
import { Activity, Camera, Loader2, Power, RotateCcw, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { ErrorNotice } from "@/components/error-notice";
import { Section } from "@/components/vmlab/workspace";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatBytes } from "@/lib/formatters";

interface DomainStats {
  state: string;
  cpuTimeNs: number;
  vCpuCount: number;
  memCurrentKiB: number;
  memAvailableKiB: number;
  memUnusedKiB: number;
  diskReadBytes: number;
  diskWriteBytes: number;
  netRxBytes: number;
  netTxBytes: number;
}

interface SnapshotInfo {
  name: string;
  state?: string;
  createdAt?: string;
  description?: string;
}

export function ServerVMStatsCard({ instanceId, running }: { instanceId: string; running: boolean }) {
  const { t, tx } = useI18n();
  const stats = useV8Query<{ stats?: DomainStats }>(
    (signal) => v8Api.call("GET", `/api/v8/vmlab/instances/${encodeURIComponent(instanceId)}/stats`, undefined, { signal }),
    [instanceId, running],
    { passSignal: true, enabled: running, dedupKey: `vmlab-stats-${instanceId}`, retry: 0 },
  );
  if (!running) return null;
  const s = stats.data?.stats;
  return (
    <Section title={<span className="flex items-center gap-2"><Activity className="h-4 w-4 text-primary" />{t("alertVmLab.k53")}</span>}>
      {stats.error ? <p className="text-xs text-muted-foreground">{t("alertVmLab.k54")}</p> : !s ? <p className="text-xs text-muted-foreground">{t("alertVmLab.k55")}</p> : (
        <div className="grid grid-cols-2 gap-3 text-xs sm:grid-cols-4">
          <div className="rounded-lg border bg-muted/20 p-2.5">
            <p className="text-muted-foreground">{t("alertVmLab.k56")}</p>
            <p className="num mt-1 font-medium">{(s.cpuTimeNs / 1e9).toFixed(1)}s ({s.vCpuCount} vCPU)</p>
          </div>
          <div className="rounded-lg border bg-muted/20 p-2.5">
            <p className="text-muted-foreground">{t("alertVmLab.k57")}</p>
            <p className="num mt-1 font-medium">{formatBytes(s.memCurrentKiB * 1024)}</p>
          </div>
          <div className="rounded-lg border bg-muted/20 p-2.5">
            <p className="text-muted-foreground">{t("alertVmLab.k58")}</p>
            <p className="num mt-1 font-medium">{formatBytes(s.diskReadBytes)} / {formatBytes(s.diskWriteBytes)}</p>
          </div>
          <div className="rounded-lg border bg-muted/20 p-2.5">
            <p className="text-muted-foreground">{t("alertVmLab.k59")}</p>
            <p className="num mt-1 font-medium">{formatBytes(s.netRxBytes)} / {formatBytes(s.netTxBytes)}</p>
          </div>
        </div>
      )}
    </Section>
  );
}

export function ServerVMSnapshotsTab({ instanceId, onReverted }: { instanceId: string; onReverted: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [name, setName] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState("");
  const query = useV8Query<{ snapshots?: SnapshotInfo[] }>(
    (signal) => v8Api.call("GET", `/api/v8/vmlab/instances/${encodeURIComponent(instanceId)}/snapshots`, undefined, { signal }),
    [instanceId],
    { passSignal: true, dedupKey: `vmlab-snaps-${instanceId}` },
  );
  const list = query.data?.snapshots || [];

  async function create() {
    const snapName = name.trim() || `snap-${new Date().toISOString().replace(/[T.:-]/g, "").slice(0, 14)}`;
    setBusy("create");
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(instanceId)}/snapshots`, { name: snapName, note: note.trim() });
      toast(t("alertVmLab.k60"), snapName);
      setName("");
      setNote("");
      query.reload();
    } catch (error) {
      toast(t("alertVmLab.k61"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function revert(snap: SnapshotInfo) {
    if (!await confirm(t("alertVmLab.k62", { name: snap.name }), { destructive: true, confirmLabel: t("alertVmLab.k63") })) return;
    setBusy(`revert:${snap.name}`);
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(instanceId)}/snapshots/${encodeURIComponent(snap.name)}/revert`);
      toast(t("alertVmLab.k64"), snap.name);
      onReverted();
      query.reload();
    } catch (error) {
      toast(t("alertVmLab.k65"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function remove(snap: SnapshotInfo) {
    if (!await confirm(t("alertVmLab.k66", { name: snap.name }), { destructive: true, confirmLabel: t("alertVmLab.k67") })) return;
    setBusy(`del:${snap.name}`);
    try {
      await v8Api.call("DELETE", `/api/v8/vmlab/instances/${encodeURIComponent(instanceId)}/snapshots/${encodeURIComponent(snap.name)}`);
      toast(t("alertVmLab.k68"), snap.name);
      query.reload();
    } catch (error) {
      toast(t("alertVmLab.k69"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  return (
    <Section title={<span className="flex items-center gap-2"><Camera className="h-4 w-4" />{t("alertVmLab.k70")}</span>}>
      {confirmDialog}
      <div className="mb-3 flex flex-wrap gap-2">
        <Input className="h-9 w-48 text-sm" value={name} onChange={(e) => setName(e.target.value)} placeholder={t("alertVmLab.k71")} />
        <Input className="h-9 min-w-[12rem] flex-1 text-sm" value={note} onChange={(e) => setNote(e.target.value)} placeholder={t("alertVmLab.k72")} />
        <Button size="sm" disabled={busy !== ""} onClick={() => void create()}>{busy === "create" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Camera className="h-4 w-4" />}{t("alertVmLab.k73")}</Button>
      </div>
      {query.error && <div className="mb-3"><ErrorNotice error={query.error} onRetry={query.reload} compact /></div>}
      {query.loading && !list.length ? <p className="text-xs text-muted-foreground">{t("alertVmLab.k74")}</p> : !list.length ? <p className="text-sm text-muted-foreground">{t("alertVmLab.k75")}</p> : (
        <ul className="divide-y rounded-lg border">
          {list.map((snap) => (
            <li key={snap.name} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2"><span className="font-mono font-medium">{snap.name}</span>{snap.state && <Badge variant="secondary">{snap.state === "running" ? t("alertVmLab.k120") : snap.state}</Badge>}</div>
                {snap.createdAt && <p className="text-xs text-muted-foreground">{snap.createdAt}</p>}
              </div>
              <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => void revert(snap)}><RotateCcw className="h-3.5 w-3.5" />{t("alertVmLab.k76")}</Button>
              <Button size="sm" variant="ghost" className="text-destructive" disabled={busy !== ""} onClick={() => void remove(snap)}><Trash2 className="h-3.5 w-3.5" /></Button>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

export function ServerVMAutostartCard({ instanceId }: { instanceId: string }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  async function setAuto(enabled: boolean) {
    setBusy(true);
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(instanceId)}/autostart`, { enabled });
      toast(enabled ? t("alertVmLab.k77") : t("alertVmLab.k78"));
    } catch (error) {
      toast(t("alertVmLab.k79"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Section title={<span className="flex items-center gap-2"><Power className="h-4 w-4" />{t("alertVmLab.k80")}</span>}>
      <p className="mb-2 text-xs text-muted-foreground">{t("alertVmLab.k81")}</p>
      <div className="flex gap-2">
        <Button size="sm" variant="outline" disabled={busy} onClick={() => void setAuto(true)}>{t("alertVmLab.k82")}</Button>
        <Button size="sm" variant="ghost" disabled={busy} onClick={() => void setAuto(false)}>{t("alertVmLab.k83")}</Button>
      </div>
    </Section>
  );
}
