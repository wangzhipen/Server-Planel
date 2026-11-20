// Alert rules.
import { useState } from "react";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8AlertCenterRule, V8AlertCenterRuleInput, V8AlertCenterRules } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { errorMessage } from "@/errors";
import { useI18n, listSep } from "@/i18n";
import { useHostMeta } from "@/components/host-groups";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { AIFillButton } from "@/components/ai-entry/lazy";
import { parseThresholdLine } from "@/lib/ai-fill";
import { binaryMetrics, type HostOption, inputClass, levelBadge, metricLabels, type Tx, UNUSUAL, usualMetrics } from "@/pages/alerts/shared";

// Metrics an "AI fill" draft may name: the ones with a threshold.
const thresholdMetrics = Object.keys(metricLabels).filter((metric) => !binaryMetrics.has(metric));

const emptyRule: V8AlertCenterRuleInput = { name: "", hostId: "", metric: "cpu_percent", operator: ">=", threshold: 90, severity: "warning", durationSeconds: 300, recoveryDurationSeconds: 300, cooldownSeconds: 3600, enabled: true };

export function RulesTab({ tx, refresh, reload, hosts, hostName }: { tx: Tx; refresh: number; reload: () => void; hosts: HostOption[]; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [hostFilter, setHostFilter] = useState("");
  const [draft, setDraft] = useState<V8AlertCenterRuleInput | undefined>();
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
  const items = rules.data?.rules || [];
  const metricName = (metric: string) => { const label = metricLabels[metric]; return label ? tx(label.zh, label.en) : metric; };
  const set = (patch: Partial<V8AlertCenterRuleInput>) => setDraft((value) => ({ ...(value || emptyRule), ...patch }));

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
      if (failed.length) toast(tx("部分主机保存失败", "Some hosts failed"), tx("已保存 {ok} 台，失败：{list}", "Saved on {ok}; failed on {list}", { ok: saved, list: failed.join(listSep()) }));
      else toast(tx("规则已保存", "Rule saved"), ids.length > 1 ? tx("{name}（{n} 台主机）", "{name} ({n} hosts)", { name: draft.name, n: ids.length }) : draft.name);
      if (saved > 0) {
        setDraft(undefined);
        reload();
      }
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function toggle(rule: V8AlertCenterRule) {
    try {
      await v8Api.call("POST", "/api/v8/alert-center/rules", { ...rule, enabled: !rule.enabled });
      reload();
    } catch (error) {
      toast(tx("操作失败", "Action failed"), errorMessage(error, t));
    }
  }

  async function remove(rule: V8AlertCenterRule) {
    if (!await confirm(tx("删除规则「{name}」？", "Delete rule \"{name}\"?", { name: rule.name }), { destructive: true, confirmLabel: tx("删除", "Delete") })) return;
    try {
      await v8Api.call("DELETE", `/api/v8/alert-center/rules/${encodeURIComponent(rule.id)}`);
      reload();
    } catch (error) {
      toast(tx("删除失败", "Delete failed"), errorMessage(error, t));
    }
  }

  return <Card>
    {confirmDialog}
    <CardHeader className="flex flex-col gap-3 space-y-0 md:flex-row md:items-start md:justify-between">
      <div className="min-w-0 flex-1"><CardTitle>{tx("主机告警规则", "Host alert rules")}</CardTitle><CardDescription>{tx("新加入的主机会自动获得磁盘、内存、服务失败、负载异常和 Agent 离线的基础规则；这里可以调整阈值、持续时间和冷却时间，或新增规则。编辑规则时会显示每个指标的含义和建议阈值。", "New hosts get baseline rules for disk, memory, failed services, unusual load and Agent offline; adjust thresholds, durations and cooldowns here, or add rules. Editing a rule shows what its metric means and a suggested threshold.")}</CardDescription></div>
      <div className="flex shrink-0 gap-2"><Select className={`${inputClass} w-40 shrink-0`} value={hostFilter} onChange={(event) => setHostFilter(event.target.value)} aria-label={tx("主机", "Host")}><option value="">{tx("所有主机", "All hosts")}</option>{hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</Select><Button onClick={() => { setTarget("host"); setDraft({ ...emptyRule, hostId: hostFilter || hosts[0]?.id || "" }); }}><Plus className="h-4 w-4" />{tx("新增", "Add")}</Button></div>
    </CardHeader>
    <CardContent>
      {rules.error && <p role="alert" className="mb-3 text-sm text-destructive">{errorMessage(rules.error, t)}</p>}
      {items.length ? <ul className="divide-y rounded-xl border">{items.map((rule) => <li key={rule.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5">
        <div className="min-w-0 flex-1 basis-72">
          <div className="flex flex-wrap items-center gap-2">{levelBadge(rule.severity, tx)}<span className="truncate font-medium">{rule.name}</span>{!rule.enabled && <Badge variant="secondary">{tx("已停用", "Disabled")}</Badge>}</div>
          <p className="mt-0.5 truncate text-xs text-muted-foreground" title={metricLabels[rule.metric] ? tx(metricLabels[rule.metric].meaning[0], metricLabels[rule.metric].meaning[1]) : undefined}>{hostName(rule.hostId)} · {metricName(rule.metric)}{binaryMetrics.has(rule.metric) ? "" : rule.operator === UNUSUAL ? ` ${tx("偏离常态 {n}σ", "unusual by {n}σ", { n: rule.threshold })}` : ` ${rule.operator} ${rule.threshold}${metricLabels[rule.metric]?.unit || ""}`} · {tx("持续 {n} 秒", "for {n}s", { n: rule.durationSeconds })} · {tx("冷却 {n} 分钟", "cooldown {n} min", { n: Math.round(rule.cooldownSeconds / 60) })}</p>
        </div>
        <div className="flex gap-1">
          <Button size="sm" variant="ghost" onClick={() => void toggle(rule)}>{rule.enabled ? tx("停用", "Disable") : tx("启用", "Enable")}</Button>
          <Button size="sm" variant="ghost" onClick={() => setDraft({ ...rule })}><Pencil className="h-3.5 w-3.5" />{tx("编辑", "Edit")}</Button>
          <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={tx("删除", "Delete")} onClick={() => void remove(rule)}><Trash2 className="h-3.5 w-3.5" /></Button>
        </div>
      </li>)}</ul> : !rules.loading && <p className="py-10 text-center text-sm text-muted-foreground">{tx("没有规则", "No rules")}</p>}
    </CardContent>
    <Dialog open={Boolean(draft)} onOpenChange={(value) => { if (!value && !saving) setDraft(undefined); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader><DialogTitle>{draft?.id ? tx("编辑规则", "Edit rule") : tx("新增规则", "New rule")}</DialogTitle><DialogDescription>{tx("指标持续超过阈值达到「持续时间」才告警；恢复同理。冷却时间内同一规则不重复告警。", "An alert fires once the metric stays past the threshold for the duration, and recovers the same way. The cooldown stops repeats of one rule.")}</DialogDescription></DialogHeader>
        {draft && <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <div className="flex justify-end sm:col-span-2"><AIFillButton kind="alert" hostId={draft.hostId || undefined} hint={`metric names: ${thresholdMetrics.join(", ")}. Write one line for one rule using one of these names.`} accept={(text) => Boolean(parseThresholdLine(text, thresholdMetrics))} onFill={(text) => { const rule = parseThresholdLine(text, thresholdMetrics); if (rule) set(rule); }} /></div>
          <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{tx("名称", "Name")}</span><Input className={`w-auto ${inputClass}`} value={draft.name} onChange={(event) => set({ name: event.target.value })} /></label>
          {!draft.id && <label className="space-y-1"><span className="text-muted-foreground">{tx("应用到", "Apply to")}</span><Select className={`w-auto ${inputClass}`} value={target} onChange={(event) => setTarget(event.target.value)}>
            <option value="host">{tx("一台主机", "One host")}</option>
            {meta.groups.map((group) => <option key={group.id} value={`group:${group.id}`}>{tx("分组：{name}（{n} 台）", "Group: {name} ({n})", { name: group.name, n: targetHosts(`group:${group.id}`, "").length })}</option>)}
            {meta.tags.map((tag) => <option key={tag.id} value={`tag:${tag.id}`}>{tx("标签：{name}（{n} 台）", "Tag: {name} ({n})", { name: tag.name, n: targetHosts(`tag:${tag.id}`, "").length })}</option>)}
            <option value="all">{tx("全部主机（{n} 台）", "All hosts ({n})", { n: hosts.length })}</option>
          </Select></label>}
          {(draft.id || target === "host") && <label className="space-y-1"><span className="text-muted-foreground">{tx("主机", "Host")}</span><Select className={`w-auto ${inputClass}`} value={draft.hostId} onChange={(event) => set({ hostId: event.target.value })}>{hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</Select></label>}
          <label className="space-y-1"><span className="text-muted-foreground">{tx("指标", "Metric")}</span><Select className={`w-auto ${inputClass}`} value={draft.metric} onChange={(event) => set({ metric: event.target.value, ...(draft.operator === UNUSUAL && !usualMetrics.has(event.target.value) ? { operator: ">=" } : {}) })}>{Object.keys(metricLabels).map((metric) => <option key={metric} value={metric}>{metricName(metric)}</option>)}</Select></label>
          {metricLabels[draft.metric] && <div className="space-y-1 rounded-lg bg-muted/50 px-3 py-2 text-xs text-muted-foreground sm:col-span-2">
            <p>{tx(metricLabels[draft.metric].meaning[0], metricLabels[draft.metric].meaning[1])}</p>
            <p><span className="font-medium text-foreground">{tx("建议：", "Suggested: ")}</span>{tx(metricLabels[draft.metric].advice[0], metricLabels[draft.metric].advice[1])}</p>
          </div>}
          {!binaryMetrics.has(draft.metric) && <>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("比较", "Comparison")}</span><Select className={`w-auto ${inputClass}`} value={draft.operator} onChange={(event) => set({ operator: event.target.value, ...(event.target.value === UNUSUAL ? { threshold: 3 } : draft.operator === UNUSUAL ? { threshold: 90 } : {}) })}>{[">=", ">", "<=", "<", "=="].map((op) => <option key={op} value={op}>{op}</option>)}{usualMetrics.has(draft.metric) && <option value={UNUSUAL}>{tx("偏离常态（动态阈值）", "Unusual (dynamic threshold)")}</option>}</Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{draft.operator === UNUSUAL ? tx("标准差倍数（1–10）", "Standard deviations (1–10)") : tx("阈值", "Threshold")}</span><Input className={`w-auto ${inputClass}`} type="number" min={draft.operator === UNUSUAL ? 1 : 0} max={draft.operator === UNUSUAL ? 10 : undefined} step="any" value={draft.threshold} onChange={(event) => set({ threshold: Number(event.target.value) })} /></label>
            {draft.operator === UNUSUAL && <p className="text-xs text-muted-foreground sm:col-span-2">{tx("阈值跟着主机自己走：过去 7 天的平均值加上这么多倍标准差，每小时更新一次。适合负载随业务变化、难定固定阈值的主机。", "The line follows the host: the past 7 days' mean plus this many standard deviations, updated hourly. Useful where load follows the business and a fixed line is hard to pick.")}</p>}
          </>}
          <label className="space-y-1"><span className="text-muted-foreground">{tx("级别", "Severity")}</span><Select className={`w-auto ${inputClass}`} value={draft.severity} onChange={(event) => set({ severity: event.target.value })}><option value="warning">{tx("警告", "Warning")}</option><option value="critical">{tx("严重", "Critical")}</option></Select></label>
          <label className="space-y-1"><span className="text-muted-foreground">{tx("持续时间（秒）", "Duration (s)")}</span><Input className={`w-auto ${inputClass}`} type="number" min={0} max={86400} value={draft.durationSeconds} onChange={(event) => set({ durationSeconds: Number(event.target.value) })} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{tx("恢复确认（秒）", "Recovery (s)")}</span><Input className={`w-auto ${inputClass}`} type="number" min={0} max={86400} value={draft.recoveryDurationSeconds} onChange={(event) => set({ recoveryDurationSeconds: Number(event.target.value) })} /></label>
          <label className="space-y-1"><span className="text-muted-foreground">{tx("冷却（秒）", "Cooldown (s)")}</span><Input className={`w-auto ${inputClass}`} type="number" min={0} max={86400} value={draft.cooldownSeconds} onChange={(event) => set({ cooldownSeconds: Number(event.target.value) })} /></label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={draft.enabled} onChange={(event) => set({ enabled: event.target.checked })} />{tx("启用", "Enabled")}</label>
        </DialogBody>}
        <DialogFooter><Button variant="outline" onClick={() => setDraft(undefined)} disabled={saving}>{tx("取消", "Cancel")}</Button><Button onClick={() => void save()} disabled={saving || !draft?.name || (draft?.id || target === "host" ? !draft?.hostId : !targetHosts(target, "").length)}>{tx("保存", "Save")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </Card>;
}
