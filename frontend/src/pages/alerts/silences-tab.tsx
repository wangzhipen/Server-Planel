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
    if (!draft.endsAt) return tx("请填写结束时间", "End time is required");
    const end = new Date(draft.endsAt).getTime();
    if (Number.isNaN(end)) return tx("结束时间格式无效", "Invalid end time");
    if (draft.startsAt) {
      const start = new Date(draft.startsAt).getTime();
      if (!Number.isNaN(start) && end <= start) return tx("结束时间必须晚于开始时间", "End time must be after start time");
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
      toast(tx("已保存", "Saved"), draft.name);
      setDraft(undefined);
      reload();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function toggleEnabled(silence: V8AlertCenterSilence) {
    try {
      await v8Api.call("POST", "/api/v8/alert-center/silences", { ...silence, enabled: !silence.enabled });
      reload();
    } catch (error) {
      toast(tx("操作失败", "Action failed"), errorMessage(error, t));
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
        <div className="min-w-0 flex-1"><CardTitle>{tx("静默与维护窗口", "Silences & maintenance windows")}</CardTitle><CardDescription>{tx("静默期间告警照常记录，只是不发通知、不触发 AI 分析。维护窗口每周按时生效，适合固定的备份或升级时段。", "Alerts are still recorded while silenced, just not sent or analysed. Maintenance windows repeat weekly, for regular backup or upgrade slots.")}</CardDescription></div>
        <div className="flex shrink-0 gap-2">
          <Button variant="outline" onClick={() => setDraft({ name: "", enabled: true, mode: "window", windows: [{ start: "02:00", end: "04:00", days: [] }] })}><Plus className="h-4 w-4" />{tx("维护窗口", "Window")}</Button>
          <Button onClick={() => setDraft({ name: "", enabled: true, mode: "once", endsAt: toLocalInput(new Date(Date.now() + 2 * 3600_000).toISOString()) })}><Plus className="h-4 w-4" />{tx("临时静默", "Silence")}</Button>
        </div>
      </div>
      <div className="flex flex-wrap gap-2">
        <Select className={`${inputClass} w-40`} value={statusFilter} onChange={(e) => setStatusFilter(e.target.value as "" | SilenceStatus)} aria-label={tx("状态筛选", "Status filter")}>
          <option value="">{tx("全部状态", "All statuses")}</option>
          <option value="active">{tx("生效中", "Active")}</option>
          <option value="scheduled">{tx("待生效", "Scheduled")}</option>
          <option value="expired">{tx("已过期", "Expired")}</option>
          <option value="disabled">{tx("已停用", "Disabled")}</option>
        </Select>
        <Input className={`${inputClass} w-56`} value={search} onChange={(e) => setSearch(e.target.value)} placeholder={tx("搜索名称或匹配词", "Search name or match")} />
      </div>
    </CardHeader>
    <CardContent>
      {silences.error && <div className="mb-3"><ErrorNotice error={silences.error} onRetry={silences.reload} compact /></div>}
      {filtered.length ? <ul className="divide-y rounded-xl border">{filtered.map((silence) => {
        const st = silenceStatus(silence);
        return <li key={silence.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5">
          <div className="min-w-0 flex-1 basis-72"><div className="flex flex-wrap items-center gap-2"><span className="font-medium">{silence.name}</span>{silence.kind === "maintenance" && <Badge variant="secondary">{tx("主机维护", "Maintenance")}</Badge>}{silence.kind === "change" && <Badge variant="secondary">{tx("变更自动静默", "Change window")}</Badge>}{st === "active" ? <Badge variant="warning">{tx("生效中", "Active")}</Badge> : st === "expired" ? <Badge variant="outline" className="text-muted-foreground">{tx("已过期", "Expired")}</Badge> : st === "disabled" ? <Badge variant="secondary">{tx("已停用", "Disabled")}</Badge> : <Badge variant="secondary">{tx("待生效", "Scheduled")}</Badge>}<Badge variant="secondary">{silence.windows?.length ? tx("维护窗口", "Window") : tx("临时", "One-off")}</Badge></div><p className="mt-0.5 text-xs text-muted-foreground">{describe(silence)}</p></div>
          <div className="flex gap-1">
            <Button size="sm" variant="ghost" onClick={() => void toggleEnabled(silence)}>{silence.enabled ? tx("停用", "Disable") : tx("启用", "Enable")}</Button>
            <Button size="sm" variant="ghost" onClick={() => setDraft({ ...silence, mode: silence.windows?.length ? "window" : "once", startsAt: toLocalInput(silence.startsAt), endsAt: toLocalInput(silence.endsAt) })}><Pencil className="h-3.5 w-3.5" />{tx("编辑", "Edit")}</Button>
            <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={tx("删除", "Delete")} onClick={() => void remove(silence)}><Trash2 className="h-3.5 w-3.5" /></Button>
          </div>
        </li>;
      })}</ul> : !silences.loading && <p className="py-10 text-center text-sm text-muted-foreground">{tx("没有匹配的静默或维护窗口", "No matching silences or windows")}</p>}
    </CardContent>
    <Dialog open={Boolean(draft)} onOpenChange={(value) => { if (!value && !saving) setDraft(undefined); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader><DialogTitle>{draft?.mode === "window" ? tx("维护窗口", "Maintenance window") : tx("临时静默", "Silence")}</DialogTitle><DialogDescription>{tx("不选来源或主机表示全部；「包含文字」匹配告警标题或标识。", "No source or host means all; the text matches an alert's title or key.")}</DialogDescription></DialogHeader>
        {draft && <DialogBody className="space-y-3 text-sm">
          <label className="block space-y-1"><span className="text-muted-foreground">{tx("名称", "Name")}</span><Input className={`w-auto ${inputClass}`} value={draft.name} onChange={(event) => set({ name: event.target.value })} placeholder={draft.mode === "window" ? tx("例如 每晚备份", "e.g. Nightly backup") : tx("例如 升级 web01", "e.g. Upgrading web01")} /></label>
          {draft.mode === "once" ? <div className="space-y-2"><div className="grid gap-3 sm:grid-cols-2">
            {/* An empty start means "now"; a bare date field would show the
                browser's mixed-language placeholder instead of saying so. */}
            <div className="space-y-1"><span className="flex items-center justify-between gap-2 text-muted-foreground">{t("alertSilence.start")}{draft.startsAt ? <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => set({ startsAt: "" })}>{t("alertSilence.startNow")}</PlainButton> : null}</span>
              {draft.startsAt ? <Input className={`w-full ${inputClass}`} type="datetime-local" aria-label={t("alertSilence.start")} value={draft.startsAt} onChange={(event) => set({ startsAt: event.target.value })} />
                : <PlainButton type="button" className={`flex w-full items-center justify-between rounded-md border bg-background px-3 text-left ${inputClass}`} onClick={() => set({ startsAt: toLocalInput(new Date().toISOString()) })}><span>{t("alertSilence.now")}</span><span className="text-xs text-primary">{t("alertSilence.pickTime")}</span></PlainButton>}
            </div>
            <label className="space-y-1"><span className="block text-muted-foreground">{tx("结束", "End")}</span><Input className={`w-full ${inputClass}`} type="datetime-local" value={draft.endsAt || ""} onChange={(event) => set({ endsAt: event.target.value })} /></label>
          </div>{timeInvalid && <p className="text-xs text-destructive">{timeInvalid}</p>}</div> : <div className="space-y-2.5">
            {draftWindows.map((win, idx) => (
              <div key={idx} className="space-y-2 rounded-lg border bg-muted/20 p-2.5">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-muted-foreground">{tx("时段 {n}", "Slot {n}", { n: idx + 1 })}</span>
                  {draftWindows.length > 1 && <PlainButton type="button" className="text-xs text-destructive hover:underline" onClick={() => removeWindow(idx)}>{tx("移除时段", "Remove slot")}</PlainButton>}
                </div>
                <div className="flex flex-wrap gap-1.5">{weekdays.map(([day, [zh, en]]) => { const on = (win.days || []).includes(day); return <PlainButton key={day} type="button" className={`h-7 w-9 rounded-md border text-xs ${on ? "border-primary bg-primary/10 text-primary" : ""}`} onClick={() => updateWindow(idx, { days: on ? (win.days || []).filter((d) => d !== day) : [...(win.days || []), day] })}>{tx(zh, en)}</PlainButton>; })}</div>
                <div className="grid gap-2 sm:grid-cols-2">
                  <label className="space-y-1"><span className="text-xs text-muted-foreground">{tx("开始时间", "From")}</span><Input className={`w-auto ${inputClass}`} type="time" value={win.start} onChange={(event) => updateWindow(idx, { start: event.target.value })} /></label>
                  <label className="space-y-1"><span className="text-xs text-muted-foreground">{tx("结束时间（早于开始表示次日）", "To (earlier = next day)")}</span><Input className={`w-auto ${inputClass}`} type="time" value={win.end} onChange={(event) => updateWindow(idx, { end: event.target.value })} /></label>
                </div>
              </div>
            ))}
            <div className="flex items-center justify-between">
              <p className="text-xs text-muted-foreground">{tx("不选星期表示每天。", "No day selected means every day.")}</p>
              <Button type="button" size="sm" variant="outline" onClick={addWindow}><Plus className="h-3.5 w-3.5" />{tx("添加时段", "Add slot")}</Button>
            </div>
          </div>}
          <div className="space-y-1"><span className="text-muted-foreground">{tx("来源", "Sources")}</span><div className="flex flex-wrap gap-3">{sources.map((item) => <label key={item} className="flex items-center gap-1.5"><Checkbox checked={(draft.sources || []).includes(item)} onChange={(event) => set({ sources: event.target.checked ? [...(draft.sources || []), item] : (draft.sources || []).filter((value) => value !== item) })} />{sourceLabel(item, tx)}</label>)}</div></div>
          <div className="space-y-1"><span className="flex items-center justify-between gap-2 text-muted-foreground">{tx("主机", "Hosts")}<span className="text-xs">{(draft.hostIds || []).length ? t("alertSilence.hostsChosen", { n: (draft.hostIds || []).length }) : t("alertSilence.allHosts")}</span></span>
            <div className="grid max-h-40 gap-x-3 gap-y-1.5 overflow-y-auto rounded-md border px-3 py-2 sm:grid-cols-2">{hosts.map((host) => { const on = (draft.hostIds || []).includes(host.id); return <label key={host.id} className="flex min-w-0 items-center gap-1.5"><Checkbox checked={on} onChange={(event) => set({ hostIds: event.target.checked ? [...(draft.hostIds || []), host.id] : (draft.hostIds || []).filter((value) => value !== host.id) })} /><span className="truncate" title={host.name || host.address}>{host.name || host.address}</span></label>; })}
              {!hosts.length && <span className="text-xs text-muted-foreground">{t("alertSilence.noHosts")}</span>}</div>
          </div>
          <label className="block space-y-1"><span className="text-muted-foreground">{tx("包含文字（可选）", "Containing text (optional)")}</span><Input className={`w-auto ${inputClass}`} value={draft.match || ""} onChange={(event) => set({ match: event.target.value })} /></label>
          <p className="rounded-md bg-muted/40 px-3 py-1.5 text-xs text-muted-foreground">{tx("影响预览：当前匹配 {n} 条正在告警的事件。", "Impact preview: matches {n} currently firing alert(s).", { n: previewAffected })}</p>
          <label className="flex items-center gap-2"><Checkbox checked={draft.enabled} onChange={(event) => set({ enabled: event.target.checked })} />{tx("启用", "Enabled")}</label>
        </DialogBody>}
        <DialogFooter><Button variant="outline" onClick={() => setDraft(undefined)} disabled={saving}>{tx("取消", "Cancel")}</Button><Button onClick={() => void save()} disabled={saving || !draft?.name || Boolean(timeInvalid)}>{tx("保存", "Save")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </Card>;
}

/** The hosts whose dependents a firing alert puts at risk: its own, or (for an incident) up to three of its members'. */
export function impactHosts(event: AlertEvent) {
  const ids = event.hostId ? [event.hostId] : (event.members || []).map((member) => member.hostId || "").filter(Boolean);
  return [...new Set(ids)].slice(0, 3);
}
