import { useEffect, useMemo, useState } from "react";
import { BookMarked, Layers, ListTree, Loader2, Play, Save, Trash2 } from "lucide-react";
import { appPath } from "@/app/routes";
import { v8Api } from "@/api/v8";
import { hostGroupApi, type HostTag } from "@/api/account";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import "@/i18n/pages/inspection-fixes";
import { useI18n } from "@/i18n";
import { groupResults, missingParams, placeholders, renderCommand, waveCount } from "@/lib/batch-jobs";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useConfirm } from "@/components/confirm-dialog";
import "@/i18n/pages/batch-exec-dialog";

type HostRow = { id: string; name?: string; address?: string; enabled?: boolean; os?: string };
type BatchResult = { hostId: string; hostName: string; state: "queued" | "running" | "success" | "failed" | "cancelled"; exitCode: number; output?: string; error?: string; durationMs: number };
type Batch = { id: string; command: string; root?: boolean; done: boolean; cancelled?: boolean; results: BatchResult[]; script?: string; wave?: number; waves?: number; paused?: boolean; pauseReason?: "canary" | "failures"; failurePercent?: number };
type ScriptParam = { name: string; label?: string; default?: string };
type Script = { id: string; name: string; description?: string; body: string; params: ScriptParam[]; hostTags?: string[] };

const select = "h-8 rounded-md border bg-background px-2 text-sm";
const input = "h-8 w-full rounded-md border bg-background px-2 text-sm";

/** BatchExecDialog: one command or library script on several hosts, eight at a time, optionally in waves. */
const maxCommandBytes = 8000;

