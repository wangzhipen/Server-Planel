import { LoadingState } from "@/components/ui/states";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { useEffect, useState } from "react";
import { CheckCircle2, Loader2, Play, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage, responseError } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useConfirm } from "@/components/confirm-dialog";
import "@/i18n/pages/service-delete";
import { TrialOption, trialDefault, trialPayload, useTrialLine, type TrialRecord } from "@/components/trial/trial-option";
import "@/i18n/pages/services-unit";

/* systemd units: edit or create a unit, the restart policy and resource
   limits, dependencies, and one action on a service across many hosts. */

type Policy = { restart: string; restartSec: string; memoryMax: string; cpuQuota: string };
export type Unit = { name: string; path: string; exists: boolean; loadState: string; activeState: string; fileState: string; override: boolean; content: string; dropIns: string[]; restart: string; restartSec: string; memoryMax: string; cpuQuota: string; panel: Policy; dependencies: Record<string, string[]> };
type UnitResult = { path: string; backup?: string; check?: string; started: boolean; output?: string; state?: string };

const field = "h-9 w-full rounded-lg border bg-background px-3 text-sm";
const base = (hostId: string, name: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/services/${encodeURIComponent(name)}`;

/** `systemctl cat` prints "# /path" before each file; the first file is the unit itself. */
export function mainUnitText(content: string) {
  const parts = content.split(/^# \/.*$/m).map((part) => part.trim()).filter(Boolean);
  return parts[0] ? parts[0] + "\n" : "";
}

export type Template = "command" | "node" | "python" | "java";

/** A starting unit for a new service. */
export function unitTemplate(kind: Template, values: { description: string; command: string; directory: string; user: string }) {
  const command = values.command.trim() || { command: "/usr/local/bin/app", node: "/usr/bin/node /opt/app/server.js", python: "/usr/bin/python3 /opt/app/main.py", java: "/usr/bin/java -jar /opt/app/app.jar" }[kind];
  const lines = ["[Unit]", `Description=${values.description.trim() || "My service"}`, "After=network-online.target", "Wants=network-online.target", "", "[Service]", "Type=simple"];
  if (values.user.trim()) lines.push(`User=${values.user.trim()}`);
  if (values.directory.trim()) lines.push(`WorkingDirectory=${values.directory.trim()}`);
  if (kind === "node") lines.push("Environment=NODE_ENV=production");
  if (kind === "python") lines.push("Environment=PYTHONUNBUFFERED=1");
  lines.push(`ExecStart=${command}`, "Restart=on-failure", "RestartSec=5", "", "[Install]", "WantedBy=multi-user.target");
  return lines.join("\n") + "\n";
}

const DEPENDENCIES: Array<{ key: string; zh: string; en: string }> = [
  { key: "Requires", zh: "强依赖（Requires）", en: "Requires" },
  { key: "BindsTo", zh: "绑定（BindsTo）", en: "Binds to" },
  { key: "Wants", zh: "弱依赖（Wants）", en: "Wants" },
  { key: "After", zh: "在这些之后启动（After）", en: "Starts after" },
  { key: "Before", zh: "在这些之前启动（Before）", en: "Starts before" },
  { key: "WantedBy", zh: "被这些需要（WantedBy）", en: "Wanted by" },
  { key: "RequiredBy", zh: "被这些依赖（RequiredBy）", en: "Required by" },
  { key: "PartOf", zh: "属于（PartOf）", en: "Part of" },
];

function ResultNote({ result }: { result: UnitResult | null }) {
  const { t } = useI18n();
  if (!result) return null;
  return (
    <div className="space-y-1 rounded-lg border bg-muted/30 p-2 text-xs">
      <p>{t("servicesUnit.wrote", { p: result.path })}{result.backup ? t("servicesUnit.thePreviousFileIs", { b: result.backup }) : ""}</p>
      {result.state && <p className={result.started && result.state === "active" ? "text-success" : "text-destructive"}>{t("servicesUnit.serviceState", { s: result.state })}</p>}
      {(result.check || result.output) && <pre className="max-h-40 overflow-auto whitespace-pre-wrap font-mono">{[result.check, result.output].filter(Boolean).join("\n")}</pre>}
    </div>
  );
}

/** One service's unit file, restart policy and limits, and dependencies. */
export function UnitDialog({ hostId, service, onClose, onSaved }: { hostId: string; service: string; onClose: () => void; onSaved: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [tab, setTab] = useState<"policy" | "file" | "deps">("policy");
  const [unit, setUnit] = useState<Unit | null>(null);
  const [error, setError] = useState("");
  const [content, setContent] = useState("");
  const [policy, setPolicy] = useState<Policy>({ restart: "", restartSec: "", memoryMax: "", cpuQuota: "" });
  const [restartNow, setRestartNow] = useState(false);
  const [start, setStart] = useState(false);
  const [trial, setTrial] = useState(trialDefault);
  const trialLine = useTrialLine();
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<UnitResult | null>(null);
  const [confirm, confirmDialog] = useConfirm();
  const load =() => v8Api.call<{ unit: Unit }>("GET", `${base(hostId, service)}/unit`).then((response) => {
    setUnit(response.unit);
    setContent(mainUnitText(response.unit.content));
    setPolicy(response.unit.panel);
  }).catch((reason) => setError(errorMessage(reason, t)));
  useEffect(() => { void load(); }, [hostId, service]); // eslint-disable-line react-hooks/exhaustive-deps

  async function savePolicy() {
    setBusy(true);
    setResult(null);
    try {
      const response = await v8Api.call<{ success: boolean; result: UnitResult }>("PUT", `${base(hostId, service)}/policy`, { ...policy, restartNow });
      if (!response.success) throw responseError(response, t);
      setResult(response.result);
      toast(t("servicesUnit.policySaved"));
      onSaved();
      void load();
    } catch (reason) {
      toast(t("servicesUnit.saveFailed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  }
  // Only a unit file under /etc/systemd/system (a self-made service) can go;
  // the server refuses packaged units as well.
  async function deleteUnit() {
    if (!unit) return;
    const name = unit.name || service;
    const ok = await confirm(t("serviceDelete.confirm", { name, path: unit.path }), { title: t("serviceDelete.title", { name }), confirmLabel: t("serviceDelete.action"), destructive: true });
    if (!ok) return;
    setBusy(true);
    try {
      const response = await v8Api.call<{ success: boolean; result: UnitResult }>("DELETE", `${base(hostId, service)}/unit`);
      if (!response.success) throw responseError(response, t);
      toast(t("serviceDelete.done", { name }), response.result.backup ? t("serviceDelete.kept", { backup: response.result.backup }) : undefined);
      onSaved();
      onClose();
    } catch (reason) {
      toast(t("serviceDelete.failed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  }
  async function saveFile() {
    setBusy(true);
    setResult(null);
    try {
      const response = await v8Api.call<{ success: boolean; result: UnitResult; trial?: TrialRecord | null }>("PUT", `${base(hostId, service)}/unit`, { content, start, trial: trialPayload(trial, start) });
      if (!response.success) throw responseError(response, t);
      setResult(response.result);
      toast(t("servicesUnit.unitSaved"), trialLine(response.trial, trial.minutes) || undefined);
      onSaved();
      void load();
    } catch (reason) {
      toast(t("servicesUnit.saveFailed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      {confirmDialog}
      <DialogContent className="max-w-3xl grid-cols-[minmax(0,1fr)] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="font-mono">{unit?.name || service}</DialogTitle>
          <DialogDescription>{unit ? <span className="font-mono">{unit.path || t("servicesUnit.noUnitFile")}</span> : t("servicesUnit.readingTheUnit")}</DialogDescription>
        </DialogHeader>
        {error ? <p className="text-sm text-destructive">{error}</p> : !unit ? <LoadingState className="py-8" /> : (
          <div className="space-y-3">
            <TabBar>
              {([["policy", t("servicesUnit.restartAndLimits")], ["file", t("servicesUnit.unitFile")], ["deps", t("servicesUnit.dependencies")]] as const).map(([value, label]) => (
                <TabBarItem key={value} active={tab === value} onClick={() => setTab(value)}>{label}</TabBarItem>
              ))}
            </TabBar>
            {tab === "policy" && (
              <div className="space-y-3">
                <p className="text-xs text-muted-foreground">{t("servicesUnit.inEffectRestartDelay", { r: unit.restart || "no", s: unit.restartSec || "—", m: unit.memoryMax || t("servicesUnit.unlimited"), c: unit.cpuQuota || t("servicesUnit.unlimited"), p: "50-server-panel.conf" })}</p>
                <div className="grid gap-3 sm:grid-cols-2">
                  <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("servicesUnit.restartAutomatically")}</span>
                    <Select className={`w-auto ${field}`} value={policy.restart} onChange={(event) => setPolicy({ ...policy, restart: event.target.value })}>
                      <option value="">{t("servicesUnit.asInTheUnit")}</option>
                      <option value="on-failure">{t("servicesUnit.onFailureRecommended")}</option>
                      <option value="always">{t("servicesUnit.always")}</option>
                      <option value="on-abnormal">{t("servicesUnit.onAbnormalExit")}</option>
                      <option value="no">{t("servicesUnit.never")}</option>
                    </Select>
                  </label>
                  <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("servicesUnit.restartDelay")}</span><Input className={`w-auto ${field}`} value={policy.restartSec} placeholder="5s" onChange={(event) => setPolicy({ ...policy, restartSec: event.target.value })} /></label>
                  <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("servicesUnit.memoryLimit")}</span><Input className={`w-auto ${field}`} value={policy.memoryMax} placeholder="512M / 2G / 50%" onChange={(event) => setPolicy({ ...policy, memoryMax: event.target.value })} /></label>
                  <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("servicesUnit.cpuLimit")}</span><Input className={`w-auto ${field}`} value={policy.cpuQuota} placeholder={t("servicesUnit.n50HalfACore")} onChange={(event) => setPolicy({ ...policy, cpuQuota: event.target.value })} /></label>
                </div>
                <label className="flex items-center gap-2 text-sm"><Checkbox checked={restartNow} onChange={(event) => setRestartNow(event.target.checked)} />{t("servicesUnit.restartTheServiceAfter")}</label>
                <div className="flex justify-end"><Button disabled={busy} onClick={() => void savePolicy()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("servicesUnit.savePolicy")}</Button></div>
              </div>
            )}
            {tab === "file" && (
              <div className="space-y-2">
                <p className="text-xs text-muted-foreground">{unit.override ? t("servicesUnit.thisUnitLivesIn") : t("servicesUnit.thisUnitComesFrom")} {t("servicesUnit.systemdAnalyzeChecksIt")}</p>
                <Textarea className="min-h-[320px] w-full rounded-lg border bg-background p-3 font-mono text-xs" spellCheck={false} value={content} onChange={(event) => setContent(event.target.value)} />
                <label className="flex items-center gap-2 text-sm"><Checkbox checked={start} onChange={(event) => setStart(event.target.checked)} />{t("servicesUnit.enableAtBootAnd")}</label>
                <TrialOption value={trial} onChange={setTrial} takesEffect={start} />
                <div className="flex justify-end gap-2">
                  {unit.override && unit.exists && <Button variant="destructive" className="mr-auto" disabled={busy} onClick={() => void deleteUnit()}>{t("serviceDelete.action")}</Button>}
                  <Button variant="outline" disabled={busy} onClick={() => setContent(mainUnitText(unit.content))}>{t("servicesUnit.revert")}</Button>
                  <Button disabled={busy || !content.includes("[Service]")} onClick={() => void saveFile()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("servicesUnit.checkAndSave")}</Button>
                </div>
              </div>
            )}
            {tab === "deps" && (
              <div className="space-y-2 text-sm">
                {DEPENDENCIES.filter((item) => unit.dependencies[item.key]?.length).map((item) => (
                  <div key={item.key}><p className="text-xs text-muted-foreground">{tx(item.zh, item.en)}</p><div className="mt-1 flex flex-wrap gap-1">{unit.dependencies[item.key].map((name) => <Badge key={name} variant="outline" className="font-mono">{name}</Badge>)}</div></div>
                ))}
                {!DEPENDENCIES.some((item) => unit.dependencies[item.key]?.length) && <p className="text-muted-foreground">{t("servicesUnit.noDependenciesDeclared")}</p>}
                {unit.dropIns.length > 0 && <div><p className="text-xs text-muted-foreground">{t("servicesUnit.dropIns")}</p>{unit.dropIns.map((path) => <p key={path} className="font-mono text-xs">{path}</p>)}</div>}
              </div>
            )}
            <ResultNote result={result} />
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

/** A new systemd service from a template. */
export function NewServiceDialog({ hostId, onClose, onSaved, initial }: { hostId: string; onClose: () => void; onSaved: () => void; initial?: { name?: string; command?: string; directory?: string; user?: string; description?: string } }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [name, setName] = useState(initial?.name || "");
  const [kind, setKind] = useState<Template>("command");
  const [values, setValues] = useState({ description: initial?.description || "", command: initial?.command || "", directory: initial?.directory || "", user: initial?.user || "" });
  const [content, setContent] = useState(() => unitTemplate("command", { description: initial?.description || "", command: initial?.command || "", directory: initial?.directory || "", user: initial?.user || "" }));
  const [edited, setEdited] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<UnitResult | null>(null);
  useEffect(() => { if (!edited) setContent(unitTemplate(kind, values)); }, [kind, values, edited]);
  const validName = /^[A-Za-z0-9@._:-]{1,100}$/.test(name) && !name.startsWith(".");
  async function create() {
    setBusy(true);
    try {
      const response = await v8Api.call<{ success: boolean; result: UnitResult }>("PUT", `${base(hostId, name)}/unit`, { content, start: true });
      if (!response.success) throw responseError(response, t);
      setResult(response.result);
      toast(response.result.state === "active" ? t("servicesUnit.serviceCreatedAndStarted") : t("servicesUnit.serviceCreatedButNot"));
      onSaved();
    } catch (reason) {
      toast(t("servicesUnit.couldNotCreate"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  }
  const templates: Array<[Template, string]> = [["command", t("servicesUnit.commandBinary")], ["node", "Node.js"], ["python", "Python"], ["java", "Java (jar)"]];
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-2xl grid-cols-[minmax(0,1fr)] overflow-y-auto">
        <DialogHeader><DialogTitle>{t("servicesUnit.newService")}</DialogTitle><DialogDescription>{t("servicesUnit.writesASystemdUnit")}</DialogDescription></DialogHeader>
        <div className="space-y-3">
          <div className="grid gap-2 sm:grid-cols-2">
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("servicesUnit.name")}</span><Input className={`w-auto ${cn(field, "font-mono")}`} value={name} placeholder="my-app" onChange={(event) => setName(event.target.value.trim())} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("servicesUnit.kind")}</span><Select className={`w-auto ${field}`} value={kind} onChange={(event) => setKind(event.target.value as Template)}>{templates.map(([value, label]) => <option key={value} value={value}>{label}</option>)}</Select></label>
            <label className="space-y-1 text-sm sm:col-span-2"><span className="text-muted-foreground">{t("servicesUnit.command")}</span><Input className={`w-auto ${cn(field, "font-mono")}`} value={values.command} placeholder={unitTemplate(kind, { ...values, command: "" }).match(/ExecStart=(.*)/)?.[1]} onChange={(event) => setValues({ ...values, command: event.target.value })} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("servicesUnit.workingDirectory")}</span><Input className={`w-auto ${cn(field, "font-mono")}`} value={values.directory} placeholder="/opt/app" onChange={(event) => setValues({ ...values, directory: event.target.value })} /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("servicesUnit.runAsOptional")}</span><Input className={`w-auto ${cn(field, "font-mono")}`} value={values.user} placeholder="www" onChange={(event) => setValues({ ...values, user: event.target.value })} /></label>
            <label className="space-y-1 text-sm sm:col-span-2"><span className="text-muted-foreground">{t("servicesUnit.description")}</span><Input className={`w-auto ${field}`} value={values.description} onChange={(event) => setValues({ ...values, description: event.target.value })} /></label>
          </div>
          <Textarea className="min-h-[220px] w-full rounded-lg border bg-background p-3 font-mono text-xs" spellCheck={false} value={content} onChange={(event) => { setContent(event.target.value); setEdited(true); }} />
          {edited && <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setEdited(false)}>{t("servicesUnit.regenerateFromTheOptions")}</PlainButton>}
          <ResultNote result={result} />
          <div className="flex justify-end gap-2">
            <Button variant="outline" disabled={busy} onClick={onClose}>{t("common.close")}</Button>
            <Button disabled={busy || !validName || !content.includes("ExecStart=")} onClick={() => void create()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{t("servicesUnit.createAndStart")}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

type HostRow = { id: string; name?: string; address?: string; os?: string };
type BatchState = Record<string, { status: "running" | "ok" | "failed"; message?: string }>;

/** Start, stop or restart one service on several hosts. */
export function BatchServiceDialog({ hosts, service, onClose }: { hosts: HostRow[]; service: string; onClose: () => void }) {
  const { t } = useI18n();
  const linux = hosts.filter((host) => !/windows/i.test(host.os || ""));
  const [name, setName] = useState(service);
  const [chosen, setChosen] = useState<string[]>([]);
  const [action, setAction] = useState<"restart" | "start" | "stop" | "reload">("restart");
  const [state, setState] = useState<BatchState>({});
  const running = Object.values(state).some((item) => item.status === "running");
  async function run() {
    const next: BatchState = Object.fromEntries(chosen.map((id) => [id, { status: "running" as const }]));
    setState(next);
    // Two at a time: quick, and a broken unit does not take every host down at once.
    const queue = [...chosen];
    const worker = async () => {
      for (let id = queue.shift(); id; id = queue.shift()) {
        try {
          const response = await v8Api.serviceAction(id, name, { hostId: id, serviceName: name, action, confirm: true });
          if (response.success !== true) throw responseError(response, t);
          setState((current) => ({ ...current, [id]: { status: "ok" } }));
        } catch (reason) {
          setState((current) => ({ ...current, [id]: { status: "failed", message: errorMessage(reason, t) } }));
        }
      }
    };
    await Promise.all([worker(), worker()]);
  }
  const labels = { restart: t("servicesUnit.restart"), start: t("servicesUnit.start"), stop: t("servicesUnit.stop"), reload: t("servicesUnit.reload") };
  return (
    <Dialog open onOpenChange={(open) => !open && !running && onClose()}>
      <DialogContent className="max-w-lg grid-cols-[minmax(0,1fr)] overflow-y-auto">
        <DialogHeader><DialogTitle>{t("servicesUnit.actOnManyHosts")}</DialogTitle><DialogDescription>{t("servicesUnit.runOneActionOn")}</DialogDescription></DialogHeader>
        <div className="space-y-3">
          <div className="flex gap-2">
            <Input className={`w-auto ${cn(field, "font-mono")}`} value={name} onChange={(event) => setName(event.target.value.trim())} aria-label={t("servicesUnit.service")} />
            <Select className={`w-auto ${cn(field, "w-40")}`} value={action} onChange={(event) => setAction(event.target.value as typeof action)}>{(Object.keys(labels) as Array<keyof typeof labels>).map((key) => <option key={key} value={key}>{labels[key]}</option>)}</Select>
          </div>
          <div className="max-h-64 space-y-1 overflow-y-auto rounded-lg border p-2">
            <label className="flex items-center gap-2 border-b pb-1 text-xs text-muted-foreground"><Checkbox checked={chosen.length === linux.length && linux.length > 0} onChange={(event) => setChosen(event.target.checked ? linux.map((host) => host.id) : [])} />{t("servicesUnit.allLinuxHosts")}</label>
            {linux.map((host) => {
              const item = state[host.id];
              return (
                <label key={host.id} className="flex items-center gap-2 text-sm">
                  <Checkbox checked={chosen.includes(host.id)} disabled={running} onChange={() => setChosen((current) => (current.includes(host.id) ? current.filter((id) => id !== host.id) : [...current, host.id]))} />
                  <span className="min-w-0 flex-1 truncate">{host.name || host.address}</span>
                  {item?.status === "running" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                  {item?.status === "ok" && <CheckCircle2 className="h-3.5 w-3.5 text-success" />}
                  {item?.status === "failed" && <span className="flex min-w-0 items-center gap-1 text-xs text-destructive" title={item.message}><XCircle className="h-3.5 w-3.5 shrink-0" /><span className="truncate">{item.message}</span></span>}
                </label>
              );
            })}
          </div>
          <div className="flex justify-end gap-2">
            <Button variant="outline" disabled={running} onClick={onClose}>{t("common.close")}</Button>
            <Button variant={action === "stop" ? "destructive" : "default"} disabled={running || !chosen.length || !name} onClick={() => void run()}>{running && <Loader2 className="h-4 w-4 animate-spin" />}{t("servicesUnit.onHosts", { n: chosen.length, a: labels[action] })}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

/** How a log line looks: errors red, warnings amber. */
export function logLineClass(line: string) {
  if (/\b(error|err|fail(ed|ure)?|fatal|panic|critical|denied|refused|segfault|killed)\b/i.test(line)) return "text-destructive";
  if (/\b(warn(ing)?|deprecated|timeout|timed out|retry(ing)?)\b/i.test(line)) return "text-warning";
  return "";
}
