import { EmptyState } from "@/components/ui/states";
import "@/i18n/pages/alert-vmlab";
// Alert rules.
import { useMemo, useState } from "react";
import { Copy, ExternalLink, Pencil, Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8AlertCenterRule, V8AlertCenterRuleInput, V8AlertCenterRules } from "@/api/generated/v8";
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
import { usePanelModules } from "@/lib/panel-modules";
import { useHostMeta } from "@/components/host-groups";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { AIFillButton } from "@/components/ai-entry/lazy";
import { parseThresholdLine } from "@/lib/ai-fill";
import { binaryMetrics, type HostOption, inputClass, levelBadge, metricLabels, type Tx, UNUSUAL, usualMetrics } from "@/pages/alerts/shared";

// Metrics an "AI fill" draft may name: the ones with a threshold.
const thresholdMetrics = Object.keys(metricLabels).filter((metric) => !binaryMetrics.has(metric));

type RuleDraft = V8AlertCenterRuleInput & { channelId?: string };
type RuleRow = V8AlertCenterRule & { channelId?: string };

const emptyRule: RuleDraft = { name: "", hostId: "", metric: "cpu_percent", operator: ">=", threshold: 90, severity: "warning", durationSeconds: 300, recoveryDurationSeconds: 300, cooldownSeconds: 3600, channelId: "", enabled: true };

const rulePresets: Array<{ id: string; zh: string; en: string; rules: Array<Omit<RuleDraft, "hostId" | "name"> & { zh: string; en: string }> }> = [
  {
    id: "web",
    zh: "生产 Web 规则包（CPU/内存/磁盘）",
    en: "Production Web Pack (CPU/Mem/Disk)",
    rules: [
      { zh: "CPU 持续高负载", en: "High CPU load", metric: "cpu_percent", operator: ">=", threshold: 85, severity: "warning", durationSeconds: 300, recoveryDurationSeconds: 180, cooldownSeconds: 1800, enabled: true },
      { zh: "内存逼近上限", en: "Memory near limit", metric: "memory_percent", operator: ">=", threshold: 90, severity: "critical", durationSeconds: 180, recoveryDurationSeconds: 180, cooldownSeconds: 1800, enabled: true },
      { zh: "磁盘空间紧张", en: "Low disk space", metric: "disk_percent", operator: ">=", threshold: 85, severity: "warning", durationSeconds: 300, recoveryDurationSeconds: 300, cooldownSeconds: 3600, enabled: true },
    ],
  },
  {
    id: "db",
    zh: "数据库高危规则包（磁盘/内存/负载异常）",
    en: "Database Critical Pack (Disk/Mem/Load)",
    rules: [
      { zh: "数据库磁盘严重告急", en: "DB disk critical", metric: "disk_percent", operator: ">=", threshold: 90, severity: "critical", durationSeconds: 120, recoveryDurationSeconds: 300, cooldownSeconds: 1800, enabled: true },
      { zh: "数据库内存高压", en: "DB memory pressure", metric: "memory_percent", operator: ">=", threshold: 92, severity: "critical", durationSeconds: 180, recoveryDurationSeconds: 180, cooldownSeconds: 1800, enabled: true },
      { zh: "数据库负载偏离常态", en: "DB unusual load", metric: "load_1", operator: UNUSUAL, threshold: 3, severity: "warning", durationSeconds: 300, recoveryDurationSeconds: 300, cooldownSeconds: 3600, enabled: true },
    ],
  },
];

