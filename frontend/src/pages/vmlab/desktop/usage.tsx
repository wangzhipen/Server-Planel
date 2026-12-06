// A machine's usage, port forwards and snapshots.
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Camera, Loader2, RotateCcw, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { gb, lab, type LabMachine, type LabSample, type LabSnapshot } from "@/pages/vmlab-desktop-shared";
import { SnapshotPlan } from "@/pages/vmlab-desktop-more";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

// Terminal colour and cursor sequences, which a log shows as noise.
export const terminalCodes = new RegExp(String.fromCharCode(27) + "(\\[[0-9;?]*[A-Za-z]|[()][0-9A-Za-z]|[=>])|\r", "g");

function rate(bytesPerSecond: number) {
  if (bytesPerSecond >= 1 << 20) return `${(bytesPerSecond / (1 << 20)).toFixed(1)} MB/s`;
  if (bytesPerSecond >= 1 << 10) return `${(bytesPerSecond / (1 << 10)).toFixed(0)} KB/s`;
  return `${Math.round(bytesPerSecond)} B/s`;
}

export function Meter({ label, value, percent, title }: { label: string; value: string; percent?: number; title?: string }) {
  const level = percent === undefined ? "" : percent >= 90 ? "bg-destructive" : percent >= 75 ? "bg-warning" : "bg-primary";
  return (
    <div className="min-w-0 space-y-1" title={title}>
      <div className="flex items-baseline justify-between gap-1 text-micro"><span className="shrink-0 whitespace-nowrap text-muted-foreground">{label}</span><span className="num truncate font-medium">{value}</span></div>
      <div className="h-1 rounded-full bg-muted">{percent !== undefined && <div className={cn("h-1 rounded-full", level)} style={{ width: `${Math.max(2, Math.min(100, percent))}%` }} />}</div>
    </div>
  );
}

// Sparkline draws one series over the last minutes; max fixes the top (100
// for percentages) or follows the data.
function Sparkline({ values, max, label, current }: { values: number[]; max?: number; label: string; current: string }) {
  const width = 240;
  const height = 40;
  const top = max ?? Math.max(1, ...values) * 1.15;
  const points = values.map((value, index) => `${values.length === 1 ? width : (index / (values.length - 1)) * width},${height - (Math.min(value, top) / top) * height}`).join(" ");
  return (
    <div className="space-y-0.5">
      <div className="flex items-baseline justify-between text-micro"><span className="text-muted-foreground">{label}</span><span className="num font-medium">{current}</span></div>
      <svg viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" className="h-10 w-full rounded bg-muted/40" role="img" aria-label={label}>
        {values.length > 1 && <polygon points={`0,${height} ${points} ${width},${height}`} className="fill-primary/15" />}
        {values.length > 0 && <polyline points={points} fill="none" className="stroke-primary" strokeWidth={1.5} vectorEffect="non-scaling-stroke" />}
      </svg>
    </div>
  );
}

