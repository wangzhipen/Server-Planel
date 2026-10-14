import { useEffect, useMemo, useRef, useState } from "react";
import { Bell, Bot, CheckCircle2, Download, Loader2, Plus, RefreshCw, Send, Server, Trash2, Upload } from "lucide-react";
import { v8Api, selectAIProvider } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import { formatNumber, formatTimestamp } from "@/lib/formatters";

const field = "h-10 w-full rounded-md border bg-background px-3 text-sm";

function text(error: unknown) {
  return error && typeof error === "object" && "message" in error ? String((error as { message: unknown }).message) : String(error);
}

/* ---------------- AI ---------------- */

interface AISettings { defaultProviderId: string; defaultModel: string; toolRounds: number }
interface UsageRow { providerId: string; model: string; requests: number; failures: number; tokens: number; avgLatencyMs: number; users: number }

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
  const { tx } = useI18n();
  const { toast } = useToast();
  const [value, setValue] = useState<AISettings | null>(null);
  const [usage, setUsage] = useState<UsageRow[]>([]);
  const [providers, setProviders] = useState<ProviderRecord[]>([]);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    aiSettingsApi.get().then((r) => { setValue(r.ai); setUsage(r.usage || []); }).catch((e) => toast(tx("读取失败", "Load failed"), text(e)));
    v8Api.listAIProviders().then((r) => setProviders([...((r as { providers?: ProviderRecord[] }).providers || []), ...((r as { managed?: ProviderRecord[] }).managed || [])])).catch(() => undefined);
  }, []);
  const selected = providers.find((item) => providerID(item) === value?.defaultProviderId);
  const totals = useMemo(() => usage.reduce((sum, row) => ({ requests: sum.requests + row.requests, failures: sum.failures + row.failures, tokens: sum.tokens + row.tokens }), { requests: 0, failures: 0, tokens: 0 }), [usage]);
  if (!value) return <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />;
  return (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Bot className="h-4 w-4" />{tx("助手默认设置", "Assistant defaults")}</CardTitle>
          <CardDescription>{tx("所有用户打开 AI 助手时默认使用的接入与模型；用户仍可在对话框中临时切换。接入的地址和密钥在本页下方管理。", "Provider and model every user starts with; users can still switch per conversation. Endpoints and keys are managed further down this page.")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-3">
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("默认接入", "Default provider")}</span>
            <select className={field} disabled={!isAdmin} value={value.defaultProviderId} onChange={(e) => setValue({ ...value, defaultProviderId: e.target.value, defaultModel: "" })}>
              <option value="">{tx("自动（第一个可用接入）", "Automatic (first available)")}</option>
              {providers.map((item) => <option key={providerID(item)} value={providerID(item)}>{String(item.name || providerID(item))}</option>)}
            </select>
          </label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("默认模型", "Default model")}</span>
            <input className={field} disabled={!isAdmin} list="ai-default-models" value={value.defaultModel} onChange={(e) => setValue({ ...value, defaultModel: e.target.value })} placeholder={tx("留空使用接入的默认模型", "Empty = provider default")} />
            <datalist id="ai-default-models">{providerModels(selected || selectAIProvider(undefined) as ProviderRecord | undefined).map((model) => <option key={model} value={model} />)}</datalist>
          </label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("每次回答最多工具步数", "Max tool steps per reply")}</span>
            <input className={field} disabled={!isAdmin} type="number" min={1} max={20} value={value.toolRounds} onChange={(e) => setValue({ ...value, toolRounds: Number(e.target.value) })} />
            <span className="block text-xs text-muted-foreground">{tx("复杂排障需要多步查询时可调大（1–20）", "Raise for multi-step troubleshooting (1–20)")}</span>
          </label>
          {isAdmin && <div className="flex gap-2 md:col-span-3">
            <Button disabled={busy} onClick={async () => {
              setBusy(true);
              try { const r = await aiSettingsApi.save(value); setValue(r.ai); toast(tx("已保存", "Saved")); } catch (e) { toast(tx("保存失败", "Save failed"), text(e)); } finally { setBusy(false); }
            }}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{tx("保存", "Save")}</Button>
          </div>}
        </CardContent>
      </Card>
      {isAdmin && <Card>
        <CardHeader>
          <CardTitle>{tx("最近 30 天用量", "Usage, last 30 days")}</CardTitle>
          <CardDescription>{tx("共 {r} 次请求，失败 {f} 次，约 {t} tokens。", "{r} requests, {f} failed, about {t} tokens.", { r: formatNumber(totals.requests), f: formatNumber(totals.failures), t: formatNumber(totals.tokens) })}</CardDescription>
        </CardHeader>
        <CardContent className="overflow-x-auto">
          {usage.length ? (
            <table className="w-full text-sm">
              <thead className="text-left text-xs text-muted-foreground"><tr><th className="py-2 pr-3">{tx("接入", "Provider")}</th><th className="py-2 pr-3">{tx("模型", "Model")}</th><th className="py-2 pr-3 text-right">{tx("请求", "Requests")}</th><th className="py-2 pr-3 text-right">{tx("失败", "Failed")}</th><th className="py-2 pr-3 text-right">Tokens</th><th className="py-2 pr-3 text-right">{tx("平均耗时", "Avg latency")}</th><th className="py-2 text-right">{tx("用户数", "Users")}</th></tr></thead>
              <tbody>{usage.map((row) => (
                <tr key={`${row.providerId}/${row.model}`} className="border-t">
                  <td className="py-2 pr-3">{row.providerId || "—"}</td><td className="py-2 pr-3 font-mono text-xs">{row.model || "—"}</td>
                  <td className="py-2 pr-3 text-right">{formatNumber(row.requests)}</td>
                  <td className={`py-2 pr-3 text-right ${row.failures ? "text-destructive" : ""}`}>{formatNumber(row.failures)}</td>
                  <td className="py-2 pr-3 text-right">{formatNumber(row.tokens)}</td>
                  <td className="py-2 pr-3 text-right">{(row.avgLatencyMs / 1000).toFixed(1)} s</td>
                  <td className="py-2 text-right">{row.users}</td>
                </tr>
              ))}</tbody>
            </table>
          ) : <p className="text-sm text-muted-foreground">{tx("最近 30 天没有使用记录。", "No usage in the last 30 days.")}</p>}
        </CardContent>
      </Card>}
    </div>
  );
}

