import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useEffect, useRef, useState } from "react";
import { AlertTriangle, ArrowRight, CheckCircle2, Circle, ExternalLink, Info, Layers, Loader2, Package, PackagePlus, ShieldCheck, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { localize, useI18n, listSep } from "@/i18n";
import { usePanelModules } from "@/lib/panel-modules";
import { cn } from "@/lib/utils";
import { MarketTaskView } from "@/pages/market-task-view";
import { AppAvatar } from "@/pages/market-avatar";
import { kindLabel, requirementRows, statusText, statusVariant, type AppCheck, type Facts, type MarketApp, type Need, type Reason, type TaskRow } from "@/pages/market-types";
import { Checkbox } from "@/components/ui/checkbox";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/inspection-fixes";
import "@/i18n/pages/market-install-dialog";
import "@/i18n/pages/market-enhancements";
import { translate } from "@/i18n";

export function ReasonIcon({ level }: { level: string }) {
  if (level === "block") return <XCircle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-destructive" />;
  if (level === "dep") return <PackagePlus className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warning" />;
  if (level === "warn") return <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warning" />;
  return <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" />;
}

export async function waitTask(taskId: string, stop: () => boolean) {
  for (;;) {
    if (stop()) return "stopped";
    try {
      const response = await v8Api.getSoftwareTask(taskId);
      const status = String((response.task as TaskRow | undefined)?.status || "");
      if (["success", "failed", "cancelled", "interrupted"].includes(status)) return status;
    } catch { /* keep polling */ }
    await new Promise((resolve) => window.setTimeout(resolve, 3000));
  }
}

type DepState = "pending" | "running" | "done" | "failed";

export function MarketInstallDialog({ app, apps, check, facts, hostId, hostName, isAdmin, ready, initialLineId, initialVersion, onClose, onStarted, onTaskDone, onRecheck }: {
  app: MarketApp; apps: MarketApp[]; check?: AppCheck; facts?: Facts; hostId?: string; hostName?: string; isAdmin: boolean; ready: boolean;
  initialLineId?: string; initialVersion?: string;
  onClose: () => void; onStarted: (taskId: string) => void; onTaskDone?: () => void; onRecheck: () => Promise<void>;
}) {
  const { t, language } = useI18n();
  const showK8s = usePanelModules().modules.k8s;
  const zh = language !== "en-US";
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const lines = app.lines.filter((line) => line.versions?.length);
  const recommended = check?.lines.find((line) => line.recommended)?.line;
  const resolvedInitialLine = initialLineId && lines.some((l) => l.id === initialLineId) ? initialLineId : recommended || lines[lines.length - 1]?.id || "";
  const [lineId, setLineId] = useState(resolvedInitialLine);
  const line = lines.find((item) => item.id === lineId) || lines[0];
  const [version, setVersion] = useState(() => (initialVersion && line?.versions.includes(initialVersion) ? initialVersion : line?.versions[0] || ""));
  const [activeTaskId, setActiveTaskId] = useState("");
  const initializedRef = useRef(true);
  useEffect(() => {
    if (initializedRef.current) {
      initializedRef.current = false;
      return;
    }
    setVersion(line?.versions[0] || "");
  }, [lineId]); // eslint-disable-line react-hooks/exhaustive-deps
  const lineCheck = check?.lines.find((item) => item.line === line?.id);
  const status = lineCheck?.status;
  const blocked = status === "blocked";
  const needs = lineCheck?.needs || [];
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [depStates, setDepStates] = useState<Record<string, DepState>>({});
  const [depTask, setDepTask] = useState("");
  const [autoContinue, setAutoContinue] = useState(true);
  const [waitingRecheck, setWaitingRecheck] = useState(false);
  const pendingAuto = useRef(false);
  const closed = useRef(false);
  useEffect(() => { closed.current = false; return () => { closed.current = true; }; }, []);
  const depsRunning = Object.values(depStates).includes("running") || waitingRecheck;
  const rows = requirementRows(app, line, facts);
  const reasons = [...(lineCheck?.reasons || [])].sort((a, b) => order(a) - order(b));
  const target = app.kind === "package" ? t("marketInstallDialog.systemPackageManagerUsr")
    : app.kind === "compose" ? `/opt/server-panel/apps/${app.id}/${version}（${t("marketInstallDialog.data")} /opt/server-panel/data/${app.id}）`
    : app.kind === "stack" ? `/opt/server-panel/data/www/${app.id}`
    : `/opt/server-panel/apps/${app.id}/${version}`;
  const notes = (zh ? app.notesZh : app.notesEn) || [];

  async function startInstall(skipConfirm = false) {
    if (!hostId || !version) return;
    if (!skipConfirm) {
      const what = app.kind === "stack" ? t("marketInstallDialog.installsInOrderAnd", { list: (app.components || []).map((item) => apps.find((entry) => entry.id === item.app)?.name || item.app).join(listSep()) })
        : app.kind === "compose" ? t("marketInstallDialog.pullsTheImagesAnd", { name: app.name })
        : t("marketInstallDialog.installsAsRoot", { name: app.name, version });
      const ok = await confirm(`${what} ${t("marketInstallDialog.hostLocationItRuns", { host: hostName || hostId, dir: target })}`, { title: t("marketInstallDialog.install", { name: app.name }), confirmLabel: t("marketInstallDialog.install2") });
      if (!ok) return;
    }
    setBusy(true); setError("");
    try {
      const response = await v8Api.installMarketApp(hostId, { appId: app.id, version, confirm: true });
      const task = response.task as TaskRow | undefined;
      if (!response.success || !task?.id) throw new Error(String(response.message || t("marketInstallDialog.theInstallJobWas")));
      toast(t("marketInstallDialog.installStarted"), `${app.name} ${version}`);
      setActiveTaskId(String(task.id));
    } catch (failure) {
      const body = (failure as { body?: { reasons?: Reason[] } })?.body;
      setError(body?.reasons?.length ? body.reasons.map((r) => (zh ? r.zh : r.en)).join("；") : errorMessage(failure, t));
    } finally { setBusy(false); }
  }

  // After the dependencies are installed and the host re-checked, carry on
  // with the app itself when the user asked for it.
  useEffect(() => {
    if (!pendingAuto.current || waitingRecheck || !lineCheck) return;
    if (lineCheck.status === "ok" || lineCheck.status === "warn") {
      pendingAuto.current = false;
      void startInstall(true);
    } else if (lineCheck.status === "blocked" || (lineCheck.needs || []).length) {
      pendingAuto.current = false;
    }
  }, [lineCheck, waitingRecheck]); // eslint-disable-line react-hooks/exhaustive-deps

  async function installDependencies() {
    if (!hostId || !needs.length) return;
    const list = needs.map((need) => `${needLabel(need)}`).join(listSep());
    const ok = await confirm(t("marketInstallDialog.installsOnInOrder", { host: hostName || hostId, list, after: (needs.some((need) => need.line === "replace") ? t("marketInstallDialog.noteTheOldDistribution") : "") + (autoContinue ? t("marketInstallDialog.thenIsInstalledAutomatically", { name: app.name }) + t("inspectionFixes.keepOpen", { name: app.name }) : t("marketInstallDialog.thenYouCanInstall", { name: app.name })) }), { title: t("marketInstallDialog.installDependencies"), confirmLabel: t("marketInstallDialog.installDependencies2") });
    if (!ok) return;
    setError("");
    for (const need of needs) {
      if (depStates[need.app] === "done") continue;
      const dep = apps.find((entry) => entry.id === need.app);
      const depVersion = dep?.lines.find((item) => item.id === need.line)?.versions[0] || dep?.lines.find((item) => item.versions.length)?.versions[0];
      if (!dep || !depVersion) { setError(t("marketInstallDialog.theDependencyIsNot", { name: need.name })); return; }
      setDepStates((current) => ({ ...current, [need.app]: "running" }));
      try {
        const response = await v8Api.installMarketApp(hostId, { appId: dep.id, version: depVersion, confirm: true });
        const task = response.task as TaskRow | undefined;
        if (!response.success || !task?.id) throw new Error(String(response.message || ""));
        setDepTask(String(task.id));
        const result = await waitTask(String(task.id), () => closed.current);
        if (result === "stopped") return;
        if (result !== "success") throw new Error(t("marketInstallDialog.failedSeeTheOutput", { name: dep.name }));
        setDepStates((current) => ({ ...current, [need.app]: "done" }));
      } catch (failure) {
        const body = (failure as { body?: { reasons?: Reason[] } })?.body;
        setDepStates((current) => ({ ...current, [need.app]: "failed" }));
        setError(body?.reasons?.length ? body.reasons.map((r) => (zh ? r.zh : r.en)).join("；") : errorMessage(failure, t));
        return;
      }
    }
    setDepTask("");
    toast(t("marketInstallDialog.dependenciesInstalled"), t("marketInstallDialog.reCheckingTheHost"));
    pendingAuto.current = autoContinue;
    setWaitingRecheck(true);
    try { await onRecheck(); } finally { setWaitingRecheck(false); }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      {confirmDialog}
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <div className="flex items-center gap-3">
            <AppAvatar id={app.id} name={app.name} />
            <div className="min-w-0">
              <DialogTitle className="flex items-center gap-2">
                {activeTaskId ? t("marketExt.dialogInstallingTitle", { name: app.name, version }) : app.name}
                {app.website && <a href={app.website} target="_blank" rel="noreferrer" className="text-muted-foreground hover:text-primary" aria-label={t("marketInstallDialog.website")}><ExternalLink className="h-3.5 w-3.5" /></a>}
              </DialogTitle>
              <DialogDescription>{activeTaskId ? t("marketExt.dialogInstallingDesc") : zh ? app.summary : app.summaryEn}</DialogDescription>
            </div>
          </div>
        </DialogHeader>
        <DialogBody className="space-y-5 overflow-x-hidden">
          {activeTaskId ? (
            <>
              <MarketTaskView key={activeTaskId} taskId={activeTaskId} onDone={onTaskDone} />
              <div className="sticky bottom-0 -mx-1 flex flex-wrap justify-end gap-2 bg-background/95 px-1 py-2 backdrop-blur">
                <Button variant="outline" onClick={() => setActiveTaskId("")}>{t("marketExt.dialogBackToConfig")}</Button>
                <Button variant="outline" onClick={() => onStarted(activeTaskId)}>{t("marketExt.dialogRunInBackground")}</Button>
                <Button onClick={onClose}>{t("marketInstallDialog.close")}</Button>
              </div>
            </>
          ) : (
            <>
          <div className="flex flex-wrap gap-1.5 text-xs">
            <Badge variant="outline">{kindLabel(app.kind)}</Badge>
            {app.kind !== "stack" && <Badge variant="outline"><ShieldCheck className="h-3 w-3" />{app.checksum === "none" ? t("marketInstallDialog.httpsDownload") : app.checksum}</Badge>}
            {app.images?.map((image) => <Badge key={image} variant="secondary" className="font-mono">{image}</Badge>)}
            {app.ports?.length ? <Badge variant="secondary">{t("marketInstallDialog.portNextFreeIf", { p: app.ports.join(", ") })}</Badge> : null}
          </div>

          {app.components?.length ? <section>
            <h3 className="mb-2 flex items-center gap-2 text-sm font-medium"><Layers className="h-4 w-4 text-primary" />{t("marketInstallDialog.whatItInstallsIn")}</h3>
            <ol className="grid gap-2 sm:grid-cols-2">
              {app.components.map((item, index) => {
                const entry = apps.find((candidate) => candidate.id === item.app);
                return <li key={item.app} className="flex items-center gap-2.5 rounded-lg border p-2.5 text-sm">
                  <span className="grid h-6 w-6 shrink-0 place-items-center rounded-full bg-primary/10 text-xs font-semibold text-primary">{index + 1}</span>
                  <span className="min-w-0"><span className="block font-medium">{entry?.name || item.app} <span className="font-mono text-xs text-muted-foreground">{entry?.lines.find((candidate) => candidate.id === item.line)?.versions[0] || item.line}</span></span><span className="block text-xs text-muted-foreground">{zh ? item.role : item.roleEn}</span></span>
                </li>;
              })}
            </ol>
            <p className="mt-2 text-xs text-muted-foreground">{t("marketInstallDialog.componentsAlreadyInstalledFrom")}</p>
          </section> : null}

          {app.kind !== "package" && app.kind !== "stack" && lines.length > 1 && <section>
            <h3 className="mb-2 text-sm font-medium">{t("marketInstallDialog.version")}</h3>
            <div className="grid gap-2 sm:grid-cols-3">
              {lines.map((item) => {
                const lc = check?.lines.find((entry) => entry.line === item.id);
                return <PlainButton key={item.id} type="button" onClick={() => setLineId(item.id)} className={cn("flex items-center gap-2 rounded-lg border p-2.5 text-left text-sm transition-colors", item.id === line?.id ? "border-primary bg-primary/5 ring-1 ring-primary/40" : "hover:bg-muted/50")}>
                  <span className={cn("h-2 w-2 shrink-0 rounded-full", lc?.status === "ok" ? "bg-success" : lc?.status === "warn" || lc?.status === "deps" ? "bg-warning" : lc?.status === "blocked" ? "bg-destructive" : "bg-muted-foreground/40")} />
                  <span className="font-medium">{item.label && !/[一-鿿]/.test(item.label) ? item.label : item.id}</span>
                  <span className="truncate text-xs text-muted-foreground">{item.versions[0]}</span>
                  <span className="ml-auto flex gap-1">{item.lts && <Badge variant="secondary">LTS</Badge>}{item.eol && <Badge variant="warning">EOL</Badge>}{lc?.recommended && <Badge variant="success">{t("marketInstallDialog.pick")}</Badge>}</span>
                </PlainButton>;
              })}
            </div>
            {line && line.versions.length > 1 && <Select aria-label={t("marketInstallDialog.exactVersion")} value={version} onChange={(event) => setVersion(event.target.value)} className="mt-2 h-9 w-full rounded-md border bg-background px-2 text-sm">{line.versions.map((v) => <option key={v} value={v}>{v}</option>)}</Select>}
          </section>}

          <section>
            <div className="mb-2 flex flex-wrap items-center gap-2">
              <h3 className="text-sm font-medium">{t("marketInstallDialog.requirementsAndThisHost")}</h3>
              {hostName && <span className="text-xs text-muted-foreground">{hostName}</span>}
              {status && <Badge className="ml-auto" variant={statusVariant(status)}>{statusText(status)}</Badge>}
            </div>
            {rows.length > 0 && <div className="overflow-x-auto">
              <Table className="min-w-[480px]">
                <TableHeader><TableRow><TableHead>{t("marketInstallDialog.item")}</TableHead><TableHead>{t("marketInstallDialog.needs")}</TableHead><TableHead>{t("marketInstallDialog.thisHost")}</TableHead><TableHead className="w-8" /></TableRow></TableHeader>
                <TableBody>
                  {rows.map((row) => <TableRow key={row.key} className={cn(row.ok === false && "bg-destructive/5")}>
                    <TableCell className="text-muted-foreground">{row.label}</TableCell>
                    <TableCell>{row.need}</TableCell>
                    <TableCell><span className={cn(row.ok === false && "font-medium text-destructive")}>{row.have}</span>{row.hint && <span className="ml-1.5 text-xs text-muted-foreground">（{row.hint}）</span>}</TableCell>
                    <TableCell>{row.ok === true ? <CheckCircle2 className="h-4 w-4 text-success" /> : row.ok === false ? (row.hint ? <PackagePlus className="h-4 w-4 text-warning" /> : <XCircle className="h-4 w-4 text-destructive" />) : <Circle className="h-4 w-4 text-muted-foreground/40" />}</TableCell>
                  </TableRow>)}
                </TableBody>
              </Table>
            </div>}
            {!lineCheck ? <p className="mt-2 text-sm text-muted-foreground">{ready ? t("marketInstallDialog.waitingForTheHost") : t("marketInstallDialog.pickAHostTo")}</p>
              : <ul className="mt-3 space-y-1.5 text-sm">
                {reasons.map((reason, index) => <li key={index} className={cn("flex gap-2", reason.level === "block" && "text-destructive")}><ReasonIcon level={reason.level} /><span>{zh ? reason.zh : reason.en}</span></li>)}
                {!reasons.length && <li className="flex gap-2 text-muted-foreground"><CheckCircle2 className="mt-0.5 h-3.5 w-3.5 text-success" />{t("marketInstallDialog.osResourcesAndNetwork")}</li>}
              </ul>}
          </section>

          {needs.length > 0 && <section className="rounded-xl border border-warning/40 bg-warning/5 p-4">
            <h3 className="flex items-center gap-2 text-sm font-medium"><PackagePlus className="h-4 w-4 text-warning" />{t("marketInstallDialog.dependenciesMissing", { n: needs.length })}</h3>
            <p className="mt-1 text-xs text-muted-foreground">{t("marketInstallDialog.needsTheseFirstInstall", { name: app.name })}</p>
            <ul className="mt-3 space-y-2">
              {needs.map((need: Need) => {
                const state = depStates[need.app] || "pending";
                return <li key={need.app} className="flex items-start gap-2.5 rounded-lg border bg-card p-2.5 text-sm">
                  {state === "done" ? <CheckCircle2 className="mt-0.5 h-4 w-4 text-success" /> : state === "running" ? <Loader2 className="mt-0.5 h-4 w-4 animate-spin text-primary" /> : state === "failed" ? <XCircle className="mt-0.5 h-4 w-4 text-destructive" /> : <Package className="mt-0.5 h-4 w-4 text-muted-foreground" />}
                  <span className="min-w-0 flex-1"><span className="block font-medium">{needLabel(need)}</span><span className="block text-xs text-muted-foreground">{zh ? need.zh : need.en}</span></span>
                  <Badge variant={state === "done" ? "success" : state === "failed" ? "danger" : state === "running" ? "default" : "secondary"}>{state === "done" ? t("marketInstallDialog.installed") : state === "failed" ? t("marketInstallDialog.failed") : state === "running" ? t("marketInstallDialog.installing") : t("marketInstallDialog.toInstall")}</Badge>
                </li>;
              })}
            </ul>
            <div className="mt-3 flex flex-wrap items-center gap-3">
              <Button onClick={() => void installDependencies()} loading={depsRunning} disabled={!isAdmin || !ready || depsRunning} disabledReason={!isAdmin ? t("marketInstallDialog.onlyAdminsCanInstall") : undefined}><PackagePlus className="h-4 w-4" />{t("marketInstallDialog.installDependencies")}</Button>
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={autoContinue} onChange={(event) => setAutoContinue(event.target.checked)} />{t("marketInstallDialog.thenInstallAutomatically", { name: app.name })}</label>
              {autoContinue && <p className="text-xs text-muted-foreground">{t("inspectionFixes.keepOpenHint")}</p>}
            </div>
            {waitingRecheck && <p className="mt-2 flex items-center gap-2 text-xs text-muted-foreground"><Loader2 className="h-3 w-3 animate-spin" />{t("marketInstallDialog.dependenciesReadyReChecking")}</p>}
          </section>}
          {depTask && <MarketTaskView key={depTask} taskId={depTask} />}

          {notes.length > 0 && <section>
            <h3 className="mb-1.5 text-sm font-medium">{t("marketInstallDialog.afterInstalling")}</h3>
            <ul className="space-y-1 text-sm text-muted-foreground">{notes.map((note) => <li key={note} className="flex gap-2"><ArrowRight className="mt-1 h-3.5 w-3.5 shrink-0" />{note}</li>)}</ul>
          </section>}

          <dl className="grid gap-2 text-xs sm:grid-cols-2">
            <div><dt className="text-muted-foreground">{t("marketInstallDialog.installLocation")}</dt><dd className="break-all font-mono">{target}</dd></div>
            {check?.installed?.length ? <div><dt className="text-muted-foreground">{t("marketInstallDialog.installed2")}</dt><dd className="font-mono">{check.installed.join(", ")}</dd></div> : null}
            {check?.system?.length ? <div><dt className="text-muted-foreground">{t("marketInstallDialog.onTheServerNot")}</dt><dd className="font-mono">{check.system.join(", ")}</dd></div> : null}
          </dl>
          {error && <p role="alert" className="rounded-md border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="sticky bottom-0 -mx-1 flex flex-wrap justify-end gap-2 bg-background/95 px-1 py-2 backdrop-blur">
            <Button variant="outline" onClick={onClose} disabled={busy}>{t("marketInstallDialog.close")}</Button>
            {app.kind === "compose" && showK8s && <Button variant="outline" disabled={busy} onClick={() => { onClose(); window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/k8s?import=${encodeURIComponent(app.id)}` } })); }}>{t("marketInstallDialog.deployToK8s")}</Button>}
            <Button onClick={() => void startInstall()} loading={busy} disabled={!isAdmin || !ready || !lineCheck || blocked || status === "deps" || depsRunning || !version}
              disabledReason={!isAdmin ? t("marketInstallDialog.onlyAdminsCanInstall") : !ready || !lineCheck ? t("marketInstallDialog.waitingForTheHost2") : blocked ? t("marketInstallDialog.theHostDoesNot") : status === "deps" ? t("marketInstallDialog.installTheDependenciesFirst") : undefined}>
              <Package className="h-4 w-4" />{check?.installed?.includes(version) ? t("marketInstallDialog.reinstall") : app.kind === "stack" ? t("marketInstallDialog.deploy") : t("marketInstallDialog.install3")}
            </Button>
          </div>
            </>
          )}
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}

function needLabel(need: Need) {
  if (need.line === "replace") return translate("marketInstallDialog.replacingTheOldDocker", { name: need.name });
  return need.line && need.line !== "repo" ? `${need.name} ${need.line}` : need.name;
}

function order(reason: Reason) {
  return { block: 0, dep: 1, warn: 2, info: 3 }[reason.level] ?? 4;
}
