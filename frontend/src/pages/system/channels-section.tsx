// Notification channels and their delivery log.
import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useEffect, useState } from "react";
import { Bell, CheckCircle2, Loader2, Plus, RefreshCw, Send, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { listSep, useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { Textarea } from "@/components/ui/textarea";
import { field, text } from "@/pages/system/shared";
import { bilingualText } from "@/pages/task-format";
import { Field } from "@/components/ui/field";
import { SystemMailCard } from "@/pages/system/system-mail-card";
import { WebPushCard } from "@/pages/system/web-push-card";
import "@/i18n/pages/web-push";
import { PhoneChannelFields, TelegramAckField, phoneChannelTypes, usePhoneTypeLabels, type PhoneChannel } from "@/pages/system/phone-channel-fields";

/* ---------------- Notification channels ---------------- */

export interface Channel extends PhoneChannel {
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
    case "webhook": return { zh: "HMAC-SHA256 密钥（可选，写入 X-Signature-256）", en: "HMAC-SHA256 secret (optional, X-Signature-256)", placeholder: "whsec_…", required: false };
    case "pagerduty": return { zh: "Routing Key（Integration Key）", en: "Routing key (Integration key)", placeholder: "32-char routing key", required: true };
    case "serverchan": return { zh: "SendKey", en: "SendKey", placeholder: "SCT…", required: true };
    case "gotify": return { zh: "应用 Token", en: "Application token", placeholder: "A…", required: true };
    default: return null;
  }
}

export function ChannelsSection() {
  const { t, tx } = useI18n();
  const phoneLabels = usePhoneTypeLabels();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [channels, setChannels] = useState<Channel[] | null>(null);
  const [busy, setBusy] = useState("");
  const typeLabel: Record<string, string> = { dingtalk: tx("钉钉机器人", "DingTalk robot"), wecom: tx("企业微信机器人", "WeCom robot"), feishu: tx("飞书机器人", "Feishu robot"), slack: "Slack", discord: "Discord", teams: "Microsoft Teams", pagerduty: "PagerDuty", telegram: "Telegram", bark: "Bark (iOS)", ntfy: "ntfy", serverchan: tx("Server 酱（微信）", "ServerChan (WeChat)"), gotify: "Gotify", email: tx("邮件 (SMTP)", "Email (SMTP)"), ...phoneLabels, webhook: tx("通用 Webhook", "Generic webhook") };
  const eventLabel: Record<string, string> = { "task.failed": tx("任务失败", "Task failed"), "task.success": tx("任务完成", "Task succeeded"), "alert.firing": tx("告警触发", "Alert firing"), "alert.resolved": tx("告警恢复", "Alert resolved"), security: tx("安全事件（账号锁定）", "Security (account lock)"), probe: tx("拨测告警与恢复", "Probe alerts and recoveries"), ai: tx("AI 故障分析与巡检报告", "AI analyses and inspection reports") };
  const urlHelp: Record<string, string> = { dingtalk: "https://oapi.dingtalk.com/robot/send?access_token=…", wecom: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…", feishu: "https://open.feishu.cn/open-apis/bot/v2/hook/…", slack: "https://hooks.slack.com/services/T000/B000/XXXX", discord: "https://discord.com/api/webhooks/…", teams: "https://outlook.office.com/webhook/…", pagerduty: "https://events.pagerduty.com/v2/enqueue", telegram: "https://api.telegram.org", bark: "https://api.day.app/<device key>", ntfy: "https://ntfy.sh/<topic>", serverchan: "https://sctapi.ftqq.com", gotify: "https://gotify.example.com", webhook: "https://example.com/hooks/panel" };
  const reload = () => channelApi.list().then((r) => setChannels(r.channels || [])).catch((e) => toast(tx("读取失败", "Load failed"), text(e)));
  useEffect(() => { void reload(); }, []);
  if (!channels) return <LoadingState className="py-6" />;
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
        if (failed.length) toast(tx("测试消息没有送达", "The test message did not arrive"), failed.join(listSep()));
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
            {item.type === "webpush" ? <Badge variant="secondary">{t("webPush.channelType")}</Badge> : (
              <Select className={`${field} max-w-[12rem]`} value={item.type} onChange={(e) => update(index, { type: e.target.value })} aria-label={tx("类型", "Type")}>
                {Object.keys(typeLabel).map((key) => <option key={key} value={key}>{typeLabel[key]}</option>)}
              </Select>
            )}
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
          {item.type === "webpush" ? <p className="text-sm text-muted-foreground">{t("webPush.channelHint")}</p> : phoneChannelTypes.includes(item.type) ? <PhoneChannelFields item={item} update={(patch) => update(index, patch)} /> : item.type !== "email" ? (
            <div className="grid gap-2 md:grid-cols-2">
              <Field label={<>{item.type === "telegram" ? tx("API 地址（可选，默认官方；可填反代）", "API URL (optional; official by default, or a proxy)") : item.type === "serverchan" ? tx("服务器地址（可选，默认官方）", "Server URL (optional; official by default)") : item.type === "gotify" ? tx("Gotify 服务器地址", "Gotify server URL") : tx("地址", "URL")} {item.hasUrl && <span className="text-xs">（{tx("已保存", "saved")}: {item.urlHint}，{tx("留空保持不变", "leave empty to keep")}）</span>}</>}><Input className={`${field} font-mono`} type="url" autoComplete="off" value={item.url || ""} onChange={(e) => update(index, { url: e.target.value })} placeholder={urlHelp[item.type]} /></Field>
              {(() => {
                const secret = secretField(item.type);
                return secret && <Field label={<>{tx(secret.zh, secret.en)} {item.hasSecret && <span className="text-xs">（{tx("已保存，留空保持不变", "saved; leave empty to keep")}）</span>}</>}><Input className={`${field} font-mono`} type="password" autoComplete="off" value={item.secret || ""} onChange={(e) => update(index, { secret: e.target.value })} placeholder={secret.placeholder} /></Field>;
              })()}
              {item.type === "telegram" && <Field label="Chat ID"><Input className={`${field} font-mono`} autoComplete="off" value={item.chatId || ""} onChange={(e) => update(index, { chatId: e.target.value })} placeholder={tx("数字 ID 或 @频道名", "Numeric ID or @channel")} /></Field>}
              {item.type === "telegram" && <TelegramAckField item={item} update={(patch) => update(index, patch)} />}
            </div>
          ) : (
            <div className="grid gap-2 md:grid-cols-3">
              <Field label={<>SMTP {tx("服务器", "server")}</>}><Input className={`${field}`} value={item.smtpHost || ""} onChange={(e) => update(index, { smtpHost: e.target.value })} placeholder="smtp.example.com" /></Field>
              <Field label={tx("端口", "Port")}><Input className={`${field}`} type="number" value={item.smtpPort || ""} onChange={(e) => update(index, { smtpPort: Number(e.target.value) })} placeholder="587" /></Field>
              <Field label={tx("加密", "Security")}><Select className={`${field}`} value={item.smtpSecurity || "starttls"} onChange={(e) => update(index, { smtpSecurity: e.target.value })}><option value="starttls">STARTTLS (587)</option><option value="tls">SSL/TLS (465)</option><option value="none">{tx("不加密", "None")}</option></Select></Field>
              <Field label={tx("用户名", "Username")}><Input className={`${field}`} autoComplete="off" value={item.smtpUser || ""} onChange={(e) => update(index, { smtpUser: e.target.value })} /></Field>
              <Field label={<>{tx("密码/授权码", "Password")} {item.hasSmtpPassword && <span className="text-xs">（{tx("已保存", "saved")}）</span>}</>}><Input className={`${field}`} type="password" autoComplete="new-password" value={item.smtpPassword || ""} onChange={(e) => update(index, { smtpPassword: e.target.value })} /></Field>
              <Field label={tx("发件人", "From")}><Input className={`${field}`} value={item.from || ""} onChange={(e) => update(index, { from: e.target.value })} placeholder="panel@example.com" /></Field>
              <Field label={tx("收件人（逗号分隔）", "Recipients (comma separated)")} className="md:col-span-3"><Input className={`${field}`} value={(item.to || []).join(", ")} onChange={(e) => update(index, { to: e.target.value.split(/[,，;\s]+/).filter(Boolean) })} /></Field>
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
            <div className="mt-2 flex flex-wrap gap-1.5">
              {["{title}", "{text}", "{level}", "{kind}", "{source}", "{link}", "{time}"].map((token) => (
                <Button key={token} type="button" size="sm" variant="outline" className="h-6 px-2 font-mono text-xs" onClick={() => update(index, { template: `${item.template || ""}${token}` })}>{token}</Button>
              ))}
            </div>
            <Textarea className="mt-2 min-h-[5rem] w-full rounded-md border bg-background p-2 font-mono text-xs" maxLength={2000} value={item.template || ""} onChange={(e) => update(index, { template: e.target.value })} placeholder={TEMPLATE_EXAMPLE} />
            {item.template && (
              <pre className="mt-2 whitespace-pre-wrap break-words rounded-md border bg-muted/30 p-2 font-mono text-xs text-muted-foreground">
                {renderTemplatePreview(item.template)}
              </pre>
            )}
            <p className="mt-1 text-xs text-muted-foreground">{tx("点击上方变量按钮可快速插入；留空使用默认格式。", "Click any variable chip to insert; leave empty for the default layout.")}</p>
          </details>
        </div>
      ))}
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" onClick={() => setChannels((items) => [...(items || []), { id: "", type: "dingtalk", name: "", enabled: true, events: ["task.failed", "alert.firing", "alert.resolved", "security", "probe"], smtpPort: 587, smtpSecurity: "starttls", to: [] }])}><Plus className="h-4 w-4" />{tx("添加渠道", "Add channel")}</Button>
        <Button onClick={() => void save()} disabled={busy !== ""}>{busy === "save" || busy === "test" ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{busy === "test" ? tx("正在发送测试消息", "Sending test messages") : tx("保存并测试", "Save and test")}</Button>
      </div>
      <WebPushCard onChanged={() => void reload()} />
      <SystemMailCard channels={channels} />
      <DeliveryLog />
    </div>
  );
}

const TEMPLATE_EXAMPLE = "[{level}] {title}\n{text}\n{source} · {link}\n{time}";

function renderTemplatePreview(tpl: string) {
  return tpl
    .replaceAll("{title}", "prod-web-01 High CPU")
    .replaceAll("{text}", "CPU 94.2% (threshold >= 85%)")
    .replaceAll("{level}", "critical")
    .replaceAll("{kind}", "alert.firing")
    .replaceAll("{source}", "monitor")
    .replaceAll("{link}", "https://panel.example.com/alerts?event=alert-demo")
    .replaceAll("{time}", new Date().toLocaleString());
}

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
  const [channelFilter, setChannelFilter] = useState("");
  const [search, setSearch] = useState("");
  const [busy, setBusy] = useState("");
  const load = () => channelApi.deliveries().then((r) => setItems(r.deliveries || [])).catch((e) => toast(tx("读取发送记录失败", "Could not load the delivery log"), text(e)));
  useEffect(() => { void load(); }, []);
  const channelNames = [...new Set((items || []).map((i) => i.channelName || i.channelId).filter(Boolean))];
  const q = search.trim().toLowerCase();
  const shown = (items || []).filter((item) => {
    if (filter && item.status !== filter) return false;
    if (channelFilter && (item.channelName || item.channelId) !== channelFilter) return false;
    if (q && !`${item.title || ""} ${item.error || ""} ${item.channelName || ""}`.toLowerCase().includes(q)) return false;
    return true;
  });
  const sentCount = (items || []).filter((item) => item.status === "sent").length;
  const failed = (items || []).filter((item) => item.status === "failed").length;
  const rate = sentCount + failed > 0 ? Math.round((sentCount / (sentCount + failed)) * 100) : 100;
  return (
    <div className="space-y-2 border-t pt-3">
      <div className="flex flex-wrap items-center gap-2">
        <h4 className="text-sm font-medium">{tx("发送记录", "Delivery log")}</h4>
        {items && items.length > 0 && <Badge variant="secondary">{tx("成功率 {r}%", "Success {r}%", { r: rate })}</Badge>}
        {failed > 0 && <Badge variant="danger">{tx("{n} 条失败", "{n} failed", { n: failed })}</Badge>}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Input className="h-8 w-44 text-xs" value={search} onChange={(e) => setSearch(e.target.value)} placeholder={tx("搜索消息或错误", "Search title or error")} />
          <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={channelFilter} onChange={(e) => setChannelFilter(e.target.value)} aria-label={tx("按渠道筛选", "Filter by channel")}>
            <option value="">{tx("全部渠道", "All channels")}</option>
            {channelNames.map((name) => <option key={name} value={name}>{name}</option>)}
          </Select>
          <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={filter} onChange={(e) => setFilter(e.target.value as typeof filter)} aria-label={tx("按状态筛选", "Filter by status")}>
            <option value="">{tx("全部状态", "All statuses")}</option>
            {(Object.keys(DELIVERY_STATUS) as Delivery["status"][]).map((key) => <option key={key} value={key}>{tx(DELIVERY_STATUS[key].zh, DELIVERY_STATUS[key].en)}</option>)}
          </Select>
          <Button size="sm" variant="outline" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{tx("刷新", "Refresh")}</Button>
        </div>
      </div>
      {!items ? <LoadingState className="py-4" /> : shown.length === 0 ? <p className="text-xs text-muted-foreground">{tx("还没有发送记录。", "Nothing sent yet.")}</p> : (
        <div className="max-h-80 overflow-auto rounded-md border">
          <Table wrapper={{ className: "overflow-visible rounded-none border-0" }} dense>
            <TableHeader className="sticky top-0 bg-muted"><TableRow><TableHead>{tx("时间", "Time")}</TableHead><TableHead>{tx("渠道", "Channel")}</TableHead><TableHead>{tx("消息", "Message")}</TableHead><TableHead>{tx("状态", "Status")}</TableHead><TableHead /></TableRow></TableHeader>
            <TableBody>{shown.map((item) => {
              const status = DELIVERY_STATUS[item.status] || DELIVERY_STATUS.sent;
              return (
                <TableRow key={item.id} className="align-top">
                  <TableCell className="whitespace-nowrap text-muted-foreground">{formatTimestamp(item.at)}</TableCell>
                  <TableCell>{item.channelName || item.channelId}</TableCell>
                  <TableCell className="max-w-[22rem]"><span className="break-words">{item.title ? bilingualText(item.title) : "—"}</span>{item.error && <span className="block break-words text-destructive">{item.error === "quiet hours" ? tx("免打扰时段", "Quiet hours") : item.error}</span>}</TableCell>
                  <TableCell className="whitespace-nowrap"><Badge variant={status.variant}>{tx(status.zh, status.en)}</Badge>{item.attempt > 1 && <span className="ml-1 text-muted-foreground">×{item.attempt}</span>}</TableCell>
                  <TableCell className="text-right">{item.status === "failed" && <Button size="sm" variant="outline" disabled={busy !== ""} onClick={async () => {
                    setBusy(item.id);
                    try { await channelApi.resend(item.id); toast(tx("已重新排队发送", "Queued to send again")); window.setTimeout(() => void load(), 3000); } catch (e) { toast(tx("重发失败", "Resend failed"), text(e)); } finally { setBusy(""); }
                  }}>{busy === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5" />}{tx("重发", "Resend")}</Button>}</TableCell>
                </TableRow>
              );
            })}</TableBody>
          </Table>
        </div>
      )}
    </div>
  );
}
