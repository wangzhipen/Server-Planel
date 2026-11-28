// Snapshot plan, trash, boot order, resources and the machine's script.
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useEffect, useState } from "react";
import { AlertTriangle, ArrowDown, ArrowUp, FileStack, Loader2, RotateCcw, Trash2, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Section } from "@/components/vmlab/workspace";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { gb, lab, type LabMachine, type LabState, type LabTrashItem } from "@/pages/vmlab-desktop-shared";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { field, type Tx, useAct } from "@/pages/vmlab/desktop-more/shared";

// ---------------------------------------------------------------- snapshot plan

export function SnapshotPlan({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { tx } = useI18n();
  const { working, act } = useAct(tx("设置没有保存", "The setting was not saved"), onChanged);
  const every = machine.snapshotEvery || (machine.autoSnapshots ? "daily" : "");
  const keep = machine.snapshotKeep || 3;
  const save = (nextEvery: string, nextKeep: number) => void act("plan", () => lab(`vms/${machine.id}/snapshot-plan`, { method: "POST", body: JSON.stringify({ every: nextEvery, keep: nextKeep }) }));
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground" title={tx("运行期间按计划自动拍快照，超出数量时删除最旧的自动快照；快照占用这台电脑的硬盘", "Taken on schedule while running; the oldest automatic ones go beyond the count. Snapshots use this computer's disk")}>
      <span>{tx("自动快照", "Automatic")}</span>
      <Select className={`w-auto ${cn(field, "h-7 text-xs")}`} value={every} disabled={working !== ""} onChange={(event) => save(event.target.value, keep)}>
        <option value="">{tx("关闭", "Off")}</option>
        <option value="daily">{tx("每天", "Daily")}</option>
        <option value="weekly">{tx("每周", "Weekly")}</option>
      </Select>
      {every && <>
        <span>{tx("保留", "keep")}</span>
        <Select className={`w-auto ${cn(field, "h-7 text-xs")}`} value={keep} disabled={working !== ""} onChange={(event) => save(every, Number(event.target.value))}>
          {Array.from({ length: 10 }, (_, index) => index + 1).map((value) => <option key={value} value={value}>{value}</option>)}
        </Select>
        <span>{tx("个", "")}</span>
      </>}
      {working && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
    </div>
  );
}

// ---------------------------------------------------------------- recycle bin

export function TrashCard({ trash, onChanged, onRestored }: { trash: LabTrashItem[]; onChanged: () => void; onRestored: (id: string) => void }) {
  const { tx } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const { working, act } = useAct(tx("回收站操作没有完成", "The recycle bin did not change"), onChanged);
  const restore = (item: LabTrashItem) => void act(item.id, async () => {
    const answer = await lab<{ name: string; id: string }>(`trash/${item.id}/restore`, { method: "POST" });
    onRestored(answer.id);
  }, tx("已还原「{name}」", "Restored \"{name}\"", { name: item.name }));
  const purge = async (item: LabTrashItem) => {
    if (!await confirm(tx("彻底删除「{name}」？它的硬盘和快照会删除，无法恢复。", "Delete \"{name}\" for good? Its disks and snapshots are deleted and cannot be recovered.", { name: item.name }), { destructive: true, confirmLabel: tx("彻底删除", "Delete for good"), requireText: item.name })) return;
    void act(item.id, () => lab(`trash/${item.id}`, { method: "DELETE" }), tx("已彻底删除", "Deleted for good"));
  };
  const empty = async () => {
    if (!await confirm(tx("清空回收站？{n} 台虚拟机的硬盘和快照会删除，无法恢复：{names}", "Empty the recycle bin? The disks and snapshots of {n} machines are deleted and cannot be recovered: {names}", { n: trash.length, names: trash.map((item) => item.name).join(listSep()) }), { destructive: true, confirmLabel: tx("清空", "Empty"), requireText: String(trash.length) })) return;
    void act("empty", () => lab("trash", { method: "DELETE" }), tx("回收站已清空", "The recycle bin is empty"));
  };
  const total = trash.reduce((sum, item) => sum + item.sizeMb, 0);
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2"><Trash2 className="h-4 w-4" />{tx("回收站", "Recycle bin")}{trash.length > 0 && <span className="num text-sm font-normal text-muted-foreground">{trash.length} · {gb(total)}</span>}</CardTitle>
            <CardDescription>{tx("删除的虚拟机在这里保留 7 天，可以原样还原（硬盘、快照、数据盘和设置都在），到期后自动彻底删除。", "Deleted machines stay here for 7 days and can be put back as they were (disks, snapshots, data disks and settings); then they are deleted for good.")}</CardDescription>
          </div>
          {trash.length > 0 && <Button variant="outline" size="sm" disabled={working !== ""} onClick={() => void empty()}>{tx("清空回收站", "Empty")}</Button>}
        </div>
      </CardHeader>
      <CardContent>
        {trash.length === 0 ? <p className="text-sm text-muted-foreground">{tx("回收站是空的。", "The recycle bin is empty.")}</p> : (
          <div className="space-y-1.5">
            {trash.map((item) => (
              <div key={item.id} className="flex flex-wrap items-center gap-2 rounded-lg border p-2 text-sm">
                <div className="min-w-0 flex-1">
                  <p className="truncate font-medium">{item.name}{item.group && <span className="ml-1.5 text-xs font-normal text-muted-foreground">{item.group}</span>}</p>
                  <p className="truncate text-xs text-muted-foreground">{item.image} · {gb(item.sizeMb)} · {tx("{at} 删除，{left} 后彻底删除", "deleted {at}; gone in {left}", { at: new Date(item.deletedAt).toLocaleString(), left: timeLeft(item.purgeAt, tx) })}</p>
                </div>
                <Button size="sm" variant="outline" className="h-7" disabled={working !== ""} onClick={() => restore(item)}>{working === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}{tx("还原", "Restore")}</Button>
                <Button size="icon" variant="ghost" className="h-7 w-7 text-muted-foreground hover:text-destructive" title={tx("彻底删除", "Delete for good")} aria-label={tx("彻底删除", "Delete for good")} disabled={working !== ""} onClick={() => void purge(item)}><X className="h-4 w-4" /></Button>
              </div>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

function timeLeft(at: string, tx: Tx) {
  const hours = Math.max(0, (new Date(at).getTime() - Date.now()) / 3600_000);
  return hours >= 24 ? tx("{n} 天", "{n} days", { n: Math.round(hours / 24) }) : tx("{n} 小时", "{n} hours", { n: Math.max(1, Math.round(hours)) });
}

// ---------------------------------------------------------------- start order

export function BootOrderCard({ machines, delay, clientAutostart, onChanged }: { machines: LabMachine[]; delay: number; clientAutostart: boolean; onChanged: () => void }) {
  const { tx } = useI18n();
  const queue = machines.filter((machine) => machine.autostart).sort((a, b) => (a.autostartOrder || 0) - (b.autostartOrder || 0) || a.createdAt.localeCompare(b.createdAt));
  const [order, setOrder] = useState(queue.map((machine) => machine.id));
  const [seconds, setSeconds] = useState(String(delay));
  const key = queue.map((machine) => machine.id).join(",");
  useEffect(() => { setOrder(key ? key.split(",") : []); }, [key]);
  useEffect(() => { setSeconds(String(delay)); }, [delay]);
  const { working, act } = useAct(tx("开机顺序没有保存", "The start order was not saved"), onChanged);
  const byId = new Map(machines.map((machine) => [machine.id, machine]));
  const dirty = order.join(",") !== key || Number(seconds) !== delay;
  const move = (index: number, step: number) => setOrder((current) => {
    const next = [...current];
    const [item] = next.splice(index, 1);
    next.splice(index + step, 0, item);
    return next;
  });
  return (
    <Card>
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2"><FileStack className="h-4 w-4" />{tx("开机自启顺序", "Start order")}</CardTitle>
        <CardDescription>{tx("电脑开机、客户端启动后，勾选了「电脑开机后自动启动」的虚拟机按这个顺序依次开机，中间间隔几秒，避免同时启动把电脑卡住。数据库等被依赖的放前面。", "When the computer and the client start, machines set to start with the computer start in this order, a few seconds apart so they do not all start at once. Put what others depend on, like databases, first.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-2">
        {!clientAutostart && <p className="flex items-center gap-1.5 text-xs text-warning"><AlertTriangle className="h-3.5 w-3.5" />{tx("客户端还没有设置随 Windows 启动，虚拟机不会自动开机。在上面的准备清单里打开。", "The client does not start with Windows yet, so machines do not start on their own. Turn it on in the checklist above.")}</p>}
        {order.length === 0 ? <p className="text-sm text-muted-foreground">{tx("还没有设置开机自启的虚拟机：在虚拟机的「设置」里勾选。", "No machine starts with the computer yet: tick it in a machine's Settings.")}</p> : (
          <ol className="space-y-1">
            {order.map((id, index) => (
              <li key={id} className="flex items-center gap-2 rounded-lg border px-2 py-1 text-sm">
                <span className="num w-5 text-center text-xs text-muted-foreground">{index + 1}</span>
                <span className="min-w-0 flex-1 truncate">{byId.get(id)?.name || id}</span>
                <Button size="icon" variant="ghost" className="h-7 w-7" disabled={index === 0} title={tx("上移", "Up")} aria-label={tx("上移", "Up")} onClick={() => move(index, -1)}><ArrowUp className="h-3.5 w-3.5" /></Button>
                <Button size="icon" variant="ghost" className="h-7 w-7" disabled={index === order.length - 1} title={tx("下移", "Down")} aria-label={tx("下移", "Down")} onClick={() => move(index, 1)}><ArrowDown className="h-3.5 w-3.5" /></Button>
              </li>
            ))}
          </ol>
        )}
        <div className="flex flex-wrap items-center gap-1.5 text-sm">
          <span className="text-muted-foreground">{tx("每台间隔", "Wait between machines")}</span>
          <Input className={`w-auto ${cn(field, "w-20")}`} type="number" min={0} max={600} value={seconds} onChange={(event) => setSeconds(event.target.value)} />
          <span className="text-muted-foreground">{tx("秒", "seconds")}</span>
          <Button size="sm" className="ml-auto h-8" disabled={!dirty || working !== ""} onClick={() => void act("order", () => lab("autostart-order", { method: "POST", body: JSON.stringify({ ids: order, delaySec: Number(seconds) }) }), tx("已保存", "Saved"))}>{working && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{tx("保存", "Save")}</Button>
        </div>
      </CardContent>
    </Card>
  );
}

// ---------------------------------------------------------------- resource overview

export function ResourceDialog({ state, onClose, onMove }: { state: LabState; onClose: () => void; onMove: () => void }) {
  const { tx } = useI18n();
  const { engine, machines } = state;
  const running = machines.filter((machine) => machine.status !== "stopped");
  const sum = (list: LabMachine[], pick: (machine: LabMachine) => number) => list.reduce((total, machine) => total + pick(machine), 0);
  const cpuRunning = sum(running, (machine) => machine.cpus);
  const cpuAll = sum(machines, (machine) => machine.cpus);
  const memRunning = sum(running, (machine) => machine.memoryMb);
  const memAll = sum(machines, (machine) => machine.memoryMb);
  const memAutostart = sum(machines.filter((machine) => machine.autostart), (machine) => machine.memoryMb);
  const systemUsed = sum(machines, (machine) => machine.diskMb);
  const dataUsed = sum(machines, (machine) => (machine.disks || []).reduce((total, disk) => total + disk.usedMb, 0));
  const imagesUsed = state.images.filter((image) => image.cached).reduce((total, image) => total + Math.round((image.bytes || 0) / 1048576), 0);
  const templatesUsed = (state.templates || []).reduce((total, template) => total + template.sizeMb, 0);
  const trashUsed = (state.trash || []).reduce((total, item) => total + item.sizeMb, 0);
  const used = systemUsed + dataUsed + imagesUsed + templatesUsed + trashUsed;
  const provisioned = sum(machines, (machine) => (machine.diskGb + (machine.disks || []).reduce((total, disk) => total + disk.sizeGb, 0)) * 1024);
  const canGrow = provisioned - systemUsed - dataUsed;
  const reserve = Math.min(4096, Math.round(engine.memoryMb * 0.2));
  const warnings: string[] = [];
  if (cpuRunning > engine.cpus) warnings.push(tx("运行中的虚拟机共分到 {a} 个 CPU，超过这台电脑的 {b} 个逻辑处理器：可以运行，但同时忙时都会变慢。", "Running machines have {a} CPUs, more than this computer's {b}: they run, but slow down when all are busy.", { a: cpuRunning, b: engine.cpus }));
  if (memRunning > engine.memoryMb - reserve) warnings.push(tx("运行中的虚拟机共分到 {a} 内存，这台电脑一共 {b}，给 Windows 留的不够：电脑会变卡，新开机可能失败。", "Running machines have {a} of memory; this computer has {b}, too little is left for Windows: it slows down and starting more may fail.", { a: gb(memRunning), b: gb(engine.memoryMb) }));
  if (memAutostart > engine.memoryMb - reserve) warnings.push(tx("开机自启的虚拟机共需 {a} 内存，电脑开机后它们无法全部启动。", "Machines that start with the computer need {a} of memory together; they cannot all start.", { a: gb(memAutostart) }));
  if (engine.diskFreeMb && canGrow > engine.diskFreeMb) warnings.push(tx("虚拟硬盘按需占用：全部写满还需要 {a}，而存放位置只剩 {b}。磁盘写满时虚拟机会被暂停。", "Disks take space as they are written: filling them all needs {a} more, and only {b} is free. A full disk pauses the machines.", { a: gb(canGrow), b: gb(engine.diskFreeMb) }));
  const rows: [string, number, number, string][] = [
    ["CPU", cpuRunning, engine.cpus, tx("运行中 {a} / {b} 个逻辑处理器 · 全部虚拟机共 {c}", "{a} running of {b} · {c} across all machines", { a: cpuRunning, b: engine.cpus, c: cpuAll })],
    [tx("内存", "Memory"), memRunning, engine.memoryMb, tx("运行中分到 {a} / 这台电脑 {b} · 全部虚拟机共 {c} · 当前可用 {d}", "{a} given to running machines of {b} · {c} across all · {d} free now", { a: gb(memRunning), b: gb(engine.memoryMb), c: gb(memAll), d: gb(engine.freeMb) })],
  ];
  const parts: [string, number][] = [
    [tx("系统盘", "System disks"), systemUsed], [tx("数据盘", "Data disks"), dataUsed], [tx("镜像", "Images"), imagesUsed], [tx("模板", "Templates"), templatesUsed], [tx("回收站", "Recycle bin"), trashUsed],
  ];
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{tx("资源总览", "Resources")}</DialogTitle>
          <DialogDescription>{tx("虚拟机分到的资源和这台电脑实际拥有的资源对比。", "What the machines are given against what this computer has.")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          {warnings.length > 0 && (
            <div className="space-y-1.5 rounded-lg border border-warning/40 bg-warning/5 p-2.5 text-sm">
              {warnings.map((warning) => <p key={warning} className="flex items-start gap-1.5"><AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" />{warning}</p>)}
            </div>
          )}
          {rows.map(([label, value, total, detail]) => (
            <div key={label} className="space-y-1">
              <div className="flex items-baseline justify-between text-sm"><span className="font-medium">{label}</span><span className="num text-xs text-muted-foreground">{total ? Math.round((value / total) * 100) : 0}%</span></div>
              <div className="h-2 rounded-full bg-muted"><div className={cn("h-2 rounded-full", value > total ? "bg-destructive" : value > total * 0.8 ? "bg-warning" : "bg-primary")} style={{ width: `${Math.max(1, Math.min(100, total ? (value / total) * 100 : 0))}%` }} /></div>
              <p className="text-xs text-muted-foreground">{detail}</p>
            </div>
          ))}
          <div className="space-y-1.5">
            <div className="flex items-baseline justify-between text-sm"><span className="font-medium">{tx("硬盘", "Disk")}</span><span className="num text-xs text-muted-foreground">{tx("实验室占用 {u} · 剩余 {f}", "lab uses {u} · {f} free", { u: gb(used), f: gb(engine.diskFreeMb) })}</span></div>
            <div className="flex h-2 overflow-hidden rounded-full bg-muted">
              {parts.map(([label, value], index) => value > 0 && <div key={label} title={`${label} ${gb(value)}`} className={["bg-primary", "bg-primary/70", "bg-primary/45", "bg-success", "bg-warning"][index]} style={{ width: `${(value / Math.max(1, used + engine.diskFreeMb)) * 100}%` }} />)}
            </div>
            <div className="grid grid-cols-2 gap-x-4 gap-y-0.5 text-xs sm:grid-cols-3">
              {parts.map(([label, value], index) => <span key={label} className="flex items-center gap-1.5"><span className={cn("h-2 w-2 rounded-full", ["bg-primary", "bg-primary/70", "bg-primary/45", "bg-success", "bg-warning"][index])} />{label}<span className="num ml-auto text-muted-foreground">{gb(value)}</span></span>)}
            </div>
            <p className="text-xs text-muted-foreground">{tx("虚拟硬盘共 {p}，按需占用；位置：", "Virtual disks total {p}, used as written; kept in ", { p: gb(provisioned) })}<span className="break-all font-mono text-micro">{state.root}</span>
              <PlainButton type="button" className="ml-1 text-primary hover:underline" onClick={() => { onClose(); onMove(); }}>{tx("更换位置", "Move")}</PlainButton></p>
          </div>
          {machines.length > 0 && (
            <Table dense>
              <TableHeader><TableRow><TableHead>{tx("虚拟机", "Machine")}</TableHead><TableHead>CPU</TableHead><TableHead>{tx("内存", "Memory")}</TableHead><TableHead className="text-right">{tx("硬盘占用", "Disk used")}</TableHead></TableRow></TableHeader>
              <TableBody>
                {[...machines].sort((a, b) => b.diskMb - a.diskMb).map((machine) => (
                  <TableRow key={machine.id}>
                    <TableCell className="max-w-0 truncate"><span className={cn("mr-1.5 inline-block h-1.5 w-1.5 rounded-full", machine.status === "stopped" ? "bg-muted-foreground/40" : "bg-success")} />{machine.name}</TableCell>
                    <TableCell className="num">{machine.cpus}</TableCell>
                    <TableCell className="num">{gb(machine.memoryMb)}</TableCell>
                    <TableCell className="num text-right">{gb(machine.diskMb + (machine.disks || []).reduce((total, disk) => total + disk.usedMb, 0))}</TableCell>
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

// ---------------------------------------------------------------- first-boot script

export const scriptExample = "#!/bin/sh\n# runs once, as root, on the first boot\napt-get update && apt-get install -y nginx || dnf install -y nginx\nsystemctl enable --now nginx\n";

export function ScriptView({ machine }: { machine: LabMachine }) {
  const { tx } = useI18n();
  if (!machine.script) return null;
  return (
    <Section title={tx("初始化脚本", "First-boot script")}>
      <p className="mb-2 text-xs text-muted-foreground">{tx("创建时填写，首次开机时以 root 运行一次；输出在「日志 → 初始化脚本」。", "Given when it was created; it ran once as root on the first boot. Its output is under Logs → First-boot script.")}</p>
      <pre className="max-h-60 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-muted/50 p-2 font-mono text-xs">{machine.script}</pre>
    </Section>
  );
}
