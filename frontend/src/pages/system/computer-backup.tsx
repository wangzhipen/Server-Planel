// Backups of the panel kept on computers by the desktop client.
import { useCallback, useEffect, useState } from "react";
import { Copy, FolderOpen, KeyRound, Loader2, MonitorDown, RefreshCw, ShieldCheck, Trash2, Undo2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import "@/i18n/pages/computer-backup";
import { isDesktop, quietRefusalSeconds } from "@/lib/desktop";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { text } from "@/pages/system/shared";

interface Drill { ok: boolean; at: string; file: string; message?: string; tables?: number }
export interface ComputerCopy { id: string; computer: string; user: string; name: string; size: number; kept: number; at?: string; problem?: string; stale: boolean; drill?: Drill | null }
interface Local { enabled: boolean; configured: boolean; id: string; dir: string; keep: number; maxGb: number; name: string; at?: string; problem: string; damaged?: string[] | null; checkedAt?: string; filesAt?: string; fetched?: number; fetchTotal?: number; doing: string; drill?: Drill | null; drillSkip: string; files: number; bytes: number; freeBytes?: number }

class Refused extends Error {
  constructor(public seconds: number) { super("refused"); }
}

async function local<T>(action?: string, more?: Record<string, unknown>): Promise<T> {
  const response = await fetch("/__local/panel-copies", action ? { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ action, ...more }) } : { credentials: "same-origin", cache: "no-store" });
  if (response.status === 403) throw new Refused(quietRefusalSeconds(response));
  if (!response.ok) throw new Error((await response.text()).trim() || String(response.status));
  return response.json() as Promise<T>;
}

