import { EmptyState } from "@/components/ui/states";
import "@/i18n/pages/alert-vmlab";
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
      toast(t("alertVmLab.k1"));
    } catch (error) {
      toast(t("alertVmLab.k2"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function rotateToken() {
    setSaving(true);
    try {
      const res = await v8Api.call<{ policies: PolicySet }>("POST", "/api/v8/alert-center/policies/rotate-token");
      setDraft(res.policies);
      toast(t("alertVmLab.k3"));
    } catch (error) {
      toast(t("alertVmLab.k4"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  if (query.error) return <ErrorNotice error={query.error} onRetry={query.reload} />;
  if (!draft) return <EmptyState title={t("alertVmLab.k5")} />;

  const webhookUrl = draft.inbound.token ? `${window.location.origin}/hooks/alerts/${draft.inbound.token}` : "";

  return (
    <div className="space-y-4">
      <div className="flex justify-end">
        <Button disabled={saving} onClick={() => void save(draft)}><Save className="h-4 w-4" />{t("alertVmLab.k6")}</Button>
      </div>

      {/* 1. Routing Rules */}
      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-3 space-y-0">
          <div>
            <CardTitle>{t("alertVmLab.k7")}</CardTitle>
            <CardDescription>{t("alertVmLab.k8")}</CardDescription>
          </div>
          <Button size="sm" variant="outline" onClick={() => setDraft({ ...draft, routes: [...draft.routes, { id: `route-${Date.now()}`, name: t("alertVmLab.k9"), enabled: true, sources: [], levels: [], hostIds: [], match: "", channelIds: [], stopOnMatch: true }] })}><Plus className="h-4 w-4" />{t("alertVmLab.k10")}</Button>
        </CardHeader>
        <CardContent className="space-y-3">
          {!draft.routes.length ? <p className="text-sm text-muted-foreground">{t("alertVmLab.k11")}</p> : draft.routes.map((route, idx) => (
            <div key={route.id} className="space-y-2 rounded-lg border p-3 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <Input className={`${inputClass} max-w-[14rem]`} value={route.name} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, name: e.target.value }; setDraft({ ...draft, routes: next }); }} placeholder={t("alertVmLab.k12")} />
                <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={route.enabled} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, enabled: e.target.checked }; setDraft({ ...draft, routes: next }); }} />{t("alertVmLab.k13")}</label>
                <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={Boolean(route.stopOnMatch)} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, stopOnMatch: e.target.checked }; setDraft({ ...draft, routes: next }); }} />{t("alertVmLab.k14")}</label>
                <Button size="sm" variant="ghost" className="ml-auto text-destructive" onClick={() => setDraft({ ...draft, routes: draft.routes.filter((_, i) => i !== idx) })}><Trash2 className="h-3.5 w-3.5" /></Button>
              </div>
              <div className="grid gap-2 md:grid-cols-3">
                <Select className={inputClass} value={route.levels?.[0] || ""} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, levels: e.target.value ? [e.target.value] : [] }; setDraft({ ...draft, routes: next }); }} aria-label={t("alertVmLab.k15")}>
                  <option value="">{t("alertVmLab.k16")}</option>
                  <option value="critical">{t("alertVmLab.k17")}</option>
                  <option value="warning">{t("alertVmLab.k18")}</option>
                </Select>
                <Select className={inputClass} value={route.sources?.[0] || ""} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, sources: e.target.value ? [e.target.value] : [] }; setDraft({ ...draft, routes: next }); }} aria-label={t("alertVmLab.k19")}>
                  <option value="">{t("alertVmLab.k20")}</option>
                  {sources.map((s) => <option key={s} value={s}>{sourceLabel(s, tx)}</option>)}
                </Select>
                <Input className={inputClass} value={route.match || ""} onChange={(e) => { const next = [...draft.routes]; next[idx] = { ...route, match: e.target.value }; setDraft({ ...draft, routes: next }); }} placeholder={t("alertVmLab.k21")} />
              </div>
              <div className="flex flex-wrap items-center gap-3 text-xs">
                <span className="text-muted-foreground">{t("alertVmLab.k22")}</span>
                {channelList.map((ch) => (
                  <label key={ch.id} className="flex items-center gap-1">
                    <Checkbox checked={(route.channelIds || []).includes(ch.id)} onChange={(e) => { const next = [...draft.routes]; const cur = route.channelIds || []; next[idx] = { ...route, channelIds: e.target.checked ? [...cur, ch.id] : cur.filter((id) => id !== ch.id) }; setDraft({ ...draft, routes: next }); }} />
                    {ch.name}
                  </label>
                ))}
                {!channelList.length && <span className="text-muted-foreground">{t("alertVmLab.k23")}</span>}
              </div>
            </div>
          ))}
        </CardContent>
      </Card>

      {/* 2. Inhibition Rules & Flap Detection */}
      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-3 space-y-0">
          <div>
            <CardTitle className="flex items-center gap-2"><ShieldAlert className="h-4 w-4 text-primary" />{t("alertVmLab.k24")}</CardTitle>
            <CardDescription>{t("alertVmLab.k25")}</CardDescription>
          </div>
          <Button size="sm" variant="outline" onClick={() => setDraft({ ...draft, inhibits: [...draft.inhibits, { id: `inh-${Date.now()}`, name: t("alertVmLab.k26"), enabled: true, sourceLevel: "critical", targetLevel: "warning", sameHost: true }] })}><Plus className="h-4 w-4" />{t("alertVmLab.k27")}</Button>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="flex flex-wrap items-center gap-3 rounded-lg border bg-muted/20 p-3 text-sm">
            <label className="flex items-center gap-2 font-medium"><Checkbox checked={draft.flap.enabled} onChange={(e) => setDraft({ ...draft, flap: { ...draft.flap, enabled: e.target.checked } })} />{t("alertVmLab.k28")}</label>
            <label className="flex items-center gap-1.5 text-xs text-muted-foreground">{t("alertVmLab.k29")}<Input type="number" min={1} max={120} className="h-8 w-20 text-xs" value={draft.flap.windowMinutes} onChange={(e) => setDraft({ ...draft, flap: { ...draft.flap, windowMinutes: Number(e.target.value) || 15 } })} /></label>
            <label className="flex items-center gap-1.5 text-xs text-muted-foreground">{t("alertVmLab.k30")}<Input type="number" min={2} max={50} className="h-8 w-20 text-xs" value={draft.flap.threshold} onChange={(e) => setDraft({ ...draft, flap: { ...draft.flap, threshold: Number(e.target.value) || 4 } })} /></label>
          </div>
          {draft.inhibits.map((inh, idx) => (
            <div key={inh.id} className="space-y-2 rounded-lg border p-3 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <Input className={`${inputClass} max-w-[16rem]`} value={inh.name} onChange={(e) => { const next = [...draft.inhibits]; next[idx] = { ...inh, name: e.target.value }; setDraft({ ...draft, inhibits: next }); }} />
                <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={inh.enabled} onChange={(e) => { const next = [...draft.inhibits]; next[idx] = { ...inh, enabled: e.target.checked }; setDraft({ ...draft, inhibits: next }); }} />{t("alertVmLab.k13")}</label>
                <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={inh.sameHost} onChange={(e) => { const next = [...draft.inhibits]; next[idx] = { ...inh, sameHost: e.target.checked }; setDraft({ ...draft, inhibits: next }); }} />{t("alertVmLab.k31")}</label>
                <Button size="sm" variant="ghost" className="ml-auto text-destructive" onClick={() => setDraft({ ...draft, inhibits: draft.inhibits.filter((_, i) => i !== idx) })}><Trash2 className="h-3.5 w-3.5" /></Button>
              </div>
              <div className="grid gap-2 sm:grid-cols-2">
                <Select className={inputClass} value={inh.sourceLevel || ""} onChange={(e) => { const next = [...draft.inhibits]; next[idx] = { ...inh, sourceLevel: e.target.value }; setDraft({ ...draft, inhibits: next }); }}>
                  <option value="critical">{t("alertVmLab.k32")}</option>
                  <option value="warning">{t("alertVmLab.k33")}</option>
                  <option value="">{t("alertVmLab.k34")}</option>
                </Select>
                <Select className={inputClass} value={inh.targetLevel || ""} onChange={(e) => { const next = [...draft.inhibits]; next[idx] = { ...inh, targetLevel: e.target.value }; setDraft({ ...draft, inhibits: next }); }}>
                  <option value="warning">{t("alertVmLab.k35")}</option>
                  <option value="info">{t("alertVmLab.k36")}</option>
                  <option value="">{t("alertVmLab.k37")}</option>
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
            <CardTitle className="flex items-center gap-2"><Users className="h-4 w-4 text-primary" />{t("alertVmLab.k38")}</CardTitle>
            <CardDescription>{t("alertVmLab.k39")}</CardDescription>
          </div>
          <Button size="sm" variant="outline" onClick={() => setDraft({ ...draft, schedules: [...draft.schedules, { id: `oc-${Date.now()}`, name: t("alertVmLab.k40"), enabled: true, members: [], rotationDays: 7, startDate: new Date().toISOString().slice(0, 10), channelIds: [] }] })}><Plus className="h-4 w-4" />{t("alertVmLab.k41")}</Button>
        </CardHeader>
        <CardContent className="space-y-3">
          {!draft.schedules.length ? <p className="text-sm text-muted-foreground">{t("alertVmLab.k42")}</p> : draft.schedules.map((sch, idx) => {
            const active = currentOnCall(sch);
            return (
              <div key={sch.id} className="space-y-2 rounded-lg border p-3 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <Input className={`${inputClass} max-w-[14rem]`} value={sch.name} onChange={(e) => { const next = [...draft.schedules]; next[idx] = { ...sch, name: e.target.value }; setDraft({ ...draft, schedules: next }); }} />
                  {active && <Badge variant="success">{t("alertVmLab.k43", { name: active })}</Badge>}
                  <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={sch.enabled} onChange={(e) => { const next = [...draft.schedules]; next[idx] = { ...sch, enabled: e.target.checked }; setDraft({ ...draft, schedules: next }); }} />{t("alertVmLab.k13")}</label>
                  <Button size="sm" variant="ghost" className="ml-auto text-destructive" onClick={() => setDraft({ ...draft, schedules: draft.schedules.filter((_, i) => i !== idx) })}><Trash2 className="h-3.5 w-3.5" /></Button>
                </div>
                <div className="grid gap-2 md:grid-cols-3">
                  <Input className={inputClass} value={sch.members.join(", ")} onChange={(e) => { const next = [...draft.schedules]; next[idx] = { ...sch, members: e.target.value.split(/[,，]/).map((s) => s.trim()).filter(Boolean) }; setDraft({ ...draft, schedules: next }); }} placeholder={t("alertVmLab.k44")} />
                  <label className="flex items-center gap-2 text-xs text-muted-foreground">{t("alertVmLab.k45")}<Input type="number" min={1} max={90} className={`${inputClass} w-24`} value={sch.rotationDays} onChange={(e) => { const next = [...draft.schedules]; next[idx] = { ...sch, rotationDays: Number(e.target.value) || 7 }; setDraft({ ...draft, schedules: next }); }} /></label>
                  <label className="flex items-center gap-2 text-xs text-muted-foreground">{t("alertVmLab.k46")}<Input type="date" className={inputClass} value={sch.startDate} onChange={(e) => { const next = [...draft.schedules]; next[idx] = { ...sch, startDate: e.target.value }; setDraft({ ...draft, schedules: next }); }} /></label>
                </div>
              </div>
            );
          })}
        </CardContent>
      </Card>

      {/* 4. Inbound External Alert Webhook */}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Webhook className="h-4 w-4 text-primary" />{t("alertVmLab.k47")}</CardTitle>
          <CardDescription>{t("alertVmLab.k48")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3 text-sm">
          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2"><Checkbox checked={draft.inbound.enabled} onChange={(e) => setDraft({ ...draft, inbound: { ...draft.inbound, enabled: e.target.checked } })} />{t("alertVmLab.k49")}</label>
            <Button size="sm" variant="outline" disabled={saving} onClick={() => void rotateToken()}><RefreshCw className="h-3.5 w-3.5" />{t("alertVmLab.k50")}</Button>
          </div>
          {webhookUrl && (
            <div className="space-y-2">
              <div className="flex items-center gap-2">
                <Input readOnly className={`${inputClass} font-mono text-xs`} value={webhookUrl} />
                <Button size="sm" variant="outline" onClick={() => { void navigator.clipboard?.writeText(webhookUrl); toast(t("alertVmLab.k51")); }}><Copy className="h-3.5 w-3.5" />{t("alertVmLab.k52")}</Button>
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
