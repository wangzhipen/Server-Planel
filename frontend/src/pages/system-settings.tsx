import { appPath } from "@/app/routes";
import { useEffect, useMemo, useRef, useState } from "react";
import { ArchiveRestore, Bell, Bot, CheckCircle2, Download, Loader2, Lock, Plus, RefreshCw, Send, Server, ShieldAlert, Trash2, Upload } from "lucide-react";
import { v8Api, selectAIProvider } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { AIPrivacyCard } from "./ai-privacy";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useDnsAccounts } from "@/pages/website-ssl-extras";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import { formatBytes, formatNumber, formatTimestamp } from "@/lib/formatters";
import { downloadPanelBackup, type PanelBundle } from "@/lib/panel-backup";
import { takePanelLogQuery } from "@/lib/panel-log-link";
import { PanelMigrationCard } from "@/pages/panel-migration";
import { PanelSelfCheckCard } from "@/pages/panel-selfcheck";
import { PanelUpdateCard } from "@/pages/panel-update";
import { Textarea } from "@/components/ui/textarea";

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
            <Select className={`w-auto ${field}`} disabled={!isAdmin} value={value.defaultProviderId} onChange={(e) => setValue({ ...value, defaultProviderId: e.target.value, defaultModel: "" })}>
              <option value="">{tx("自动（第一个可用接入）", "Automatic (first available)")}</option>
              {providers.map((item) => <option key={providerID(item)} value={providerID(item)}>{String(item.name || providerID(item))}</option>)}
            </Select>
          </label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("默认模型", "Default model")}</span>
            <Input className={`w-auto ${field}`} disabled={!isAdmin} list="ai-default-models" value={value.defaultModel} onChange={(e) => setValue({ ...value, defaultModel: e.target.value })} placeholder={tx("留空使用接入的默认模型", "Empty = provider default")} />
            <datalist id="ai-default-models">{providerModels(selected || selectAIProvider(undefined) as ProviderRecord | undefined).map((model) => <option key={model} value={model} />)}</datalist>
          </label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("每次回答最多工具步数", "Max tool steps per reply")}</span>
            <Input className={`w-auto ${field}`} disabled={!isAdmin} type="number" min={1} max={20} value={value.toolRounds} onChange={(e) => setValue({ ...value, toolRounds: Number(e.target.value) })} />
            <span className="block text-xs text-muted-foreground">{tx("普通问答和排障最多用这么多步（1–20）。有任务清单的长任务（如开发并部署网站）会按这个步数分段自动续上，最多 120 步", "Questions and troubleshooting stop at this many steps (1–20). A long task with a checklist (such as building and deploying a site) carries on in stages of this size, up to 120 steps")}</span>
          </label>
          {isAdmin && <div className="flex gap-2 md:col-span-3">
            <Button disabled={busy} onClick={async () => {
              setBusy(true);
              try { const r = await aiSettingsApi.save(value); setValue(r.ai); toast(tx("已保存", "Saved")); } catch (e) { toast(tx("保存失败", "Save failed"), text(e)); } finally { setBusy(false); }
            }}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{tx("保存", "Save")}</Button>
          </div>}
        </CardContent>
      </Card>
      {isAdmin && <AIPrivacyCard />}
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

export interface Channel {
  id: string; type: string; name: string; enabled: boolean; events: string[];
  url?: string; secret?: string; chatId?: string; minLevel?: string; smtpHost?: string; smtpPort?: number; smtpUser?: string; smtpPassword?: string; smtpSecurity?: string; from?: string; to?: string[];
  quietFrom?: string; quietTo?: string; quietZone?: string; template?: string;
  urlHint?: string; hasUrl?: boolean; hasSecret?: boolean; hasSmtpPassword?: boolean; lastStatus?: string; lastError?: string; lastAt?: string;
  fallback?: boolean; failStreak?: number;
}

export const channelApi = {
  list: () => v8Api.call<{ success: boolean; channels: Channel[]; events: string[] }>("GET", "/api/v8/notifications/channels"),
  save: (channels: Channel[]) => v8Api.call<{ success: boolean; channels: Channel[] }>("PUT", "/api/v8/notifications/channels", { channels }),
  test: (channelId: string) => v8Api.call<{ success: boolean }>("POST", "/api/v8/notifications/channels/test", { channelId }),
  deliveries: () => v8Api.call<{ success: boolean; deliveries: Delivery[] }>("GET", "/api/v8/notifications/deliveries"),
  resend: (id: string) => v8Api.call<{ success: boolean }>("POST", `/api/v8/notifications/deliveries/${encodeURIComponent(id)}/resend`),
};

export interface Delivery { id: string; at: string; channelId: string; channelName: string; kind: string; title: string; level: string; status: "sent" | "failed" | "retrying" | "skipped"; error?: string; attempt: number }

