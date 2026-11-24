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
  const { tx } = useI18n();
  const stats = useV8Query<{ stats?: DomainStats }>(
    (signal) => v8Api.call("GET", `/api/v8/vmlab/instances/${encodeURIComponent(instanceId)}/stats`, undefined, { signal }),
    [instanceId, running],
    { passSignal: true, enabled: running, dedupKey: `vmlab-stats-${instanceId}`, retry: 0 },
  );
  if (!running) return null;
  const s = stats.data?.stats;
  return (
    <Section title={<span className="flex items-center gap-2"><Activity className="h-4 w-4 text-primary" />{tx("实时运行指标", "Live telemetry")}</span>}>
      {stats.error ? <p className="text-xs text-muted-foreground">{tx("暂无法读取 libvirt 运行指标。", "Live libvirt stats unavailable.")}</p> : !s ? <p className="text-xs text-muted-foreground">{tx("正在读取…", "Loading…")}</p> : (
        <div className="grid grid-cols-2 gap-3 text-xs sm:grid-cols-4">
          <div className="rounded-lg border bg-muted/20 p-2.5">
            <p className="text-muted-foreground">{tx("CPU 累计耗时", "CPU time")}</p>
            <p className="num mt-1 font-medium">{(s.cpuTimeNs / 1e9).toFixed(1)}s ({s.vCpuCount} vCPU)</p>
          </div>
          <div className="rounded-lg border bg-muted/20 p-2.5">
            <p className="text-muted-foreground">{tx("内存分配", "Memory")}</p>
            <p className="num mt-1 font-medium">{formatBytes(s.memCurrentKiB * 1024)}</p>
          </div>
          <div className="rounded-lg border bg-muted/20 p-2.5">
            <p className="text-muted-foreground">{tx("磁盘读 / 写", "Disk R / W")}</p>
            <p className="num mt-1 font-medium">{formatBytes(s.diskReadBytes)} / {formatBytes(s.diskWriteBytes)}</p>
          </div>
          <div className="rounded-lg border bg-muted/20 p-2.5">
            <p className="text-muted-foreground">{tx("网络收 / 发", "Net Rx / Tx")}</p>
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
    const snapName = name.trim() || `snap-${new Date().toISOString().replace(/[-:T.]/g, "").slice(0, 14)}`;
    setBusy("create");
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(instanceId)}/snapshots`, { name: snapName, note: note.trim() });
      toast(tx("快照已创建", "Snapshot created"), snapName);
      setName("");
      setNote("");
      query.reload();
    } catch (error) {
      toast(tx("创建快照失败", "Snapshot failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function revert(snap: SnapshotInfo) {
    if (!await confirm(tx("恢复到快照「{name}」？当前未保存的系统状态将被覆盖。", "Revert to snapshot \"{name}\"? Current unsaved state will be overwritten.", { name: snap.name }), { destructive: true, confirmLabel: tx("恢复快照", "Revert") })) return;
    setBusy(`revert:${snap.name}`);
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(instanceId)}/snapshots/${encodeURIComponent(snap.name)}/revert`);
      toast(tx("已恢复快照", "Snapshot reverted"), snap.name);
      onReverted();
      query.reload();
    } catch (error) {
      toast(tx("恢复失败", "Revert failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function remove(snap: SnapshotInfo) {
    if (!await confirm(tx("删除快照「{name}」？", "Delete snapshot \"{name}\"?", { name: snap.name }), { destructive: true, confirmLabel: tx("删除", "Delete") })) return;
    setBusy(`del:${snap.name}`);
    try {
      await v8Api.call("DELETE", `/api/v8/vmlab/instances/${encodeURIComponent(instanceId)}/snapshots/${encodeURIComponent(snap.name)}`);
      toast(tx("快照已删除", "Snapshot deleted"), snap.name);
      query.reload();
    } catch (error) {
      toast(tx("删除失败", "Delete failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  return (
    <Section title={<span className="flex items-center gap-2"><Camera className="h-4 w-4" />{tx("快照管理", "Snapshots")}</span>}>
      {confirmDialog}
      <div className="mb-3 flex flex-wrap gap-2">
        <Input className="h-9 w-48 text-sm" value={name} onChange={(e) => setName(e.target.value)} placeholder={tx("快照名（留空自动生成）", "Name (auto if blank)")} />
        <Input className="h-9 min-w-[12rem] flex-1 text-sm" value={note} onChange={(e) => setNote(e.target.value)} placeholder={tx("备注（可选）", "Note (optional)")} />
        <Button size="sm" disabled={busy !== ""} onClick={() => void create()}>{busy === "create" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Camera className="h-4 w-4" />}{tx("拍摄快照", "Take snapshot")}</Button>
      </div>
      {query.error && <div className="mb-3"><ErrorNotice error={query.error} onRetry={query.reload} compact /></div>}
      {query.loading && !list.length ? <p className="text-xs text-muted-foreground">{tx("正在读取快照…", "Loading snapshots…")}</p> : !list.length ? <p className="text-sm text-muted-foreground">{tx("还没有快照。做高危实验前建议先拍一个快照。", "No snapshots yet. Take one before risky experiments.")}</p> : (
        <ul className="divide-y rounded-lg border">
          {list.map((snap) => (
            <li key={snap.name} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2"><span className="font-mono font-medium">{snap.name}</span>{snap.state && <Badge variant="secondary">{snap.state}</Badge>}</div>
                {snap.createdAt && <p className="text-xs text-muted-foreground">{snap.createdAt}</p>}
              </div>
              <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => void revert(snap)}><RotateCcw className="h-3.5 w-3.5" />{tx("回滚", "Revert")}</Button>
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
      toast(enabled ? tx("已开启随宿主机开机自启", "Host boot autostart enabled") : tx("已关闭开机自启", "Host boot autostart disabled"));
    } catch (error) {
      toast(tx("设置失败", "Update failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Section title={<span className="flex items-center gap-2"><Power className="h-4 w-4" />{tx("宿主机开机自启", "Start on host boot")}</span>}>
      <p className="mb-2 text-xs text-muted-foreground">{tx("开启后，宿主机重启时 libvirt 会自动拉起这台虚拟机。", "When enabled, libvirt starts this VM automatically after host reboot.")}</p>
      <div className="flex gap-2">
        <Button size="sm" variant="outline" disabled={busy} onClick={() => void setAuto(true)}>{tx("开启自启", "Enable autostart")}</Button>
        <Button size="sm" variant="ghost" disabled={busy} onClick={() => void setAuto(false)}>{tx("关闭自启", "Disable autostart")}</Button>
      </div>
    </Section>
  );
}
