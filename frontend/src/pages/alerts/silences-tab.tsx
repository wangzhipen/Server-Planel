// Silences: quiet periods for alerts.
import "@/i18n/pages/alert-silence";
import { useState } from "react";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8AlertCenterSilence, V8AlertCenterSilences } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { errorMessage } from "@/errors";
import { useI18n, listSep } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import type { AlertEvent } from "@/pages/alert-remedy";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { type HostOption, inputClass, sourceLabel, sources, type Tx } from "@/pages/alerts/shared";

const weekdays: Array<[number, [string, string]]> = [[1, ["一", "Mon"]], [2, ["二", "Tue"]], [3, ["三", "Wed"]], [4, ["四", "Thu"]], [5, ["五", "Fri"]], [6, ["六", "Sat"]], [0, ["日", "Sun"]]];

function toLocalInput(value?: string) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function SilencesTab({ tx, refresh, reload, hosts, hostName }: { tx: Tx; refresh: number; reload: () => void; hosts: HostOption[]; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [draft, setDraft] = useState<V8AlertCenterSilence & { mode: "once" | "window" } | undefined>();
  const [saving, setSaving] = useState(false);
  const silences = useV8Query<V8AlertCenterSilences>((signal) => v8Api.call("GET", "/api/v8/alert-center/silences", undefined, { signal }), [refresh], { passSignal: true, dedupKey: "alert-silences" });
  const items = silences.data?.silences || [];
  const set = (patch: Partial<V8AlertCenterSilence & { mode: "once" | "window" }>) => setDraft((value) => (value ? { ...value, ...patch } : value));

  async function save() {
    if (!draft) return;
    setSaving(true);
    try {
      const { mode, ...silence } = draft;
      const body = mode === "once" ? { ...silence, windows: [], startsAt: silence.startsAt ? new Date(silence.startsAt).toISOString() : undefined, endsAt: silence.endsAt ? new Date(silence.endsAt).toISOString() : undefined } : { ...silence, startsAt: undefined, endsAt: undefined };
      await v8Api.call("POST", "/api/v8/alert-center/silences", body);
      toast(tx("已保存", "Saved"), draft.name);
      setDraft(undefined);
      reload();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function remove(silence: V8AlertCenterSilence) {
    if (!await confirm(tx("删除「{name}」？之后匹配的告警会正常通知。", "Delete \"{name}\"? Matching alerts will notify again.", { name: silence.name }), { destructive: true, confirmLabel: tx("删除", "Delete") })) return;
    try {
      await v8Api.call("DELETE", `/api/v8/alert-center/silences/${encodeURIComponent(silence.id || "")}`);
      reload();
    } catch (error) {
      toast(tx("删除失败", "Delete failed"), errorMessage(error, t));
    }
  }

  const describe = (silence: V8AlertCenterSilence) => {
    const parts: string[] = [];
    parts.push(silence.sources?.length ? silence.sources.map((item) => sourceLabel(item, tx)).join(listSep()) : tx("所有来源", "all sources"));
    parts.push(silence.hostIds?.length ? silence.hostIds.map((id) => hostName(id)).join(listSep()) : tx("所有主机", "all hosts"));
    if (silence.match) parts.push(tx("包含「{m}」", "containing \"{m}\"", { m: silence.match }));
    if (silence.windows?.length) parts.push(silence.windows.map((w) => `${w.days?.length ? w.days.map((d) => { const day = weekdays.find((item) => item[0] === d); return day ? tx(day[1][0], day[1][1]) : String(d); }).join(tx("", " ")) : tx("每天", "daily")} ${w.start}-${w.end}`).join("; "));
    else parts.push(`${silence.startsAt ? formatTimestamp(silence.startsAt) : tx("现在", "now")} → ${formatTimestamp(silence.endsAt)}`);
    return parts.join(" · ");
  };
  const window0 = draft?.windows?.[0] || { start: "02:00", end: "04:00", days: [] };

  return <Card>
    {confirmDialog}
    <CardHeader className="flex flex-col gap-3 space-y-0 md:flex-row md:items-start md:justify-between">
      <div className="min-w-0 flex-1"><CardTitle>{tx("静默与维护窗口", "Silences & maintenance windows")}</CardTitle><CardDescription>{tx("静默期间告警照常记录，只是不发通知、不触发 AI 分析。维护窗口每周按时生效，适合固定的备份或升级时段。", "Alerts are still recorded while silenced, just not sent or analysed. Maintenance windows repeat weekly, for regular backup or upgrade slots.")}</CardDescription></div>
      <div className="flex shrink-0 gap-2">
        <Button variant="outline" onClick={() => setDraft({ name: "", enabled: true, mode: "window", windows: [{ start: "02:00", end: "04:00", days: [] }] })}><Plus className="h-4 w-4" />{tx("维护窗口", "Window")}</Button>
        <Button onClick={() => setDraft({ name: "", enabled: true, mode: "once", endsAt: toLocalInput(new Date(Date.now() + 2 * 3600_000).toISOString()) })}><Plus className="h-4 w-4" />{tx("临时静默", "Silence")}</Button>
      </div>
    </CardHeader>
    <CardContent>
      {silences.error && <p role="alert" className="mb-3 text-sm text-destructive">{errorMessage(silences.error, t)}</p>}
      {items.length ? <ul className="divide-y rounded-xl border">{items.map((silence) => <li key={silence.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5">
        <div className="min-w-0 flex-1 basis-72"><div className="flex flex-wrap items-center gap-2"><span className="font-medium">{silence.name}</span>{silence.kind === "maintenance" && <Badge variant="secondary">{tx("主机维护", "Maintenance")}</Badge>}{silence.kind === "change" && <Badge variant="secondary">{tx("变更自动静默", "Change window")}</Badge>}{silence.active ? <Badge variant="warning">{tx("生效中", "Active")}</Badge> : <Badge variant="secondary">{silence.enabled ? tx("未在生效时段", "Not active now") : tx("已停用", "Disabled")}</Badge>}<Badge variant="secondary">{silence.windows?.length ? tx("维护窗口", "Window") : tx("临时", "One-off")}</Badge></div><p className="mt-0.5 text-xs text-muted-foreground">{describe(silence)}</p></div>
        <div className="flex gap-1">
          <Button size="sm" variant="ghost" onClick={() => setDraft({ ...silence, mode: silence.windows?.length ? "window" : "once", startsAt: toLocalInput(silence.startsAt), endsAt: toLocalInput(silence.endsAt) })}><Pencil className="h-3.5 w-3.5" />{tx("编辑", "Edit")}</Button>
          <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={tx("删除", "Delete")} onClick={() => void remove(silence)}><Trash2 className="h-3.5 w-3.5" /></Button>
        </div>
      </li>)}</ul> : !silences.loading && <p className="py-10 text-center text-sm text-muted-foreground">{tx("没有静默或维护窗口", "No silences or windows")}</p>}
    </CardContent>
    <Dialog open={Boolean(draft)} onOpenChange={(value) => { if (!value && !saving) setDraft(undefined); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader><DialogTitle>{draft?.mode === "window" ? tx("维护窗口", "Maintenance window") : tx("临时静默", "Silence")}</DialogTitle><DialogDescription>{tx("不选来源或主机表示全部；「包含文字」匹配告警标题或标识。", "No source or host means all; the text matches an alert's title or key.")}</DialogDescription></DialogHeader>
        {draft && <DialogBody className="space-y-3 text-sm">
          <label className="block space-y-1"><span className="text-muted-foreground">{tx("名称", "Name")}</span><Input className={`w-auto ${inputClass}`} value={draft.name} onChange={(event) => set({ name: event.target.value })} placeholder={draft.mode === "window" ? tx("例如 每晚备份", "e.g. Nightly backup") : tx("例如 升级 web01", "e.g. Upgrading web01")} /></label>
          {draft.mode === "once" ? <div className="grid gap-3 sm:grid-cols-2">
            {/* An empty start means "now"; a bare date field would show the
                browser's mixed-language placeholder instead of saying so. */}
            <div className="space-y-1"><span className="flex items-center justify-between gap-2 text-muted-foreground">{t("alertSilence.start")}{draft.startsAt ? <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => set({ startsAt: "" })}>{t("alertSilence.startNow")}</PlainButton> : null}</span>
              {draft.startsAt ? <Input className={`w-full ${inputClass}`} type="datetime-local" aria-label={t("alertSilence.start")} value={draft.startsAt} onChange={(event) => set({ startsAt: event.target.value })} />
                : <PlainButton type="button" className={`flex w-full items-center justify-between rounded-md border bg-background px-3 text-left ${inputClass}`} onClick={() => set({ startsAt: toLocalInput(new Date().toISOString()) })}><span>{t("alertSilence.now")}</span><span className="text-xs text-primary">{t("alertSilence.pickTime")}</span></PlainButton>}
            </div>
            <label className="space-y-1"><span className="block text-muted-foreground">{tx("结束", "End")}</span><Input className={`w-full ${inputClass}`} type="datetime-local" value={draft.endsAt || ""} onChange={(event) => set({ endsAt: event.target.value })} /></label>
          </div> : <div className="space-y-2">
            <div className="flex flex-wrap gap-2">{weekdays.map(([day, [zh, en]]) => { const on = (window0.days || []).includes(day); return <PlainButton key={day} type="button" className={`h-8 w-10 rounded-md border text-xs ${on ? "border-primary bg-primary/10 text-primary" : ""}`} onClick={() => set({ windows: [{ ...window0, days: on ? (window0.days || []).filter((d) => d !== day) : [...(window0.days || []), day] }] })}>{tx(zh, en)}</PlainButton>; })}</div>
            <p className="text-xs text-muted-foreground">{tx("不选星期表示每天。", "No day selected means every day.")}</p>
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1"><span className="text-muted-foreground">{tx("开始时间", "From")}</span><Input className={`w-auto ${inputClass}`} type="time" value={window0.start} onChange={(event) => set({ windows: [{ ...window0, start: event.target.value }] })} /></label>
              <label className="space-y-1"><span className="text-muted-foreground">{tx("结束时间（早于开始表示次日）", "To (earlier = next day)")}</span><Input className={`w-auto ${inputClass}`} type="time" value={window0.end} onChange={(event) => set({ windows: [{ ...window0, end: event.target.value }] })} /></label>
            </div>
          </div>}
          <div className="space-y-1"><span className="text-muted-foreground">{tx("来源", "Sources")}</span><div className="flex flex-wrap gap-3">{sources.map((item) => <label key={item} className="flex items-center gap-1.5"><Checkbox checked={(draft.sources || []).includes(item)} onChange={(event) => set({ sources: event.target.checked ? [...(draft.sources || []), item] : (draft.sources || []).filter((value) => value !== item) })} />{sourceLabel(item, tx)}</label>)}</div></div>
          <div className="space-y-1"><span className="flex items-center justify-between gap-2 text-muted-foreground">{tx("主机", "Hosts")}<span className="text-xs">{(draft.hostIds || []).length ? t("alertSilence.hostsChosen", { n: (draft.hostIds || []).length }) : t("alertSilence.allHosts")}</span></span>
            <div className="grid max-h-40 gap-x-3 gap-y-1.5 overflow-y-auto rounded-md border px-3 py-2 sm:grid-cols-2">{hosts.map((host) => { const on = (draft.hostIds || []).includes(host.id); return <label key={host.id} className="flex min-w-0 items-center gap-1.5"><Checkbox checked={on} onChange={(event) => set({ hostIds: event.target.checked ? [...(draft.hostIds || []), host.id] : (draft.hostIds || []).filter((value) => value !== host.id) })} /><span className="truncate" title={host.name || host.address}>{host.name || host.address}</span></label>; })}
              {!hosts.length && <span className="text-xs text-muted-foreground">{t("alertSilence.noHosts")}</span>}</div>
          </div>
          <label className="block space-y-1"><span className="text-muted-foreground">{tx("包含文字（可选）", "Containing text (optional)")}</span><Input className={`w-auto ${inputClass}`} value={draft.match || ""} onChange={(event) => set({ match: event.target.value })} /></label>
          <label className="flex items-center gap-2"><Checkbox checked={draft.enabled} onChange={(event) => set({ enabled: event.target.checked })} />{tx("启用", "Enabled")}</label>
        </DialogBody>}
        <DialogFooter><Button variant="outline" onClick={() => setDraft(undefined)} disabled={saving}>{tx("取消", "Cancel")}</Button><Button onClick={() => void save()} disabled={saving || !draft?.name}>{tx("保存", "Save")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </Card>;
}

/** The hosts whose dependents a firing alert puts at risk: its own, or (for an incident) up to three of its members'. */
export function impactHosts(event: AlertEvent) {
  const ids = event.hostId ? [event.hostId] : (event.members || []).map((member) => member.hostId || "").filter(Boolean);
  return [...new Set(ids)].slice(0, 3);
}