/** The browser's time zone, for quiet hours. */
export function browserZone() {
  try { return Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch { return ""; }
}

/** Where a channel keeps its secret, by type: what it is called, and whether it is required. */
export function secretField(type: string): { zh: string; en: string; placeholder: string; required: boolean } | null {
  switch (type) {
    case "telegram": return { zh: "Bot Token", en: "Bot token", placeholder: "123456:ABC…", required: true };
    case "ntfy": return { zh: "访问令牌（可选，私有主题）", en: "Access token (optional, protected topics)", placeholder: "tk_…", required: false };
    case "dingtalk": case "feishu": return { zh: "加签密钥（可选）", en: "Signing secret (optional)", placeholder: "SEC…", required: false };
    case "serverchan": return { zh: "SendKey", en: "SendKey", placeholder: "SCT…", required: true };
    case "gotify": return { zh: "应用 Token", en: "Application token", placeholder: "A…", required: true };
    default: return null;
  }
}

export function ChannelsSection() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [channels, setChannels] = useState<Channel[] | null>(null);
  const [busy, setBusy] = useState("");
  const typeLabel: Record<string, string> = { dingtalk: tx("钉钉机器人", "DingTalk robot"), wecom: tx("企业微信机器人", "WeCom robot"), feishu: tx("飞书机器人", "Feishu robot"), telegram: "Telegram", bark: "Bark (iOS)", ntfy: "ntfy", serverchan: tx("Server 酱（微信）", "ServerChan (WeChat)"), gotify: "Gotify", email: tx("邮件 (SMTP)", "Email (SMTP)"), webhook: tx("通用 Webhook", "Generic webhook") };
  const eventLabel: Record<string, string> = { "task.failed": tx("任务失败", "Task failed"), "task.success": tx("任务完成", "Task succeeded"), "alert.firing": tx("告警触发", "Alert firing"), "alert.resolved": tx("告警恢复", "Alert resolved"), security: tx("安全事件（账号锁定）", "Security (account lock)"), probe: tx("拨测告警与恢复", "Probe alerts and recoveries"), ai: tx("AI 故障分析与巡检报告", "AI analyses and inspection reports") };
  const urlHelp: Record<string, string> = { dingtalk: "https://oapi.dingtalk.com/robot/send?access_token=…", wecom: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…", feishu: "https://open.feishu.cn/open-apis/bot/v2/hook/…", telegram: "https://api.telegram.org", bark: "https://api.day.app/<device key>", ntfy: "https://ntfy.sh/<topic>", serverchan: "https://sctapi.ftqq.com", gotify: "https://gotify.example.com", webhook: "https://example.com/hooks/panel" };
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
      // A channel is only trusted once a test arrived: every new or
      // re-addressed channel is tested right after saving (delivery plan 2.5).
      const untested = (result.channels || []).filter((item) => item.enabled && !item.lastStatus);
      if (untested.length) {
        setBusy("test");
        const failed: string[] = [];
        for (const item of untested) {
          try { await channelApi.test(item.id); } catch (e) { failed.push(`${item.name || item.type}: ${text(e)}`); }
        }
        if (failed.length) toast(tx("测试消息没有送达", "The test message did not arrive"), failed.join("；"));
        else toast(tx("测试消息已发送", "Test message sent"), tx("请到对应的群或邮箱确认已经收到。", "Check that it arrived in the group or mailbox."));
        await reload();
      }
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
            <Input className={`${field} max-w-[14rem]`} value={item.name} maxLength={64} onChange={(e) => update(index, { name: e.target.value })} placeholder={tx("渠道名称", "Channel name")} aria-label={tx("渠道名称", "Channel name")} />
            <Select className={`${field} max-w-[12rem]`} value={item.type} onChange={(e) => update(index, { type: e.target.value })} aria-label={tx("类型", "Type")}>
              {Object.keys(typeLabel).map((key) => <option key={key} value={key}>{typeLabel[key]}</option>)}
            </Select>
            <label className="flex items-center gap-1 text-sm"><Checkbox checked={item.enabled} onChange={(e) => update(index, { enabled: e.target.checked })} />{tx("启用", "Enabled")}</label>
            {item.lastStatus ? <Badge variant={item.lastStatus === "success" ? "success" : "danger"} title={item.lastError}>{item.lastStatus === "success" ? tx("最近发送成功", "Last send OK") : (item.failStreak || 0) > 1 ? tx("连续 {n} 次发送失败", "{n} sends failed in a row", { n: item.failStreak || 0 }) : tx("最近发送失败", "Last send failed")} · {formatTimestamp(item.lastAt)}</Badge> : item.id ? <Badge variant="warning">{tx("未测试", "Untested")}</Badge> : null}
            {item.fallback && <Badge variant="secondary">{tx("备用渠道", "Backup channel")}</Badge>}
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
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{item.type === "telegram" ? tx("API 地址（可选，默认官方；可填反代）", "API URL (optional; official by default, or a proxy)") : item.type === "serverchan" ? tx("服务器地址（可选，默认官方）", "Server URL (optional; official by default)") : item.type === "gotify" ? tx("Gotify 服务器地址", "Gotify server URL") : tx("地址", "URL")} {item.hasUrl && <span className="text-xs">（{tx("已保存", "saved")}: {item.urlHint}，{tx("留空保持不变", "leave empty to keep")}）</span>}</span><Input className={`w-auto ${field} font-mono`} type="url" autoComplete="off" value={item.url || ""} onChange={(e) => update(index, { url: e.target.value })} placeholder={urlHelp[item.type]} /></label>
              {(() => {
                const secret = secretField(item.type);
                return secret && <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx(secret.zh, secret.en)} {item.hasSecret && <span className="text-xs">（{tx("已保存，留空保持不变", "saved; leave empty to keep")}）</span>}</span><Input className={`w-auto ${field} font-mono`} type="password" autoComplete="off" value={item.secret || ""} onChange={(e) => update(index, { secret: e.target.value })} placeholder={secret.placeholder} /></label>;
              })()}
              {item.type === "telegram" && <label className="space-y-1 text-sm"><span className="text-muted-foreground">Chat ID</span><Input className={`w-auto ${field} font-mono`} autoComplete="off" value={item.chatId || ""} onChange={(e) => update(index, { chatId: e.target.value })} placeholder={tx("数字 ID 或 @频道名", "Numeric ID or @channel")} /></label>}
            </div>
          ) : (
            <div className="grid gap-2 md:grid-cols-3">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">SMTP {tx("服务器", "server")}</span><Input className={`w-auto ${field}`} value={item.smtpHost || ""} onChange={(e) => update(index, { smtpHost: e.target.value })} placeholder="smtp.example.com" /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("端口", "Port")}</span><Input className={`w-auto ${field}`} type="number" value={item.smtpPort || ""} onChange={(e) => update(index, { smtpPort: Number(e.target.value) })} placeholder="587" /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("加密", "Security")}</span><Select className={`w-auto ${field}`} value={item.smtpSecurity || "starttls"} onChange={(e) => update(index, { smtpSecurity: e.target.value })}><option value="starttls">STARTTLS (587)</option><option value="tls">SSL/TLS (465)</option><option value="none">{tx("不加密", "None")}</option></Select></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("用户名", "Username")}</span><Input className={`w-auto ${field}`} autoComplete="off" value={item.smtpUser || ""} onChange={(e) => update(index, { smtpUser: e.target.value })} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("密码/授权码", "Password")} {item.hasSmtpPassword && <span className="text-xs">（{tx("已保存", "saved")}）</span>}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={item.smtpPassword || ""} onChange={(e) => update(index, { smtpPassword: e.target.value })} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("发件人", "From")}</span><Input className={`w-auto ${field}`} value={item.from || ""} onChange={(e) => update(index, { from: e.target.value })} placeholder="panel@example.com" /></label>
              <label className="space-y-1 text-sm md:col-span-3"><span className="text-muted-foreground">{tx("收件人（逗号分隔）", "Recipients (comma separated)")}</span><Input className={`w-auto ${field}`} value={(item.to || []).join(", ")} onChange={(e) => update(index, { to: e.target.value.split(/[,，;\s]+/).filter(Boolean) })} /></label>
            </div>
          )}
          <div className="flex flex-wrap gap-3 text-sm">
            <span className="text-muted-foreground">{tx("推送事件：", "Events:")}</span>
            {Object.keys(eventLabel).map((kind) => (
              <label key={kind} className="flex items-center gap-1"><Checkbox checked={item.events.includes(kind)} onChange={() => update(index, { events: item.events.includes(kind) ? item.events.filter((e) => e !== kind) : [...item.events, kind] })} />{eventLabel[kind]}</label>
            ))}
          </div>
          <label className="flex items-start gap-2 text-sm"><Checkbox className="mt-0.5" checked={Boolean(item.fallback)} onChange={(e) => update(index, { fallback: e.target.checked })} /><span>{tx("作为备用渠道", "Use as the backup channel")}<span className="block text-xs text-muted-foreground">{tx("其他渠道重试后仍发送失败时，消息连同失败原因转到这里。建议选一个和主渠道不同的方式（例如主渠道是钉钉，备用用邮件）。", "When another channel still fails after its retries, the message comes here with the reason. Pick a different kind than the main one (for example email behind a DingTalk robot).")}</span></span></label>
          <label className="flex flex-wrap items-center gap-2 text-sm">
            <span className="text-muted-foreground">{tx("最低级别：", "At least:")}</span>
            <Select className="w-auto h-8 rounded-md border bg-background px-2 text-sm" value={item.minLevel || ""} onChange={(e) => update(index, { minLevel: e.target.value })}>
              <option value="">{tx("全部消息", "Everything")}</option>
              <option value="warning">{tx("警告及以上", "Warnings and up")}</option>
              <option value="critical">{tx("只收严重告警", "Critical only")}</option>
            </Select>
            <span className="text-xs text-muted-foreground">{tx("短信、电话这类强提醒渠道建议只收严重告警；恢复通知总会送达。", "For loud channels such as SMS, critical only is a good choice; recoveries always get through.")}</span>
          </label>
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <span className="text-muted-foreground">{tx("免打扰：", "Quiet hours:")}</span>
            <Input type="time" className="w-auto h-8 rounded-md border bg-background px-2 text-sm" aria-label={tx("免打扰开始", "Quiet from")} value={item.quietFrom || ""} onChange={(e) => update(index, { quietFrom: e.target.value, quietZone: item.quietZone || browserZone() })} />
            <span>—</span>
            <Input type="time" className="w-auto h-8 rounded-md border bg-background px-2 text-sm" aria-label={tx("免打扰结束", "Quiet until")} value={item.quietTo || ""} onChange={(e) => update(index, { quietTo: e.target.value, quietZone: item.quietZone || browserZone() })} />
            {(item.quietFrom || item.quietTo) && <>
              <span className="text-xs text-muted-foreground">{item.quietZone || browserZone()}</span>
              <Button size="sm" variant="ghost" onClick={() => update(index, { quietFrom: "", quietTo: "", quietZone: "" })}>{tx("清除", "Clear")}</Button>
            </>}
            <span className="text-xs text-muted-foreground">{tx("这段时间只发送严重告警和测试消息，其余记为“免打扰跳过”。可跨午夜，如 22:00—07:00。", "Only critical alerts and tests go out then; the rest are logged as skipped. May cross midnight, such as 22:00–07:00.")}</span>
          </div>
          <details className="text-sm" open={Boolean(item.template)}>
            <summary className="cursor-pointer text-muted-foreground">{tx("消息模板（可选）", "Message template (optional)")}</summary>
            <Textarea className="mt-2 min-h-[5rem] w-full rounded-md border bg-background p-2 font-mono text-xs" maxLength={2000} value={item.template || ""} onChange={(e) => update(index, { template: e.target.value })} placeholder={TEMPLATE_EXAMPLE} />
            <p className="text-xs text-muted-foreground">{tx("可用占位符：{title} 标题、{text} 内容、{level} 级别、{kind} 事件类型、{time} 时间。留空使用默认格式。", "Placeholders: {title}, {text}, {level}, {kind} and {time}. Leave empty for the default layout.", { title: "{title}", text: "{text}", level: "{level}", kind: "{kind}", time: "{time}" })}</p>
          </details>
        </div>
      ))}
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" onClick={() => setChannels((items) => [...(items || []), { id: "", type: "dingtalk", name: "", enabled: true, events: ["task.failed", "alert.firing", "alert.resolved", "security", "probe"], smtpPort: 587, smtpSecurity: "starttls", to: [] }])}><Plus className="h-4 w-4" />{tx("添加渠道", "Add channel")}</Button>
        <Button onClick={() => void save()} disabled={busy !== ""}>{busy === "save" || busy === "test" ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{busy === "test" ? tx("正在发送测试消息", "Sending test messages") : tx("保存并测试", "Save and test")}</Button>
      </div>
      <DeliveryLog />
    </div>
  );
}

