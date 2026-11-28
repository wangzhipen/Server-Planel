// Readiness, warnings, events and images: the lab's status cards.
import "@/i18n/pages/lab-disk-check";
import "@/i18n/pages/lab-readiness";
import { useState } from "react";
import { AlertTriangle, ShieldCheck, Download, HardDrive, Loader2, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { gb, type LabImage, type LabJob, type LabMachine, type LabState, type LabWarning } from "@/pages/vmlab-desktop-shared";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { useConfirm } from "@/components/confirm-dialog";
import { labJobText } from "@/pages/vmlab-desktop-shared";

export function Fact({ icon, label, value, detail, action }: { icon: React.ReactNode; label: string; value: string; detail?: string; action?: React.ReactNode }) {
  return (
    <div className="min-w-0 rounded-lg border bg-card p-3">
      <p className="flex items-center gap-1.5 text-xs text-muted-foreground">{icon}{label}{action && <span className="-my-1 ml-auto">{action}</span>}</p>
      <p title={value} className="mt-1 truncate text-sm font-semibold">{value}</p>
      {detail && <p title={detail} className="mt-0.5 truncate text-xs text-muted-foreground">{detail}</p>}
    </div>
  );
}

export function JobBar({ job }: { job: LabJob }) {
  const { tx } = useI18n();
  return (
    <div className="space-y-1">
      <p className="flex items-center gap-2 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{labJobText(job.message, tx)}<span className="num ml-auto">{Math.round(job.progress * 100)}%</span></p>
      <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className="h-full rounded-full bg-primary transition-[width] duration-500" style={{ width: `${Math.max(2, job.progress * 100)}%` }} /></div>
    </div>
  );
}

// Readiness is the preparation list: what this computer needs before
// machines run well, each with its fix.
export function Readiness({ state, acting, onRun }: { state: LabState; acting: string; onRun: (key: string, path: string, body?: unknown) => void }) {
  const { tx, t } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const { engine, readiness } = state;
  const jobRunning = (target: string) => state.jobs.some((job) => job.state === "running" && job.target === target);
  // Older clients send no platformState: read it from the older fields.
  const platform = engine.whpx ? "on" : readiness?.platformState || (readiness?.platformPending ? "restart" : readiness && !readiness.virtFirmware ? "firmware" : "off");
  const conflicts = (readiness?.conflicts || []).join(", ");
  const accelDetail = { on: t("labReady.accelOn"), restart: t("labReady.accelRestart"), firmware: t("labReady.accelFirmware"), launchOff: t("labReady.accelLaunchOff"), off: t("labReady.accelOff"), unknown: t("labReady.accelOff") }[platform]
    + (conflicts && platform !== "on" ? " " + t("labReady.accelConflicts", { list: conflicts }) : "");
  const accelLabel = platform === "launchOff" ? t("labReady.repair") : platform === "firmware" ? t("labReady.tryAnyway") : t("labReady.turnOn");
  const turnOnPlatform = async () => {
    if (conflicts && !await confirm(t("labReady.conflictConfirm", { list: conflicts }), { destructive: true, confirmLabel: t("labReady.conflictConfirmLabel") })) return;
    onRun("setup:platform", "setup/platform");
  };
  const items: { key: string; ok: boolean; optional?: boolean; title: string; detail: string; action?: { label: string; run: () => void; busy: boolean } }[] = [
    { key: "engine", ok: engine.found, title: tx("虚拟化引擎 QEMU", "QEMU"), detail: engine.found ? `QEMU ${engine.version || ""}` : tx("见上方安装说明", "See the install step above") },
    {
      key: "accel", ok: engine.whpx, title: t("labReady.accelTitle"),
      detail: accelDetail,
      action: platform === "on" || platform === "restart" ? undefined : { label: accelLabel, run: () => void turnOnPlatform(), busy: jobRunning("setup:platform") || acting === "setup:platform" },
    },
    {
      key: "defender", ok: Boolean(readiness?.defenderExcluded), optional: true, title: tx("Defender 排除（可选）", "Defender exclusion (optional)"),
      detail: readiness?.defenderExcluded ? tx("实验室文件夹和 QEMU 已排除，扫描不会拖慢虚拟机硬盘", "The lab folder and QEMU are excluded, so scanning does not slow machine disks") : tx("Microsoft Defender 会扫描虚拟机硬盘的每次写入，明显变慢。排除实验室文件夹 {path} 和 QEMU 进程", "Microsoft Defender scans every write to machine disks, which slows them a lot. Exclude the lab folder {path} and QEMU's processes", { path: readiness?.storage || state.root }),
      action: readiness?.defenderExcluded ? undefined : { label: tx("添加排除", "Exclude"), run: () => onRun("setup:defender", "setup/defender"), busy: jobRunning("setup:defender") || acting === "setup:defender" },
    },
    {
      key: "autostart", ok: state.clientAutostart, title: tx("客户端开机时启动", "Client starts with Windows"),
      detail: state.clientAutostart ? tx("电脑重启后虚拟机会自动恢复运行", "Machines come back after the computer restarts") : tx("不开启的话，电脑重启后要手动打开客户端，虚拟机才会恢复", "Otherwise machines come back only when you open the client after a restart"),
      action: state.clientAutostart ? undefined : { label: tx("开启", "Turn on"), run: () => onRun("setup:autostart", "setup/autostart", { on: true }), busy: acting === "setup:autostart" },
    },
    ...(readiness?.laptop ? [{
      key: "lid", ok: !readiness.lidSleeps, title: tx("合上笔记本盖子时不睡眠（接通电源时）", "Lid closed does not sleep (plugged in)"),
      detail: readiness.lidSleeps ? tx("现在接通电源合盖时电脑会睡眠，虚拟机会随之暂停。可改为合盖时不采取任何操作；使用电池时保持原设置", "Plugged in, closing the lid now sleeps the computer and the machines stop with it. Set it to do nothing then; on battery it stays as it is") : tx("接通电源时合盖不会睡眠，虚拟机继续运行", "Plugged in, closing the lid does not sleep; machines keep running"),
      action: readiness.lidSleeps ? { label: tx("改为不睡眠", "Keep awake"), run: () => onRun("setup:lid", "setup/lid"), busy: acting === "setup:lid" } : undefined,
    }] : []),
    {
      key: "image", ok: state.images.some((image) => image.cached), optional: true, title: tx("系统镜像", "System image"),
      detail: state.images.some((image) => image.cached) ? tx("已有可用的镜像，新建虚拟机无需等待下载", "An image is ready, so new machines need no download") : tx("新建虚拟机时会自动下载；已经下载好的可以在下方「系统镜像」里导入", "Downloaded when you create a machine; one you already have can be imported under Images below"),
    },
  ];
  const missing = items.filter((item) => !item.ok && !item.optional).length;
  const [open, setOpen] = useState(missing > 0);
  const done = items.filter((item) => item.ok).length;
  return (
    <div className="rounded-lg border">
      {confirmDialog}
      <PlainButton type="button" className="flex w-full items-center gap-2 p-3 text-left text-sm" aria-expanded={open} onClick={() => setOpen(!open)}>
        {missing > 0 ? <AlertTriangle className="h-4 w-4 text-warning" /> : <ShieldCheck className="h-4 w-4 text-success" />}
        <span className="font-medium">{missing > 0 ? tx("准备清单：还有 {n} 项需要处理", "Preparation: {n} to do", { n: missing }) : tx("准备就绪", "Ready")}</span>
        <span className="num text-xs text-muted-foreground">{done}/{items.length}</span>
        <span className="ml-auto text-xs text-primary">{open ? tx("收起", "Hide") : tx("查看", "Show")}</span>
      </PlainButton>
      {open && (
        <ul className="space-y-2 border-t p-3">
          {items.map((item) => (
            <li key={item.key} className="flex items-start gap-2 text-sm">
              <span className={cn("mt-1 h-2.5 w-2.5 shrink-0 rounded-full", item.ok ? "bg-success" : item.optional ? "bg-muted-foreground/40" : "bg-warning")} />
              <div className="min-w-0 flex-1">
                <p className="font-medium">{item.title}</p>
                <p className="text-xs text-muted-foreground">{item.detail}</p>
              </div>
              {item.action && <Button size="sm" variant="outline" className="h-7 shrink-0" disabled={item.action.busy} onClick={item.action.run}>{item.action.busy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{item.action.label}</Button>}
            </li>
          ))}
          {readiness?.proxyTun && (
            <li className="flex items-start gap-2 text-sm">
              <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warning" />
              <div className="min-w-0 flex-1">
                <p className="font-medium">{t("labReady.proxyTitle", { name: readiness.proxyTun })}</p>
                <p className="text-xs text-muted-foreground">{t("labReady.proxyDetail")}</p>
              </div>
            </li>
          )}
        </ul>
      )}
    </div>
  );
}

// GuardNote says what the client does to keep machines running.
export function GuardNote({ autostart }: { autostart: boolean }) {
  const { tx } = useI18n();
  return (
    <div className="mb-3 flex gap-2 rounded-lg border bg-card p-3 text-xs text-muted-foreground">
      <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-success" />
      <div className="space-y-1">
        <p>{tx("客户端在运行时会守护虚拟机：意外退出会自动重新开机（10 分钟内最多 3 次）；有虚拟机运行时电脑不会空闲睡眠；Windows 关机时先让虚拟机正常关机。关掉客户端窗口不影响虚拟机运行。", "While the client runs it looks after the machines: one that fails is started again (up to 3 times in 10 minutes), the computer does not sleep when idle while machines run, and machines shut down cleanly before Windows does. Closing the client's window leaves them running.")}</p>
        {autostart
          ? <p>{tx("电脑重启后，客户端随 Windows 启动，并把之前在运行的虚拟机自动开机。", "After the computer restarts, the client starts with Windows and starts the machines that were running.")}</p>
          : <p className="flex items-center gap-1.5 text-warning"><AlertTriangle className="h-3.5 w-3.5" />{tx("客户端没有设置开机时启动：电脑重启后虚拟机要等你打开客户端才会恢复。可在客户端「设置 → 开机时启动」打开。", "The client does not start with Windows, so after a restart machines come back only when you open it. Turn on Settings → Start with Windows in the client.")}</p>}
      </div>
    </div>
  );
}

// Warnings says what this computer is running short of for the machines.
export function Warnings({ warnings, onMove }: { warnings: LabWarning[]; onMove: () => void }) {
  const { tx } = useI18n();
  if (warnings.length === 0) return null;
  return (
    <div className="mb-3 space-y-1.5">
      {warnings.map((warning) => {
        const free = gb(warning.freeMb);
        const text = {
          "disk-critical": tx("虚拟机所在硬盘只剩 {free}：写满时虚拟机会被暂停，快照和开机也会被拒绝。请清理空间或更换存放位置。", "Only {free} left on the lab's disk: machines are paused when it fills, and snapshots and starts are refused. Free space or move the lab.", { free }),
          "disk-low": tx("虚拟机所在硬盘只剩 {free}，建议尽早清理或更换存放位置。", "{free} left on the lab's disk; free space or move the lab soon.", { free }),
          "disk-overcommit": tx("虚拟机硬盘最多还能再增长 {need}，而所在硬盘只剩 {free}；都用满之前请留意空间。", "The machines' disks can still grow by {need}, but the drive has {free} free; keep an eye on space before they fill.", { need: gb(warning.needMb || 0), free }),
          "memory-low": tx("电脑可用内存只剩 {free}，虚拟机和其他程序可能明显变慢。可以关闭不用的程序或部分虚拟机。", "Only {free} of memory free; machines and programs may slow down. Close programs or some machines.", { free }),
        }[warning.kind];
        const disk = warning.kind !== "memory-low";
        return (
          <div key={warning.kind} className={cn("flex items-start gap-2 rounded-lg border p-3 text-xs", warning.level === "critical" ? "border-destructive/50 text-destructive" : "border-warning/50 text-warning")}>
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
            <p className="flex-1">{text}</p>
            {disk && <Button variant="outline" size="sm" className="h-7 shrink-0" onClick={onMove}>{tx("更换存放位置", "Move the lab")}</Button>}
          </div>
        );
      })}
    </div>
  );
}

// EventLine shows the last thing the lab did to a machine on its own.
export function EventLine({ machine }: { machine: LabMachine }) {
  const { t, tx } = useI18n();
  if (!machine.event || !machine.eventAt) return null;
  const at = new Date(machine.eventAt);
  if (Date.now() - at.getTime() > 7 * 86400_000) return null;
  const when = at.toLocaleString();
  const words: Record<string, [string, string, boolean]> = {
    restored: [tx("{when} 电脑重启后已自动恢复运行", "{when}: started again after the computer restarted", { when }), "", false],
    "guest-shutdown": [tx("{when} 在系统内执行了关机，已保持关机", "{when}: shut down from inside; left off", { when }), "", false],
    restarted: [tx("{when} 意外退出，已自动重新开机", "{when}: stopped unexpectedly and was started again", { when }), machine.eventDetail || "", true],
    "crash-loop": [tx("{when} 10 分钟内意外退出 3 次，已停止自动重启", "{when}: failed 3 times in 10 minutes; no longer restarted", { when }), machine.eventDetail || "", true],
    "disk-full": [tx("{when} 这台电脑的硬盘写满，虚拟机已暂停；腾出空间后点「继续」", "{when}: this computer's disk is full, so the machine was paused; free some space and press Resume", { when }), machine.eventDetail || "", true],
    ready: [tx("{when} 首次启动完成，已可登录使用", "{when}: first boot finished; ready to log in", { when }), "", false],
    "first-boot": [tx("{when} 首次启动没有完成", "{when}: the first boot did not finish", { when }), machine.eventDetail || "", true],
    "agent-failed": [tx("{when} 面板 Agent 没有运行，可点「重新接入面板」", "{when}: the panel Agent is not running; press Re-enroll", { when }), machine.eventDetail || "", true],
    "hung-reset": [tx("{when} 虚拟机内的系统长时间没有响应，已自动重启", "{when}: the system inside stopped answering and was reset", { when }), machine.eventDetail || "", true],
    "forward-skipped": [tx("{when} 部分端口转发没有生效：端口被其他程序占用", "{when}: some port forwards were skipped because other programs use their ports", { when }), machine.eventDetail || "", true],
    "disk-repaired": [t("labDiskCheck.repaired", { when }), machine.eventDetail || "", false],
    "accel-fallback": [t("labReady.accelFallback", { when }), machine.eventDetail || "", true],
    "disk-damaged": [t("labDiskCheck.damaged", { when }), machine.eventDetail || "", true],
    "start-failed": [tx("{when} 自动开机没有成功", "{when}: could not be started again", { when }), machine.eventDetail || "", true],
    idle: [machine.eventDetail?.startsWith("shut down") ? tx("{when} 空闲已久，已自动关机", "{when}: shut down after being idle", { when }) : tx("{when} 空闲已久，已自动暂停；点「继续」恢复", "{when}: paused after being idle; press Resume", { when }), "", false],
  };
  const [text, detail, warn] = words[machine.event] || [machine.event, machine.eventDetail || "", false];
  return <p title={detail || undefined} className={cn("mt-0.5 truncate text-xs", warn ? "text-warning" : "text-muted-foreground")}>{text}{detail ? ` — ${detail}` : ""}</p>;
}

// SettingsDialog changes a machine after it was made.
export function ImagesCard({ images, acting, onDownload, onImport, onRemove }: { images: LabImage[]; acting: string; onDownload: (image: LabImage) => void; onImport: (image: LabImage, path: string) => void; onRemove: (image: LabImage) => void }) {
  const { tx } = useI18n();
  const [importing, setImporting] = useState("");
  const [path, setPath] = useState("");
  return (
    <Card>
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2"><HardDrive className="h-4 w-4" />{tx("系统镜像", "Images")}</CardTitle>
        <CardDescription>{tx("各发行版官方的最小化云镜像，优先从国内镜像站下载，并按官方公布的校验值验证。每个镜像只下载一次，虚拟机的硬盘只保存自己改动的部分。", "Each distribution's official minimal cloud image, fetched from a mirror in China where possible and checked against the checksum the project publishes. An image is downloaded once; a machine's disk keeps only its own changes.")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
        {images.map((image) => {
          const busy = image.busy || acting === `image:${image.id}`;
          return (
            <div key={image.id} className="rounded-lg border bg-card p-3">
              <div className="flex items-center gap-2">
                <div className="min-w-0 flex-1">
                  <p className="truncate text-sm font-medium">{image.name} {image.version}</p>
                  <p className="truncate text-xs text-muted-foreground">{image.cached ? tx("已下载 · {size}", "Downloaded · {size}", { size: gb(Math.round((image.bytes || 0) / 1048576)) }) : tx("约 {size}，首次使用时下载", "About {size}, downloaded when first used", { size: gb(image.sizeMb) })}</p>
                </div>
                {image.cached
                  ? <Button variant="ghost" size="icon" className="h-7 w-7" title={tx("删除镜像", "Delete image")} aria-label={tx("删除镜像", "Delete image")} disabled={busy} onClick={() => onRemove(image)}><Trash2 className="h-4 w-4" /></Button>
                  : image.found
                    ? <Button size="sm" disabled={busy} onClick={() => onImport(image, image.found!)}>{busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <HardDrive className="h-3.5 w-3.5" />}{tx("导入", "Import")}</Button>
                    : <Button variant="outline" size="sm" disabled={busy} onClick={() => onDownload(image)}>{busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}{tx("下载", "Download")}</Button>}
              </div>
              {!image.cached && image.found && <p className="mt-1 truncate text-xs text-success" title={image.found}>{tx("已在这台电脑上找到：{path}", "Found on this computer: {path}", { path: image.found })}</p>}
              {!image.cached && !busy && (importing === image.id ? (
                <form className="mt-2 flex items-center gap-1.5" onSubmit={(event) => { event.preventDefault(); onImport(image, path); setImporting(""); }}>
                  <Input className="h-8 min-w-0 flex-1 rounded-lg border border-input bg-background px-2 text-xs" value={path} onChange={(event) => setPath(event.target.value)} placeholder={tx("文件或所在文件夹的完整路径，如 D:\\Downloads", "Full path of the file or its folder, e.g. D:\\Downloads")} required autoFocus />
                  <Button type="submit" size="sm" className="h-8">{tx("导入", "Import")}</Button>
                  <Button type="button" size="sm" variant="ghost" className="h-8" onClick={() => setImporting("")}>{tx("取消", "Cancel")}</Button>
                </form>
              ) : (
                <PlainButton type="button" className="mt-1 text-xs text-primary hover:underline" title={tx("文件名需为 {file}；在资源管理器里按住 Shift 右键文件可「复制为路径」", "The file must be named {file}; in Explorer, Shift+right-click it and choose Copy as path", { file: image.file })} onClick={() => { setImporting(image.id); setPath(""); }}>{tx("已经下载好了？从本地导入", "Already downloaded? Import it")}</PlainButton>
              ))}
            </div>
          );
        })}
      </CardContent>
    </Card>
  );
}
