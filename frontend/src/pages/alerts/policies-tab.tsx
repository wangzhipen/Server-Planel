// P2 Alert Center Policies: Routing rules, Inhibition rules, Real-time Flap Detection, On-Call Rotation & Inbound Webhook.
import { useEffect, useState } from "react";
import { Copy, Plus, RefreshCw, Save, ShieldAlert, Trash2, Users, Webhook } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { ErrorNotice } from "@/components/error-notice";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { type HostOption, inputClass, sourceLabel, sources, type Tx } from "@/pages/alerts/shared";

interface RouteRule {
  id: string;
  name: string;
  enabled: boolean;
  sources?: string[];
  levels?: string[];
  hostIds?: string[];
  match?: string;
  channelIds?: string[];
  stopOnMatch?: boolean;
}

interface InhibitRule {
  id: string;
  name: string;
  enabled: boolean;
  sourceLevel?: string;
  sourceSources?: string[];
  targetLevel?: string;
  targetSources?: string[];
  sameHost: boolean;
  match?: string;
}

interface OnCallSchedule {
  id: string;
  name: string;
  enabled: boolean;
  members: string[];
  rotationDays: number;
  startDate: string;
  channelIds?: string[];
}

interface PolicySet {
  routes: RouteRule[];
  inhibits: InhibitRule[];
  flap: { enabled: boolean; windowMinutes: number; threshold: number };
  schedules: OnCallSchedule[];
  inbound: { enabled: boolean; token: string };
}

function currentOnCall(schedule: OnCallSchedule): string {
  if (!schedule.enabled || !schedule.members.length) return "";
  const days = schedule.rotationDays > 0 ? schedule.rotationDays : 7;
  const start = new Date(`${schedule.startDate}T00:00:00Z`).getTime();
  if (Number.isNaN(start)) return schedule.members[0];
  const elapsed = Math.max(0, Math.floor((Date.now() - start) / 86_400_000));
  return schedule.members[Math.floor(elapsed / days) % schedule.members.length];
}