const TEMPLATE_EXAMPLE = "[{level}] {title}\n{text}\n{time}";

const DELIVERY_STATUS: Record<Delivery["status"], { zh: string; en: string; variant: "success" | "danger" | "warning" | "secondary" }> = {
  sent: { zh: "已发送", en: "Sent", variant: "success" },
  failed: { zh: "失败", en: "Failed", variant: "danger" },
  retrying: { zh: "重试中", en: "Retrying", variant: "warning" },
  skipped: { zh: "免打扰跳过", en: "Quiet hours", variant: "secondary" },
};

/** The last 200 messages sent to the channels; failed ones can be sent again. */
function DeliveryLog() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [items, setItems] = useState<Delivery[] | null>(null);
  const [filter, setFilter] = useState<"" | Delivery["status"]>("");
  const [busy, setBusy] = useState("");
  const load = () => channelApi.deliveries().then((r) => setItems(r.deliveries || [])).catch((e) => toast(tx("读取发送记录失败", "Could not load the delivery log"), text(e)));
  useEffect(() => { void load(); }, []);
  const shown = (items || []).filter((item) => !filter || item.status === filter);
  const failed = (items || []).filter((item) => item.status === "failed").length;
  return (
    <div className="space-y-2 border-t pt-3">
      <div className="flex flex-wrap items-center gap-2">
        <h4 className="text-sm font-medium">{tx("发送记录", "Delivery log")}</h4>
        {failed > 0 && <Badge variant="danger">{tx("{n} 条失败", "{n} failed", { n: failed })}</Badge>}
        <Select className="w-auto ml-auto h-8 rounded-md border bg-background px-2 text-sm" value={filter} onChange={(e) => setFilter(e.target.value as typeof filter)} aria-label={tx("按状态筛选", "Filter by status")}>
          <option value="">{tx("全部", "All")}</option>
          {(Object.keys(DELIVERY_STATUS) as Delivery["status"][]).map((key) => <option key={key} value={key}>{tx(DELIVERY_STATUS[key].zh, DELIVERY_STATUS[key].en)}</option>)}
        </Select>
        <Button size="sm" variant="outline" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{tx("刷新", "Refresh")}</Button>
      </div>
      {!items ? <Loader2 className="mx-auto h-4 w-4 animate-spin" /> : shown.length === 0 ? <p className="text-xs text-muted-foreground">{tx("还没有发送记录。", "Nothing sent yet.")}</p> : (
        <div className="max-h-80 overflow-auto rounded-md border">
          <table className="w-full text-xs">
            <thead className="sticky top-0 bg-muted/60 text-left text-muted-foreground"><tr><th className="px-2 py-1.5">{tx("时间", "Time")}</th><th className="px-2 py-1.5">{tx("渠道", "Channel")}</th><th className="px-2 py-1.5">{tx("消息", "Message")}</th><th className="px-2 py-1.5">{tx("状态", "Status")}</th><th className="px-2 py-1.5" /></tr></thead>
            <tbody>{shown.map((item) => {
              const status = DELIVERY_STATUS[item.status] || DELIVERY_STATUS.sent;
              return (
                <tr key={item.id} className="border-t align-top">
                  <td className="whitespace-nowrap px-2 py-1.5 text-muted-foreground">{formatTimestamp(item.at)}</td>
                  <td className="px-2 py-1.5">{item.channelName || item.channelId}</td>
                  <td className="max-w-[22rem] px-2 py-1.5"><span className="break-words">{item.title || "—"}</span>{item.error && <span className="block break-words text-destructive">{item.error === "quiet hours" ? tx("免打扰时段", "Quiet hours") : item.error}</span>}</td>
                  <td className="whitespace-nowrap px-2 py-1.5"><Badge variant={status.variant}>{tx(status.zh, status.en)}</Badge>{item.attempt > 1 && <span className="ml-1 text-muted-foreground">×{item.attempt}</span>}</td>
                  <td className="px-2 py-1.5 text-right">{item.status === "failed" && <Button size="sm" variant="outline" disabled={busy !== ""} onClick={async () => {
                    setBusy(item.id);
                    try { await channelApi.resend(item.id); toast(tx("已重新排队发送", "Queued to send again")); window.setTimeout(() => void load(), 3000); } catch (e) { toast(tx("重发失败", "Resend failed"), text(e)); } finally { setBusy(""); }
                  }}>{busy === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5" />}{tx("重发", "Resend")}</Button>}</td>
                </tr>
              );
            })}</tbody>
          </table>
        </div>
      )}
    </div>
  );
}

/* ---------------- System ---------------- */

interface SystemSettings { panelName: string; publicUrl: string; portRangeMin: number; portRangeMax: number; updateManifestUrl: string }
interface RuntimeInfo { version?: string; productVersion?: string; commit?: string; schemaVersion?: number; relayEndpoints?: string[]; bind?: string; trustedProxies?: string[]; portRange?: { min: number; max: number }; portMapListenHost?: string }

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
      <div className="flex flex-wrap items-center gap-3 rounded-lg border p-3 text-sm">
        <span className="min-w-0 flex-1 text-muted-foreground">{tx("首次设置向导：账号安全、面板地址与证书、第一台主机、通知渠道、面板备份。", "First-time setup wizard: account security, panel address and certificate, first host, notifications, panel backup.")}</span>
        <a className="text-primary hover:underline" href={appPath("/setup")}>{tx("打开首次设置向导", "Open the setup wizard")}</a>
      </div>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Server className="h-4 w-4" />{tx("运行信息", "Runtime")}</CardTitle>
          <CardDescription>{tx("由服务器环境配置决定，在此只读显示。", "Set by the server environment; shown read-only.")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <Info label={tx("版本", "Version")} value={productVersion(runtime.productVersion, runtime.version)} />
          <Info label={tx("提交", "Commit")} value={(runtime.commit || "").slice(0, 12)} mono />
          <Info label={tx("数据库结构版本", "Schema version")} value={String(runtime.schemaVersion ?? "")} />
          <Info label={tx("面板监听地址", "Panel listen address")} value={runtime.bind || ""} mono />
          <Info label={tx("Relay 地址（Agent 连接入口）", "Relay endpoints (Agent entry)")} value={(runtime.relayEndpoints || []).join(", ") || tx("未配置（Agent 直连面板）", "Not configured (Agents connect directly)")} mono />
          <Info label={tx("受信任的反向代理", "Trusted proxies")} value={(runtime.trustedProxies || []).join(", ")} mono />
          <Info label={tx("端口映射监听", "Port-mapping listener")} value={`${runtime.portMapListenHost || "0.0.0.0"} : ${runtime.portRange?.min ?? ""}–${runtime.portRange?.max ?? ""}`} mono />
        </CardContent>
      </Card>
      <PanelHTTPSCard />
      <PanelBackupCard />
      <PanelMigrationCard />
      <PanelUpdateCard />
      <PanelReleaseCard />
      <PanelLogCard />
      <PanelSelfCheckCard />
      <UpgradeCheckCard />
      <Card>
        <CardHeader>
          <CardTitle>{tx("系统设置", "System settings")}</CardTitle>
          <CardDescription>{tx("对外访问地址用于通知消息中的链接和 Agent 安装命令提示。端口映射范围只影响之后新建的映射。", "The public address is used in notification links and Agent install hints. The port range only affects mappings created afterwards.")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("面板名称", "Panel name")}</span><Input className={`w-auto ${field}`} maxLength={40} value={system.panelName} onChange={(e) => set("panelName", e.target.value)} placeholder="Server Panel" /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("对外访问地址", "Public address")}</span><Input className={`w-auto ${field}`} type="url" value={system.publicUrl} onChange={(e) => set("publicUrl", e.target.value)} placeholder="https://panel.example.com" /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("端口映射起始端口", "Port-mapping range start")}</span><Input className={`w-auto ${field}`} type="number" min={1024} max={65535} value={system.portRangeMin || ""} onChange={(e) => set("portRangeMin", Number(e.target.value))} placeholder={String(runtime.portRange?.min ?? 20000)} /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("端口映射结束端口", "Port-mapping range end")}</span><Input className={`w-auto ${field}`} type="number" min={1024} max={65535} value={system.portRangeMax || ""} onChange={(e) => set("portRangeMax", Number(e.target.value))} placeholder={String(runtime.portRange?.max ?? 20999)} /></label>
          <label className="space-y-1 text-sm md:col-span-2"><span className="text-muted-foreground">{tx("更新源（返回 {\"version\":…} 的 HTTPS 地址）", "Update source (HTTPS URL returning {\"version\":…})")}</span><Input className={`w-auto ${field}`} type="url" value={system.updateManifestUrl} onChange={(e) => set("updateManifestUrl", e.target.value)} placeholder="https://example.com/server-panel/latest.json" /></label>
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
          <Input ref={fileRef} type="file" accept="application/json,.json" className="hidden" onChange={(event) => {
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
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={includeSecurity} onChange={(e) => setIncludeSecurity(e.target.checked)} />{tx("同时导入安全策略（注意登录白名单可能把你挡在外面）", "Also import the security policy (an allowlist could lock you out)")}</label>
        </CardContent>
      </Card>
    </div>
  );
}