/* ---------------- Notification channels ---------------- */

interface Channel {
  id: string; type: string; name: string; enabled: boolean; events: string[];
  url?: string; secret?: string; smtpHost?: string; smtpPort?: number; smtpUser?: string; smtpPassword?: string; smtpSecurity?: string; from?: string; to?: string[];
  urlHint?: string; hasUrl?: boolean; hasSecret?: boolean; hasSmtpPassword?: boolean; lastStatus?: string; lastError?: string; lastAt?: string;
}

const channelApi = {
  list: () => v8Api.call<{ success: boolean; channels: Channel[]; events: string[] }>("GET", "/api/v8/notifications/channels"),
  save: (channels: Channel[]) => v8Api.call<{ success: boolean; channels: Channel[] }>("PUT", "/api/v8/notifications/channels", { channels }),
  test: (channelId: string) => v8Api.call<{ success: boolean }>("POST", "/api/v8/notifications/channels/test", { channelId }),
};

export function ChannelsSection() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [channels, setChannels] = useState<Channel[] | null>(null);
  const [busy, setBusy] = useState("");
  const typeLabel: Record<string, string> = { dingtalk: tx("钉钉机器人", "DingTalk robot"), wecom: tx("企业微信机器人", "WeCom robot"), feishu: tx("飞书机器人", "Feishu robot"), email: tx("邮件 (SMTP)", "Email (SMTP)"), webhook: tx("通用 Webhook", "Generic webhook") };
  const eventLabel: Record<string, string> = { "task.failed": tx("任务失败", "Task failed"), "task.success": tx("任务完成", "Task succeeded"), "alert.firing": tx("告警触发", "Alert firing"), "alert.resolved": tx("告警恢复", "Alert resolved"), security: tx("安全事件（账号锁定）", "Security (account lock)"), probe: tx("拨测告警与恢复", "Probe alerts and recoveries"), ai: tx("AI 故障分析与巡检报告", "AI analyses and inspection reports") };
  const urlHelp: Record<string, string> = { dingtalk: "https://oapi.dingtalk.com/robot/send?access_token=…", wecom: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…", feishu: "https://open.feishu.cn/open-apis/bot/v2/hook/…", webhook: "https://example.com/hooks/panel" };
  const reload = () => channelApi.list().then((r) => setChannels(r.channels || [])).catch((e) => toast(tx("读取失败", "Load failed"), text(e)));
  useEffect(() => { void reload(); }, []);
  if (!channels) return <Loader2 className="mx-auto my-6 h-5 w-5 animate-spin" />;
  const update = (index: number, patch: Partial<Channel>) => setChannels((items) => items && items.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  async function save() {
    setBusy("save");
    try {
      const result = await channelApi.save(channels || []);
      setChannels(result.channels);
      toast(tx("通知渠道已保存", "Channels saved"));
    } catch (e) {
      toast(tx("保存失败", "Save failed"), text(e));
    } finally {
      setBusy("");
    }
  }
  return (
    <div className="space-y-4 rounded-lg border p-4">
      {confirmDialog}
      <div>
        <h3 className="flex items-center gap-2 font-medium"><Bell className="h-4 w-4" />{tx("外部通知渠道", "External channels")}</h3>
        <p className="mt-1 text-sm text-muted-foreground">{tx("把任务结果、告警和安全事件推送到钉钉/企业微信/飞书群、邮箱或你的系统。机器人地址、签名密钥和 SMTP 密码加密保存，保存后不再显示。", "Push task results, alerts and security events to DingTalk / WeCom / Feishu groups, email, or your own system. Robot URLs, signing secrets and SMTP passwords are encrypted and never shown again.")}</p>
      </div>
      {channels.map((item, index) => (
        <div key={item.id || index} className="space-y-3 rounded-md border p-3">
          <div className="flex flex-wrap items-center gap-2">
            <input className={`${field} max-w-[14rem]`} value={item.name} maxLength={64} onChange={(e) => update(index, { name: e.target.value })} placeholder={tx("渠道名称", "Channel name")} aria-label={tx("渠道名称", "Channel name")} />
            <select className={`${field} max-w-[12rem]`} value={item.type} onChange={(e) => update(index, { type: e.target.value })} aria-label={tx("类型", "Type")}>
              {Object.keys(typeLabel).map((key) => <option key={key} value={key}>{typeLabel[key]}</option>)}
            </select>
            <label className="flex items-center gap-1 text-sm"><input type="checkbox" checked={item.enabled} onChange={(e) => update(index, { enabled: e.target.checked })} />{tx("启用", "Enabled")}</label>
            {item.lastStatus && <Badge variant={item.lastStatus === "success" ? "success" : "danger"} title={item.lastError}>{item.lastStatus === "success" ? tx("最近发送成功", "Last send OK") : tx("最近发送失败", "Last send failed")} · {formatTimestamp(item.lastAt)}</Badge>}
            <div className="ml-auto flex gap-1">
              <Button size="sm" variant="outline" disabled={!item.id || busy !== ""} title={!item.id ? tx("先保存再测试", "Save before testing") : undefined} onClick={async () => {
                setBusy(item.id);
                try { await channelApi.test(item.id); toast(tx("测试消息已发送", "Test message sent")); } catch (e) { toast(tx("发送失败", "Send failed"), text(e)); } finally { setBusy(""); void reload(); }
              }}>{busy === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5" />}{tx("测试", "Test")}</Button>
              <Button size="sm" variant="ghost" aria-label={tx("删除渠道", "Remove channel")} onClick={async () => { if (await confirm(tx("移除渠道「{name}」？保存后生效。", "Remove channel {name}? Takes effect when saved.", { name: item.name || "—" }), { destructive: true })) setChannels((items) => items && items.filter((_, i) => i !== index)); }}><Trash2 className="h-3.5 w-3.5" /></Button>
            </div>
          </div>
          {item.lastStatus === "failed" && item.lastError && <p className="text-xs text-destructive">{item.lastError}</p>}
          {item.type !== "email" ? (
            <div className="grid gap-2 md:grid-cols-2">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("地址", "URL")} {item.hasUrl && <span className="text-xs">（{tx("已保存", "saved")}: {item.urlHint}，{tx("留空保持不变", "leave empty to keep")}）</span>}</span><input className={`${field} font-mono`} type="url" autoComplete="off" value={item.url || ""} onChange={(e) => update(index, { url: e.target.value })} placeholder={urlHelp[item.type]} /></label>
              {(item.type === "dingtalk" || item.type === "feishu") && <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("加签密钥（可选）", "Signing secret (optional)")} {item.hasSecret && <span className="text-xs">（{tx("已保存", "saved")}）</span>}</span><input className={`${field} font-mono`} type="password" autoComplete="off" value={item.secret || ""} onChange={(e) => update(index, { secret: e.target.value })} placeholder="SEC…" /></label>}
            </div>
          ) : (
            <div className="grid gap-2 md:grid-cols-3">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">SMTP {tx("服务器", "server")}</span><input className={field} value={item.smtpHost || ""} onChange={(e) => update(index, { smtpHost: e.target.value })} placeholder="smtp.example.com" /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("端口", "Port")}</span><input className={field} type="number" value={item.smtpPort || ""} onChange={(e) => update(index, { smtpPort: Number(e.target.value) })} placeholder="587" /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("加密", "Security")}</span><select className={field} value={item.smtpSecurity || "starttls"} onChange={(e) => update(index, { smtpSecurity: e.target.value })}><option value="starttls">STARTTLS (587)</option><option value="tls">SSL/TLS (465)</option><option value="none">{tx("不加密", "None")}</option></select></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("用户名", "Username")}</span><input className={field} autoComplete="off" value={item.smtpUser || ""} onChange={(e) => update(index, { smtpUser: e.target.value })} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("密码/授权码", "Password")} {item.hasSmtpPassword && <span className="text-xs">（{tx("已保存", "saved")}）</span>}</span><input className={field} type="password" autoComplete="new-password" value={item.smtpPassword || ""} onChange={(e) => update(index, { smtpPassword: e.target.value })} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("发件人", "From")}</span><input className={field} value={item.from || ""} onChange={(e) => update(index, { from: e.target.value })} placeholder="panel@example.com" /></label>
              <label className="space-y-1 text-sm md:col-span-3"><span className="text-muted-foreground">{tx("收件人（逗号分隔）", "Recipients (comma separated)")}</span><input className={field} value={(item.to || []).join(", ")} onChange={(e) => update(index, { to: e.target.value.split(/[,，;\s]+/).filter(Boolean) })} /></label>
            </div>
          )}
          <div className="flex flex-wrap gap-3 text-sm">
            <span className="text-muted-foreground">{tx("推送事件：", "Events:")}</span>
            {Object.keys(eventLabel).map((kind) => (
              <label key={kind} className="flex items-center gap-1"><input type="checkbox" checked={item.events.includes(kind)} onChange={() => update(index, { events: item.events.includes(kind) ? item.events.filter((e) => e !== kind) : [...item.events, kind] })} />{eventLabel[kind]}</label>
            ))}
          </div>
        </div>
      ))}
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" onClick={() => setChannels((items) => [...(items || []), { id: "", type: "dingtalk", name: "", enabled: true, events: ["task.failed", "alert.firing", "alert.resolved", "security", "probe"], smtpPort: 587, smtpSecurity: "starttls", to: [] }])}><Plus className="h-4 w-4" />{tx("添加渠道", "Add channel")}</Button>
        <Button onClick={() => void save()} disabled={busy !== ""}>{busy === "save" ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{tx("保存渠道", "Save channels")}</Button>
      </div>
    </div>
  );
}

/* ---------------- System ---------------- */

interface SystemSettings { panelName: string; publicUrl: string; portRangeMin: number; portRangeMax: number; updateManifestUrl: string }
interface RuntimeInfo { version?: string; commit?: string; schemaVersion?: number; relayEndpoints?: string[]; bind?: string; trustedProxies?: string[]; portRange?: { min: number; max: number }; portMapListenHost?: string }

const systemApi = {
  get: () => v8Api.call<{ success: boolean; system: SystemSettings; runtime: RuntimeInfo }>("GET", "/api/v8/settings/system"),
  save: (system: SystemSettings) => v8Api.call<{ success: boolean; system: SystemSettings; runtime: RuntimeInfo }>("PUT", "/api/v8/settings/system", { system }),
  check: () => v8Api.call<{ success: boolean; result: { status: string; current?: string; latest?: string; notes?: string; url?: string; error?: string } }>("POST", "/api/v8/settings/system/update-check"),
  exportAll: () => v8Api.call<{ success: boolean; document: Record<string, unknown> }>("GET", "/api/v8/settings/export"),
  importAll: (document: unknown, includeSecurity: boolean, dryRun: boolean) => v8Api.call<{ success: boolean; applied: string[] }>("POST", "/api/v8/settings/import", { document, includeSecurity, dryRun }),
};

function Info({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return <div className="rounded-lg border bg-muted/20 p-3"><p className="text-xs text-muted-foreground">{label}</p><p className={`mt-1 break-all text-sm ${mono ? "font-mono" : ""}`}>{value || "—"}</p></div>;
}

export function SystemSection() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [system, setSystem] = useState<SystemSettings | null>(null);
  const [runtime, setRuntime] = useState<RuntimeInfo>({});
  const [busy, setBusy] = useState("");
  const [update, setUpdate] = useState<Awaited<ReturnType<typeof systemApi.check>>["result"] | null>(null);
  const [includeSecurity, setIncludeSecurity] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);
  useEffect(() => { systemApi.get().then((r) => { setSystem(r.system); setRuntime(r.runtime || {}); }).catch((e) => toast(tx("读取失败", "Load failed"), text(e))); }, []);
  if (!system) return <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />;
  const set = <K extends keyof SystemSettings>(key: K, value: SystemSettings[K]) => setSystem({ ...system, [key]: value });
  async function act(name: string, action: () => Promise<void>) {
    setBusy(name);
    try { await action(); } catch (e) { toast(tx("操作失败", "Operation failed"), text(e)); } finally { setBusy(""); }
  }
  return (
    <div className="space-y-6">
      {confirmDialog}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Server className="h-4 w-4" />{tx("运行信息", "Runtime")}</CardTitle>
          <CardDescription>{tx("由服务器环境配置决定，在此只读显示。", "Set by the server environment; shown read-only.")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <Info label={tx("版本", "Version")} value={runtime.version || ""} />
          <Info label={tx("提交", "Commit")} value={(runtime.commit || "").slice(0, 12)} mono />
          <Info label={tx("数据库结构版本", "Schema version")} value={String(runtime.schemaVersion ?? "")} />
          <Info label={tx("面板监听地址", "Panel listen address")} value={runtime.bind || ""} mono />
          <Info label={tx("Relay 地址（Agent 连接入口）", "Relay endpoints (Agent entry)")} value={(runtime.relayEndpoints || []).join(", ") || tx("未配置（Agent 直连面板）", "Not configured (Agents connect directly)")} mono />
          <Info label={tx("受信任的反向代理", "Trusted proxies")} value={(runtime.trustedProxies || []).join(", ")} mono />
          <Info label={tx("端口映射监听", "Port-mapping listener")} value={`${runtime.portMapListenHost || "0.0.0.0"} : ${runtime.portRange?.min ?? ""}–${runtime.portRange?.max ?? ""}`} mono />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{tx("系统设置", "System settings")}</CardTitle>
          <CardDescription>{tx("对外访问地址用于通知消息中的链接和 Agent 安装命令提示。端口映射范围只影响之后新建的映射。", "The public address is used in notification links and Agent install hints. The port range only affects mappings created afterwards.")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("面板名称", "Panel name")}</span><input className={field} maxLength={40} value={system.panelName} onChange={(e) => set("panelName", e.target.value)} placeholder="Server Panel" /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("对外访问地址", "Public address")}</span><input className={field} type="url" value={system.publicUrl} onChange={(e) => set("publicUrl", e.target.value)} placeholder="https://panel.example.com" /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("端口映射起始端口", "Port-mapping range start")}</span><input className={field} type="number" min={1024} max={65535} value={system.portRangeMin || ""} onChange={(e) => set("portRangeMin", Number(e.target.value))} placeholder={String(runtime.portRange?.min ?? 20000)} /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("端口映射结束端口", "Port-mapping range end")}</span><input className={field} type="number" min={1024} max={65535} value={system.portRangeMax || ""} onChange={(e) => set("portRangeMax", Number(e.target.value))} placeholder={String(runtime.portRange?.max ?? 20999)} /></label>
          <label className="space-y-1 text-sm md:col-span-2"><span className="text-muted-foreground">{tx("更新源（返回 {\"version\":…} 的 HTTPS 地址）", "Update source (HTTPS URL returning {\"version\":…})")}</span><input className={field} type="url" value={system.updateManifestUrl} onChange={(e) => set("updateManifestUrl", e.target.value)} placeholder="https://example.com/server-panel/latest.json" /></label>
          <div className="flex flex-wrap gap-2 md:col-span-2">
            <Button disabled={busy !== ""} onClick={() => void act("save", async () => { const r = await systemApi.save(system); setSystem(r.system); setRuntime(r.runtime || {}); toast(tx("已保存", "Saved")); })}>{busy === "save" ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{tx("保存", "Save")}</Button>
            <Button variant="outline" disabled={busy !== ""} onClick={() => void act("check", async () => setUpdate((await systemApi.check()).result))}>{busy === "check" ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{tx("检查更新", "Check for updates")}</Button>
          </div>
          {update && <p role="status" className="text-sm md:col-span-2">
            {update.status === "unconfigured" && tx("尚未配置更新源。当前版本 {v}。", "No update source configured. Current version {v}.", { v: update.current || "—" })}
            {update.status === "current" && tx("已是最新版本 {v}。", "Up to date ({v}).", { v: update.current || "—" })}
            {update.status === "available" && <>{tx("有新版本 {l}（当前 {c}）。", "Version {l} is available (current {c}).", { l: update.latest || "", c: update.current || "" })} {update.notes} {update.url && <a className="text-primary underline" href={update.url} target="_blank" rel="noreferrer">{tx("查看", "Details")}</a>}</>}
            {(update.status === "unreachable" || update.status === "invalid") && <span className="text-destructive">{update.error}</span>}
          </p>}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{tx("配置导入导出", "Configuration import / export")}</CardTitle>
          <CardDescription>{tx("导出常规、监控、软件任务、系统、AI 和安全策略设置为 JSON（不含任何密码、密钥和通知渠道地址），可用于备份或在另一台面板上导入。", "Export general, monitoring, software-task, system, AI and security settings as JSON (no passwords, keys or channel URLs) to back up or import on another panel.")}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap items-center gap-3">
          <Button variant="outline" disabled={busy !== ""} onClick={() => void act("export", async () => {
            const { document } = await systemApi.exportAll();
            const blob = new Blob([JSON.stringify(document, null, 2)], { type: "application/json" });
            const link = Object.assign(window.document.createElement("a"), { href: URL.createObjectURL(blob), download: `server-panel-settings-${new Date().toISOString().slice(0, 10)}.json` });
            link.click();
            URL.revokeObjectURL(link.href);
          })}><Download className="h-4 w-4" />{tx("导出配置", "Export")}</Button>
          <input ref={fileRef} type="file" accept="application/json,.json" className="hidden" onChange={(event) => {
            const file = event.target.files?.[0];
            event.target.value = "";
            if (!file) return;
            void act("import", async () => {
              const document = JSON.parse(await file.text());
              const preview = await systemApi.importAll(document, includeSecurity, true);
              if (!(await confirm(tx("将导入以下部分并覆盖当前设置：{parts}。继续？", "Import and overwrite these sections: {parts}. Continue?", { parts: preview.applied.join(", ") }), { destructive: true }))) return;
              await systemApi.importAll(document, includeSecurity, false);
              toast(tx("配置已导入，刷新页面后生效", "Imported; reload the page to see it"));
            });
          }} />
          <Button variant="outline" disabled={busy !== ""} onClick={() => fileRef.current?.click()}>{busy === "import" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Upload className="h-4 w-4" />}{tx("导入配置", "Import")}</Button>
          <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={includeSecurity} onChange={(e) => setIncludeSecurity(e.target.checked)} />{tx("同时导入安全策略（注意登录白名单可能把你挡在外面）", "Also import the security policy (an allowlist could lock you out)")}</label>
        </CardContent>
      </Card>
    </div>
  );
}
