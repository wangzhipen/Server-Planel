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
import "@/i18n/pages/machine-settings";

// ---------------------------------------------------------------- snapshot plan

export function SnapshotPlan({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { t } = useI18n();
  const { working, act } = useAct(t("machineSettings.theSettingWasNot"), onChanged);
  const every = machine.snapshotEvery || (machine.autoSnapshots ? "daily" : "");
  const keep = machine.snapshotKeep || 3;
  const save = (nextEvery: string, nextKeep: number) => void act("plan", () => lab(`vms/${machine.id}/snapshot-plan`, { method: "POST", body: JSON.stringify({ every: nextEvery, keep: nextKeep }) }));
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground" title={t("machineSettings.takenOnScheduleWhile")}>
      <span>{t("machineSettings.automatic")}</span>
      <Select className={`w-auto ${cn(field, "h-7 text-xs")}`} value={every} disabled={working !== ""} onChange={(event) => save(event.target.value, keep)}>
        <option value="">{t("machineSettings.off")}</option>
        <option value="daily">{t("machineSettings.daily")}</option>
        <option value="weekly">{t("machineSettings.weekly")}</option>
      </Select>
      {every && <>
        <span>{t("machineSettings.keep")}</span>
        <Select className={`w-auto ${cn(field, "h-7 text-xs")}`} value={keep} disabled={working !== ""} onChange={(event) => save(every, Number(event.target.value))}>
          {Array.from({ length: 10 }, (_, index) => index + 1).map((value) => <option key={value} value={value}>{value}</option>)}
        </Select>
        <span>{t("machineSettings.text")}</span>
      </>}
      {working && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
    </div>
  );
}

// ---------------------------------------------------------------- recycle bin

export function TrashCard({ trash, onChanged, onRestored }: { trash: LabTrashItem[]; onChanged: () => void; onRestored: (id: string) => void }) {
  const { t, tx } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const { working, act } = useAct(t("machineSettings.theRecycleBinDid"), onChanged);
  const restore = (item: LabTrashItem) => void act(item.id, async () => {
    const answer = await lab<{ name: string; id: string }>(`trash/${item.id}/restore`, { method: "POST" });
    onRestored(answer.id);
  }, t("machineSettings.restored", { name: item.name }));
  const purge = async (item: LabTrashItem) => {
    if (!await confirm(t("machineSettings.deleteForGoodIts", { name: item.name }), { destructive: true, confirmLabel: t("machineSettings.deleteForGood"), requireText: item.name })) return;
    void act(item.id, () => lab(`trash/${item.id}`, { method: "DELETE" }), t("machineSettings.deletedForGood"));
  };
  const empty = async () => {
    if (!await confirm(t("machineSettings.emptyTheRecycleBin", { n: trash.length, names: trash.map((item) => item.name).join(listSep()) }), { destructive: true, confirmLabel: t("machineSettings.empty"), requireText: String(trash.length) })) return;
    void act("empty", () => lab("trash", { method: "DELETE" }), t("machineSettings.theRecycleBinIs"));
  };
  const total = trash.reduce((sum, item) => sum + item.sizeMb, 0);
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2"><Trash2 className="h-4 w-4" />{t("machineSettings.recycleBin")}{trash.length > 0 && <span className="num text-sm font-normal text-muted-foreground">{trash.length} · {gb(total)}</span>}</CardTitle>
            <CardDescription>{t("machineSettings.deletedMachinesStayHere")}</CardDescription>
          </div>
          {trash.length > 0 && <Button variant="outline" size="sm" disabled={working !== ""} onClick={() => void empty()}>{t("machineSettings.empty2")}</Button>}
        </div>
      </CardHeader>
      <CardContent>
        {trash.length === 0 ? <p className="text-sm text-muted-foreground">{t("machineSettings.theRecycleBinIs2")}</p> : (
          <div className="space-y-1.5">
            {trash.map((item) => (
              <div key={item.id} className="flex flex-wrap items-center gap-2 rounded-lg border p-2 text-sm">
                <div className="min-w-0 flex-1">
                  <p className="truncate font-medium">{item.name}{item.group && <span className="ml-1.5 text-xs font-normal text-muted-foreground">{item.group}</span>}</p>
                  <p className="truncate text-xs text-muted-foreground">{item.image} · {gb(item.sizeMb)} · {t("machineSettings.deletedGoneIn", { at: new Date(item.deletedAt).toLocaleString(), left: timeLeft(item.purgeAt, tx) })}</p>
                </div>
                <Button size="sm" variant="outline" className="h-7" disabled={working !== ""} onClick={() => restore(item)}>{working === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}{t("machineSettings.restore")}</Button>
                <Button size="icon" variant="ghost" className="h-7 w-7 text-muted-foreground hover:text-destructive" title={t("machineSettings.deleteForGood")} aria-label={t("machineSettings.deleteForGood")} disabled={working !== ""} onClick={() => void purge(item)}><X className="h-4 w-4" /></Button>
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
  const { t } = useI18n();
  const queue = machines.filter((machine) => machine.autostart).sort((a, b) => (a.autostartOrder || 0) - (b.autostartOrder || 0) || a.createdAt.localeCompare(b.createdAt));
  const [order, setOrder] = useState(queue.map((machine) => machine.id));
  const [seconds, setSeconds] = useState(String(delay));
  const key = queue.map((machine) => machine.id).join(",");
  useEffect(() => { setOrder(key ? key.split(",") : []); }, [key]);
  useEffect(() => { setSeconds(String(delay)); }, [delay]);
  const { working, act } = useAct(t("machineSettings.theStartOrderWas"), onChanged);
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
        <CardTitle className="flex items-center gap-2"><FileStack className="h-4 w-4" />{t("machineSettings.startOrder")}</CardTitle>
        <CardDescription>{t("machineSettings.whenTheComputerAnd")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-2">
        {!clientAutostart && <p className="flex items-center gap-1.5 text-xs text-warning"><AlertTriangle className="h-3.5 w-3.5" />{t("machineSettings.theClientDoesNot")}</p>}
        {order.length === 0 ? <p className="text-sm text-muted-foreground">{t("machineSettings.noMachineStartsWith")}</p> : (
          <ol className="space-y-1">
            {order.map((id, index) => (
              <li key={id} className="flex items-center gap-2 rounded-lg border px-2 py-1 text-sm">
                <span className="num w-5 text-center text-xs text-muted-foreground">{index + 1}</span>
                <span className="min-w-0 flex-1 truncate">{byId.get(id)?.name || id}</span>
                <Button size="icon" variant="ghost" className="h-7 w-7" disabled={index === 0} title={t("machineSettings.up")} aria-label={t("machineSettings.up")} onClick={() => move(index, -1)}><ArrowUp className="h-3.5 w-3.5" /></Button>
                <Button size="icon" variant="ghost" className="h-7 w-7" disabled={index === order.length - 1} title={t("machineSettings.down")} aria-label={t("machineSettings.down")} onClick={() => move(index, 1)}><ArrowDown className="h-3.5 w-3.5" /></Button>
              </li>
            ))}
          </ol>
        )}
        <div className="flex flex-wrap items-center gap-1.5 text-sm">
          <span className="text-muted-foreground">{t("machineSettings.waitBetweenMachines")}</span>
          <Input className={`w-auto ${cn(field, "w-20")}`} type="number" min={0} max={600} value={seconds} onChange={(event) => setSeconds(event.target.value)} />
          <span className="text-muted-foreground">{t("machineSettings.seconds")}</span>
          <Button size="sm" className="ml-auto h-8" disabled={!dirty || working !== ""} onClick={() => void act("order", () => lab("autostart-order", { method: "POST", body: JSON.stringify({ ids: order, delaySec: Number(seconds) }) }), t("machineSettings.saved"))}>{working && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t("machineSettings.save")}</Button>
        </div>
      </CardContent>
    </Card>
  );
}

// ---------------------------------------------------------------- resource overview

export function ResourceDialog({ state, onClose, onMove }: { state: LabState; onClose: () => void; onMove: () => void }) {
  const { t } = useI18n();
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
  if (cpuRunning > engine.cpus) warnings.push(t("machineSettings.runningMachinesHaveCpus", { a: cpuRunning, b: engine.cpus }));
  if (memRunning > engine.memoryMb - reserve) warnings.push(t("machineSettings.runningMachinesHaveOf", { a: gb(memRunning), b: gb(engine.memoryMb) }));
  if (memAutostart > engine.memoryMb - reserve) warnings.push(t("machineSettings.machinesThatStartWith", { a: gb(memAutostart) }));
  if (engine.diskFreeMb && canGrow > engine.diskFreeMb) warnings.push(t("machineSettings.disksTakeSpaceAs", { a: gb(canGrow), b: gb(engine.diskFreeMb) }));
  const rows: [string, number, number, string][] = [
    ["CPU", cpuRunning, engine.cpus, t("machineSettings.runningOfAcrossAll", { a: cpuRunning, b: engine.cpus, c: cpuAll })],
    [t("machineSettings.memory"), memRunning, engine.memoryMb, t("machineSettings.givenToRunningMachines", { a: gb(memRunning), b: gb(engine.memoryMb), c: gb(memAll), d: gb(engine.freeMb) })],
  ];
  const parts: [string, number][] = [
    [t("machineSettings.systemDisks"), systemUsed], [t("machineSettings.dataDisks"), dataUsed], [t("machineSettings.images"), imagesUsed], [t("machineSettings.templates"), templatesUsed], [t("machineSettings.recycleBin"), trashUsed],
  ];
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{t("machineSettings.resources")}</DialogTitle>
          <DialogDescription>{t("machineSettings.whatTheMachinesAre")}</DialogDescription>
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
            <div className="flex items-baseline justify-between text-sm"><span className="font-medium">{t("machineSettings.disk")}</span><span className="num text-xs text-muted-foreground">{t("machineSettings.labUsesFree", { u: gb(used), f: gb(engine.diskFreeMb) })}</span></div>
            <div className="flex h-2 overflow-hidden rounded-full bg-muted">
              {parts.map(([label, value], index) => value > 0 && <div key={label} title={`${label} ${gb(value)}`} className={["bg-primary", "bg-primary/70", "bg-primary/45", "bg-success", "bg-warning"][index]} style={{ width: `${(value / Math.max(1, used + engine.diskFreeMb)) * 100}%` }} />)}
            </div>
            <div className="grid grid-cols-2 gap-x-4 gap-y-0.5 text-xs sm:grid-cols-3">
              {parts.map(([label, value], index) => <span key={label} className="flex items-center gap-1.5"><span className={cn("h-2 w-2 rounded-full", ["bg-primary", "bg-primary/70", "bg-primary/45", "bg-success", "bg-warning"][index])} />{label}<span className="num ml-auto text-muted-foreground">{gb(value)}</span></span>)}
            </div>
            <p className="text-xs text-muted-foreground">{t("machineSettings.virtualDisksTotalUsed", { p: gb(provisioned) })}<span className="break-all font-mono text-micro">{state.root}</span>
              <PlainButton type="button" className="ml-1 text-primary hover:underline" onClick={() => { onClose(); onMove(); }}>{t("machineSettings.move")}</PlainButton></p>
          </div>
          {machines.length > 0 && (
            <Table dense>
              <TableHeader><TableRow><TableHead>{t("machineSettings.machine")}</TableHead><TableHead>CPU</TableHead><TableHead>{t("machineSettings.memory")}</TableHead><TableHead className="text-right">{t("machineSettings.diskUsed")}</TableHead></TableRow></TableHeader>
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
  const { t } = useI18n();
  if (!machine.script) return null;
  return (
    <Section title={t("machineSettings.firstBootScript")}>
      <p className="mb-2 text-xs text-muted-foreground">{t("machineSettings.givenWhenItWas")}</p>
      <pre className="max-h-60 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-muted/50 p-2 font-mono text-xs">{machine.script}</pre>
    </Section>
  );
}