export function ComputerBackup({ copies, onChanged }: { copies: ComputerCopy[]; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const desktop = isDesktop();
  const [state, setState] = useState<Local | null>(null);
  const [busy, setBusy] = useState("");
  const [code, setCode] = useState<{ text: string; start: boolean } | null>(null);
  const [removing, setRemoving] = useState("");
  const [keep, setKeep] = useState("");
  const [maxGb, setMaxGb] = useState("");
  const show = useCallback((next: Local) => { setState(next); setKeep(String(next.keep || 14)); setMaxGb(String(next.maxGb || 10)); }, []);
  const load = useCallback(() => local<Local>().then(show).catch(() => setState(null)), [show]);
  useEffect(() => { if (desktop) void load(); }, [desktop, load]);
  const doing = state?.doing || "";
  useEffect(() => {
    if (!doing) return;
    const timer = window.setInterval(() => void local<Local>().then((next) => { setState(next); if (!next.doing) onChanged(); }).catch(() => undefined), 3000);
    return () => window.clearInterval(timer);
  }, [doing, onChanged]);

  const problemText = (problem: string) => ({ "signed-out": t("computerBackup.problemSignedOut"), "needs-admin": t("computerBackup.problemAdmin"), "download-stopped": t("computerBackup.problemStopped"), "disk-full": t("computerBackup.problemDisk"), "code-unreadable": t("computerBackup.problemCode"), "no-backups": t("computerBackup.problemEmpty"), removed: t("computerBackup.problemRemoved") }[problem] || problem);
  const skipText = (reason: string) => ({ "no-lab": t("computerBackup.skipLab"), "no-image": t("computerBackup.skipImage"), "no-memory": t("computerBackup.skipMemory"), "no-disk": t("computerBackup.skipDisk") }[reason] || reason);
  const fail = (error: unknown) => toast(error instanceof Refused ? (error.seconds ? t("computerBackup.refusedRecently", { seconds: error.seconds }) : t("computerBackup.refused")) : t("computerBackup.failed", { error: text(error) }));
  const act = (action: string, more?: Record<string, unknown>, done?: () => void) => {
    setBusy(action);
    local<Local>(action, more).then((next) => { setState(next); done?.(); }).catch(fail).finally(() => setBusy(""));
  };
  const turnOn = async () => {
    setBusy("prepare");
    try {
      const prepared = await local<{ cancelled?: boolean; id: string; computer: string; code: string; codeHash: string }>("prepare");
      if (prepared.cancelled) return;
      setBusy("enroll");
      await v8Api.call("POST", "/api/v8/settings/panel-backups/copies/enroll", { id: prepared.id, computer: prepared.computer, codeHash: prepared.codeHash });
      setCode({ text: prepared.code, start: true });
      onChanged();
    } catch (error) {
      fail(error);
    } finally {
      setBusy("");
      void load();
    }
  };
  const reveal = () => {
    setBusy("reveal");
    local<{ code: string }>("reveal").then((answer) => setCode({ text: answer.code, start: false })).catch(fail).finally(() => setBusy(""));
  };
  const remove = (id: string) => {
    setBusy("remove");
    v8Api.call("DELETE", `/api/v8/settings/panel-backups/copies/${encodeURIComponent(id)}`).then(() => { setRemoving(""); onChanged(); }).catch(fail).finally(() => setBusy(""));
  };
  const idle = busy === "" && doing === "";
  const settingsValid = Number(keep) >= 3 && Number(keep) <= 90 && Number(maxGb) >= 1 && Number(maxGb) <= 1024;
  return (
    <section className="space-y-3 rounded-lg border p-3">
      <div className="space-y-1">
        <h3 className="flex items-center gap-2 text-sm font-medium"><MonitorDown className="h-4 w-4" />{t("computerBackup.title")}</h3>
        <p className="text-sm text-muted-foreground">{t("computerBackup.intro")}</p>
      </div>
      {!desktop && <p className="text-sm text-muted-foreground">{t("computerBackup.needClient")}</p>}
      {desktop && state && <div className="space-y-2 text-sm">
        {state.configured && <p className="flex flex-wrap items-center gap-2 font-medium">{t("computerBackup.here")}<Badge variant={state.enabled ? "success" : "secondary"}>{state.enabled ? t("computerBackup.on") : t("computerBackup.off")}</Badge></p>}
        {doing && <p className="flex items-center gap-2 text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{doing === "drill" ? t("computerBackup.drilling") : doing === "check" ? t("computerBackup.checking") : state.fetchTotal ? t("computerBackup.fetching", { done: formatBytes(state.fetched || 0), total: formatBytes(state.fetchTotal) }) : t("computerBackup.working")}</p>}
        {state.configured && <div className="space-y-1 text-muted-foreground">
          <p>{state.at ? t("computerBackup.last", { time: formatTimestamp(state.at) }) : t("computerBackup.noneYet")}</p>
          {state.filesAt && <p>{t("computerBackup.filesLast", { time: formatTimestamp(state.filesAt) })}</p>}
          <p className="break-all">{t("computerBackup.folder", { dir: state.dir })}</p>
          <p>{t("computerBackup.stored", { count: state.files, size: formatBytes(state.bytes), free: formatBytes(state.freeBytes || 0) })}</p>
          {state.problem && !doing && <p className="text-destructive">{state.problem === "removed" ? t("computerBackup.problemRemoved") : t("computerBackup.problem", { reason: problemText(state.problem) })}</p>}
          {(state.damaged || []).length > 0 ? <p className="break-all text-destructive">{t("computerBackup.damaged", { count: state.damaged!.length, names: state.damaged!.join(", ") })}</p>
            : state.checkedAt && <p>{t("computerBackup.checked", { time: formatTimestamp(state.checkedAt) })}</p>}
          {state.drill ? <p className={state.drill.ok ? "" : "break-all text-destructive"}>{state.drill.ok ? t("computerBackup.drillOk", { time: formatTimestamp(state.drill.at), tables: state.drill.tables || 0 }) : t("computerBackup.drillFailed", { time: formatTimestamp(state.drill.at), message: state.drill.message || "" })}</p>
            : !state.drillSkip && <p>{t("computerBackup.drillNever")}</p>}
          {state.drillSkip && <p>{t("computerBackup.drillSkip", { reason: skipText(state.drillSkip) })}</p>}
        </div>}
        {code ? <div className="space-y-2 rounded-lg border border-amber-500/40 bg-amber-500/10 p-3">
          <p className="font-medium">{t("computerBackup.codeTitle")}</p>
          <p>{t("computerBackup.codeText")}</p>
          <div className="flex flex-wrap items-center gap-2">
            <code className="select-all break-all rounded bg-muted px-2 py-1 font-mono text-base">{code.text}</code>
            <Button size="sm" variant="outline" onClick={() => void navigator.clipboard.writeText(code.text).then(() => toast(t("computerBackup.copied"))).catch(() => toast(t("computerBackup.copyFailed")))}><Copy className="h-4 w-4" />{t("computerBackup.copy")}</Button>
          </div>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" disabled={busy !== ""} onClick={() => { if (code.start) act("start", undefined, () => { setCode(null); window.setTimeout(() => void load(), 1500); }); else setCode(null); }}>{code.start ? t("computerBackup.codeSaved") : t("computerBackup.codeDone")}</Button>
            {code.start && <Button size="sm" variant="outline" onClick={() => { setCode(null); if (state.id) remove(state.id); }}>{t("computerBackup.cancel")}</Button>}
          </div>
        </div> : <div className="flex flex-wrap gap-2">
          {!state.enabled && <Button disabled={!idle} onClick={() => void turnOn()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <MonitorDown className="h-4 w-4" />}{state.configured ? t("computerBackup.again") : t("computerBackup.start")}</Button>}
          {state.enabled && <>
            <Button size="sm" variant="outline" disabled={!idle} onClick={() => act("run")}><RefreshCw className="h-4 w-4" />{t("computerBackup.run")}</Button>
            <Button size="sm" variant="outline" disabled={!idle || state.files === 0} onClick={() => act("check")}><ShieldCheck className="h-4 w-4" />{t("computerBackup.check")}</Button>
            <Button size="sm" variant="outline" disabled={!idle || !state.name} onClick={() => act("drill")}><Undo2 className="h-4 w-4" />{t("computerBackup.drill")}</Button>
          </>}
          {state.configured && <>
            <Button size="sm" variant="outline" disabled={busy !== "" || state.files === 0} onClick={() => act("open")}><FolderOpen className="h-4 w-4" />{t("computerBackup.open")}</Button>
            <Button size="sm" variant="outline" disabled={busy !== ""} onClick={reveal}><KeyRound className="h-4 w-4" />{t("computerBackup.reveal")}</Button>
          </>}
          {state.enabled && <Button size="sm" variant="ghost" disabled={!idle} onClick={() => act("stop", undefined, () => remove(state.id))}>{t("computerBackup.stop")}</Button>}
        </div>}
        {busy === "prepare" && <p className="text-muted-foreground">{t("computerBackup.preparing")}</p>}
        {busy === "enroll" && <p className="text-muted-foreground">{t("computerBackup.enrolling")}</p>}
        {state.enabled && !code && <div className="flex flex-wrap items-end gap-3">
          <Field label={t("computerBackup.keep")}><Input className="w-28" type="number" min={3} max={90} value={keep} onChange={(event) => setKeep(event.target.value)} /></Field>
          <Field label={t("computerBackup.maxGb")}><Input className="w-28" type="number" min={1} max={1024} value={maxGb} onChange={(event) => setMaxGb(event.target.value)} /></Field>
          <Button variant="outline" disabled={!idle || !settingsValid || (Number(keep) === state.keep && Number(maxGb) === state.maxGb)} onClick={() => act("settings", { keep: Number(keep), maxGb: Number(maxGb) }, () => toast(t("computerBackup.saved")))}>{t("computerBackup.save")}</Button>
        </div>}
        <p className="text-xs text-muted-foreground">{t("computerBackup.more")}</p>
      </div>}
      {copies.length === 0 ? !state?.configured && <p className="text-sm text-muted-foreground">{t("computerBackup.none")}</p> : <div className="space-y-2">
        <p className="text-sm font-medium">{t("computerBackup.others")}</p>
        {copies.map((item) => <div key={item.id} className="space-y-1 rounded-md border p-2 text-sm">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-medium">{item.computer}</span>
            {item.id === state?.id && <Badge variant="outline">{t("computerBackup.here")}</Badge>}
            <Badge variant={item.stale ? "warning" : item.at ? "success" : "secondary"}>{item.stale ? t("computerBackup.stale") : item.at ? t("computerBackup.fresh") : t("computerBackup.noneYet")}</Badge>
            {removing !== item.id && <Button className="ml-auto" size="sm" variant="ghost" onClick={() => setRemoving(item.id)}><Trash2 className="h-4 w-4" />{t("computerBackup.remove")}</Button>}
          </div>
          <p className="text-muted-foreground">{t("computerBackup.row", { user: item.user, count: item.kept, time: item.at ? formatTimestamp(item.at) : "—" })}</p>
          {item.problem && <p className="text-destructive">{t("computerBackup.problem", { reason: problemText(item.problem) })}</p>}
          {item.drill && <p className={item.drill.ok ? "text-muted-foreground" : "break-all text-destructive"}>{item.drill.ok ? t("computerBackup.drillOk", { time: formatTimestamp(item.drill.at), tables: item.drill.tables || 0 }) : t("computerBackup.drillFailed", { time: formatTimestamp(item.drill.at), message: item.drill.message || "" })}</p>}
          {removing === item.id && <div className="flex flex-wrap items-center gap-2">
            <span>{t("computerBackup.removeAsk", { name: item.computer })}</span>
            <Button size="sm" variant="destructive" disabled={busy !== ""} onClick={() => remove(item.id)}>{t("computerBackup.removeYes")}</Button>
            <Button size="sm" variant="outline" onClick={() => setRemoving("")}>{t("computerBackup.cancel")}</Button>
          </div>}
        </div>)}
      </div>}
    </section>
  );
}