export function PoliciesTab({ tx, refresh, hosts }: { tx: Tx; refresh: number; hosts: HostOption[] }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [saving, setSaving] = useState(false);
  const [draft, setDraft] = useState<PolicySet | null>(null);
  const query = useV8Query<{ policies: PolicySet }>((signal) => v8Api.call("GET", "/api/v8/alert-center/policies", undefined, { signal }), [refresh], { passSignal: true, dedupKey: "alert-policies" });
  const channels = useV8Query<{ channels?: Array<{ id: string; name: string; type: string }> }>((signal) => v8Api.call("GET", "/api/v8/notifications/channels", undefined, { signal }).catch(() => ({ channels: [] })), [], { passSignal: true, dedupKey: "alert-policy-channels" });
  const channelList = channels.data?.channels || [];

  useEffect(() => {
    if (query.data?.policies) setDraft(query.data.policies);
  }, [query.data]);

  async function save(next: PolicySet) {
    setSaving(true);
    try {
      const res = await v8Api.call<{ policies: PolicySet }>("PUT", "/api/v8/alert-center/policies", next);
      setDraft(res.policies);
      toast(tx("策略已保存", "Policies saved"));
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function rotateToken() {
    setSaving(true);
    try {
      const res = await v8Api.call<{ policies: PolicySet }>("POST", "/api/v8/alert-center/policies/rotate-token");
      setDraft(res.policies);
      toast(tx("接入密钥已轮换", "Inbound token rotated"));
    } catch (error) {
      toast(tx("轮换失败", "Rotate failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  if (query.error) return <ErrorNotice error={query.error} onRetry={query.reload} />;
  if (!draft) return <p className="py-10 text-center text-sm text-muted-foreground">{tx("正在读取策略配置…", "Loading policies…")}</p>;

  const webhookUrl = draft.inbound.token ? `${window.location.origin}/hooks/alerts/${draft.inbound.token}` : "";

  return (
    <div className="space-y-4">
      <div className="flex justify-end">
        <Button disabled={saving} onClick={() => void save(draft)}><Save className="h-4 w-4" />{tx("保存全部策略", "Save all policies")}</Button>
      </div>

      {/* 1. Routing Rules */}
      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-3 space-y-0">
          <div>
            <CardTitle>{tx("告警路由分发规则", "Alert routing rules")}</CardTitle>
            <CardDescription>{tx("按来源、级别、主机或关键字将告警精准路由到指定通知渠道；未命中任何规则时走全局订阅渠道。", "Route alerts by source, level, host, or keyword to specific channels; unmatched alerts fall back to global subscriptions.")}</CardDescription>
          </div>
          <Button size="sm" variant="outline" onClick={() => setDraft({ ...draft, routes: [...draft.routes, { id: `route-${Date.now()}`, name: tx("新路由规则", "New route"), enabled: true, sources: [], levels: [], hostIds: [], match: "", channelIds: [], stopOnMatch: true }] })}><Plus className="h-4 w-4" />{tx("新增路由", "Add route")}</Button>
        </CardHeader>
        <CardContent className="space-y-3">
          {!draft.routes.length ? <p className="text-sm text-muted-foreground">{tx("暂无路由规则，所有告警按渠道全局订阅发送。", "No routing rules yet; alerts use global channel subscriptions.")}</p> : draft.routes.map((route, idx) => (
            <div key={route.id} className="space-y-2 rounded-lg border p-3 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <Input className={`${inputClass} max-w-[14rem]`} value={route.name} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, name: e.target.value }; setDraft({ ...draft, routes: next }); }} placeholder={tx("规则名", "Rule name")} />
                <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={route.enabled} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, enabled: e.target.checked }; setDraft({ ...draft, routes: next }); }} />{tx("启用", "Enabled")}</label>
                <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={Boolean(route.stopOnMatch)} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, stopOnMatch: e.target.checked }; setDraft({ ...draft, routes: next }); }} />{tx("命中后停止继续匹配", "Stop on match")}</label>
                <Button size="sm" variant="ghost" className="ml-auto text-destructive" onClick={() => setDraft({ ...draft, routes: draft.routes.filter((_, i) => i !== idx) })}><Trash2 className="h-3.5 w-3.5" /></Button>
              </div>
              <div className="grid gap-2 md:grid-cols-3">
                <Select className={inputClass} value={route.levels?.[0] || ""} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, levels: e.target.value ? [e.target.value] : [] }; setDraft({ ...draft, routes: next }); }} aria-label={tx("级别", "Level")}>
                  <option value="">{tx("所有级别", "All levels")}</option>
                  <option value="critical">{tx("仅严重", "Critical only")}</option>
                  <option value="warning">{tx("仅警告", "Warning only")}</option>
                </Select>
                <Select className={inputClass} value={route.sources?.[0] || ""} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, sources: e.target.value ? [e.target.value] : [] }; setDraft({ ...draft, routes: next }); }} aria-label={tx("来源", "Source")}>
                  <option value="">{tx("所有来源", "All sources")}</option>
                  {sources.map((s) => <option key={s} value={s}>{sourceLabel(s, tx)}</option>)}
                </Select>
                <Input className={inputClass} value={route.match || ""} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, match: e.target.value }; setDraft({ ...draft, routes: next }); }} placeholder={tx("标题/内容包含关键字（可选）", "Keyword match (optional)")} />
              </div>
              <div className="flex flex-wrap items-center gap-3 text-xs">
                <span className="text-muted-foreground">{tx("目标渠道：", "Target channels:")}</span>
                {channelList.map((ch) => (
                  <label key={ch.id} className="flex items-center gap-1">
                    <Checkbox checked={(route.channelIds || []).includes(ch.id)} onChange={(e) => { const next = [...draft.routes]; const cur = route.channelIds || []; next[idx] = { ...route, channelIds: e.target.checked ? [...cur, ch.id] : cur.filter((id) => id !== ch.id) }; setDraft({ ...draft, routes: next }); }} />
                    {ch.name}
                  </label>
                ))}
                {!channelList.length && <span className="text-muted-foreground">{tx("请先在系统设置中配置通知渠道", "Configure notification channels in System Settings first")}</span>}
              </div>
            </div>
          ))}
        </CardContent>
      </Card>

      {/* 2. Inhibition Rules & Flap Detection */}
      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-3 space-y-0">
          <div>
            <CardTitle className="flex items-center gap-2"><ShieldAlert className="h-4 w-4 text-primary" />{tx("告警抑制与实时防抖", "Inhibition & real-time flap control")}</CardTitle>
            <CardDescription>{tx("当高级别或根因告警触发时自动抑制下级重复告警；实时抖动检测会在短时间内频繁震荡时自动降噪。", "Suppress downstream alerts when a root-cause alert is firing; flap control throttles rapidly oscillating alerts automatically.")}</CardDescription>
          </div>
          <Button size="sm" variant="outline" onClick={() => setDraft({ ...draft, inhibits: [...draft.inhibits, { id: `inh-${Date.now()}`, name: tx("严重告警抑制同主机警告", "Critical inhibits same-host warning"), enabled: true, sourceLevel: "critical", targetLevel: "warning", sameHost: true }] })}><Plus className="h-4 w-4" />{tx("新增抑制规则", "Add inhibition")}</Button>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="flex flex-wrap items-center gap-3 rounded-lg border bg-muted/20 p-3 text-sm">
            <label className="flex items-center gap-2 font-medium"><Checkbox checked={draft.flap.enabled} onChange={(e) => setDraft({ ...draft, flap: { ...draft.flap, enabled: e.target.checked } })} />{tx("启用实时抖动抑制", "Enable real-time flap suppression")}</label>
            <label className="flex items-center gap-1.5 text-xs text-muted-foreground">{tx("统计窗口（分钟）", "Window (min)")}<Input type="number" min={1} max={120} className="h-8 w-20 text-xs" value={draft.flap.windowMinutes} onChange={(e) => setDraft({ ...draft, flap: { ...draft.flap, windowMinutes: Number(e.target.value) || 15 } })} /></label>
            <label className="flex items-center gap-1.5 text-xs text-muted-foreground">{tx("触发次数阈值", "Transition threshold")}<Input type="number" min={2} max={50} className="h-8 w-20 text-xs" value={draft.flap.threshold} onChange={(e) => setDraft({ ...draft, flap: { ...draft.flap, threshold: Number(e.target.value) || 4 } })} /></label>
          </div>
          {draft.inhibits.map((inh, idx) => (
            <div key={inh.id} className="space-y-2 rounded-lg border p-3 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <Input className={`${inputClass} max-w-[16rem]`} value={inh.name} onChange={(e) => { const next = [...draft.inhibits]; next[idx] = { ...inh, name: e.target.value }; setDraft({ ...draft, inhibits: next }); }} />
                <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={inh.enabled} onChange={(e) => { const next = [...draft.inhibits]; next[idx] = { ...inh, enabled: e.target.checked }; setDraft({ ...draft, inhibits: next }); }} />{tx("启用", "Enabled")}</label>
                <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={inh.sameHost} onChange={(e) => { const next = [...draft.inhibits]; next[idx] = { ...inh, sameHost: e.target.checked }; setDraft({ ...draft, inhibits: next }); }} />{tx("限同一主机", "Same host only")}</label>
                <Button size="sm" variant="ghost" className="ml-auto text-destructive" onClick={() => setDraft({ ...draft, inhibits: draft.inhibits.filter((_, i) => i !== idx) })}><Trash2 className="h-3.5 w-3.5" /></Button>
              </div>
              <div className="grid gap-2 sm:grid-cols-2">
                <Select className={inputClass} value={inh.sourceLevel || ""} onChange={(e) => { const next = [...draft.inhibits]; next[idx] = { ...inh, sourceLevel: e.target.value }; setDraft({ ...draft, inhibits: next }); }}>
                  <option value="critical">{tx("当存在：严重告警", "When firing: Critical")}</option>
                  <option value="warning">{tx("当存在：警告告警", "When firing: Warning")}</option>
                  <option value="">{tx("当存在：任意级别", "When firing: Any level")}</option>
                </Select>
                <Select className={inputClass} value={inh.targetLevel || ""} onChange={(e) => { const next = [...draft.inhibits]; next[idx] = { ...inh, targetLevel: e.target.value }; setDraft({ ...draft, inhibits: next }); }}>
                  <option value="warning">{tx("抑制：警告告警", "Suppress: Warning")}</option>
                  <option value="info">{tx("抑制：通知类告警", "Suppress: Info")}</option>
                  <option value="">{tx("抑制：任意级别", "Suppress: Any level")}</option>
                </Select>
              </div>
            </div>
          ))}
        </CardContent>
      </Card>

      {/* 3. On-Call Rotation */}
      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-3 space-y-0">
          <div>
            <CardTitle className="flex items-center gap-2"><Users className="h-4 w-4 text-primary" />{tx("值班排班表（On-Call Rotation）", "On-call schedules")}</CardTitle>
            <CardDescription>{tx("按周期轮换值班成员，实时展示当前值班人，支持绑定专属通知渠道。", "Rotate on-call responders on a fixed cadence and display the active responder.")}</CardDescription>
          </div>
          <Button size="sm" variant="outline" onClick={() => setDraft({ ...draft, schedules: [...draft.schedules, { id: `oc-${Date.now()}`, name: tx("主值班组", "Primary On-Call"), enabled: true, members: [], rotationDays: 7, startDate: new Date().toISOString().slice(0, 10), channelIds: [] }] })}><Plus className="h-4 w-4" />{tx("新增排班", "Add schedule")}</Button>
        </CardHeader>
        <CardContent className="space-y-3">
          {!draft.schedules.length ? <p className="text-sm text-muted-foreground">{tx("暂无值班排班表。", "No on-call schedules configured.")}</p> : draft.schedules.map((sch, idx) => {
            const active = currentOnCall(sch);
            return (
              <div key={sch.id} className="space-y-2 rounded-lg border p-3 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <Input className={`${inputClass} max-w-[14rem]`} value={sch.name} onChange={(e) => { const next = [...draft.schedules]; next[idx] = { ...sch, name: e.target.value }; setDraft({ ...draft, schedules: next }); }} />
                  {active && <Badge variant="success">{tx("当前值班：{name}", "On call: {name}", { name: active })}</Badge>}
                  <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={sch.enabled} onChange={(e) => { const next = [...draft.schedules]; next[idx] = { ...sch, enabled: e.target.checked }; setDraft({ ...draft, schedules: next }); }} />{tx("启用", "Enabled")}</label>
                  <Button size="sm" variant="ghost" className="ml-auto text-destructive" onClick={() => setDraft({ ...draft, schedules: draft.schedules.filter((_, i) => i !== idx) })}><Trash2 className="h-3.5 w-3.5" /></Button>
                </div>
                <div className="grid gap-2 md:grid-cols-3">
                  <Input className={inputClass} value={sch.members.join(", ")} onChange={(e) => { const next = [...draft.schedules]; next[idx] = { ...sch, members: e.target.value.split(/[,，]/).map((s) => s.trim()).filter(Boolean) }; setDraft({ ...draft, schedules: next }); }} placeholder={tx("值班成员（逗号分隔，如 张三, 李四）", "Members (comma separated)")} />
                  <label className="flex items-center gap-2 text-xs text-muted-foreground">{tx("轮换周期（天）", "Rotate (days)")}<Input type="number" min={1} max={90} className={`${inputClass} w-24`} value={sch.rotationDays} onChange={(e) => { const next = [...draft.schedules]; next[idx] = { ...sch, rotationDays: Number(e.target.value) || 7 }; setDraft({ ...draft, schedules: next }); }} /></label>
                  <label className="flex items-center gap-2 text-xs text-muted-foreground">{tx("起始日期", "Start date")}<Input type="date" className={inputClass} value={sch.startDate} onChange={(e) => { const next = [...draft.schedules]; next[idx] = { ...sch, startDate: e.target.value }; setDraft({ ...draft, schedules: next }); }} /></label>
                </div>
              </div>
            );
          })}
        </CardContent>
      </Card>

      {/* 4. Inbound External Alert Webhook */}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Webhook className="h-4 w-4 text-primary" />{tx("外部告警接入 Webhook", "Inbound alert webhook")}</CardTitle>
          <CardDescription>{tx("兼容 Prometheus Alertmanager、Grafana 与通用 JSON 告警推送，接入后统一参与去重、静默、抑制、路由与 AI 根因分析。", "Accepts Prometheus Alertmanager, Grafana, and generic JSON payloads into the unified Alert Hub pipeline.")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3 text-sm">
          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2"><Checkbox checked={draft.inbound.enabled} onChange={(e) => setDraft({ ...draft, inbound: { ...draft.inbound, enabled: e.target.checked } })} />{tx("启用外部告警 Webhook 接入", "Enable inbound webhook")}</label>
            <Button size="sm" variant="outline" disabled={saving} onClick={() => void rotateToken()}><RefreshCw className="h-3.5 w-3.5" />{tx("生成/轮换密钥", "Rotate token")}</Button>
          </div>
          {webhookUrl && (
            <div className="space-y-2">
              <div className="flex items-center gap-2">
                <Input readOnly className={`${inputClass} font-mono text-xs`} value={webhookUrl} />
                <Button size="sm" variant="outline" onClick={() => { void navigator.clipboard?.writeText(webhookUrl); toast(tx("已复制接入地址", "Webhook URL copied")); }}><Copy className="h-3.5 w-3.5" />{tx("复制", "Copy")}</Button>
              </div>
              <pre className="overflow-x-auto rounded-md border bg-muted/30 p-2.5 font-mono text-xs text-muted-foreground">{`curl -X POST "${webhookUrl}" -H "Content-Type: application/json" -d '{"title":"Demo Alert","level":"critical","text":"Disk > 95%"}'`}</pre>
            </div>
          )}
          {!hosts.length && null}
        </CardContent>
      </Card>
    </div>
  );
}