// Usage shows what a running machine uses now, and its last minutes on demand.
export function Usage({ machine }: { machine: LabMachine }) {
  const { tx } = useI18n();
  const [open, setOpen] = useState(false);
  const [samples, setSamples] = useState<LabSample[]>([]);
  useEffect(() => {
    if (!open) return;
    let alive = true;
    const load = () => void lab<{ samples: LabSample[] }>(`vms/${machine.id}/stats`).then((answer) => { if (alive) setSamples(answer.samples || []); }, () => undefined);
    load();
    const timer = window.setInterval(load, 10_000);
    return () => { alive = false; window.clearInterval(timer); };
  }, [open, machine.id]);
  const stats = machine.stats;
  if (machine.status !== "running") return null;
  if (!stats) return <p className="mt-2 text-micro text-muted-foreground">{tx("正在采集资源使用情况…", "Measuring its use…")}</p>;
  const memory = stats.memTotalMb ? `${gb(stats.memUsedMb || 0)} / ${gb(stats.memTotalMb)}` : gb(stats.hostMb || 0);
  return (
    <div className="mt-2 rounded-lg border bg-muted/20 p-2">
      <div className="grid grid-cols-2 gap-x-3 gap-y-1.5 sm:grid-cols-4">
        <Meter label="CPU" value={`${stats.cpu.toFixed(0)}%`} percent={stats.cpu} title={tx("占这台虚拟机全部 {n} 个 CPU 的比例", "Share of all {n} of its CPUs", { n: machine.cpus })} />
        <Meter label={tx("内存", "Memory")} value={memory} percent={stats.memTotalMb ? ((stats.memUsedMb || 0) / stats.memTotalMb) * 100 : undefined}
          title={stats.memTotalMb ? tx("虚拟机系统里已用的内存；占用这台电脑 {host}", "Used inside; takes {host} of this computer", { host: gb(stats.hostMb || 0) }) : tx("占用这台电脑的内存（重启虚拟机后可显示系统内的使用量）", "Taken from this computer (restart it to see the use inside)")} />
        <Meter label={tx("硬盘", "Disk")} value={stats.diskTotalMb ? `${gb(stats.diskUsedMb || 0)} / ${gb(stats.diskTotalMb)}` : "—"} percent={stats.diskTotalMb ? ((stats.diskUsedMb || 0) / stats.diskTotalMb) * 100 : undefined} title={tx("根分区的使用量", "Use of the root filesystem")} />
        <Meter label={tx("网络", "Network")} value={stats.hasNet ? `↓${rate(stats.rxBps)} ↑${rate(stats.txBps)}` : "—"} />
      </div>
      <PlainButton type="button" className="mt-1.5 text-micro text-primary hover:underline" onClick={() => setOpen(!open)}>{open ? tx("收起趋势", "Hide trends") : tx("查看最近 15 分钟趋势", "Last 15 minutes")}</PlainButton>
      {open && (
        <div className="mt-1.5 grid gap-2 sm:grid-cols-3">
          <Sparkline label="CPU %" values={samples.map((sample) => sample.cpu)} max={100} current={`${stats.cpu.toFixed(0)}%`} />
          <Sparkline label={tx("内存", "Memory")} values={samples.map((sample) => sample.memTotalMb ? sample.memUsedMb || 0 : sample.hostMb || 0)} max={stats.memTotalMb || undefined} current={memory} />
          <Sparkline label={tx("网络（收+发）", "Network (in+out)")} values={samples.map((sample) => sample.rxBps + sample.txBps)} current={stats.hasNet ? rate(stats.rxBps + stats.txBps) : "—"} />
        </div>
      )}
    </div>
  );
}

export function Forwards({ machine, lanAddresses, onChanged }: { machine: LabMachine; lanAddresses: string[]; onChanged: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [adding, setAdding] = useState(false);
  const [hostPort, setHostPort] = useState("");
  const [guestPort, setGuestPort] = useState("80");
  const [proto, setProto] = useState<"tcp" | "udp">("tcp");
  const [lan, setLan] = useState(false);
  const [working, setWorking] = useState(false);
  const forwards = machine.forwards || [];
  const act = async (work: () => Promise<unknown>) => {
    setWorking(true);
    try {
      await work();
      onChanged();
      return true;
    } catch (failure) {
      toast(tx("端口转发没有改成", "The port forward was not changed"), failure instanceof Error ? failure.message : String(failure));
      return false;
    } finally {
      setWorking(false);
    }
  };
  const add = async (event: FormEvent) => {
    event.preventDefault();
    const ok = await act(() => lab(`vms/${machine.id}/forwards`, { method: "POST", body: JSON.stringify({ proto, hostPort: Number(hostPort), guestPort: Number(guestPort), lan }) }));
    if (ok) {
      setAdding(false);
      setHostPort("");
    }
  };
  const field = "h-8 rounded-lg border border-input bg-background px-2 text-sm";
  return (
    <div className="mt-2 space-y-1">
      {forwards.map((forward) => (
        <p key={`${forward.proto}:${forward.hostPort}`} className="flex items-center gap-1.5 text-xs text-muted-foreground">
          <span className="num truncate">{forward.lan ? (lanAddresses[0] || tx("局域网", "LAN")) : "127.0.0.1"}:{forward.hostPort} → {tx("虚拟机", "machine")} {forward.guestPort}/{forward.proto}</span>
          {forward.proto === "tcp" && machine.status === "running" && <a className="text-primary hover:underline" href={`http://127.0.0.1:${forward.hostPort}`} target="_blank" rel="noreferrer">{tx("打开", "Open")}</a>}
          <PlainButton type="button" className="ml-auto text-muted-foreground hover:text-destructive" title={tx("删除转发", "Remove forward")} aria-label={tx("删除转发", "Remove forward")} disabled={working}
            onClick={() => void act(() => lab(`vms/${machine.id}/forwards/${forward.proto}/${forward.hostPort}`, { method: "DELETE" }))}><X className="h-3.5 w-3.5" /></PlainButton>
        </p>
      ))}
      {adding ? (
        <form className="flex flex-wrap items-center gap-1.5 text-xs" onSubmit={(event) => void add(event)}>
          <span className="text-muted-foreground">{tx("本机端口", "This computer")}</span>
          <Input className={`w-auto ${cn(field, "w-20")}`} type="number" min={1024} max={65535} value={hostPort} onChange={(event) => setHostPort(event.target.value)} placeholder="8080" required autoFocus />
          <span className="text-muted-foreground">→ {tx("虚拟机端口", "machine")}</span>
          <Input className={`w-auto ${cn(field, "w-16")}`} type="number" min={1} max={65535} value={guestPort} onChange={(event) => setGuestPort(event.target.value)} required />
          <Select className={`w-auto ${field}`} value={proto} onChange={(event) => setProto(event.target.value as "tcp" | "udp")}><option value="tcp">TCP</option><option value="udp">UDP</option></Select>
          <label className="flex items-center gap-1" title={tx("局域网里的其他设备也能访问；第一次使用时 Windows 防火墙会询问是否允许 QEMU", "Other devices on the network can reach it too; Windows' firewall asks once whether to allow QEMU")}><Checkbox checked={lan} onChange={(event) => setLan(event.target.checked)} />{tx("允许局域网访问", "Allow the LAN")}</label>
          <Button type="submit" size="sm" className="h-7" disabled={working}>{tx("添加", "Add")}</Button>
          <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setAdding(false)}>{tx("取消", "Cancel")}</Button>
        </form>
      ) : (
        <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setAdding(true)}>{tx("+ 端口转发：从这台电脑访问虚拟机里的网站或服务", "+ Port forward: reach a site or service in the machine from this computer")}</PlainButton>
      )}
    </div>
  );
}

