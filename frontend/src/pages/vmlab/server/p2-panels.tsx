import "@/i18n/pages/alert-vmlab";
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
      toast(t("alertVmLab.k84"));
      onChanged();
    } catch (error) {
      toast(t("alertVmLab.k85"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function createBackup() {
    const name = backupName.trim() || `bak-${new Date().toISOString().replace(/[-:T.]/g, "").slice(0, 14)}`;
    setBusy("backup");
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/backups`, { name });
      toast(t("alertVmLab.k86"), name);
      setBackupName("");
      backups.reload();
    } catch (error) {
      toast(t("alertVmLab.k87"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function deleteBackup(name: string) {
    if (!await confirm(t("alertVmLab.k88", { name }), { destructive: true, confirmLabel: t("alertVmLab.k67") })) return;
    setBusy(`del:${name}`);
    try {
      await v8Api.call("DELETE", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/backups/${encodeURIComponent(name)}`);
      toast(t("alertVmLab.k89"), name);
      backups.reload();
    } catch (error) {
      toast(t("alertVmLab.k69"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function setEgress(isolate: boolean) {
    setBusy("egress");
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/egress`, { isolate });
      toast(isolate ? t("alertVmLab.k90") : t("alertVmLab.k91"));
      info.reload();
    } catch (error) {
      toast(t("alertVmLab.k92"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function applyTTL(hours: number) {
    setBusy("ttl");
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/ttl`, { hours });
      toast(hours > 0 ? t("alertVmLab.k93", { h: hours }) : t("alertVmLab.k94"));
      info.reload();
    } catch (error) {
      toast(t("alertVmLab.k95"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function changeMedia(action: "eject" | "insert") {
    setBusy("media");
    try {
      await v8Api.call("POST", `/api/v8/vmlab/instances/${encodeURIComponent(item.id)}/media`, { action, isoName: action === "insert" ? isoName.trim() : undefined });
      toast(action === "eject" ? t("alertVmLab.k96") : t("alertVmLab.k97"));
    } catch (error) {
      toast(t("alertVmLab.k98"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  const backupList = backups.data?.backups || [];
  return (
    <div className="space-y-3">
      {confirmDialog}

      {/* 1. Compute & Disk Resize */}
      <Section title={<span className="flex items-center gap-2"><Cpu className="h-4 w-4" />{t("alertVmLab.k99")}</span>}>
        <p className="mb-2 text-xs text-muted-foreground">{t("alertVmLab.k100")}</p>
        <div className="flex flex-wrap items-end gap-2 text-xs">
          <label className="space-y-1"><span className="text-muted-foreground">vCPU</span><Input type="number" min={1} max={64} className="h-8 w-20" value={vCpu} onChange={(e) => setVCpu(e.target.value)} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k101")}</span><Input type="number" min={1} className="h-8 w-24" value={memGiB} onChange={(e) => setMemGiB(e.target.value)} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k102")}</span><Input type="number" min={Math.round(item.diskBytes / 1024 ** 3)} className="h-8 w-24" value={diskGiB} onChange={(e) => setDiskGiB(e.target.value)} /></label>
          <Button size="sm" disabled={busy !== "" || item.state !== "stopped"} onClick={() => void doResize()}>{busy === "resize" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t("alertVmLab.k103")}</Button>
        </div>
      </Section>

      {/* 2. VNC, Network Egress & TTL */}
      <Section title={<span className="flex items-center gap-2"><ShieldOff className="h-4 w-4" />{t("alertVmLab.k104")}</span>}>
        <div className="space-y-2.5 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            <Monitor className="h-3.5 w-3.5 text-muted-foreground" />
            <span className="text-muted-foreground">{t("alertVmLab.k105")}</span>
            <Badge variant="secondary" className="font-mono">{info.data?.vncDisplay || t("alertVmLab.k106")}</Badge>
            {info.data?.vncDisplay && (
              <Button size="sm" variant="outline" onClick={() => setVncOpen(true)}><Monitor className="h-3.5 w-3.5" />{t("alertVmLab.k107")}</Button>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-muted-foreground">{t("alertVmLab.k108")}</span>
            <Badge variant={info.data?.isolated ? "warning" : "success"}>{info.data?.isolated ? t("alertVmLab.k109") : t("alertVmLab.k110")}</Badge>
            <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => void setEgress(!info.data?.isolated)}>{info.data?.isolated ? t("alertVmLab.k111") : t("alertVmLab.k112")}</Button>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Clock className="h-3.5 w-3.5 text-muted-foreground" />
            <span className="text-muted-foreground">{t("alertVmLab.k113")}</span>
            {info.data?.expiresAt ? <Badge variant="warning">{new Date(info.data.expiresAt).toLocaleString()}</Badge> : <Badge variant="secondary">{t("alertVmLab.k114")}</Badge>}
            <Select className="h-8 w-28 rounded-md border bg-background px-2 text-xs" value={ttlHours} onChange={(e) => setTtlHours(e.target.value)}>
              <option value="2">2h</option>
              <option value="8">8h</option>
              <option value="24">24h</option>
              <option value="72">72h</option>
              <option value="168">7d</option>
            </Select>
            <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => void applyTTL(Number(ttlHours))}>{t("alertVmLab.k115")}</Button>
            {info.data?.expiresAt && <Button size="sm" variant="ghost" disabled={busy !== ""} onClick={() => void applyTTL(0)}>{t("alertVmLab.k116")}</Button>}
          </div>
        </div>
      </Section>

      {/* 3. CD-ROM Media */}
      <Section title={<span className="flex items-center gap-2"><Disc className="h-4 w-4" />{t("alertVmLab.k117")}</span>}>
        <div className="flex flex-wrap items-center gap-2">
          <Input className="h-8 w-56 font-mono text-xs" value={isoName} onChange={(e) => setIsoName(e.target.value)} placeholder={t("alertVmLab.k118")} />
          <Button size="sm" variant="outline" disabled={busy !== "" || !isoName.trim().endsWith(".iso")} onClick={() => void changeMedia("insert")}>{t("alertVmLab.k119")}</Button>
          <Button size="sm" variant="ghost" disabled={busy !== ""} onClick={() => void changeMedia("eject")}>{t("alertVmLab.k120")}</Button>
        </div>
      </Section>

      {/* 4. Backups */}
      <Section title={<span className="flex items-center gap-2"><Archive className="h-4 w-4" />{t("alertVmLab.k121")}</span>}>
        <div className="mb-2 flex flex-wrap gap-2">
          <Input className="h-8 w-52 text-xs" value={backupName} onChange={(e) => setBackupName(e.target.value)} placeholder={t("alertVmLab.k122")} />
          <Button size="sm" disabled={busy !== ""} onClick={() => void createBackup()}>{busy === "backup" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Archive className="h-3.5 w-3.5" />}{t("alertVmLab.k123")}</Button>
        </div>
        {backups.error && <div className="mb-2"><ErrorNotice error={backups.error} onRetry={backups.reload} compact /></div>}
        {!backupList.length ? <p className="text-xs text-muted-foreground">{t("alertVmLab.k124")}</p> : (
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
  const { t, tx } = useI18n();
  const hostRef = useRef<HTMLDivElement | null>(null);
  const [status, setStatus] = useState(t("alertVmLab.k125"));

  useEffect(() => {
    let active = true;
    let rfb: { disconnect?: () => void; scaleViewport?: boolean } | null = null;
    const loader = lazyNoVnc["/node_modules/@novnc/novnc/core/rfb.js"];
    if (!loader || !hostRef.current) {
      setStatus(t("alertVmLab.k126"));
      return;
    }
    const url = v8WebSocketURL(`/ws/v8/vmlab/instances/${encodeURIComponent(instanceId)}/vnc`);
    void loader().then((ctor) => {
      if (!active || !hostRef.current || typeof ctor !== "function") return;
      const RFBCtor = ctor as new (target: HTMLElement, url: string) => { disconnect: () => void; scaleViewport: boolean; addEventListener: (e: string, cb: () => void) => void };
      const client = new RFBCtor(hostRef.current, url);
      client.scaleViewport = true;
      client.addEventListener("connect", () => setStatus(t("alertVmLab.k127")));
      client.addEventListener("disconnect", () => setStatus(t("alertVmLab.k128")));
      rfb = client;
    }).catch(() => setStatus(t("alertVmLab.k129")));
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
            <span>{t("alertVmLab.k130", { name })}</span>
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
      toast(t("alertVmLab.k131"));
    } catch (error) {
      toast(t("alertVmLab.k2"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  if (!isAdmin) return null;
  return (
    <Section title={t("alertVmLab.k132")}>
      <div className="grid gap-2 text-xs sm:grid-cols-5">
        <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k133")}</span><Input type="number" min={0} className="h-8" value={draft.maxVms} onChange={(e) => setDraft({ ...draft, maxVms: Number(e.target.value) || 0 })} /></label>
        <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k134")}</span><Input type="number" min={0} className="h-8" value={draft.maxVcpu} onChange={(e) => setDraft({ ...draft, maxVcpu: Number(e.target.value) || 0 })} /></label>
        <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k135")}</span><Input type="number" min={0} className="h-8" value={draft.maxMemGiB} onChange={(e) => setDraft({ ...draft, maxMemGiB: Number(e.target.value) || 0 })} /></label>
        <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k136")}</span><Input type="number" min={0} className="h-8" value={draft.maxDiskGiB} onChange={(e) => setDraft({ ...draft, maxDiskGiB: Number(e.target.value) || 0 })} /></label>
        <div className="flex items-end"><Button size="sm" disabled={saving} onClick={() => void save()}>{t("alertVmLab.k137")}</Button></div>
      </div>
    </Section>
  );
}
