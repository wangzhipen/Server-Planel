// AI settings: providers, models and usage.
import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useEffect, useMemo, useState } from "react";
import { Bot, CheckCircle2, Loader2 } from "lucide-react";
import { v8Api, selectAIProvider } from "@/api/v8";
import { AIPrivacyCard } from "@/pages/ai-privacy";
import { AIEvalCard } from "@/pages/system/ai-eval-card";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { formatNumber } from "@/lib/formatters";
import { field, text } from "@/pages/system/shared";
import { Field } from "@/components/ui/field";
import "@/i18n/pages/ai-model-usage";
import "@/i18n/pages/ai-agents";
import "@/i18n/pages/ai-permissions";
import "@/i18n/pages/ai-task";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { parseSystemRules, systemRulesText, type SystemRule } from "@/pages/system/ai-permission-rules";

/* ---------------- AI ---------------- */

interface AISettings { defaultProviderId: string; defaultModel: string; toolRounds: number; lightProviderId?: string; lightModel?: string; agentProviderId?: string; agentModel?: string; maxRuns?: number; disableAutoMode?: boolean; permissionRules?: SystemRule[] }

interface UsageRow { providerId: string; model: string; purpose?: string; requests: number; failures: number; tokens: number; avgLatencyMs: number; users: number }

export const aiSettingsApi = {
  get: () => v8Api.call<{ success: boolean; ai: AISettings; usage: UsageRow[] }>("GET", "/api/v8/settings/ai"),
  save: (ai: AISettings) => v8Api.call<{ success: boolean; ai: AISettings }>("PUT", "/api/v8/settings/ai", { ai }),
};

type ProviderRecord = Record<string, unknown>;

const providerID = (item: ProviderRecord) => String(item.id || item.providerId || "");

const providerModels = (item?: ProviderRecord) => {
  const models = (item?.models as unknown[]) || [];
  const list = models.map((model) => (typeof model === "string" ? model : String((model as { id?: string; name?: string })?.id || (model as { name?: string })?.name || ""))).filter(Boolean);
  const single = String(item?.model || item?.defaultModel || "");
  return single && !list.includes(single) ? [single, ...list] : list;
};

