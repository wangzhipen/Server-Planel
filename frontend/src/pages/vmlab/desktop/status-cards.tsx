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
import "@/i18n/pages/status-cards";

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
  const { t } = useI18n();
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
    { key: "engine", ok: engine.found, title: t("statusCards.qemu"), detail: engine.found ? `QEMU ${engine.version || ""}` : t("statusCards.seeTheInstallStep") },
    {
      key: "accel", ok: engine.whpx, title: t("labReady.accelTitle"),
      detail: accelDetail,
      action: platform === "on" || platform === "restart" ? undefined : { label: accelLabel, run: () => void turnOnPlatform(), busy: jobRunning("setup:platform") || acting === "setup:platform" },
    },
    {
      key: "defender", ok: Boolean(readiness?.defenderExcluded), optional: true, title: t("statusCards.defenderExclusionOptional"),
      detail: readiness?.defenderExcluded ? t("statusCards.theLabFolderAnd") : t("statusCards.microsoftDefenderScansEvery", { path: readiness?.storage || state.root }),
      action: readiness?.defenderExcluded ? undefined : { label: t("statusCards.exclude"), run: () => onRun("setup:defender", "setup/defender"), busy: jobRunning("setup:defender") || acting === "setup:defender" },
    },
    {
      key: "autostart", ok: state.clientAutostart, title: t("statusCards.clientStartsWithWindows"),
      detail: state.clientAutostart ? t("statusCards.machinesComeBackAfter") : t("statusCards.otherwiseMachinesComeBack"),
      action: state.clientAutostart ? undefined : { label: t("statusCards.turnOn"), run: () => onRun("setup:autostart", "setup/autostart", { on: true }), busy: acting === "setup:autostart" },
    },
    ...(readiness?.laptop ? [{
      key: "lid", ok: !readiness.lidSleeps, title: t("statusCards.lidClosedDoesNot"),
      detail: readiness.lidSleeps ? t("statusCards.pluggedInClosingThe") : t("statusCards.pluggedInClosingThe2"),
      action: readiness.lidSleeps ? { label: t("statusCards.keepAwake"), run: () => onRun("setup:lid", "setup/lid"), busy: acting === "setup:lid" } : undefined,
    }] : []),
    {
      key: "image", ok: state.images.some((image) => image.cached), optional: true, title: t("statusCards.systemImage"),
      detail: state.images.some((image) => image.cached) ? t("statusCards.anImageIsReady") : t("statusCards.downloadedWhenYouCreate"),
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
        <span className="font-medium">{missing > 0 ? t("statusCards.preparationToDo", { n: missing }) : t("statusCards.ready")}</span>
        <span className="num text-xs text-muted-foreground">{done}/{items.length}</span>
        <span className="ml-auto text-xs text-primary">{open ? t("statusCards.hide") : t("statusCards.show")}</span>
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
  const { t } = useI18n();
  return (
    <div className="mb-3 flex gap-2 rounded-lg border bg-card p-3 text-xs text-muted-foreground">
      <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-success" />
      <div className="space-y-1">
        <p>{t("statusCards.whileTheClientRuns")}</p>
        {autostart
          ? <p>{t("statusCards.afterTheComputerRestarts")}</p>
          : <p className="flex items-center gap-1.5 text-warning"><AlertTriangle className="h-3.5 w-3.5" />{t("statusCards.theClientDoesNot")}</p>}
      </div>
    </div>
  );
}

// Warnings says what this computer is running short of for the machines.
export function Warnings({ warnings, onMove }: { warnings: LabWarning[]; onMove: () => void }) {
  const { t } = useI18n();
  if (warnings.length === 0) return null;
  return (
    <div className="mb-3 space-y-1.5">
      {warnings.map((warning) => {
        const free = gb(warning.freeMb);
        const text = {
          "disk-critical": t("statusCards.onlyLeftOnThe", { free }),
          "disk-low": t("statusCards.leftOnTheLab", { free }),
          "disk-overcommit": t("statusCards.theMachinesDisksCan", { need: gb(warning.needMb || 0), free }),
          "memory-low": t("statusCards.onlyOfMemoryFree", { free }),
        }[warning.kind];
        const disk = warning.kind !== "memory-low";
        return (
          <div key={warning.kind} className={cn("flex items-start gap-2 rounded-lg border p-3 text-xs", warning.level === "critical" ? "border-destructive/50 text-destructive" : "border-warning/50 text-warning")}>
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
            <p className="flex-1">{text}</p>
            {disk && <Button variant="outline" size="sm" className="h-7 shrink-0" onClick={onMove}>{t("statusCards.moveTheLab")}</Button>}
          </div>
        );
      })}
    </div>
  );
}

