import { useEffect, useRef, useState } from "react";
import { Archive, Clock, Cpu, Disc, Loader2, Monitor, ShieldOff, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8VMLabInstance } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { ErrorNotice } from "@/components/error-notice";
import { Section } from "@/components/vmlab/workspace";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatBytes } from "@/lib/formatters";
import { v8WebSocketURL } from "@/lib/network";

interface BackupInfo {
  name: string;
  sizeBytes: number;
  createdAt: string;
}

interface UserQuota {
  maxVms: number;
  maxVcpu: number;
  maxMemGiB: number;
  maxDiskGiB: number;
}

export function ServerVMAdvancedTab({ item, onChanged }: { item: V8VMLabInstance; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");

  // Resize state (stopped VM only)
  const [vCpu, setVCpu] = useState(String(item.vCpu));
  const [memGiB, setMemGiB] = useState(String(Math.max(1, Math.round(item.memoryBytes / 1024 ** 3))));
  const [diskGiB, setDiskGiB] = useState(String(Math.max(4, Math.round(item.diskBytes / 1024 ** 3))));

  // Backup state
  const [backupName, setBackupName] = useState("");
  const backups = useV8Query<{ backups?: BackupInfo[] }>(
    (signal) => v8Api.call("GET", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/backups`, undefined, { signal }),
    [item.id],
    { passSignal: true, dedupKey: `vmlab-backups-${item.id}` },
  );

  // VNC, Egress & TTL state
  const info = useV8Query<{ vncDisplay?: string; isolated?: boolean; expiresAt?: string | null }>(
    (signal) => v8Api.call("GET", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/vnc`, undefined, { signal }),
    [item.id],
    { passSignal: true, dedupKey: `vmlab-vnc-${item.id}`, retry: 0 },
  );
  const [ttlHours, setTtlHours] = useState("24");
  const [isoName, setIsoName] = useState("");
  const [vncOpen, setVncOpen] = useState(false);

  async function doResize() {
    setBusy("resize");
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/resize`, {
        vCpu: Number(vCpu),
        memoryBytes: Number(memGiB) * 1024 ** 3,
        systemDiskBytes: Number(diskGiB) * 1024 ** 3,
      });
      toast(tx("配置已更新", "Resources updated"));
      onChanged();
    } catch (error) {
      toast(tx("调整失败", "Resize failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function createBackup() {
    const name = backupName.trim() || `bak-${new Date().toISOString().replace(/[-:T.]/g, "").slice(0, 14)}`;
    setBusy("backup");
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/backups`, { name });
      toast(tx("备份已创建", "Backup created"), name);
      setBackupName("");
      backups.reload();
    } catch (error) {
      toast(tx("备份失败", "Backup failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function deleteBackup(name: string) {
    if (!await confirm(tx("删除备份「{name}」？", "Delete backup \"{name}\"?", { name }), { destructive: true, confirmLabel: tx("删除", "Delete") })) return;
    setBusy(`del:${name}`);
    try {
      await v8Api.call("DELETE", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/backups/${encodeURIComponent(name)}`);
      toast(tx("备份已删除", "Backup deleted"), name);
      backups.reload();
    } catch (error) {
      toast(tx("删除失败", "Delete failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function setEgress(isolate: boolean) {
    setBusy("egress");
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/egress`, { isolate });
      toast(isolate ? tx("已隔离外网出站流量", "Outbound internet isolated") : tx("已恢复正常出站网络", "Outbound network restored"));
      info.reload();
    } catch (error) {
      toast(tx("网络策略设置失败", "Egress update failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function applyTTL(hours: number) {
    setBusy("ttl");
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/ttl`, { hours });
      toast(hours > 0 ? tx("已设置 {h} 小时后自动停机", "Auto-stop scheduled in {h}h", { h: hours }) : tx("已取消自动到期", "Auto-expire cleared"));
      info.reload();
    } catch (error) {
      toast(tx("设置租期失败", "TTL update failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function changeMedia(action: "eject" | "insert") {
    setBusy("media");
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/media`, { action, isoName: action === "insert" ? isoName.trim() : undefined });
      toast(action === "eject" ? tx("光驱介质已弹出", "CD-ROM ejected") : tx("ISO 镜像已挂载", "ISO inserted"));
    } catch (error) {
      toast(tx("光驱操作失败", "Media action failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  const backupList = backups.data?.backups || [];
  return (
    <div className="space-y-3">
      {confirmDialog}

      {/* 1. Compute & Disk Resize */}
      <Section title={<span className="flex items-center gap-2"><Cpu className="h-4 w-4" />{tx("规格调整与系统盘扩容", "Resize CPU / RAM / Disk")}</span>}>
        <p className="mb-2 text-xs text-muted-foreground">{tx("需先将虚拟机正常关机；系统盘仅支持扩容（不可缩小）。", "Stop the VM first; system disk can only grow.")}</p>
        <div className="flex flex-wrap items-end gap-2 text-xs">
          <label className="space-y-1"><span className="text-muted-foreground">vCPU</span><Input type="number" min={1} max={64} className="h-8 w-20" value={vCpu} onChange={(e) => setVCpu(e.target.value)} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{tx("内存 (GiB)", "RAM (GiB)")}</span><Input type="number" min={1} className="h-8 w-24" value={memGiB} onChange={(e) => setMemGiB(e.target.value)} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{tx("系统盘 (GiB)", "Disk (GiB)")}</span><Input type="number" min={Math.round(item.diskBytes / 1024 ** 3)} className="h-8 w-24" value={diskGiB} onChange={(e) => setDiskGiB(e.target.value)} /></label>
          <Button size="sm" disabled={busy !== "" || item.state !== "stopped"} onClick={() => void doResize()}>{busy === "resize" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{tx("应用新规格", "Apply resize")}</Button>
        </div>
      </Section>

      {/* 2. VNC, Network Egress & TTL */}
      <Section title={<span className="flex items-center gap-2"><ShieldOff className="h-4 w-4" />{tx("图形端口、出站隔离与实验租期", "VNC, Egress isolation & Lab TTL")}</span>}>
        <div className="space-y-2.5 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            <Monitor className="h-3.5 w-3.5 text-muted-foreground" />
            <span className="text-muted-foreground">{tx("本机回环 VNC 端口：", "Loopback VNC display:")}</span>
            <Badge variant="secondary" className="font-mono">{info.data?.vncDisplay || tx("未运行或未分配", "Not active")}</Badge>
            {info.data?.vncDisplay && (
              <Button size="sm" variant="outline" onClick={() => setVncOpen(true)}><Monitor className="h-3.5 w-3.5" />{tx("打开图形控制台 (VNC)", "Open VNC console")}</Button>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-muted-foreground">{tx("外网出站策略：", "Outbound network:")}</span>
            <Badge variant={info.data?.isolated ? "warning" : "success"}>{info.data?.isolated ? tx("已隔离（断外网）", "Isolated") : tx("正常放行", "Allowed")}</Badge>
            <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => void setEgress(!info.data?.isolated)}>{info.data?.isolated ? tx("恢复出站", "Allow egress") : tx("一键断外网隔离", "Isolate egress")}</Button>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Clock className="h-3.5 w-3.5 text-muted-foreground" />
            <span className="text-muted-foreground">{tx("自动到期停机：", "Auto-expire TTL:")}</span>
            {info.data?.expiresAt ? <Badge variant="warning">{new Date(info.data.expiresAt).toLocaleString()}</Badge> : <Badge variant="secondary">{tx("永不过期", "Never")}</Badge>}
            <Select className="h-8 w-28 rounded-md border bg-background px-2 text-xs" value={ttlHours} onChange={(e) => setTtlHours(e.target.value)}>
              <option value="2">2h</option>
              <option value="8">8h</option>
              <option value="24">24h</option>
              <option value="72">72h</option>
              <option value="168">7d</option>
            </Select>
            <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => void applyTTL(Number(ttlHours))}>{tx("设置租期", "Set TTL")}</Button>
            {info.data?.expiresAt && <Button size="sm" variant="ghost" disabled={busy !== ""} onClick={() => void applyTTL(0)}>{tx("取消到期", "Clear")}</Button>}
          </div>
        </div>
      </Section>

      {/* 3. CD-ROM Media */}
      <Section title={<span className="flex items-center gap-2"><Disc className="h-4 w-4" />{tx("光驱 ISO 挂载 / 弹出", "CD-ROM ISO media")}</span>}>
        <div className="flex flex-wrap items-center gap-2">
          <Input className="h-8 w-56 font-mono text-xs" value={isoName} onChange={(e) => setIsoName(e.target.value)} placeholder={tx("vm-data/isos 下的 .iso 文件名", "ISO filename in vm-data/isos")} />
          <Button size="sm" variant="outline" disabled={busy !== "" || !isoName.trim().endsWith(".iso")} onClick={() => void changeMedia("insert")}>{tx("挂载 ISO", "Insert ISO")}</Button>
          <Button size="sm" variant="ghost" disabled={busy !== ""} onClick={() => void changeMedia("eject")}>{tx("弹出光驱", "Eject")}</Button>
        </div>
      </Section>

      {/* 4. Backups */}
      <Section title={<span className="flex items-center gap-2"><Archive className="h-4 w-4" />{tx("压缩镜像备份（vm-data/backups）", "Compressed qcow2 backups")}</span>}>
        <div className="mb-2 flex flex-wrap gap-2">
          <Input className="h-8 w-52 text-xs" value={backupName} onChange={(e) => setBackupName(e.target.value)} placeholder={tx("备份名（留空自动生成）", "Name (auto if blank)")} />
          <Button size="sm" disabled={busy !== ""} onClick={() => void createBackup()}>{busy === "backup" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Archive className="h-3.5 w-3.5" />}{tx("创建压缩备份", "Create backup")}</Button>
        </div>
        {backups.error && <div className="mb-2"><ErrorNotice error={backups.error} onRetry={backups.reload} compact /></div>}
        {!backupList.length ? <p className="text-xs text-muted-foreground">{tx("暂无备份文件。", "No backups yet.")}</p> : (
          <ul className="divide-y rounded-lg border text-xs">
            {backupList.map((b) => (
              <li key={b.name} className="flex items-center gap-2 px-3 py-2">
                <span className="font-mono font-medium">{b.name}.qcow2</span>
                <span className="num text-muted-foreground">{formatBytes(b.sizeBytes)}</span>
                <span className="ml-auto text-muted-foreground">{new Date(b.createdAt).toLocaleString()}</span>
                <Button size="sm" variant="ghost" className="h-7 text-destructive" disabled={busy !== ""} onClick={() => void deleteBackup(b.name)}><Trash2 className="h-3.5 w-3.5" /></Button>
              </li>
            ))}
          </ul>
        )}
      </Section>
      {vncOpen && <VNCModal instanceId={item.id} name={item.name} onClose={() => setVncOpen(false)} />}
    </div>
  );
}

const lazyNoVnc = import.meta.glob("/node_modules/@novnc/novnc/core/rfb.js", { import: "default" }) as Record<string, () => Promise<unknown>>;

function VNCModal({ instanceId, name, onClose }: { instanceId: string; name: string; onClose: () => void }) {
  const { tx } = useI18n();
  const hostRef = useRef<HTMLDivElement | null>(null);
  const [status, setStatus] = useState(tx("正在连接 VNC…", "Connecting to VNC…"));

  useEffect(() => {
    let active = true;
    let rfb: { disconnect?: () => void; scaleViewport?: boolean } | null = null;
    const loader = lazyNoVnc["/node_modules/@novnc/novnc/core/rfb.js"];
    if (!loader || !hostRef.current) {
      setStatus(tx("无法加载 noVNC 组件", "noVNC module unavailable"));
      return;
    }
    const url = v8WebSocketURL(`/ws/v8/vmlab/instances/${encodeURIComponent(instanceId)}/vnc`);
    void loader().then((ctor) => {
      if (!active || !hostRef.current || typeof ctor !== "function") return;
      const RFBCtor = ctor as new (target: HTMLElement, url: string) => { disconnect: () => void; scaleViewport: boolean; addEventListener: (e: string, cb: () => void) => void };
      const client = new RFBCtor(hostRef.current, url);
      client.scaleViewport = true;
      client.addEventListener("connect", () => setStatus(tx("已连接", "Connected")));
      client.addEventListener("disconnect", () => setStatus(tx("连接已断开", "Disconnected")));
      rfb = client;
    }).catch(() => setStatus(tx("加载 VNC 客户端失败", "Failed to load VNC client")));
    return () => {
      active = false;
      try { rfb?.disconnect?.(); } catch { /* ignore */ }
    };
  }, [instanceId, tx]);

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-5xl">
        <DialogHeader>
          <DialogTitle className="flex items-center justify-between gap-2 pr-6">
            <span>{tx("图形控制台 (VNC) · {name}", "Graphical Console (VNC) · {name}", { name })}</span>
            <Badge variant="secondary">{status}</Badge>
          </DialogTitle>
        </DialogHeader>
        <div ref={hostRef} className="h-[min(72vh,640px)] w-full overflow-hidden rounded-lg border bg-black" />
      </DialogContent>
    </Dialog>
  );
}

export function UserQuotaSection({ isAdmin }: { isAdmin: boolean }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const query = useV8Query<{ quota?: UserQuota }>((signal) => v8Api.call("GET", "/api/v8/vmlab/quota", undefined, { signal }), [], { passSignal: true, dedupKey: "vmlab-quota" });
  const [draft, setDraft] = useState<UserQuota>({ maxVms: 0, maxVcpu: 0, maxMemGiB: 0, maxDiskGiB: 0 });
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (query.data?.quota) setDraft(query.data.quota);
  }, [query.data]);

  async function save() {
    setSaving(true);
    try {
      const res = await v8Api.call<{ quota: UserQuota }>("PUT", "/api/v8/vmlab/quota", draft);
      setDraft(res.quota);
      toast(tx("用户配额已保存", "User quotas saved"));
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  if (!isAdmin) return null;
  return (
    <Section title={tx("普通成员资源配额（0 表示不限）", "Per-user resource quota (0 = unlimited)")}>
      <div className="grid gap-2 text-xs sm:grid-cols-5">
        <label className="space-y-1"><span className="text-muted-foreground">{tx("最多 VM 台数", "Max VMs")}</span><Input type="number" min={0} className="h-8" value={draft.maxVms} onChange={(e) => setDraft({ ...draft, maxVms: Number(e.target.value) || 0 })} /></label>
        <label className="space-y-1"><span className="text-muted-foreground">{tx("最多 vCPU", "Max vCPU")}</span><Input type="number" min={0} className="h-8" value={draft.maxVcpu} onChange={(e) => setDraft({ ...draft, maxVcpu: Number(e.target.value) || 0 })} /></label>
        <label className="space-y-1"><span className="text-muted-foreground">{tx("最多内存 (GiB)", "Max RAM (GiB)")}</span><Input type="number" min={0} className="h-8" value={draft.maxMemGiB} onChange={(e) => setDraft({ ...draft, maxMemGiB: Number(e.target.value) || 0 })} /></label>
        <label className="space-y-1"><span className="text-muted-foreground">{tx("最多硬盘 (GiB)", "Max Disk (GiB)")}</span><Input type="number" min={0} className="h-8" value={draft.maxDiskGiB} onChange={(e) => setDraft({ ...draft, maxDiskGiB: Number(e.target.value) || 0 })} /></label>
        <div className="flex items-end"><Button size="sm" disabled={saving} onClick={() => void save()}>{tx("保存配额", "Save quota")}</Button></div>
      </div>
    </Section>
  );
}
