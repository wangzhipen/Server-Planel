// Single checks of a host (internal/web/host_watch.go): a service, process
// or container that must run, a script's number, a log keyword.
import { useEffect, useState } from "react";
import { Loader2, Pencil, Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { formatTimestamp } from "@/lib/formatters";
import { type HostOption, inputClass } from "@/pages/alerts/shared";
import "@/i18n/pages/watches";

type Kind = "service" | "process" | "container" | "script" | "log";
export type Watch = { id?: string; hostId: string; name: string; kind: Kind; target: string; pattern?: string; regex?: boolean; operator?: string; threshold: number; minutes: number; level: string; enabled: boolean };
type Reading = { value: number; error?: string; sample?: string };
type View = Watch & { id: string; state: "ok" | "bad" | "firing" | "unknown"; last?: Reading; lastAt?: string };

const kinds: Kind[] = ["service", "process", "container", "script", "log"];
const call = <T,>(body: object) => v8Api.call<T & { watches: View[] }>("POST", "/api/v8/alert-center/watches", body);

const blank = (hostId: string): Watch => ({ hostId, name: "", kind: "service", target: "", pattern: "", regex: false, operator: ">", threshold: 0, minutes: 3, level: "warning", enabled: true });

export function WatchesCard({ hosts, hostName }: { hosts: (HostOption & { os?: string })[]; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [items, setItems] = useState<View[] | null>(null);
  const [draft, setDraft] = useState<Watch>();
  const [busy, setBusy] = useState("");
  const [tested, setTested] = useState<{ state: string; reading: Reading } | null>(null);

  useEffect(() => {
    call({ action: "list" }).then((result) => setItems(result.watches)).catch(() => setItems([]));
    const timer = window.setInterval(() => call({ action: "list" }).then((result) => setItems(result.watches)).catch(() => undefined), 30000);
    return () => window.clearInterval(timer);
  }, []);

  const windows = (hostId: string) => /windows/i.test(hosts.find((host) => host.id === hostId)?.os || "");

  function readingText(item: Watch, reading?: Reading) {
    if (!reading) return "";
    if (reading.error) return reading.error;
    if (item.kind === "service" || item.kind === "container") return reading.value >= 1 ? t("watches.running") : t("watches.stopped");
    if (item.kind === "process") return t("watches.processes", { n: reading.value });
    if (item.kind === "log") return t("watches.matches", { n: reading.value }) + (reading.sample ? ` · ${t("watches.sample", { line: reading.sample })}` : "");
    return t("watches.value", { v: reading.value });
  }

  async function run(kind: string, body: object, after?: (result: { watches: View[]; reading?: Reading; state?: string }) => void) {
    setBusy(kind);
    try {
      const result = await call<{ reading?: Reading; state?: string }>(body);
      setItems(result.watches);
      after?.(result);
    } catch (error) {
      toast(t("watches.failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  const save = (watch: Watch) => run("save", { action: "save", watch }, () => { setDraft(undefined); toast(t("watches.saved"), watch.name); });
  const badge = (state: View["state"]) => <Badge variant={state === "firing" ? "danger" : state === "bad" ? "warning" : state === "ok" ? "success" : "secondary"}>{t(`watches.state_${state}`)}</Badge>;
  const valid = draft && draft.name.trim() && draft.hostId && draft.target.trim() && (draft.kind !== "log" || (draft.pattern || "").trim());

  return <Card>
    {confirmDialog}
    <CardHeader className="flex flex-col gap-3 md:flex-row md:items-start md:justify-between">
      <div className="min-w-0 flex-1"><CardTitle>{t("watches.title")}</CardTitle><CardDescription>{t("watches.description")}</CardDescription></div>
      <Button disabled={!hosts.length} onClick={() => { setTested(null); setDraft(blank(hosts[0]?.id || "")); }}><Plus className="h-4 w-4" />{t("watches.add")}</Button>
    </CardHeader>
    <CardContent>
      {items === null ? <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" /> : items.length === 0 ? <p className="text-sm text-muted-foreground">{t("watches.empty")}</p> : <ul className="divide-y rounded-xl border">
        {items.map((item) => <li key={item.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 text-sm">
          <div className="min-w-0 flex-1 basis-72">
            <div className="flex flex-wrap items-center gap-2">{item.enabled ? badge(item.state) : <Badge variant="secondary">{t("watches.disabled")}</Badge>}<span className="font-medium">{item.name}</span><span className="text-xs text-muted-foreground">{hostName(item.hostId)} · {t(`watches.kind_${item.kind}`)}</span></div>
            <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground" title={item.target}>{item.kind === "log" ? `${item.target} · ${item.pattern}` : item.kind === "script" ? item.target.split("\n")[0] : item.target}</p>
            {item.last && <p className="truncate text-xs text-muted-foreground" title={readingText(item, item.last)}>{readingText(item, item.last)}{item.lastAt ? ` · ${formatTimestamp(item.lastAt)}` : ""}</p>}
          </div>
          <div className="flex gap-1">
            <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => void save({ ...item, enabled: !item.enabled })}>{item.enabled ? t("watches.disabled") : t("watches.enabled")}</Button>
            <Button size="sm" variant="ghost" onClick={() => { setTested(null); setDraft({ ...item }); }}><Pencil className="h-3.5 w-3.5" />{t("watches.edit")}</Button>
            <Button size="sm" variant="ghost" className="text-destructive" aria-label={t("watches.remove")} disabled={Boolean(busy)} onClick={async () => { if (await confirm(t("watches.removeAsk", { name: item.name }), { destructive: true, confirmLabel: t("watches.remove") })) void run("delete", { action: "delete", id: item.id }); }}><Trash2 className="h-3.5 w-3.5" /></Button>
          </div>
        </li>)}
      </ul>}
    </CardContent>
    <Dialog open={Boolean(draft)} onOpenChange={(open) => { if (!open && !busy) setDraft(undefined); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader><DialogTitle>{draft?.id ? t("watches.edit") : t("watches.create")}</DialogTitle></DialogHeader>
        {draft && <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{t("watches.name")}</span><Input className={inputClass} value={draft.name} maxLength={80} onChange={(event) => setDraft({ ...draft, name: event.target.value })} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{t("watches.host")}</span><Select className={inputClass} value={draft.hostId} disabled={Boolean(draft.id)} onChange={(event) => setDraft({ ...draft, hostId: event.target.value })}>{hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</Select></label>
          <label className="space-y-1"><span className="text-muted-foreground">{t("watches.kind")}</span><Select className={inputClass} value={draft.kind} onChange={(event) => { setTested(null); setDraft({ ...draft, kind: event.target.value as Kind, threshold: event.target.value === "log" ? 1 : 0, minutes: event.target.value === "log" ? 5 : 3 }); }}>{kinds.filter((kind) => !windows(draft.hostId) || kind === "service" || kind === "process").map((kind) => <option key={kind} value={kind}>{t(`watches.kind_${kind}`)}</option>)}</Select></label>
          {windows(draft.hostId) && <p className="text-xs text-muted-foreground sm:col-span-2">{t("watches.windowsHint")}</p>}
          <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{t(`watches.target_${draft.kind}`)}</span>
            {draft.kind === "script" ? <Textarea rows={4} spellCheck={false} className="w-full rounded-lg border bg-background p-2 font-mono text-xs" value={draft.target} onChange={(event) => setDraft({ ...draft, target: event.target.value })} /> : <Input className={`${inputClass} font-mono`} value={draft.target} placeholder={draft.kind === "log" ? "/var/log/nginx/error.log" : draft.kind === "service" ? "nginx" : draft.kind === "process" ? "php-fpm" : "mysql"} onChange={(event) => setDraft({ ...draft, target: event.target.value })} />}
          </label>
          {draft.kind === "script" && <>
            <p className="text-xs text-muted-foreground sm:col-span-2">{t("watches.scriptHint")}</p>
            <label className="space-y-1"><span className="text-muted-foreground">{t("watches.operator")}</span><Select className={inputClass} value={draft.operator} onChange={(event) => setDraft({ ...draft, operator: event.target.value })}>{[">", ">=", "<", "<=", "==", "!="].map((value) => <option key={value} value={value}>{value}</option>)}</Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("watches.threshold")}</span><Input type="number" className={inputClass} value={draft.threshold} onChange={(event) => setDraft({ ...draft, threshold: Number(event.target.value) })} /></label>
          </>}
          {draft.kind === "log" && <>
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{t("watches.pattern")}</span><Input className={`${inputClass} font-mono`} value={draft.pattern} placeholder="error" onChange={(event) => setDraft({ ...draft, pattern: event.target.value })} /></label>
            <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={Boolean(draft.regex)} onChange={(event) => setDraft({ ...draft, regex: event.target.checked })} />{t("watches.regex")}</label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("watches.count")}</span><Input type="number" min={1} className={inputClass} value={draft.threshold} onChange={(event) => setDraft({ ...draft, threshold: Number(event.target.value) })} /></label>
            <p className="text-xs text-muted-foreground sm:col-span-2">{t("watches.logHint")}</p>
          </>}
          <label className="space-y-1"><span className="text-muted-foreground">{draft.kind === "log" ? t("watches.window") : t("watches.minutes")}</span><Input type="number" min={1} max={1440} className={inputClass} value={draft.minutes} onChange={(event) => setDraft({ ...draft, minutes: Number(event.target.value) })} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{t("watches.level")}</span><Select className={inputClass} value={draft.level} onChange={(event) => setDraft({ ...draft, level: event.target.value })}><option value="warning">{t("watches.warning")}</option><option value="critical">{t("watches.critical")}</option></Select></label>
          {tested && <p className={`rounded-lg p-2 text-xs sm:col-span-2 ${tested.state === "bad" ? "bg-warning/10" : "bg-success/10"}`}>{tested.state === "bad" ? t("watches.tested_bad") : t("watches.tested_ok")} · {readingText(draft, tested.reading)}</p>}
        </DialogBody>}
        <DialogFooter>
          <Button variant="outline" disabled={!valid || Boolean(busy)} onClick={() => draft && void run("test", { action: "test", watch: draft }, (result) => setTested({ state: result.state || "ok", reading: result.reading || { value: 0 } }))}>{busy === "test" && <Loader2 className="h-4 w-4 animate-spin" />}{busy === "test" ? t("watches.testing") : t("watches.test")}</Button>
          <Button variant="outline" disabled={Boolean(busy)} onClick={() => setDraft(undefined)}>{t("watches.cancel")}</Button>
          <Button disabled={!valid || Boolean(busy)} onClick={() => draft && void save(draft)}>{busy === "save" && <Loader2 className="h-4 w-4 animate-spin" />}{t("watches.save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </Card>;
}
