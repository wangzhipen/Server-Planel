import { EmptyState } from "@/components/ui/states";
import "@/i18n/pages/alert-vmlab";
// Silences: quiet periods for alerts.
import "@/i18n/pages/alert-silence";
import { useMemo, useState } from "react";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8AlertCenterEvents, V8AlertCenterSilence, V8AlertCenterSilences } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { ErrorNotice } from "@/components/error-notice";
import { errorMessage } from "@/errors";
import { useI18n, listSep } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import type { AlertEvent } from "@/pages/alert-remedy";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { type HostOption, inputClass, sourceLabel, sources, type Tx } from "@/pages/alerts/shared";

const weekdays: Array<[number, [string, string]]> = [[1, ["一", "Mon"]], [2, ["二", "Tue"]], [3, ["三", "Wed"]], [4, ["四", "Thu"]], [5, ["五", "Fri"]], [6, ["六", "Sat"]], [0, ["日", "Sun"]]];

function toLocalInput(value?: string) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

type SilenceStatus = "active" | "scheduled" | "expired" | "disabled";

function silenceStatus(silence: V8AlertCenterSilence): SilenceStatus {
  if (!silence.enabled) return "disabled";
  if (silence.active) return "active";
  if (!silence.windows?.length && silence.endsAt) {
    const end = new Date(silence.endsAt).getTime();
    if (!Number.isNaN(end) && end <= Date.now()) return "expired";
  }
  return "scheduled";
}