export function BatchExecDialog({ open, onOpenChange, hosts, initialHostId }: { open: boolean; onOpenChange: (open: boolean) => void; hosts: HostRow[]; initialHostId?: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [selected, setSelected] = useState<string[]>(initialHostId ? [initialHostId] : []);
  const [command, setCommand] = useState("");
  const commandBytes = new TextEncoder().encode(command.trim()).length;
  const [timeout, setTimeoutSeconds] = useState(120);
  const [approved, setApproved] = useState(false);
  const [asRoot, setAsRoot] = useState(false);
  const [waveSize, setWaveSize] = useState(0);
  const [canary, setCanary] = useState(false);
  const [failurePercent, setFailurePercent] = useState(0);
  const [values, setValues] = useState<Record<string, string>>({});
  const [scripts, setScripts] = useState<Script[] | null>(null);
  const [scriptId, setScriptId] = useState("");
  const [saving, setSaving] = useState<{ name: string; description: string; hostTags: string[] } | null>(null);
  const [tags, setTags] = useState<HostTag[] | null>(null);
  const [batch, setBatch] = useState<Batch | null>(null);
  const [expanded, setExpanded] = useState<string>("");
  const [view, setView] = useState<"hosts" | "compare">("hosts");
  const [busy, setBusy] = useState(false);
  const usable = hosts.filter((host) => host.enabled !== false);
  const script = scripts?.find((item) => item.id === scriptId);
  const names = useMemo(() => placeholders(command), [command]);
  const missing = missingParams(command, values);
  const waves = waveCount(selected.length, waveSize);

  useEffect(() => {
    if (!open || scripts) return;
    v8Api.call<{ scripts: Script[] }>("GET", "/api/v8/batch-scripts").then((response) => setScripts(response.scripts || [])).catch(() => setScripts([]));
  }, [open, scripts]);

  // Tags limit where the terminal's snippet bar offers a script.
  useEffect(() => {
    if (!saving || tags) return;
    hostGroupApi.list().then((response) => setTags(response.tags || [])).catch(() => setTags([]));
  }, [saving, tags]);

  useEffect(() => {
    if (!batch || batch.done) return;
    const timer = window.setInterval(() => {
      v8Api.call<{ batch: Batch }>("GET", `/api/v8/batch-exec/${batch.id}`).then((response) => setBatch(response.batch)).catch(() => undefined);
    }, 1000);
    return () => window.clearInterval(timer);
  }, [batch]);

  function pickScript(id: string) {
    setScriptId(id);
    setSaving(null);
    const next = scripts?.find((item) => item.id === id);
    if (!next) return;
    setCommand(next.body);
    setValues(Object.fromEntries(next.params.map((param) => [param.name, param.default || ""])));
    setApproved(false);
  }

  async function saveScript(name: string, description: string, hostTags: string[]) {
    try {
      const params = names.map((param) => script?.params.find((item) => item.name === param) || { name: param, default: values[param] || "" });
      const response = await v8Api.call<{ script: Script }>("PUT", "/api/v8/batch-scripts", { id: saving ? "" : scriptId, name, description, body: command.trim(), params, hostTags });
      setScripts((current) => [...(current || []).filter((item) => item.id !== response.script.id), response.script].sort((a, b) => a.name.localeCompare(b.name)));
      setScriptId(response.script.id);
      setSaving(null);
      toast(t("batchExecDialog.scriptSaved"));
    } catch (failure) {
      toast(t("core.operationFailed"), errorMessage(failure, t));
    }
  }

  async function deleteScript() {
    if (!script || !(await confirm(t("batchExecDialog.theSavedScriptIs", { name: script.name }), { title: t("batchExecDialog.deleteTheScript"), confirmLabel: t("batchExecDialog.delete"), destructive: true }))) return;
    try {
      await v8Api.call("DELETE", `/api/v8/batch-scripts/${encodeURIComponent(script.id)}`);
      setScripts((current) => (current || []).filter((item) => item.id !== script.id));
      setScriptId("");
    } catch (failure) {
      toast(t("core.operationFailed"), errorMessage(failure, t));
    }
  }

  async function run() {
    setBusy(true);
    try {
      const params = Object.fromEntries(names.map((name) => [name, values[name] || ""]));
      const response = await v8Api.call<{ batch: Batch }>("POST", "/api/v8/batch-exec", { hostIds: selected, command: command.trim(), timeoutSeconds: timeout, asRoot, confirm: true, params, script: script && script.body.trim() === command.trim() ? script.name : "", waveSize: waves > 1 ? waveSize : 0, canary: waves > 1 && canary, failurePercent: waves > 1 ? failurePercent : 0 });
      setBatch(response.batch);
      setApproved(false);
      setExpanded("");
    } catch (failure) {
      toast(t("batchExecDialog.runFailed"), errorMessage(failure, t));
    } finally {
      setBusy(false);
    }
  }

  async function resume() {
    if (!batch) return;
    try {
      const response = await v8Api.call<{ batch: Batch }>("POST", `/api/v8/batch-exec/${batch.id}/resume`);
      setBatch(response.batch);
    } catch (failure) {
      toast(t("batchExecDialog.resumeFailed"), errorMessage(failure, t));
    }
  }

  async function stop() {
    if (!batch) return;
    try {
      await v8Api.cancelTask(batch.id);
    } catch (failure) {
      toast(t("batchExecDialog.cancelFailed"), errorMessage(failure, t));
    }
  }

  const ok = batch?.results.filter((item) => item.state === "success").length || 0;
  const bad = batch?.results.filter((item) => item.state === "failed").length || 0;
  const groups = useMemo(() => groupResults(batch?.results || []), [batch]);
  const running = batch !== null && !batch.done;
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {confirmDialog}
      <DialogContent className="max-w-3xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t("batchExecDialog.runOnSeveralHosts")}</DialogTitle>
          <DialogDescription>{t("batchExecDialog.aCommandOrLibrary")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <div className="max-h-40 overflow-y-auto rounded-md border p-2">
            <label className="mb-1 flex items-center gap-2 text-xs font-medium"><Checkbox checked={selected.length === usable.length && usable.length > 0} onChange={(event) => setSelected(event.target.checked ? usable.map((host) => host.id) : [])} />{t("batchExecDialog.all")} ({selected.length}/{usable.length})</label>
            <div className="grid gap-1 sm:grid-cols-2">
              {usable.map((host) => (
                <label key={host.id} className="flex min-w-0 items-center gap-2 text-sm">
                  <Checkbox checked={selected.includes(host.id)} onChange={(event) => setSelected((current) => event.target.checked ? [...current, host.id] : current.filter((id) => id !== host.id))} />
                  <span className="truncate">{host.name || host.address || host.id}</span>
                  {/windows/i.test(host.os || "") && <Badge variant="secondary" className="h-4 text-micro">PowerShell</Badge>}
                </label>
              ))}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <BookMarked className="h-4 w-4 text-muted-foreground" />
            <Select className={cn(select, "min-w-0 flex-1 sm:max-w-xs")} value={scriptId} onChange={(event) => pickScript(event.target.value)} aria-label={t("batchExecDialog.scriptLibrary")}>
              <option value="">{scripts === null ? t("batchExecDialog.loadingTheLibrary") : scripts.length ? t("batchExecDialog.pickFromTheLibrary") : t("batchExecDialog.theLibraryIsEmpty")}</option>
              {scripts?.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
            </Select>
            {script && script.body.trim() !== command.trim() && command.trim() && <Button size="sm" variant="outline" onClick={() => void saveScript(script.name, script.description || "", script.hostTags || [])}><Save className="h-3.5 w-3.5" />{t("batchExecDialog.updateScript")}</Button>}
            <Button size="sm" variant="ghost" disabled={!command.trim()} onClick={() => setSaving({ name: "", description: "", hostTags: [] })}><Save className="h-3.5 w-3.5" />{t("batchExecDialog.saveAsScript")}</Button>
            {script && <Button size="sm" variant="ghost" onClick={() => void deleteScript()} aria-label={t("batchExecDialog.deleteScript")}><Trash2 className="h-3.5 w-3.5" /></Button>}
          </div>
          {script?.description && <p className="text-xs text-muted-foreground">{script.description}</p>}
          {saving && (
            <form className="grid gap-2 rounded-md border p-2 sm:grid-cols-[1fr_2fr_auto]" onSubmit={(event) => { event.preventDefault(); if (saving.name.trim()) void saveScript(saving.name.trim(), saving.description.trim(), saving.hostTags); }}>
              <Input className={`w-auto ${input}`} autoFocus maxLength={120} placeholder={t("batchExecDialog.scriptName")} value={saving.name} onChange={(event) => setSaving({ ...saving, name: event.target.value })} />
              <Input className={`w-auto ${input}`} maxLength={1000} placeholder={t("batchExecDialog.descriptionOptional")} value={saving.description} onChange={(event) => setSaving({ ...saving, description: event.target.value })} />
              {tags && tags.length > 0 && (
                <div className="flex flex-wrap items-center gap-1 text-xs sm:col-span-3">
                  <span className="text-muted-foreground">{t("batchExecDialog.offerInTheTerminal")}</span>
                  {tags.map((tag) => {
                    const on = saving.hostTags.includes(tag.id);
                    return <PlainButton key={tag.id} type="button" aria-pressed={on} className={cn("rounded-full border px-2 py-0.5", on ? "border-primary bg-primary/10 text-primary" : "text-muted-foreground hover:bg-muted")} onClick={() => setSaving({ ...saving, hostTags: on ? saving.hostTags.filter((id) => id !== tag.id) : [...saving.hostTags, tag.id] })}>{tag.name}</PlainButton>;
                  })}
                </div>
              )}
              <div className="flex gap-1"><Button size="sm" type="submit" disabled={!saving.name.trim()}>{t("batchExecDialog.save")}</Button><Button size="sm" type="button" variant="ghost" onClick={() => setSaving(null)}>{t("common.cancel")}</Button></div>
            </form>
          )}

          <Textarea className="min-h-20 w-full rounded-md border bg-background p-2 font-mono text-sm" value={command} onChange={(event) => { setCommand(event.target.value); setApproved(false); }} placeholder={t("batchExecDialog.eGSystemctlRestart")} />
          {commandBytes > maxCommandBytes * 0.75 && (
            <p className={commandBytes > maxCommandBytes ? "text-xs text-destructive" : "text-xs text-muted-foreground"}>
              {t("inspectionFixes.commandBytes", { n: commandBytes, max: maxCommandBytes })}
            </p>
          )}
          {names.length > 0 && (
            <div className="space-y-2 rounded-md border p-2">
              <div className="grid gap-2 sm:grid-cols-2">
                {names.map((name) => {
                  const param = script?.params.find((item) => item.name === name);
                  return (
                    <label key={name} className="space-y-1 text-xs">
                      <span className="text-muted-foreground">{param?.label || name} <code className="text-micro">{`{{${name}}}`}</code></span>
                      <Input className={`w-auto ${cn(input, missing.includes(name) && "border-warning")}`} value={values[name] || ""} maxLength={1000} onChange={(event) => { setValues((current) => ({ ...current, [name]: event.target.value })); setApproved(false); }} />
                    </label>
                  );
                })}
              </div>
              <div className="text-xs text-muted-foreground">{t("batchExecDialog.willRun")}<code className="mt-1 block max-h-24 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/50 p-1.5 font-mono">{renderCommand(command.trim(), values)}</code></div>
            </div>
          )}

          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2 text-sm">{t("batchExecDialog.timeoutPerHost")}<Select className={`w-auto ${select}`} value={timeout} onChange={(event) => setTimeoutSeconds(Number(event.target.value))}><option value={30}>30s</option><option value={120}>2 min</option><option value={600}>10 min</option><option value={1800}>30 min</option></Select></label>
            <label className="flex items-center gap-2 text-sm"><Layers className="h-4 w-4 text-muted-foreground" />{t("batchExecDialog.waves")}<Select className={`w-auto ${select}`} value={waveSize} onChange={(event) => setWaveSize(Number(event.target.value))}><option value={0}>{t("batchExecDialog.allAtOnce")}</option>{[1, 2, 5, 10, 20].map((size) => <option key={size} value={size}>{t("batchExecDialog.perWave", { n: size })}</option>)}</Select></label>
            {waves > 1 && <span className="text-xs text-muted-foreground">{t("batchExecDialog.waves2", { n: waves })}</span>}
            {waves > 1 && <label className="flex items-center gap-2 text-sm" title={t("batchExecDialog.pauseAfterTheFirst")}><Checkbox checked={canary} onChange={(event) => setCanary(event.target.checked)} />{t("batchExecDialog.confirmAfterFirstWave")}</label>}
            {waves > 1 && <label className="flex items-center gap-2 text-sm">{t("batchExecDialog.pauseAtFailureRate")}<Select className={`w-auto ${select}`} value={failurePercent} onChange={(event) => setFailurePercent(Number(event.target.value))}><option value={0}>{t("batchExecDialog.off")}</option>{[10, 25, 50].map((percent) => <option key={percent} value={percent}>≥ {percent}%</option>)}</Select></label>}
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2 text-sm" title={t("batchExecDialog.dedicatedAgentsRunCommands")}><Checkbox checked={asRoot} onChange={(event) => { setAsRoot(event.target.checked); setApproved(false); }} />{t("batchExecDialog.runAsRoot")}</label>
            <label className={`flex items-center gap-2 text-sm ${asRoot ? "text-amber-600 dark:text-amber-400" : ""}`}><Checkbox checked={approved} onChange={(event) => setApproved(event.target.checked)} />{asRoot ? t("batchExecDialog.iConfirmRunningThis", { n: selected.length }) : t("batchExecDialog.iConfirmRunningThis2", { n: selected.length })}</label>
            <Button className="ml-auto" disabled={busy || !approved || !selected.length || !command.trim() || commandBytes > maxCommandBytes || missing.length > 0 || running} title={missing.length ? t("batchExecDialog.fillIn", { names: missing.join(", ") }) : undefined} onClick={() => void run()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{t("batchExecDialog.run")}</Button>
          </div>

          {batch && (
            <div className="space-y-1.5">
              {batch.paused && (
                <div className="flex flex-wrap items-center gap-2 rounded-md border border-warning/50 bg-warning/10 p-2 text-sm">
                  <span className="min-w-0 flex-1">{batch.pauseReason === "failures" ? t("batchExecDialog.theFailureRateReached", { p: batch.failurePercent || 0, bad, done: ok + bad }) : t("batchExecDialog.theFirstWaveIs", { ok, bad })}</span>
                  <Button size="sm" onClick={() => void resume()}><Play className="h-3.5 w-3.5" />{t("batchExecDialog.continue")}</Button>
                  <Button size="sm" variant="outline" onClick={() => void stop()}>{t("batchExecDialog.cancelTheRest")}</Button>
                </div>
              )}
              <div className="flex flex-wrap items-center gap-2">
                <p className="min-w-0 flex-1 text-xs text-muted-foreground">
                  {batch.done ? (batch.cancelled ? t("batchExecDialog.cancelledSucceededFailed", { ok, bad }) : t("batchExecDialog.doneSucceededFailed", { ok, bad })) : t("batchExecDialog.running", { n: ok + bad, total: batch.results.length })}
                  {(batch.waves || 0) > 1 && !batch.done && ` · ${t("batchExecDialog.waveOf", { w: batch.wave || 1, n: batch.waves || 1 })}`}
                </p>
                <div className="flex rounded-md border p-0.5 text-xs">
                  <PlainButton type="button" className={cn("rounded px-2 py-0.5", view === "hosts" && "bg-muted font-medium")} onClick={() => setView("hosts")}>{t("batchExecDialog.byHost")}</PlainButton>
                  <PlainButton type="button" className={cn("inline-flex items-center gap-1 rounded px-2 py-0.5", view === "compare" && "bg-muted font-medium")} onClick={() => setView("compare")}><ListTree className="h-3 w-3" />{t("batchExecDialog.compare")}</PlainButton>
                </div>
                {running && !batch.paused && <Button size="sm" variant="outline" onClick={() => void stop()}>{t("batchExecDialog.cancel")}</Button>}
                <a className="text-xs text-primary hover:underline" href={appPath(`/tasks?task=${encodeURIComponent(batch.id)}`)}>{t("batchExecDialog.openInTaskCenter")}</a>
              </div>
              {view === "hosts" ? (
                <ul className="max-h-80 divide-y overflow-y-auto rounded-md border text-sm">
                  {batch.results.map((item, index) => (
                    <li key={item.hostId || index}>
                      <PlainButton type="button" className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-muted" onClick={() => setExpanded(expanded === item.hostId ? "" : item.hostId)}>
                        {item.state === "running" || (item.state === "queued" && !batch.paused) ? <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" /> : <span className={`h-2 w-2 rounded-full ${item.state === "success" ? "bg-emerald-500" : item.state === "cancelled" || item.state === "queued" ? "bg-muted-foreground" : "bg-destructive"}`} />}
                        <span className="min-w-0 flex-1 truncate">{item.hostName}</span>
                        {(item.state === "success" || item.state === "failed") && <span className="text-xs text-muted-foreground">exit {item.exitCode} · {(item.durationMs / 1000).toFixed(1)}s</span>}
                        {item.state === "queued" && batch.paused && <span className="text-xs text-muted-foreground">{t("batchExecDialog.waiting")}</span>}
                        {item.state === "cancelled" && <span className="text-xs text-muted-foreground">{t("batchExecDialog.cancelled")}</span>}
                      </PlainButton>
                      {expanded === item.hostId && <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all bg-muted/40 px-3 py-2 font-mono text-xs">{item.error ? `${item.error}\n` : ""}{item.output || t("batchExecDialog.noOutput")}</pre>}
                    </li>
                  ))}
                </ul>
              ) : groups.length === 0 ? (
                <p className="rounded-md border p-3 text-sm text-muted-foreground">{t("batchExecDialog.noHostHasFinished")}</p>
              ) : (
                <ul className="max-h-96 space-y-2 overflow-y-auto">
                  {groups.length > 1 && <li className="text-xs text-muted-foreground">{t("batchExecDialog.differentOutcomes", { n: groups.length })}</li>}
                  {groups.map((group) => (
                    <li key={group.key} className={cn("rounded-md border text-sm", group.state === "failed" && "border-destructive/40")}>
                      <div className="flex flex-wrap items-center gap-2 border-b px-3 py-1.5">
                        <span className={`h-2 w-2 rounded-full ${group.state === "success" ? "bg-emerald-500" : "bg-destructive"}`} />
                        <span className="font-medium">{t("batchExecDialog.hosts", { n: group.hosts.length })}</span>
                        <span className="text-xs text-muted-foreground">exit {group.exitCode}</span>
                        <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground" title={group.hosts.map((host) => host.hostName).join(", ")}>{group.hosts.map((host) => host.hostName).join(", ")}</span>
                      </div>
                      <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all bg-muted/40 px-3 py-2 font-mono text-xs">{group.output || t("batchExecDialog.noOutput")}</pre>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