// Snapshots keep the disk as it was, to go back to before a risky change.
export function Snapshots({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const open = true;
  const [list, setList] = useState<LabSnapshot[] | null>(null);
  const [name, setName] = useState("");
  const [note, setNote] = useState("");
  const [editing, setEditing] = useState<string | null>(null);
  const [editNote, setEditNote] = useState("");
  const [working, setWorking] = useState(false);
  const running = machine.status === "running";
  const load = useCallback(async () => {
    try {
      setList((await lab<{ snapshots: LabSnapshot[] }>(`vms/${machine.id}/snapshots`)).snapshots);
    } catch (failure) {
      setList([]);
      toast(tx("读取快照失败", "Could not read the snapshots"), failure instanceof Error ? failure.message : String(failure));
    }
  }, [machine.id, toast, tx]);
  useEffect(() => {
    if (open) void load();
  }, [open, load, machine.status, machine.history?.length]);
  const act = async (work: () => Promise<unknown>, failed: string) => {
    setWorking(true);
    try {
      await work();
      return true;
    } catch (failure) {
      toast(failed, failure instanceof Error ? failure.message : String(failure));
      return false;
    } finally {
      setWorking(false);
      if (open) void load();
      onChanged();
    }
  };
  const take = async (event: FormEvent) => {
    event.preventDefault();
    if (await act(() => lab(`vms/${machine.id}/snapshots`, { method: "POST", body: JSON.stringify({ name: name.trim(), note: note.trim() }) }), tx("快照没有拍成", "The snapshot was not taken"))) { setName(""); setNote(""); }
  };
  const revert = async (snapshot: LabSnapshot) => {
    const message = running
      ? tx("回到快照「{name}」？之后写入硬盘的内容都会丢失。虚拟机会先关闭，回滚后重新开机。", "Go back to snapshot \"{name}\"? Everything written to the disk since is lost. The machine is turned off and started again afterwards.", { name: snapshot.name })
      : tx("回到快照「{name}」？之后写入硬盘的内容都会丢失。", "Go back to snapshot \"{name}\"? Everything written to the disk since is lost.", { name: snapshot.name });
    if (!await confirm(message, { destructive: true, confirmLabel: tx("回滚", "Go back") })) return;
    await act(() => lab(`vms/${machine.id}/snapshots/${encodeURIComponent(snapshot.name)}/revert`, { method: "POST" }), tx("没有回滚成功", "Could not go back"));
  };
  const remove = async (snapshot: LabSnapshot) => {
    if (!await confirm(tx("删除快照「{name}」？虚拟机当前的内容不受影响。", "Delete snapshot \"{name}\"? The machine as it is now is not affected.", { name: snapshot.name }), { destructive: true, confirmLabel: tx("删除", "Delete") })) return;
    await act(() => lab(`vms/${machine.id}/snapshots/${encodeURIComponent(snapshot.name)}`, { method: "DELETE" }), tx("快照没有删除", "The snapshot was not deleted"));
  };
  const field = "h-8 rounded-lg border border-input bg-background px-2 text-sm";
  return (
    <div className="mt-1 space-y-1 text-xs">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-3">
        <p className="flex items-center gap-1 text-sm text-muted-foreground"><Camera className="h-4 w-4" />{tx("改动前保存一份，出问题可以回滚", "Keep a copy before a change; go back if it goes wrong")}</p>
        <SnapshotPlan machine={machine} onChanged={onChanged} />
      </div>
      {open && (
        <div className="space-y-1 rounded-lg border p-2">
          {list === null && <p className="flex items-center gap-1.5 text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{tx("读取中", "Loading")}</p>}
          {list?.length === 0 && <p className="text-muted-foreground">{tx("还没有快照。", "No snapshots yet.")}</p>}
          {list?.map((snapshot) => (
            <div key={snapshot.name} className="border-b pb-1 last:border-0">
            <p className="flex items-center gap-1.5">
              <span className="truncate font-medium">{snapshot.name}</span>
              {snapshot.auto && <Badge variant="secondary">{tx("自动", "Auto")}</Badge>}
              <span className="num text-muted-foreground">{new Date(snapshot.at).toLocaleString()}</span>
              <span className="ml-auto flex items-center gap-1">
                <Button type="button" size="sm" variant="ghost" className="h-6 px-1.5 text-xs" disabled={working || machine.busy} onClick={() => void revert(snapshot)}><RotateCcw className="h-3 w-3" />{tx("回滚", "Go back")}</Button>
                <Button type="button" size="sm" variant="ghost" className="h-6 px-1.5 text-xs" disabled={working} onClick={() => { setEditing(snapshot.name); setEditNote(snapshot.note || ""); }}>{tx("备注", "Note")}</Button>
                <PlainButton type="button" className="text-muted-foreground hover:text-destructive" title={tx("删除快照", "Delete snapshot")} aria-label={tx("删除快照", "Delete snapshot")} disabled={working || machine.busy} onClick={() => void remove(snapshot)}><X className="h-3.5 w-3.5" /></PlainButton>
              </span>
            </p>
            {editing === snapshot.name ? (
              <form className="mt-1 flex flex-wrap items-center gap-1.5" onSubmit={(event) => { event.preventDefault(); void act(() => lab(`vms/${machine.id}/snapshots/${encodeURIComponent(snapshot.name)}/note`, { method: "POST", body: JSON.stringify({ note: editNote.trim() }) }), tx("备注没有保存", "The note was not saved")).then((ok) => { if (ok) setEditing(null); }); }}>
                <Input className={cn(field, "min-w-[12rem] flex-1")} value={editNote} maxLength={200} autoFocus onChange={(event) => setEditNote(event.target.value)} placeholder={tx("这个快照是什么状态，如：装好 MySQL 8", "What state it keeps, e.g. MySQL 8 installed")} />
                <Button type="submit" size="sm" className="h-7" disabled={working}>{tx("保存", "Save")}</Button>
                <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setEditing(null)}>{tx("取消", "Cancel")}</Button>
              </form>
            ) : snapshot.note ? <p className="whitespace-pre-wrap pl-0.5 text-muted-foreground">{snapshot.note}</p> : null}
            </div>
          ))}
          <form className="flex flex-wrap items-center gap-1.5 pt-1" onSubmit={(event) => void take(event)}>
            <Input className={`w-auto ${cn(field, "w-48")}`} value={name} maxLength={40} onChange={(event) => setName(event.target.value)} placeholder={tx("快照名称，如：升级前", "Name, e.g. before upgrade")} required />
            <Input className={cn(field, "min-w-[10rem] flex-1")} value={note} maxLength={200} onChange={(event) => setNote(event.target.value)} placeholder={tx("备注（可选）", "Note (optional)")} />
            <Button type="submit" size="sm" className="h-7" disabled={working || machine.busy}>{working ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Camera className="h-3.5 w-3.5" />}{tx("拍快照", "Take snapshot")}</Button>
            {running && <span className="text-muted-foreground">{tx("运行中也可以拍，虚拟机不会停", "Works while running; the machine keeps going")}</span>}
          </form>
        </div>
      )}
    </div>
  );
}