export function SilencesTab({ tx, refresh, reload, hosts, hostName }: { tx: Tx; refresh: number; reload: () => void; hosts: HostOption[]; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [draft, setDraft] = useState<V8AlertCenterSilence & { mode: "once" | "window" } | undefined>();
  const [saving, setSaving] = useState(false);
  const [statusFilter, setStatusFilter] = useState<"" | SilenceStatus>("");
  const [search, setSearch] = useState("");
  const silences = useV8Query<V8AlertCenterSilences>((signal) => v8Api.call("GET", "/api/v8/alert-center/silences", undefined, { signal }), [refresh], { passSignal: true, dedupKey: "alert-silences" });
  const firing = useV8Query<V8AlertCenterEvents>((signal) => v8Api.call("GET", "/api/v8/alert-center/events?state=firing&limit=200", undefined, { signal }), [refresh], { passSignal: true, dedupKey: "alert-silences-firing-preview", enabled: Boolean(draft) });
  const items = silences.data?.silences || [];
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return items.filter((item) => {
      if (statusFilter && silenceStatus(item) !== statusFilter) return false;
      if (q && !`${item.name} ${item.match || ""}`.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [items, statusFilter, search]);
  const set = (patch: Partial<V8AlertCenterSilence & { mode: "once" | "window" }>) => setDraft((value) => (value ? { ...value, ...patch } : value));

  const previewAffected = useMemo(() => {
    if (!draft) return 0;
    const list = firing.data?.events || [];
    const matchText = (draft.match || "").trim().toLowerCase();
    return list.filter((ev) => {
      if (draft.sources?.length && !draft.sources.includes(ev.source)) return false;
      if (draft.hostIds?.length && (!ev.hostId || !draft.hostIds.includes(ev.hostId))) return false;
      if (matchText && !`${ev.title} ${ev.key}`.toLowerCase().includes(matchText)) return false;
      return true;
    }).length;
  }, [draft, firing.data]);

  const timeInvalid = useMemo(() => {
    if (!draft || draft.mode !== "once") return "";
    if (!draft.endsAt) return t("alertVmLab.k138");
    const end = new Date(draft.endsAt).getTime();
    if (Number.isNaN(end)) return t("alertVmLab.k139");
    if (draft.startsAt) {
      const start = new Date(draft.startsAt).getTime();
      if (!Number.isNaN(start) && end <= start) return t("alertVmLab.k140");
    }
    return "";
  }, [draft, tx]);

  async function save() {
    if (!draft || timeInvalid) return;
    setSaving(true);
    try {
      const { mode, ...silence } = draft;
      const body = mode === "once" ? { ...silence, windows: [], startsAt: silence.startsAt ? new Date(silence.startsAt).toISOString() : undefined, endsAt: silence.endsAt ? new Date(silence.endsAt).toISOString() : undefined } : { ...silence, startsAt: undefined, endsAt: undefined };
      await v8Api.call("POST", "/api/v8/alert-center/silences", body);
      toast(t("alertVmLab.k141"), draft.name);
      setDraft(undefined);
      reload();
    } catch (error) {
      toast(t("alertVmLab.k2"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function toggleEnabled(silence: V8AlertCenterSilence) {
    try {
      await v8Api.call("POST", "/api/v8/alert-center/silences", { ...silence, enabled: !silence.enabled });
      reload();
    } catch (error) {
      toast(t("alertVmLab.k142"), errorMessage(error, t));
    }
  }

  async function remove(silence: V8AlertCenterSilence) {
    if (!await confirm(t("alertVmLab.k143", { name: silence.name }), { destructive: true, confirmLabel: t("alertVmLab.k67") })) return;
    try {
      await v8Api.call("DELETE", `/api/v8/alert-center/silences/${encodeURIComponent(silence.id || "")}`);
      reload();
    } catch (error) {
      toast(t("alertVmLab.k69"), errorMessage(error, t));
    }
  }

  const describe = (silence: V8AlertCenterSilence) => {
    const parts: string[] = [];
    parts.push(silence.sources?.length ? silence.sources.map((item) => sourceLabel(item, tx)).join(listSep()) : t("alertVmLab.k144"));
    parts.push(silence.hostIds?.length ? silence.hostIds.map((id) => hostName(id)).join(listSep()) : t("alertVmLab.k145"));
    if (silence.match) parts.push(t("alertVmLab.k146", { m: silence.match }));
    if (silence.windows?.length) parts.push(silence.windows.map((w) => `${w.days?.length ? w.days.map((d) => { const day = weekdays.find((item) => item[0] === d); return day ? tx(day[1][0], day[1][1]) : String(d); }).join(t("alertVmLab.k147")) : t("alertVmLab.k148")} ${w.start}-${w.end}`).join("; "));
    else parts.push(`${silence.startsAt ? formatTimestamp(silence.startsAt) : t("alertVmLab.k149")} → ${formatTimestamp(silence.endsAt)}`);
    return parts.join(" · ");
  };
  const draftWindows = draft?.windows?.length ? draft.windows : [{ start: "02:00", end: "04:00", days: [] as number[] }];
  const updateWindow = (index: number, patch: Partial<{ start: string; end: string; days?: number[] }>) => {
    const next = draftWindows.map((w, i) => (i === index ? { ...w, ...patch } : w));
    set({ windows: next });
  };
  const addWindow = () => set({ windows: [...draftWindows, { start: "02:00", end: "04:00", days: [] }] });
  const removeWindow = (index: number) => set({ windows: draftWindows.filter((_, i) => i !== index) });

  return <Card>
    {confirmDialog}
    <CardHeader className="space-y-3">
      <div className="flex flex-col gap-3 md:flex-row md:items-start md:justify-between">
        <div className="min-w-0 flex-1"><CardTitle>{t("alertVmLab.k150")}</CardTitle><CardDescription>{t("alertVmLab.k151")}</CardDescription></div>
        <div className="flex shrink-0 gap-2">
          <Button variant="outline" onClick={() => setDraft({ name: "", enabled: true, mode: "window", windows: [{ start: "02:00", end: "04:00", days: [] }] })}><Plus className="h-4 w-4" />{t("alertVmLab.k152")}</Button>
          <Button onClick={() => setDraft({ name: "", enabled: true, mode: "once", endsAt: toLocalInput(new Date(Date.now() + 2 * 3600_000).toISOString()) })}><Plus className="h-4 w-4" />{t("alertVmLab.k153")}</Button>
        </div>
      </div>
      <div className="flex flex-wrap gap-2">
        <Select className={`${inputClass} w-40`} value={statusFilter} onChange={(e) => setStatusFilter(e.target.value as "" | SilenceStatus)} aria-label={t("alertVmLab.k154")}>
          <option value="">{t("alertVmLab.k155")}</option>
          <option value="active">{t("alertVmLab.k156")}</option>
          <option value="scheduled">{t("alertVmLab.k157")}</option>
          <option value="expired">{t("alertVmLab.k158")}</option>
          <option value="disabled">{t("alertVmLab.k159")}</option>
        </Select>
        <Input className={`${inputClass} w-56`} value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t("alertVmLab.k160")} />
      </div>
    </CardHeader>
    <CardContent>
      {silences.error && <div className="mb-3"><ErrorNotice error={silences.error} onRetry={silences.reload} compact /></div>}
      {filtered.length ? <ul className="divide-y rounded-xl border">{filtered.map((silence) => {
        const st = silenceStatus(silence);
        return <li key={silence.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5">
          <div className="min-w-0 flex-1 basis-72"><div className="flex flex-wrap items-center gap-2"><span className="font-medium">{silence.name}</span>{silence.kind === "maintenance" && <Badge variant="secondary">{t("alertVmLab.k161")}</Badge>}{silence.kind === "change" && <Badge variant="secondary">{t("alertVmLab.k162")}</Badge>}{st === "active" ? <Badge variant="warning">{t("alertVmLab.k156")}</Badge> : st === "expired" ? <Badge variant="outline" className="text-muted-foreground">{t("alertVmLab.k158")}</Badge> : st === "disabled" ? <Badge variant="secondary">{t("alertVmLab.k159")}</Badge> : <Badge variant="secondary">{t("alertVmLab.k157")}</Badge>}<Badge variant="secondary">{silence.windows?.length ? t("alertVmLab.k152") : t("alertVmLab.k163")}</Badge></div><p className="mt-0.5 text-xs text-muted-foreground">{describe(silence)}</p></div>
          <div className="flex gap-1">
            <Button size="sm" variant="ghost" onClick={() => void toggleEnabled(silence)}>{silence.enabled ? t("alertVmLab.k164") : t("alertVmLab.k165")}</Button>
            <Button size="sm" variant="ghost" onClick={() => setDraft({ ...silence, mode: silence.windows?.length ? "window" : "once", startsAt: toLocalInput(silence.startsAt), endsAt: toLocalInput(silence.endsAt) })}><Pencil className="h-3.5 w-3.5" />{t("alertVmLab.k166")}</Button>
            <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={t("alertVmLab.k67")} onClick={() => void remove(silence)}><Trash2 className="h-3.5 w-3.5" /></Button>
          </div>
        </li>;
      })}</ul> : !silences.loading && <EmptyState title={t("alertVmLab.k167")} />}
    </CardContent>
    <Dialog open={Boolean(draft)} onOpenChange={(value) => { if (!value && !saving) setDraft(undefined); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader><DialogTitle>{draft?.mode === "window" ? t("alertVmLab.k168") : t("alertVmLab.k153")}</DialogTitle><DialogDescription>{t("alertVmLab.k169")}</DialogDescription></DialogHeader>
        {draft && <DialogBody className="space-y-3 text-sm">
          <label className="block space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k170")}</span><Input className={`w-auto ${inputClass}`} value={draft.name} onChange={(event) => set({ name: event.target.value })} placeholder={draft.mode === "window" ? t("alertVmLab.k171") : t("alertVmLab.k172")} /></label>
          {draft.mode === "once" ? <div className="space-y-2"><div className="grid gap-3 sm:grid-cols-2">
            {/* An empty start means "now"; a bare date field would show the
                browser's mixed-language placeholder instead of saying so. */}
            <div className="space-y-1"><span className="flex items-center justify-between gap-2 text-muted-foreground">{t("alertSilence.start")}{draft.startsAt ? <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => set({ startsAt: "" })}>{t("alertSilence.startNow")}</PlainButton> : null}</span>
              {draft.startsAt ? <Input className={`w-full ${inputClass}`} type="datetime-local" aria-label={t("alertSilence.start")} value={draft.startsAt} onChange={(event) => set({ startsAt: event.target.value })} />
                : <PlainButton type="button" className={`flex w-full items-center justify-between rounded-md border bg-background px-3 text-left ${inputClass}`} onClick={() => set({ startsAt: toLocalInput(new Date().toISOString()) })}><span>{t("alertSilence.now")}</span><span className="text-xs text-primary">{t("alertSilence.pickTime")}</span></PlainButton>}
            </div>
            <label className="space-y-1"><span className="block text-muted-foreground">{t("alertVmLab.k173")}</span><Input className={`w-full ${inputClass}`} type="datetime-local" value={draft.endsAt || ""} onChange={(event) => set({ endsAt: event.target.value })} /></label>
          </div>{timeInvalid && <p className="text-xs text-destructive">{timeInvalid}</p>}</div> : <div className="space-y-2.5">
            {draftWindows.map((win, idx) => (
              <div key={idx} className="space-y-2 rounded-lg border bg-muted/20 p-2.5">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-muted-foreground">{t("alertVmLab.k174", { n: idx + 1 })}</span>
                  {draftWindows.length > 1 && <PlainButton type="button" className="text-xs text-destructive hover:underline" onClick={() => removeWindow(idx)}>{t("alertVmLab.k175")}</PlainButton>}
                </div>
                <div className="flex flex-wrap gap-1.5">{weekdays.map(([day, [zh, en]]) => { const on = (win.days || []).includes(day); return <PlainButton key={day} type="button" className={`h-7 w-9 rounded-md border text-xs ${on ? "border-primary bg-primary/10 text-primary" : ""}`} onClick={() => updateWindow(idx, { days: on ? (win.days || []).filter((d) => d !== day) : [...(win.days || []), day] })}>{tx(zh, en)}</PlainButton>; })}</div>
                <div className="grid gap-2 sm:grid-cols-2">
                  <label className="space-y-1"><span className="text-xs text-muted-foreground">{t("alertVmLab.k176")}</span><Input className={`w-auto ${inputClass}`} type="time" value={win.start} onChange={(event) => updateWindow(idx, { start: event.target.value })} /></label>
                  <label className="space-y-1"><span className="text-xs text-muted-foreground">{t("alertVmLab.k177")}</span><Input className={`w-auto ${inputClass}`} type="time" value={win.end} onChange={(event) => updateWindow(idx, { end: event.target.value })} /></label>
                </div>
              </div>
            ))}
            <div className="flex items-center justify-between">
              <p className="text-xs text-muted-foreground">{t("alertVmLab.k178")}</p>
              <Button type="button" size="sm" variant="outline" onClick={addWindow}><Plus className="h-3.5 w-3.5" />{t("alertVmLab.k179")}</Button>
            </div>
          </div>}
          <div className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k180")}</span><div className="flex flex-wrap gap-3">{sources.map((item) => <label key={item} className="flex items-center gap-1.5"><Checkbox checked={(draft.sources || []).includes(item)} onChange={(event) => set({ sources: event.target.checked ? [...(draft.sources || []), item] : (draft.sources || []).filter((value) => value !== item) })} />{sourceLabel(item, tx)}</label>)}</div></div>
          <div className="space-y-1"><span className="flex items-center justify-between gap-2 text-muted-foreground">{t("alertVmLab.k181")}<span className="text-xs">{(draft.hostIds || []).length ? t("alertSilence.hostsChosen", { n: (draft.hostIds || []).length }) : t("alertSilence.allHosts")}</span></span>
            <div className="grid max-h-40 gap-x-3 gap-y-1.5 overflow-y-auto rounded-md border px-3 py-2 sm:grid-cols-2">{hosts.map((host) => { const on = (draft.hostIds || []).includes(host.id); return <label key={host.id} className="flex min-w-0 items-center gap-1.5"><Checkbox checked={on} onChange={(event) => set({ hostIds: event.target.checked ? [...(draft.hostIds || []), host.id] : (draft.hostIds || []).filter((value) => value !== host.id) })} /><span className="truncate" title={host.name || host.address}>{host.name || host.address}</span></label>; })}
              {!hosts.length && <span className="text-xs text-muted-foreground">{t("alertSilence.noHosts")}</span>}</div>
          </div>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k182")}</span><Input className={`w-auto ${inputClass}`} value={draft.match || ""} onChange={(event) => set({ match: event.target.value })} /></label>
          <p className="rounded-md bg-muted/40 px-3 py-1.5 text-xs text-muted-foreground">{t("alertVmLab.k183", { n: previewAffected })}</p>
          <label className="flex items-center gap-2"><Checkbox checked={draft.enabled} onChange={(event) => set({ enabled: event.target.checked })} />{t("alertVmLab.k13")}</label>
        </DialogBody>}
        <DialogFooter><Button variant="outline" onClick={() => setDraft(undefined)} disabled={saving}>{t("alertVmLab.k184")}</Button><Button onClick={() => void save()} disabled={saving || !draft?.name || Boolean(timeInvalid)}>{t("alertVmLab.k185")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </Card>;
}

/** The hosts whose dependents a firing alert puts at risk: its own, or (for an incident) up to three of its members'. */
export function impactHosts(event: AlertEvent) {
  const ids = event.hostId ? [event.hostId] : (event.members || []).map((member) => member.hostId || "").filter(Boolean);
  return [...new Set(ids)].slice(0, 3);
}