export function AISection({ isAdmin }: { isAdmin: boolean }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [value, setValue] = useState<AISettings | null>(null);
  const [usage, setUsage] = useState<UsageRow[]>([]);
  const [providers, setProviders] = useState<ProviderRecord[]>([]);
  const [busy, setBusy] = useState(false);
  const [rulesText, setRulesText] = useState("");
  useEffect(() => {
    aiSettingsApi.get().then((r) => { setValue(r.ai); setRulesText(systemRulesText(r.ai.permissionRules)); setUsage(r.usage || []); }).catch((e) => toast(tx("读取失败", "Load failed"), text(e)));
    v8Api.listAIProviders().then((r) => {
      // An admin's own providers are also in "managed": list each one once.
      const all = [...((r as { providers?: ProviderRecord[] }).providers || []), ...((r as { managed?: ProviderRecord[] }).managed || [])];
      setProviders(all.filter((item, index) => all.findIndex((other) => providerID(other) === providerID(item)) === index));
    }).catch(() => undefined);
  }, []);
  const selected = providers.find((item) => providerID(item) === value?.defaultProviderId);
  const agentProvider = providers.find((item) => providerID(item) === value?.agentProviderId) || selected;
  const lightProvider = providers.find((item) => providerID(item) === value?.lightProviderId) || selected;
  const totals = useMemo(() => usage.reduce((sum, row) => ({ requests: sum.requests + row.requests, failures: sum.failures + row.failures, tokens: sum.tokens + row.tokens }), { requests: 0, failures: 0, tokens: 0 }), [usage]);
  if (!value) return <LoadingState />;
  return (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Bot className="h-4 w-4" />{tx("助手默认设置", "Assistant defaults")}</CardTitle>
          <CardDescription>{tx("所有用户打开 AI 助手时默认使用的接入与模型；用户仍可在对话框中临时切换。接入的地址和密钥在本页下方管理。", "Provider and model every user starts with; users can still switch per conversation. Endpoints and keys are managed further down this page.")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-3">
          <Field label={tx("默认接入", "Default provider")}><Select className={`${field}`} disabled={!isAdmin} value={value.defaultProviderId} onChange={(e) => setValue({ ...value, defaultProviderId: e.target.value, defaultModel: "" })}>
              <option value="">{tx("自动（第一个可用接入）", "Automatic (first available)")}</option>
              {providers.map((item) => <option key={providerID(item)} value={providerID(item)}>{String(item.name || providerID(item))}</option>)}
            </Select></Field>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("默认模型", "Default model")}</span>
            <Input className={`w-auto ${field}`} disabled={!isAdmin} list="ai-default-models" value={value.defaultModel} onChange={(e) => setValue({ ...value, defaultModel: e.target.value })} placeholder={tx("留空使用接入的默认模型", "Empty = provider default")} />
            <datalist id="ai-default-models">{providerModels(selected || selectAIProvider(undefined) as ProviderRecord | undefined).map((model) => <option key={model} value={model} />)}</datalist>
          </label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("每次回答最多工具步数", "Max tool steps per reply")}</span>
            <Input className={`w-auto ${field}`} disabled={!isAdmin} type="number" min={1} max={20} value={value.toolRounds} onChange={(e) => setValue({ ...value, toolRounds: Number(e.target.value) })} />
            <span className="block text-xs text-muted-foreground">{tx("普通问答和排障最多用这么多步（1–20）。有任务清单的长任务（如开发并部署网站）会按这个步数分段自动续上，最多 120 步", "Questions and troubleshooting stop at this many steps (1–20). A long task with a checklist (such as building and deploying a site) carries on in stages of this size, up to 120 steps")}</span>
          </label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("aiAgents.maxRuns")}</span>
            <Input className={`w-auto ${field}`} disabled={!isAdmin} type="number" min={1} max={8} value={value.maxRuns || 3} onChange={(e) => setValue({ ...value, maxRuns: Number(e.target.value) })} />
            <span className="block text-xs text-muted-foreground">{t("aiAgents.maxRunsHint")}</span>
          </label>
          <div className="space-y-2 rounded-lg border border-dashed p-3 md:col-span-3">
            <p className="text-sm font-medium">{t("aiModelUsage.light.title")}</p>
            <p className="text-xs text-muted-foreground">{t("aiModelUsage.light.hint")}</p>
            <div className="grid gap-4 md:grid-cols-3">
              <Field label={t("aiModelUsage.light.provider")}><Select className={field} disabled={!isAdmin} value={value.lightProviderId || ""} onChange={(e) => setValue({ ...value, lightProviderId: e.target.value })}>
                <option value="">{t("aiModelUsage.light.sameProvider")}</option>
                {providers.map((item) => <option key={providerID(item)} value={providerID(item)}>{String(item.name || providerID(item))}</option>)}
              </Select></Field>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("aiModelUsage.light.model")}</span>
                <Input className={`w-auto ${field}`} disabled={!isAdmin} list="ai-light-models" value={value.lightModel || ""} onChange={(e) => setValue({ ...value, lightModel: e.target.value })} placeholder={t("aiModelUsage.light.modelPlaceholder")} />
                <datalist id="ai-light-models">{providerModels(lightProvider || selectAIProvider(undefined) as ProviderRecord | undefined).map((model) => <option key={model} value={model} />)}</datalist>
              </label>
            </div>
          </div>
          <div className="space-y-2 rounded-lg border border-dashed p-3 md:col-span-3" data-testid="ai-agent-model">
            <p className="text-sm font-medium">{t("aiTask.agentModelTitle")}</p>
            <p className="text-xs text-muted-foreground">{t("aiTask.agentModelHint")}</p>
            <div className="grid gap-4 md:grid-cols-3">
              <Field label={t("aiModelUsage.light.provider")}><Select className={field} disabled={!isAdmin} value={value.agentProviderId || ""} onChange={(e) => setValue({ ...value, agentProviderId: e.target.value })}>
                <option value="">{t("aiModelUsage.light.sameProvider")}</option>
                {providers.map((item) => <option key={providerID(item)} value={providerID(item)}>{String(item.name || providerID(item))}</option>)}
              </Select></Field>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("aiModelUsage.light.model")}</span>
                <Input className={`w-auto ${field}`} disabled={!isAdmin} list="ai-agent-models" value={value.agentModel || ""} onChange={(e) => setValue({ ...value, agentModel: e.target.value })} placeholder={t("aiTask.agentModelPlaceholder")} />
                <datalist id="ai-agent-models">{providerModels(agentProvider || selectAIProvider(undefined) as ProviderRecord | undefined).map((model) => <option key={model} value={model} />)}</datalist>
              </label>
            </div>
          </div>
          <div className="space-y-3 rounded-lg border border-dashed p-3 md:col-span-3" data-testid="ai-permission-settings">
            <p className="text-sm font-medium">{t("aiPermissions.admin.title")}</p>
            <label className="flex items-start gap-3 text-sm">
              <Switch checked={value.disableAutoMode === true} disabled={!isAdmin} onCheckedChange={(checked) => setValue({ ...value, disableAutoMode: checked })} aria-label={t("aiPermissions.admin.disableAuto")} />
              <span className="min-w-0">
                <span className="block">{t("aiPermissions.admin.disableAuto")}</span>
                <span className="block text-xs text-muted-foreground">{t("aiPermissions.admin.disableAutoHint")}</span>
              </span>
            </label>
            <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{t("aiPermissions.admin.rules")}</span>
              <Textarea disabled={!isAdmin} rows={4} value={rulesText} onChange={(e) => setRulesText(e.target.value)} placeholder="run_command(rm -rf *) deny" className="font-mono text-xs" />
              <span className="block text-xs text-muted-foreground">{t("aiPermissions.admin.rulesHint")}</span>
            </label>
          </div>
          {isAdmin && <div className="flex gap-2 md:col-span-3">
            <Button disabled={busy} onClick={async () => {
              const parsed = parseSystemRules(rulesText);
              if (parsed.badLine) { toast(tx("保存失败", "Save failed"), t("aiPermissions.admin.rulesInvalid", { line: parsed.badLine })); return; }
              setBusy(true);
              try { const r = await aiSettingsApi.save({ ...value, permissionRules: parsed.rules }); setValue(r.ai); setRulesText(systemRulesText(r.ai.permissionRules)); toast(tx("已保存", "Saved")); } catch (e) { toast(tx("保存失败", "Save failed"), text(e)); } finally { setBusy(false); }
            }}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{tx("保存", "Save")}</Button>
          </div>}
        </CardContent>
      </Card>
      {isAdmin && <AIPrivacyCard />}
      {isAdmin && <AIEvalCard providers={providers.map((item) => ({ id: providerID(item), name: String(item.name || providerID(item)) }))} defaults={{ providerId: value.defaultProviderId, model: value.defaultModel }} />}
      {isAdmin && <Card>
        <CardHeader>
          <CardTitle>{tx("最近 30 天用量", "Usage, last 30 days")}</CardTitle>
          <CardDescription>{tx("共 {r} 次请求，失败 {f} 次，约 {t} tokens。", "{r} requests, {f} failed, about {t} tokens.", { r: formatNumber(totals.requests), f: formatNumber(totals.failures), t: formatNumber(totals.tokens) })}</CardDescription>
        </CardHeader>
        <CardContent className="overflow-x-auto">
          {usage.length ? (
            <Table>
              <TableHeader><TableRow><TableHead>{tx("接入", "Provider")}</TableHead><TableHead>{tx("模型", "Model")}</TableHead><TableHead>{t("aiModelUsage.purpose.title")}</TableHead><TableHead className="text-right">{tx("请求", "Requests")}</TableHead><TableHead className="text-right">{tx("失败", "Failed")}</TableHead><TableHead className="text-right">Tokens</TableHead><TableHead className="text-right">{tx("平均耗时", "Avg latency")}</TableHead><TableHead className="text-right">{tx("用户数", "Users")}</TableHead></TableRow></TableHeader>
              <TableBody>{usage.map((row) => (
                <TableRow key={`${row.providerId}/${row.model}/${row.purpose || ""}`}>
                  <TableCell title={row.providerId}>{String(providers.find((item) => providerID(item) === row.providerId)?.name || row.providerId || "—")}</TableCell><TableCell className="font-mono text-xs">{row.model || "—"}</TableCell><TableCell className="text-xs">{t(`aiModelUsage.purpose.${row.purpose || "chat"}`)}</TableCell>
                  <TableCell className="text-right">{formatNumber(row.requests)}</TableCell>
                  <TableCell className={`text-right ${row.failures ? "text-destructive" : ""}`}>{formatNumber(row.failures)}</TableCell>
                  <TableCell className="text-right">{formatNumber(row.tokens)}</TableCell>
                  <TableCell className="text-right">{(row.avgLatencyMs / 1000).toFixed(1)} s</TableCell>
                  <TableCell className="text-right">{row.users}</TableCell>
                </TableRow>
              ))}</TableBody>
            </Table>
          ) : <p className="text-sm text-muted-foreground">{tx("最近 30 天没有使用记录。", "No usage in the last 30 days.")}</p>}
        </CardContent>
      </Card>}
    </div>
  );
}