export function RulesTab({ tx, refresh, reload, hosts, hostName, onNavigate }: { tx: Tx; refresh: number; reload: () => void; hosts: HostOption[]; hostName: (id?: string) => string; onNavigate?: (path: string) => void }) {
  const showK8s = usePanelModules().modules.k8s;
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [hostFilter, setHostFilter] = useState("");
  const [severityFilter, setSeverityFilter] = useState("");
  const [enabledFilter, setEnabledFilter] = useState("");
  const [search, setSearch] = useState("");
  const [selected, setSelected] = useState<string[]>([]);
  const [draft, setDraft] = useState<RuleDraft | undefined>();
  const [saving, setSaving] = useState(false);
  // A new rule can go to one host, every host of a group or tag, or all hosts.
  const [target, setTarget] = useState("host");
  const meta = useHostMeta();
  const targetHosts = (value: string, hostId: string) => {
    if (value === "all") return hosts.map((host) => host.id);
    if (value.startsWith("group:")) return hosts.filter((host) => meta.byHost.get(host.id)?.group?.id === value.slice(6)).map((host) => host.id);
    if (value.startsWith("tag:")) return hosts.filter((host) => meta.byHost.get(host.id)?.tags.some((tag) => tag.id === value.slice(4))).map((host) => host.id);
    return hostId ? [hostId] : [];
  };
  const rules = useV8Query<V8AlertCenterRules>((signal) => v8Api.call("GET", `/api/v8/alert-center/rules${hostFilter ? `?hostId=${encodeURIComponent(hostFilter)}` : ""}`, undefined, { signal }), [refresh, hostFilter], { passSignal: true, dedupKey: `alert-rules-${hostFilter}` });
  const channels = useV8Query<{ channels?: Array<{ id: string; name: string; type: string; enabled: boolean }> }>((signal) => v8Api.call("GET", "/api/v8/notifications/channels", undefined, { signal }).catch(() => ({ channels: [] })), [], { passSignal: true, dedupKey: "alert-rule-channels" });
  const channelList = channels.data?.channels || [];
  const channelName = (id?: string) => channelList.find((c) => c.id === id)?.name || "";
  const items = (rules.data?.rules || []) as RuleRow[];
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return items.filter((rule) => {
      if (severityFilter && rule.severity !== severityFilter) return false;
      if (enabledFilter === "enabled" && !rule.enabled) return false;
      if (enabledFilter === "disabled" && rule.enabled) return false;
      if (q && !`${rule.name} ${rule.metric} ${hostName(rule.hostId)}`.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [items, severityFilter, enabledFilter, search, hostName]);
  const metricName = (metric: string) => { const label = metricLabels[metric]; return label ? tx(label.zh, label.en) : metric; };
  const set = (patch: Partial<RuleDraft>) => setDraft((value) => ({ ...(value || emptyRule), ...patch }));

  async function applyPreset(presetId: string) {
    const preset = rulePresets.find((p) => p.id === presetId);
    const hostId = hostFilter || hosts[0]?.id || "";
    if (!preset || !hostId) return;
    setSaving(true);
    try {
      let ok = 0;
      for (const r of preset.rules) {
        try {
          const { zh, en, ...rest } = r;
          await v8Api.call("POST", "/api/v8/alert-center/rules", { ...rest, name: language.startsWith("zh") ? zh : en, hostId });
          ok += 1;
        } catch { /* skip existing/failed */ }
      }
      toast(t("alertVmLab.k186"), t("alertVmLab.k187", { host: hostName(hostId), n: ok }));
      reload();
    } finally {
      setSaving(false);
    }
  }

  async function bulkRuleAction(action: "enable" | "disable" | "delete") {
    const targets = filtered.filter((r) => selected.includes(r.id));
    if (!targets.length) return;
    if (action === "delete" && !await confirm(t("alertVmLab.k188", { n: targets.length }), { destructive: true, confirmLabel: t("alertVmLab.k67") })) return;
    setSaving(true);
    try {
      let ok = 0;
      for (const rule of targets) {
        try {
          if (action === "delete") await v8Api.call("DELETE", `/api/v8/alert-center/rules/${encodeURIComponent(rule.id)}`);
          else await v8Api.call("POST", "/api/v8/alert-center/rules", { ...rule, enabled: action === "enable" });
          ok += 1;
        } catch { /* continue */ }
      }
      toast(t("alertVmLab.k189"), t("alertVmLab.k190", { n: ok }));
      setSelected([]);
      reload();
    } finally {
      setSaving(false);
    }
  }

  async function save() {
    if (!draft) return;
    setSaving(true);
    try {
      const body = binaryMetrics.has(draft.metric) ? { ...draft, operator: "==", threshold: draft.metric === "agent_offline" ? 0 : 1 } : draft;
      const ids = draft.id ? [draft.hostId] : targetHosts(target, draft.hostId);
      let saved = 0;
      const failed: string[] = [];
      for (const hostId of ids) {
        try {
          await v8Api.call("POST", "/api/v8/alert-center/rules", { ...body, hostId });
          saved += 1;
        } catch {
          failed.push(hostName(hostId));
        }
      }
      if (failed.length) toast(t("alertVmLab.k191"), t("alertVmLab.k192", { ok: saved, list: failed.join(listSep()) }));
      else toast(t("alertVmLab.k193"), ids.length > 1 ? t("alertVmLab.k194", { name: draft.name, n: ids.length }) : draft.name);
      if (saved > 0) {
        setDraft(undefined);
        reload();
      }
    } catch (error) {
      toast(t("alertVmLab.k2"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function toggle(rule: V8AlertCenterRule) {
    try {
      await v8Api.call("POST", "/api/v8/alert-center/rules", { ...rule, enabled: !rule.enabled });
      reload();
    } catch (error) {
      toast(t("alertVmLab.k142"), errorMessage(error, t));
    }
  }

  async function remove(rule: V8AlertCenterRule) {
    if (!await confirm(t("alertVmLab.k195", { name: rule.name }), { destructive: true, confirmLabel: t("alertVmLab.k67") })) return;
    try {
      await v8Api.call("DELETE", `/api/v8/alert-center/rules/${encodeURIComponent(rule.id)}`);
      reload();
    } catch (error) {
      toast(t("alertVmLab.k69"), errorMessage(error, t));
    }
  }

  return <Card>
    {confirmDialog}
    <CardHeader className="space-y-3">
      <div className="flex flex-col gap-3 md:flex-row md:items-start md:justify-between">
        <div className="min-w-0 flex-1"><CardTitle>{t("alertVmLab.k196")}</CardTitle><CardDescription>{t("alertVmLab.k197")}</CardDescription></div>
        <div className="flex flex-wrap shrink-0 gap-2">
          {onNavigate && showK8s && <Button variant="ghost" size="sm" onClick={() => onNavigate("/k8s")}><ExternalLink className="h-3.5 w-3.5" />{t("alertVmLab.k198")}</Button>}
          {onNavigate && <Button variant="ghost" size="sm" onClick={() => onNavigate("/probe")}><ExternalLink className="h-3.5 w-3.5" />{t("alertVmLab.k199")}</Button>}
          <Select className={`${inputClass} w-44`} value="" disabled={saving || !hosts.length} aria-label={t("alertVmLab.k200")} onChange={(e) => { if (e.target.value) void applyPreset(e.target.value); }}>
            <option value="">{t("alertVmLab.k201")}</option>
            {rulePresets.map((p) => <option key={p.id} value={p.id}>{tx(p.zh, p.en)}</option>)}
          </Select>
          <Button onClick={() => { setTarget("host"); setDraft({ ...emptyRule, hostId: hostFilter || hosts[0]?.id || "" }); }}><Plus className="h-4 w-4" />{t("alertVmLab.k202")}</Button>
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Select className={`${inputClass} w-40`} value={hostFilter} onChange={(event) => { setHostFilter(event.target.value); setSelected([]); }} aria-label={t("alertVmLab.k203")}><option value="">{t("alertVmLab.k204")}</option>{hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</Select>
        <Select className={`${inputClass} w-32`} value={severityFilter} onChange={(e) => setSeverityFilter(e.target.value)} aria-label={t("alertVmLab.k205")}><option value="">{t("alertVmLab.k206")}</option><option value="critical">{t("alertVmLab.k207")}</option><option value="warning">{t("alertVmLab.k208")}</option></Select>
        <Select className={`${inputClass} w-32`} value={enabledFilter} onChange={(e) => setEnabledFilter(e.target.value)} aria-label={t("alertVmLab.k209")}><option value="">{t("alertVmLab.k210")}</option><option value="enabled">{t("alertVmLab.k211")}</option><option value="disabled">{t("alertVmLab.k159")}</option></Select>
        <Input className={`${inputClass} w-52`} value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t("alertVmLab.k212")} />
        {filtered.length > 0 && <label className="ml-auto flex items-center gap-1.5 text-xs text-muted-foreground"><Checkbox checked={selected.length > 0 && selected.length === filtered.length} onChange={(e) => setSelected(e.target.checked ? filtered.map((r) => r.id) : [])} />{t("alertVmLab.k213")}</label>}
        {selected.length > 0 && <>
          <Button size="sm" variant="outline" disabled={saving} onClick={() => void bulkRuleAction("enable")}>{t("alertVmLab.k214")}</Button>
          <Button size="sm" variant="outline" disabled={saving} onClick={() => void bulkRuleAction("disable")}>{t("alertVmLab.k215")}</Button>
          <Button size="sm" variant="outline" className="text-destructive" disabled={saving} onClick={() => void bulkRuleAction("delete")}>{t("alertVmLab.k216")}</Button>
        </>}
      </div>
    </CardHeader>
    <CardContent>
      {rules.error && <div className="mb-3"><ErrorNotice error={rules.error} onRetry={rules.reload} compact /></div>}
      {filtered.length ? <ul className="divide-y rounded-xl border">{filtered.map((rule) => <li key={rule.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5">
        <Checkbox checked={selected.includes(rule.id)} onChange={(e) => setSelected((prev) => e.target.checked ? [...prev, rule.id] : prev.filter((id) => id !== rule.id))} aria-label={t("alertVmLab.k217")} />
        <div className="min-w-0 flex-1 basis-72">
          <div className="flex flex-wrap items-center gap-2">{levelBadge(rule.severity, tx)}<span className="truncate font-medium">{rule.name}</span>{!rule.enabled && <Badge variant="secondary">{t("alertVmLab.k159")}</Badge>}{rule.channelId && <Badge variant="outline" className="text-xs">{t("alertVmLab.k218", { name: channelName(rule.channelId) || rule.channelId })}</Badge>}</div>
          <p className="mt-0.5 truncate text-xs text-muted-foreground" title={metricLabels[rule.metric] ? tx(metricLabels[rule.metric].meaning[0], metricLabels[rule.metric].meaning[1]) : undefined}>{hostName(rule.hostId)} · {metricName(rule.metric)}{binaryMetrics.has(rule.metric) ? "" : rule.operator === UNUSUAL ? ` ${t("alertVmLab.k219", { n: rule.threshold })}` : ` ${rule.operator} ${rule.threshold}${metricLabels[rule.metric]?.unit || ""}`} · {t("alertVmLab.k220", { n: rule.durationSeconds })} · {t("alertVmLab.k221", { n: Math.round(rule.cooldownSeconds / 60) })}</p>
        </div>
        <div className="flex gap-1">
          <Button size="sm" variant="ghost" onClick={() => void toggle(rule)}>{rule.enabled ? t("alertVmLab.k164") : t("alertVmLab.k165")}</Button>
          <Button size="sm" variant="ghost" title={t("alertVmLab.k222")} aria-label={t("alertVmLab.k223")} onClick={() => { setTarget("host"); setDraft({ ...rule, id: undefined, name: `${rule.name} (${t("alertVmLab.k224")})` }); }}><Copy className="h-3.5 w-3.5" /></Button>
          <Button size="sm" variant="ghost" onClick={() => setDraft({ ...rule })}><Pencil className="h-3.5 w-3.5" />{t("alertVmLab.k166")}</Button>
          <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={t("alertVmLab.k67")} onClick={() => void remove(rule)}><Trash2 className="h-3.5 w-3.5" /></Button>
        </div>
      </li>)}</ul> : !rules.loading && <EmptyState title={t("alertVmLab.k225")} />}
    </CardContent>
    <Dialog open={Boolean(draft)} onOpenChange={(value) => { if (!value && !saving) setDraft(undefined); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader><DialogTitle>{draft?.id ? t("alertVmLab.k226") : t("alertVmLab.k227")}</DialogTitle><DialogDescription>{t("alertVmLab.k228")}</DialogDescription></DialogHeader>
        {draft && <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <div className="flex justify-end sm:col-span-2"><AIFillButton kind="alert" hostId={draft.hostId || undefined} hint={`metric names: ${thresholdMetrics.join(", ")}. Write one line for one rule using one of these names.`} accept={(text) => Boolean(parseThresholdLine(text, thresholdMetrics))} onFill={(text) => { const rule = parseThresholdLine(text, thresholdMetrics); if (rule) set(rule); }} /></div>
          <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{t("alertVmLab.k170")}</span><Input className={`w-auto ${inputClass}`} value={draft.name} onChange={(event) => set({ name: event.target.value })} /></label>
          {!draft.id && <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k229")}</span><Select className={`w-auto ${inputClass}`} value={target} onChange={(event) => setTarget(event.target.value)}>
            <option value="host">{t("alertVmLab.k230")}</option>
            {meta.groups.map((group) => <option key={group.id} value={`group:${group.id}`}>{tx("分组：{name}（{n} 台）", "Group: {name} ({n})", { name: group.name, n: targetHosts(`group:${group.id}`, "").length })}</option>)}
            {meta.tags.map((tag) => <option key={tag.id} value={`tag:${tag.id}`}>{tx("标签：{name}（{n} 台）", "Tag: {name} ({n})", { name: tag.name, n: targetHosts(`tag:${tag.id}`, "").length })}</option>)}
            <option value="all">{t("alertVmLab.k231", { n: hosts.length })}</option>
          </Select></label>}
          {(draft.id || target === "host") && <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k203")}</span><Select className={`w-auto ${inputClass}`} value={draft.hostId} onChange={(event) => set({ hostId: event.target.value })}>{hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</Select></label>}
          <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k232")}</span><Select className={`w-auto ${inputClass}`} value={draft.metric} onChange={(event) => set({ metric: event.target.value, ...(draft.operator === UNUSUAL && !usualMetrics.has(event.target.value) ? { operator: ">=" } : {}) })}>{Object.keys(metricLabels).map((metric) => <option key={metric} value={metric}>{metricName(metric)}</option>)}</Select></label>
          {metricLabels[draft.metric] && <div className="space-y-1 rounded-lg bg-muted/50 px-3 py-2 text-xs text-muted-foreground sm:col-span-2">
            <p>{tx(metricLabels[draft.metric].meaning[0], metricLabels[draft.metric].meaning[1])}</p>
            <p><span className="font-medium text-foreground">{t("alertVmLab.k233")}</span>{tx(metricLabels[draft.metric].advice[0], metricLabels[draft.metric].advice[1])}</p>
          </div>}
          {!binaryMetrics.has(draft.metric) && <>
            <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k234")}</span><Select className={`w-auto ${inputClass}`} value={draft.operator} onChange={(event) => set({ operator: event.target.value, ...(event.target.value === UNUSUAL ? { threshold: 3 } : draft.operator === UNUSUAL ? { threshold: 90 } : {}) })}>{[">=", ">", "<=", "<", "=="].map((op) => <option key={op} value={op}>{op}</option>)}{usualMetrics.has(draft.metric) && <option value={UNUSUAL}>{t("alertVmLab.k235")}</option>}</Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{draft.operator === UNUSUAL ? t("alertVmLab.k236") : t("alertVmLab.k237")}</span><Input className={`w-auto ${inputClass}`} type="number" min={draft.operator === UNUSUAL ? 1 : 0} max={draft.operator === UNUSUAL ? 10 : undefined} step="any" value={draft.threshold} onChange={(event) => set({ threshold: Number(event.target.value) })} /></label>
            {draft.operator === UNUSUAL && <p className="text-xs text-muted-foreground sm:col-span-2">{t("alertVmLab.k238")}</p>}
          </>}
          <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k205")}</span><Select className={`w-auto ${inputClass}`} value={draft.severity} onChange={(event) => set({ severity: event.target.value })}><option value="warning">{t("alertVmLab.k208")}</option><option value="critical">{t("alertVmLab.k207")}</option></Select></label>
          <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k239")}</span><Input className={`w-auto ${inputClass}`} type="number" min={0} max={86400} value={draft.durationSeconds} onChange={(event) => set({ durationSeconds: Number(event.target.value) })} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k240")}</span><Input className={`w-auto ${inputClass}`} type="number" min={0} max={86400} value={draft.recoveryDurationSeconds} onChange={(event) => set({ recoveryDurationSeconds: Number(event.target.value) })} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{t("alertVmLab.k241")}</span><Input className={`w-auto ${inputClass}`} type="number" min={0} max={86400} value={draft.cooldownSeconds} onChange={(event) => set({ cooldownSeconds: Number(event.target.value) })} /></label>
          <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{t("alertVmLab.k242")}</span><Select className={`w-auto ${inputClass}`} value={draft.channelId || ""} onChange={(e) => set({ channelId: e.target.value })}><option value="">{t("alertVmLab.k243")}</option>{channelList.map((ch) => <option key={ch.id} value={ch.id}>{ch.name} ({ch.type}){ch.enabled ? "" : t("alertVmLab.k244")}</option>)}</Select></label>
          <p className="text-xs text-muted-foreground sm:col-span-2">{t("alertVmLab.k245")}</p>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={draft.enabled} onChange={(event) => set({ enabled: event.target.checked })} />{t("alertVmLab.k13")}</label>
        </DialogBody>}
        <DialogFooter><Button variant="outline" onClick={() => setDraft(undefined)} disabled={saving}>{t("alertVmLab.k184")}</Button><Button onClick={() => void save()} disabled={saving || !draft?.name || (draft?.id || target === "host" ? !draft?.hostId : !targetHosts(target, "").length)}>{t("alertVmLab.k185")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </Card>;
}