// EventLine shows the last thing the lab did to a machine on its own.
export function EventLine({ machine }: { machine: LabMachine }) {
  const { t } = useI18n();
  if (!machine.event || !machine.eventAt) return null;
  const at = new Date(machine.eventAt);
  if (Date.now() - at.getTime() > 7 * 86400_000) return null;
  const when = at.toLocaleString();
  const words: Record<string, [string, string, boolean]> = {
    restored: [t("statusCards.startedAgainAfterThe", { when }), "", false],
    "guest-shutdown": [t("statusCards.shutDownFromInside", { when }), "", false],
    restarted: [t("statusCards.stoppedUnexpectedlyAndWas", { when }), machine.eventDetail || "", true],
    "crash-loop": [t("statusCards.failed3TimesIn", { when }), machine.eventDetail || "", true],
    "disk-full": [t("statusCards.thisComputerSDisk", { when }), machine.eventDetail || "", true],
    ready: [t("statusCards.firstBootFinishedReady", { when }), "", false],
    "first-boot": [t("statusCards.theFirstBootDid", { when }), machine.eventDetail || "", true],
    "agent-failed": [t("statusCards.thePanelAgentIs", { when }), machine.eventDetail || "", true],
    "hung-reset": [t("statusCards.theSystemInsideStopped", { when }), machine.eventDetail || "", true],
    "forward-skipped": [t("statusCards.somePortForwardsWere", { when }), machine.eventDetail || "", true],
    "disk-repaired": [t("labDiskCheck.repaired", { when }), machine.eventDetail || "", false],
    "accel-fallback": [t("labReady.accelFallback", { when }), machine.eventDetail || "", true],
    "disk-damaged": [t("labDiskCheck.damaged", { when }), machine.eventDetail || "", true],
    "start-failed": [t("statusCards.couldNotBeStarted", { when }), machine.eventDetail || "", true],
    idle: [machine.eventDetail?.startsWith("shut down") ? t("statusCards.shutDownAfterBeing", { when }) : t("statusCards.pausedAfterBeingIdle", { when }), "", false],
  };
  const [text, detail, warn] = words[machine.event] || [machine.event, machine.eventDetail || "", false];
  return <p title={detail || undefined} className={cn("mt-0.5 truncate text-xs", warn ? "text-warning" : "text-muted-foreground")}>{text}{detail ? ` — ${detail}` : ""}</p>;
}

// SettingsDialog changes a machine after it was made.
export function ImagesCard({ images, acting, onDownload, onImport, onRemove }: { images: LabImage[]; acting: string; onDownload: (image: LabImage) => void; onImport: (image: LabImage, path: string) => void; onRemove: (image: LabImage) => void }) {
  const { t } = useI18n();
  const [importing, setImporting] = useState("");
  const [path, setPath] = useState("");
  return (
    <Card>
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2"><HardDrive className="h-4 w-4" />{t("statusCards.images")}</CardTitle>
        <CardDescription>{t("statusCards.eachDistributionSOfficial")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
        {images.map((image) => {
          const busy = image.busy || acting === `image:${image.id}`;
          return (
            <div key={image.id} className="rounded-lg border bg-card p-3">
              <div className="flex items-center gap-2">
                <div className="min-w-0 flex-1">
                  <p className="truncate text-sm font-medium">{image.name} {image.version}</p>
                  <p className="truncate text-xs text-muted-foreground">{image.cached ? t("statusCards.downloaded", { size: gb(Math.round((image.bytes || 0) / 1048576)) }) : t("statusCards.aboutDownloadedWhenFirst", { size: gb(image.sizeMb) })}</p>
                </div>
                {image.cached
                  ? <Button variant="ghost" size="icon" className="h-7 w-7" title={t("statusCards.deleteImage")} aria-label={t("statusCards.deleteImage")} disabled={busy} onClick={() => onRemove(image)}><Trash2 className="h-4 w-4" /></Button>
                  : image.found
                    ? <Button size="sm" disabled={busy} onClick={() => onImport(image, image.found!)}>{busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <HardDrive className="h-3.5 w-3.5" />}{t("statusCards.import")}</Button>
                    : <Button variant="outline" size="sm" disabled={busy} onClick={() => onDownload(image)}>{busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}{t("statusCards.download")}</Button>}
              </div>
              {!image.cached && image.found && <p className="mt-1 truncate text-xs text-success" title={image.found}>{t("statusCards.foundOnThisComputer", { path: image.found })}</p>}
              {!image.cached && !busy && (importing === image.id ? (
                <form className="mt-2 flex items-center gap-1.5" onSubmit={(event) => { event.preventDefault(); onImport(image, path); setImporting(""); }}>
                  <Input className="h-8 min-w-0 flex-1 rounded-lg border border-input bg-background px-2 text-xs" value={path} onChange={(event) => setPath(event.target.value)} placeholder={t("statusCards.fullPathOfThe")} required autoFocus />
                  <Button type="submit" size="sm" className="h-8">{t("statusCards.import")}</Button>
                  <Button type="button" size="sm" variant="ghost" className="h-8" onClick={() => setImporting("")}>{t("statusCards.cancel")}</Button>
                </form>
              ) : (
                <PlainButton type="button" className="mt-1 text-xs text-primary hover:underline" title={t("statusCards.theFileMustBe", { file: image.file })} onClick={() => { setImporting(image.id); setPath(""); }}>{t("statusCards.alreadyDownloadedImportIt")}</PlainButton>
              ))}
            </div>
          );
        })}
      </CardContent>
    </Card>
  );
}