/* ---------------- Releases and rollback ---------------- */

interface PanelRelease { name: string; current: boolean; installedAt: string }
interface PanelReleaseInfo { current: string; previous?: string; releases: PanelRelease[]; available: boolean; pending: boolean; last?: { state: string; message?: string; restoreDb: boolean; from?: string; to?: string; at: string } }

/** The releases kept on this server, and going back to the previous one. */
type PanelLogEntry = { seq: number; time: string; level: "error" | "warn" | "info"; message: string; requestId?: string };

// PanelLogCard: the panel's own recent log lines (failed and slow requests
// carry their request ID), filtered by level and words, optionally followed.
export function PanelLogCard() {
  const { tx } = useI18n();
  // A request ID handed over from an error message: show every line of it.
  const [handed] = useState(takePanelLogQuery);
  const card = useRef<HTMLDivElement>(null);
  const [level, setLevel] = useState(handed ? "info" : "warn");
  const [query, setQuery] = useState(handed);
  useEffect(() => {
    if (handed) card.current?.scrollIntoView({ block: "start" });
  }, [handed]);
  const [follow, setFollow] = useState(false);
  const [entries, setEntries] = useState<PanelLogEntry[] | null>(null);
  const [error, setError] = useState("");
  const load = useMemo(() => async () => {
    try {
      const response = await v8Api.call<{ entries: PanelLogEntry[] }>("GET", `/api/v8/settings/panel-logs?level=${level}&limit=500&q=${encodeURIComponent(query.trim())}`);
      setEntries(response.entries || []);
      setError("");
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    }
  }, [level, query]);
  useEffect(() => {
    const timer = window.setTimeout(() => void load(), 300);
    return () => window.clearTimeout(timer);
  }, [load]);
  useEffect(() => {
    if (!follow) return;
    const timer = window.setInterval(() => void load(), 3000);
    return () => window.clearInterval(timer);
  }, [follow, load]);
  const tone = { error: "text-destructive", warn: "text-warning", info: "text-muted-foreground" };
  return (
    <Card ref={card}>
      <CardHeader>
        <CardTitle>{tx("面板日志", "Panel log")}</CardTitle>
        <CardDescription>{tx("面板进程最近 3000 行日志（重启后清空，完整历史见 journalctl -u server-panel）。失败和超过 5 秒的请求带有请求 ID、用户、主机和模块；用错误提示里的请求 ID 搜索，能看到这次请求的所有日志。主机上 Agent 的失败也带同一个 ID，可在主机上执行 journalctl -u server-panel-agent-v8 | grep 请求ID 查看。", "The panel process's last 3000 log lines (cleared on restart; the full history is in journalctl -u server-panel). Failed and slower-than-5-second requests carry their request ID, user, host and module; search for the ID from an error message to see every line of that request. The Agent logs its failures with the same ID: run journalctl -u server-panel-agent-v8 | grep <ID> on the host.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <Select className="w-auto h-9 rounded-md border bg-background px-2 text-sm" value={level} onChange={(event) => setLevel(event.target.value)} aria-label={tx("级别", "Level")}>
            <option value="error">{tx("只看错误", "Errors")}</option><option value="warn">{tx("警告及以上", "Warnings and errors")}</option><option value="info">{tx("全部", "All")}</option>
          </Select>
          <Input className="h-9 min-w-0 flex-1 rounded-md border bg-background px-3 text-sm" value={query} onChange={(event) => setQuery(event.target.value)} placeholder={tx("搜索文字或请求 ID", "Search text or a request ID")} />
          <label className="flex items-center gap-1.5 text-sm"><Checkbox checked={follow} onChange={(event) => setFollow(event.target.checked)} />{tx("自动刷新", "Follow")}</label>
          <Button size="sm" variant="outline" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{tx("刷新", "Refresh")}</Button>
        </div>
        {error && <p className="text-sm text-destructive">{error}</p>}
        <div className="max-h-96 overflow-auto rounded-md border bg-muted/30 p-2 font-mono text-xs">
          {entries === null ? <p className="text-muted-foreground">{tx("正在读取…", "Loading…")}</p> : entries.length === 0 ? <p className="text-muted-foreground">{tx("没有匹配的日志", "No matching lines")}</p> : [...entries].reverse().map((entry) => (
            <p key={entry.seq} className="break-all py-0.5"><span className="text-muted-foreground">{formatTimestamp(entry.time)}</span> <span className={tone[entry.level]}>{entry.level.toUpperCase()}</span> {entry.message}</p>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}

export function PanelReleaseCard() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [info, setInfo] = useState<PanelReleaseInfo | null>(null);
  const [restoreDb, setRestoreDb] = useState(false);
  const [waiting, setWaiting] = useState(false);
  const load = () => v8Api.call<{ success: boolean; release?: PanelReleaseInfo }>("GET", "/api/v8/settings/panel-release").then((r) => setInfo(r.release || null)).catch(() => setInfo(null));
  useEffect(() => { void load(); }, []);
  // While the panel restarts on the other release the requests fail; once it
  // answers again the page reloads into that release.
  useEffect(() => {
    if (!waiting) return;
    const started = Date.now();
    let seenDown = false;
    const timer = window.setInterval(async () => {
      try {
        // Any answer from the panel itself counts; a proxy's 502 does not.
        const response = await fetch(appPath("/api/v8/runtime"), { cache: "no-store", credentials: "include" });
        const up = response.status < 500;
        if (up && (seenDown || Date.now() - started > 90_000)) window.location.reload();
        if (!up) seenDown = true;
      } catch { seenDown = true; }
    }, 3000);
    return () => window.clearInterval(timer);
  }, [waiting]);
  if (!info) return null;
  const rollback = async () => {
    const ok = await confirm(restoreDb
      ? tx("面板会切回 {to} 并重启，同时把数据库恢复到上次升级前（之后的设置、告警记录等改动会丢失）。", "The panel switches back to {to} and restarts, and the database goes back to before the last upgrade (changes since then are lost).", { to: info.previous || "" })
      : tx("面板会切回 {to} 并重启，约一分钟不可用。数据库保持不变。", "The panel switches back to {to} and restarts; it is unavailable for about a minute. The database is kept.", { to: info.previous || "" }), { title: tx("回滚到上一版本？", "Roll back to the previous release?"), confirmLabel: tx("回滚", "Roll back"), destructive: true });
    if (!ok) return;
    try {
      const response = await v8Api.call<{ success: boolean; message?: string }>("POST", "/api/v8/settings/panel-release/rollback", { restoreDb, confirm: "rollback" });
      if (!response.success) throw new Error(response.message || "failed");
      setWaiting(true);
      toast(tx("已开始回滚", "Rolling back"), tx("面板重启后页面会自动刷新。", "The page reloads once the panel is back."));
    } catch (error) {
      toast(tx("无法回滚", "Cannot roll back"), error instanceof Error ? error.message : String(error));
    }
  };
  const last = info.last;
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ArchiveRestore className="h-4 w-4" />{tx("版本与回滚", "Releases and rollback")}</CardTitle>
        <CardDescription>{tx("当前运行 {current}。新版本由发布流程推送并自动自检；出问题时可以在这里切回上一版本。", "Running {current}. New releases are pushed by the release process and checked automatically; if one misbehaves, switch back here.", { current: info.current || "—" })}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {waiting || info.pending || last?.state === "running" ? (
          <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{tx("正在回滚，面板会重启…", "Rolling back; the panel restarts…")}</p>
        ) : last ? (
          <p className={last.state === "failed" ? "text-destructive" : "text-muted-foreground"}>
            {last.state === "succeeded" ? tx("上次回滚：{from} → {to}，{at}", "Last rollback: {from} → {to}, {at}", { from: last.from || "", to: last.to || "", at: formatTimestamp(last.at) }) : tx("上次回滚失败（{at}）：{message}", "The last rollback failed ({at}): {message}", { at: formatTimestamp(last.at), message: last.message || "" })}
          </p>
        ) : null}
        {info.releases.length > 0 && <div className="flex flex-wrap gap-1.5">{info.releases.map((release) => <Badge key={release.name} variant={release.current ? "success" : "secondary"} title={formatTimestamp(release.installedAt)}>{release.name}{release.current ? ` · ${tx("当前", "current")}` : ""}</Badge>)}</div>}
        {!info.available ? (
          <p className="text-muted-foreground">{tx("这台服务器还没有安装回滚服务，下次升级时会自动装上。", "The rollback service is not installed yet; the next upgrade installs it.")}</p>
        ) : !info.previous ? (
          <p className="text-muted-foreground">{tx("服务器上没有保留更早的版本。", "No earlier release is kept on this server.")}</p>
        ) : (
          <div className="flex flex-wrap items-center gap-3">
            <Button variant="outline" disabled={waiting || info.pending} onClick={() => void rollback()}><ArchiveRestore className="h-4 w-4" />{tx("回滚到 {to}", "Roll back to {to}", { to: info.previous })}</Button>
            <label className="flex items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={restoreDb} onChange={(event) => setRestoreDb(event.target.checked)} />{tx("同时恢复升级前的数据库（一般不需要）", "Also restore the database from before the upgrade (rarely needed)")}</label>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

/* ---------------- Post-upgrade check ---------------- */

interface SmokeCheck { name: string; ok: boolean; ms: number; error?: string }
interface SmokeReport { ok: boolean; version: string; finishedAt: string; summary: string; failedHosts: number; panel: SmokeCheck[]; hosts: { id: string; name: string; os: string; ok: boolean; checks: SmokeCheck[] }[] }

export function UpgradeCheckCard() {
  const { tx } = useI18n();
  const [report, setReport] = useState<SmokeReport | null | undefined>(undefined);
  useEffect(() => { v8Api.call<{ success: boolean; report?: SmokeReport }>("GET", "/api/v8/settings/upgrade-check").then((r) => setReport(r.report || null)).catch(() => setReport(null)); }, []);
  if (report === undefined) return null;
  const checkLabel = (name: string) => ({ reconnect: tx("重新连接", "reconnect"), "overview.get": tx("系统概览", "overview"), "processes.list": tx("进程列表", "processes"), "services.list": tx("服务列表", "services"), database: tx("数据库", "database"), hosts: tx("主机清单", "host list") } as Record<string, string>)[name] || name;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><CheckCircle2 className="h-4 w-4" />{tx("升级自检", "Post-upgrade check")}</CardTitle>
        <CardDescription>{tx("每次升级后，新版本会让升级前在线的每台主机重新连上，并执行只读操作（系统概览、进程、服务）。大面积失败时自动回滚到上一版本。", "After every upgrade the new release has each host that was online reconnect and answer read-only operations (overview, processes, services). A widespread failure rolls the upgrade back automatically.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {!report ? <p className="text-muted-foreground">{tx("还没有升级自检记录，下次升级后显示。", "No check yet; it appears after the next upgrade.")}</p> : <>
          <p className={report.ok ? "" : "text-destructive"}>{report.ok ? tx("通过", "Passed") : tx("未通过，升级已回滚", "Failed; the upgrade was rolled back")} · {report.version} · {formatTimestamp(report.finishedAt)} · {tx("{ok}/{all} 台主机正常", "{ok}/{all} hosts fine", { ok: report.hosts.length - report.failedHosts, all: report.hosts.length })}</p>
          <div className="space-y-1">{report.hosts.map((host) => <div key={host.id} className="flex flex-wrap items-center gap-2">
            <Badge variant={host.ok ? "success" : "danger"}>{host.ok ? "OK" : tx("失败", "Failed")}</Badge>
            <span className="font-medium">{host.name}</span><span className="text-xs text-muted-foreground">{host.os}</span>
            <span className="text-xs text-muted-foreground">{host.checks.map((check) => `${checkLabel(check.name)} ${check.ok ? `${check.ms}ms` : "✗"}`).join(" · ")}</span>
            {host.checks.filter((check) => !check.ok).map((check) => <span key={check.name} className="w-full text-xs text-destructive">{checkLabel(check.name)}：{check.error}</span>)}
          </div>)}</div>
        </>}
      </CardContent>
    </Card>
  );
}

/* ---------------- Panel data backup ---------------- */

export interface PanelBackupState { scheduled: boolean; pending: boolean; bundles: PanelBundle[]; last?: { ok: boolean; time: string; reason: string; file: string; message: string }; drill?: { ok: boolean; time: string; file: string; message: string } }

export const panelBackupApi = {
  list: () => v8Api.call<PanelBackupState & { success: boolean }>("GET", "/api/v8/settings/panel-backups"),
  run: () => v8Api.call<{ success: boolean }>("POST", "/api/v8/settings/panel-backups"),
};

export function PanelBackupCard() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [state, setState] = useState<PanelBackupState | null>(null);
  const [failed, setFailed] = useState("");
  const [busy, setBusy] = useState("");
  const [selected, setSelected] = useState("");
  const [passphrase, setPassphrase] = useState("");
  const [again, setAgain] = useState("");
  const load = () => panelBackupApi.list().then((r) => { setState(r); setFailed(""); }).catch((e) => setFailed(text(e)));
  useEffect(() => { void load(); }, []);
  useEffect(() => {
    if (!state?.pending) return;
    const timer = window.setInterval(() => void load(), 3000);
    return () => window.clearInterval(timer);
  }, [state?.pending]);
  const reasonLabel = (reason?: string) => reason === "manual" ? tx("手动", "manual") : reason === "pre-restore" ? tx("恢复前", "before restore") : reason === "pre-upgrade" ? tx("升级前", "before upgrade") : tx("每日自动", "daily");
  const weak = passphrase.length > 0 && passphrase.length < 8;
  const mismatch = again.length > 0 && again !== passphrase;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ArchiveRestore className="h-4 w-4" />{tx("面板数据备份", "Panel data backup")}</CardTitle>
        <CardDescription>{tx("每天凌晨自动备份面板数据库、凭据加密密钥、Relay 设置和证书，保留最近 7 份每日备份，另保留最近 3 份手动、升级前和恢复前的备份。服务器损坏时，用备份即可在新服务器上恢复整个面板。", "Every night the panel database, the credential encryption key, Relay settings and certificates are backed up; the newest 7 dailies and the newest 3 manual, pre-upgrade or pre-restore backups are kept. If the server is lost, a backup rebuilds the whole panel on a new one.")} {tx("这些备份保存在本机；要异地保存一份，请在", "These stay on this server; for an off-site copy use ")}<a className="text-primary hover:underline" href={appPath("/backups")}>{tx("备份中心", "Backups")}</a>{tx("新建「面板数据」备份。", " and create a Panel data backup.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {failed && <p className="text-sm text-destructive">{failed}</p>}
        {!state && !failed && <Loader2 className="mx-auto h-5 w-5 animate-spin" />}
        {state && <>
          {!state.scheduled && <p className="rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-sm">{tx("本机还没有安装每日备份服务，升级面板后会自动安装。", "The daily backup service is not installed here yet; the next panel upgrade installs it.")}</p>}
          {state.last && <p className={`text-sm ${state.last.ok ? "text-muted-foreground" : "text-destructive"}`}>
            {state.last.ok ? tx("最近一次备份成功：{time}（{reason}）", "Last backup succeeded: {time} ({reason})", { time: formatTimestamp(state.last.time), reason: reasonLabel(state.last.reason) })
              : tx("最近一次备份失败：{time}，原因：{message}。可查看 journalctl -u server-panel-backup。", "Last backup failed at {time}: {message}. See journalctl -u server-panel-backup.", { time: formatTimestamp(state.last.time), message: state.last.message })}
          </p>}
          {state.scheduled && <p className={`text-sm ${state.drill && !state.drill.ok ? "text-destructive" : "text-muted-foreground"}`}>
            {!state.drill ? tx("每周会自动把一份每日备份恢复到临时数据库做演练，确认备份真的能用；第一次演练在下一次每日备份后进行。", "Once a week a daily backup is restored into a throwaway database to prove it works; the first drill runs after the next daily backup.")
              : state.drill.ok ? tx("最近一次恢复演练通过：{time}（{file}）。每周自动演练一次。", "Last restore drill passed: {time} ({file}). A drill runs every week.", { time: formatTimestamp(state.drill.time), file: state.drill.file })
              : tx("最近一次恢复演练失败：{time}，{file} 无法恢复：{message}", "Last restore drill failed at {time}: {file} could not be restored: {message}", { time: formatTimestamp(state.drill.time), file: state.drill.file, message: state.drill.message })}
          </p>}
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" disabled={busy !== "" || state.pending || !state.scheduled} onClick={() => {
              setBusy("run");
              panelBackupApi.run().then(() => load()).catch((e) => toast(tx("操作失败", "Operation failed"), text(e))).finally(() => setBusy(""));
            }}>{state.pending ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{state.pending ? tx("正在备份…", "Backing up…") : tx("立即备份", "Back up now")}</Button>
          </div>
          {state.bundles.length === 0 ? <p className="text-sm text-muted-foreground">{tx("还没有备份。", "No backups yet.")}</p> : <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="text-left text-xs text-muted-foreground"><tr><th className="py-2 pr-3">{tx("时间", "Time")}</th><th className="pr-3">{tx("类型", "Kind")}</th><th className="pr-3">{tx("面板版本", "Panel version")}</th><th className="pr-3">{tx("大小", "Size")}</th><th /></tr></thead>
              <tbody>{state.bundles.map((bundle) => <tr key={bundle.name} className="border-t">
                <td className="py-2 pr-3">{formatTimestamp(bundle.createdAt)}</td>
                <td className="pr-3"><Badge variant="outline">{reasonLabel(bundle.reason)}</Badge></td>
                <td className="pr-3 font-mono text-xs">{bundle.version || "—"}</td>
                <td className="pr-3">{formatBytes(bundle.size)}</td>
                <td className="text-right"><Button size="sm" variant="ghost" onClick={() => { setSelected(bundle.name); setPassphrase(""); setAgain(""); }}><Download className="h-4 w-4" />{tx("下载", "Download")}</Button></td>
              </tr>)}</tbody>
            </table>
          </div>}
          {selected && <div className="space-y-3 rounded-lg border p-3">
            <p className="text-sm">{tx("备份包含解密全部已保存密码的密钥，下载前必须设置口令加密。恢复时需要这个口令，面板不保存它，请记好。", "The backup holds the key to every stored password, so it is encrypted with a passphrase before download. Restoring needs this passphrase; the panel does not keep it.")}</p>
            <p className="font-mono text-xs text-muted-foreground">{selected}</p>
            <div className="grid gap-3 md:grid-cols-2">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("加密口令（至少 8 位）", "Passphrase (8+ characters)")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("再输入一次", "Repeat")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} /></label>
            </div>
            {(weak || mismatch) && <p className="text-xs text-destructive">{weak ? tx("口令至少 8 位", "At least 8 characters") : tx("两次输入不一致", "The two entries differ")}</p>}
            <div className="flex flex-wrap gap-2">
              <Button disabled={busy !== "" || passphrase.length < 8 || again !== passphrase} onClick={() => {
                setBusy("download");
                downloadPanelBackup(selected, passphrase).then(() => { toast(tx("已下载加密备份", "Encrypted backup downloaded")); setSelected(""); setPassphrase(""); setAgain(""); }).catch((e) => toast(tx("下载失败", "Download failed"), text(e))).finally(() => setBusy(""));
              }}>{busy === "download" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}{tx("加密并下载", "Encrypt and download")}</Button>
              <Button variant="outline" onClick={() => { setSelected(""); setPassphrase(""); setAgain(""); }}>{tx("取消", "Cancel")}</Button>
            </div>
          </div>}
          <details className="rounded-lg border p-3 text-sm">
            <summary className="cursor-pointer font-medium">{tx("如何在新服务器上恢复", "How to restore on a new server")}</summary>
            <ol className="mt-2 list-decimal space-y-1 pl-5 text-muted-foreground">
              <li>{tx("在新服务器上按正常方式安装同版本或更新版本的面板。", "Install the same or a newer panel version on the new server as usual.")}</li>
              <li>{tx("把下载的 .enc 备份文件复制到新服务器，以 root 运行（会提示输入口令）：", "Copy the downloaded .enc file to the new server and run as root (asks for the passphrase):")}<code className="mt-1 block break-all rounded bg-muted px-2 py-1 font-mono text-xs">/opt/server-panel/current/deploy/panel-restore.sh panel-backup-….tar.gz.enc</code></li>
              <li>{tx("把面板的域名或 IP 指向新服务器，Agent 会自动重新连上。", "Point the panel's domain or IP at the new server; Agents reconnect on their own.")}</li>
            </ol>
            <p className="mt-2 text-muted-foreground">{tx("只想确认备份可用、不改动面板时，加 --verify-only：会把数据库恢复到临时库检查后删除。", "To only check a backup without changing anything, add --verify-only: the database is restored into a temporary database, checked and dropped.")}</p>
          </details>
        </>}
      </CardContent>
    </Card>
  );
}

/* ---------------- Panel HTTPS ---------------- */

export interface PanelCertificate { source: string; subject: string; names: string[]; notAfter: string; fingerprint: string; selfSigned: boolean }
export interface PanelHTTPS {
  url: string; port: number; secure: boolean; needsPinning: boolean; plainAgents: number;
  certificate: PanelCertificate; settings: { redirectBrowsers: boolean; blockAgentHttp: boolean; acmeDomain?: string; acmeAccount?: string }; agents: Record<string, string>;
  acme?: { available: boolean; domain: string; dnsAccount: string; issuing: boolean; lastError: string; lastAttempt?: string };
}

export const httpsApi = {
  get: () => v8Api.call<{ success: boolean; https: PanelHTTPS }>("GET", "/api/v8/settings/https"),
  save: (body: { redirectBrowsers?: boolean; blockAgentHttp?: boolean; force?: boolean }) => v8Api.call<{ success: boolean; https: PanelHTTPS }>("PUT", "/api/v8/settings/https", body),
  setCertificate: (certificate: string, privateKey: string) => v8Api.call<{ success: boolean; https: PanelHTTPS }>("POST", "/api/v8/settings/https/certificate", { certificate, privateKey }),
  clearCertificate: () => v8Api.call<{ success: boolean; https: PanelHTTPS }>("DELETE", "/api/v8/settings/https/certificate"),
  requestACME: (domain: string, dnsAccount: string) => v8Api.call<{ success: boolean; https: PanelHTTPS }>("POST", "/api/v8/settings/https/acme", { domain, dnsAccount }),
  stopACME: () => v8Api.call<{ success: boolean; https: PanelHTTPS }>("DELETE", "/api/v8/settings/https/acme"),
};

export function PanelHTTPSCard() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [state, setState] = useState<PanelHTTPS | null>(null);
  const [unavailable, setUnavailable] = useState("");
  const [busy, setBusy] = useState("");
  const [certificate, setCertificate] = useState("");
  const [privateKey, setPrivateKey] = useState("");
  useEffect(() => { httpsApi.get().then((r) => setState(r.https)).catch((e) => setUnavailable(text(e))); }, []);
  async function act(name: string, action: () => Promise<void>) {
    setBusy(name);
    try { await action(); } catch (e) { toast(tx("操作失败", "Operation failed"), text(e)); } finally { setBusy(""); }
  }
  const sourceLabel = (source: string) => source === "custom" && state?.settings.acmeDomain ? "Let's Encrypt" : source === "custom" ? tx("自定义证书", "Custom certificate") : source === "installation" ? tx("安装时生成的证书", "Installation certificate") : tx("面板自动生成的证书", "Generated by the panel");
  const agents = state ? Object.values(state.agents || {}) : [];
  const secureAgents = agents.filter((value) => value === "https").length;
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Lock className="h-4 w-4" />{tx("面板访问与 HTTPS", "Panel access and HTTPS")}</CardTitle>
        <CardDescription>{tx("面板同时在 HTTPS 端口提供加密访问；浏览器访问 HTTP 时自动跳转，Agent 心跳后会自动切换到 HTTPS。", "The panel also serves encrypted HTTPS; browsers on HTTP are redirected and Agents switch to HTTPS on their own after a heartbeat.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {unavailable && <p className="text-sm text-muted-foreground">{unavailable}</p>}
        {!state && !unavailable && <Loader2 className="mx-auto h-5 w-5 animate-spin" />}
        {state && <>
          {!state.secure && <div className="flex flex-wrap items-center gap-3 rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-sm">
            <ShieldAlert className="h-4 w-4 text-amber-600" />
            <span>{tx("你当前通过明文 HTTP 访问，密码和会话可能被窃听。", "You are on plain HTTP; passwords and sessions can be read on the way.")}</span>
            <a className="font-medium text-primary underline" href={state.url + window.location.pathname}>{tx("改用 HTTPS 打开", "Open over HTTPS")}</a>
          </div>}
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <Info label={tx("HTTPS 地址", "HTTPS address")} value={state.url} mono />
            <Info label={tx("证书来源", "Certificate source")} value={sourceLabel(state.certificate.source) + (state.certificate.selfSigned ? tx("（自签名）", " (self-signed)") : "")} />
            <Info label={tx("证书到期", "Certificate expires")} value={formatTimestamp(state.certificate.notAfter)} />
            <Info label={tx("证书包含的地址", "Names in the certificate")} value={(state.certificate.names || []).join(", ")} mono />
            <Info label={tx("证书指纹 SHA-256", "Fingerprint SHA-256")} value={state.certificate.fingerprint} mono />
            <Info label={tx("Agent 连接方式（近 10 分钟）", "Agent transport (last 10 min)")} value={tx("HTTPS {s} 台 · 明文 HTTP {p} 台", "HTTPS {s} · plain HTTP {p}", { s: secureAgents, p: state.plainAgents })} />
          </div>
          {state.certificate.selfSigned && <p className="text-xs text-muted-foreground">{tx("自签名证书首次打开时浏览器会提示“不安全”，核对上面的指纹一致后继续即可；新的 Agent 安装命令会自动带上此证书。要去掉提示，请在下方上传受信任的证书（例如为域名申请的 Let's Encrypt 证书）。", "Browsers warn about a self-signed certificate the first time; continue after checking the fingerprint above. New Agent install commands carry this certificate automatically. Upload a trusted certificate below (e.g. Let's Encrypt for your domain) to remove the warning.")}</p>}
          <div className="space-y-2">
            <label className="flex items-center gap-2 text-sm"><Checkbox checked={state.settings.redirectBrowsers} disabled={busy !== ""} onChange={(e) => {
              const redirect = e.target.checked;
              void act("redirect", async () => setState((await httpsApi.save({ redirectBrowsers: redirect })).https));
            }} />{tx("浏览器通过 HTTP 访问时自动跳转到 HTTPS（推荐）", "Redirect browsers from HTTP to HTTPS (recommended)")}</label>
            <label className="flex items-center gap-2 text-sm"><Checkbox checked={state.settings.blockAgentHttp} disabled={busy !== ""} onChange={(e) => {
              const block = e.target.checked;
              void act("block", async () => {
                if (block && state.plainAgents > 0) {
                  if (!(await confirm(tx("还有 {n} 台 Agent 在用明文 HTTP，现在禁止会让它们离线，需要在主机上重新安装 Agent 才能恢复。确定强制禁止？", "{n} Agents still use plain HTTP and will go offline until reinstalled. Block anyway?", { n: state.plainAgents }), { destructive: true }))) return;
                  setState((await httpsApi.save({ blockAgentHttp: true, force: true })).https);
                  return;
                }
                setState((await httpsApi.save({ blockAgentHttp: block })).https);
              });
            }} />{tx("禁止 Agent 使用明文 HTTP 连接（所有 Agent 都切换到 HTTPS 后再开启）", "Refuse plain-HTTP Agent connections (turn on once every Agent uses HTTPS)")}</label>
          </div>
          <PanelACME state={state} busy={busy} act={act} setState={setState} />
          <details className="rounded-lg border p-3">
            <summary className="cursor-pointer text-sm font-medium">{tx("使用自己的证书", "Use your own certificate")}</summary>
            <div className="mt-3 grid gap-3 md:grid-cols-2">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("证书（PEM，含中间证书）", "Certificate (PEM, with chain)")}</span><Textarea className="h-32 w-full rounded-md border bg-background p-2 font-mono text-xs" value={certificate} onChange={(e) => setCertificate(e.target.value)} placeholder="-----BEGIN CERTIFICATE-----" /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("私钥（PEM）", "Private key (PEM)")}</span><Textarea className="h-32 w-full rounded-md border bg-background p-2 font-mono text-xs" value={privateKey} onChange={(e) => setPrivateKey(e.target.value)} placeholder="-----BEGIN PRIVATE KEY-----" autoComplete="off" spellCheck={false} /></label>
              <div className="flex flex-wrap gap-2 md:col-span-2">
                <Button disabled={busy !== "" || !certificate.trim() || !privateKey.trim()} onClick={() => void act("cert", async () => { setState((await httpsApi.setCertificate(certificate, privateKey)).https); setCertificate(""); setPrivateKey(""); toast(tx("证书已生效", "Certificate in use")); })}>{busy === "cert" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Upload className="h-4 w-4" />}{tx("上传并启用", "Upload and use")}</Button>
                {state.certificate.source === "custom" && <Button variant="outline" disabled={busy !== ""} onClick={() => void act("clear", async () => {
                  if (!(await confirm(tx("删除自定义证书并改回面板自带的证书？", "Remove the custom certificate and go back to the panel's own?"), { destructive: true }))) return;
                  setState((await httpsApi.clearCertificate()).https);
                })}><Trash2 className="h-4 w-4" />{tx("恢复默认证书", "Back to the default certificate")}</Button>}
              </div>
              <p className="text-xs text-muted-foreground md:col-span-2">{tx("证书需包含访问面板所用的域名或 IP。更换为受信任证书后，已连接的 Agent 不受影响。", "The certificate must cover the name or IP you use for the panel. Connected Agents keep working after a switch to a trusted certificate.")}</p>
            </div>
          </details>
        </>}
      </CardContent>
    </Card>
  );
}

/** "1.0.0-rc.1" and "v1.0.0-ab12cd3-r368" → "1.0.0-rc.1 (r368)"; without a product version, the build version. */
export function productVersion(product?: string, build?: string) {
  const number = /-(r\d+)(\+|$)/.exec(String(build || ""))?.[1];
  if (!product) return build || "";
  return number ? `${product} (${number})` : product;
}

/** Let's Encrypt for the panel itself, proved through a DNS account and renewed 30 days before expiry. */
function PanelACME({ state, busy, act, setState }: { state: PanelHTTPS; busy: string; act: (name: string, action: () => Promise<void>) => Promise<void>; setState: (value: PanelHTTPS) => void }) {
  const { tx } = useI18n();
  const acme = state.acme;
  const accounts = useDnsAccounts(Boolean(acme?.available));
  const [domain, setDomain] = useState(acme?.domain || "");
  const [account, setAccount] = useState(acme?.dnsAccount || "");
  const issuing = Boolean(acme?.issuing);
  // While a request runs, look again every few seconds.
  useEffect(() => {
    if (!issuing) return undefined;
    const timer = window.setInterval(() => { httpsApi.get().then((r) => setState(r.https)).catch(() => undefined); }, 4000);
    return () => window.clearInterval(timer);
  }, [issuing]);
  if (!acme?.available) return null;
  const list = accounts.data ?? [];
  return (
    <details className="rounded-lg border p-3" open={Boolean(acme.domain) || issuing || Boolean(acme.lastError)}>
      <summary className="cursor-pointer text-sm font-medium">{tx("用 Let's Encrypt 申请受信任证书", "Get a trusted certificate from Let's Encrypt")}</summary>
      <div className="mt-3 space-y-3">
        <p className="text-xs text-muted-foreground">{tx("面板域名需要解析到本机。证书用 DNS 验证申请（不需要开放 80 端口），到期前 30 天自动续期，续期失败会在告警中心提醒。", "The panel's domain must point to this server. The certificate is proved over DNS (port 80 is not needed) and renewed 30 days before it expires; a failed renewal raises an alert.")}</p>
        <div className="grid gap-3 md:grid-cols-2">
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("面板域名", "Panel domain")}</span><Input value={domain} onChange={(e) => setDomain(e.target.value)} placeholder="panel.example.com" className="font-mono" disabled={issuing} /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("DNS 账号", "DNS account")}</span>
            <Select value={account} onChange={(e) => setAccount(e.target.value)} disabled={issuing}>
              <option value="">{list.length ? tx("选择账号", "Choose an account") : tx("还没有 DNS 账号：在 网站 → SSL 证书 中添加", "No DNS account yet: add one under Websites → SSL")}</option>
              {list.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
            </Select>
          </label>
        </div>
        {acme.lastError && !issuing && <p className="rounded-md border border-destructive/40 bg-destructive/10 p-2 text-xs text-destructive">{tx("上次申请失败：", "The last request failed: ")}{acme.lastError}</p>}
        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={busy !== "" || issuing || !domain.trim() || !account} onClick={() => void act("acme", async () => setState((await httpsApi.requestACME(domain.trim(), account)).https))}>
            {issuing ? <Loader2 className="h-4 w-4 animate-spin" /> : <Lock className="h-4 w-4" />}{issuing ? tx("正在申请（约 1–3 分钟）", "Requesting (1–3 minutes)") : acme.domain ? tx("重新申请", "Request again") : tx("申请并启用", "Request and use")}
          </Button>
          {acme.domain && !issuing && <Button variant="outline" disabled={busy !== ""} onClick={() => void act("acme-stop", async () => setState((await httpsApi.stopACME()).https))}>{tx("停止自动续期", "Stop renewing")}</Button>}
          {acme.domain && <span className="text-xs text-muted-foreground">{tx("自动续期：{d}", "Renewing: {d}", { d: acme.domain })}</span>}
        </div>
      </div>
    </details>
  );
}
