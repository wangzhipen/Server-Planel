// Notification channels and their delivery log.
import { LoadingState } from "@/components/ui/states";
import { DataTable, type DataColumn } from "@/components/data-table";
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
import "@/i18n/pages/channels-section";

/* ---------------- Notification channels ---------------- */

export interface Channel extends PhoneChannel {
  id: string; type: string; name: string; enabled: boolean; events: string[];
  url?: string; secret?: string; chatId?: string; minLevel?: string; smtpHost?: string; smtpPort?: number; smtpUser?: string; smtpPassword?: string; smtpSecurity?: string; from?: string; to?: string[];
  quietFrom?: string; quietTo?: string; quietZone?: string; template?: string;
  urlHint?: string; hasUrl?: boolean; hasSecret?: boolean; hasSmtpPassword?: boolean; lastStatus?: string; lastError?: string; lastAt?: string; ackError?: string; monthSent?: number;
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
  const typeLabel: Record<string, string> = { dingtalk: t("channelsSection.dingtalkRobot"), wecom: t("channelsSection.wecomRobot"), feishu: t("channelsSection.feishuRobot"), slack: "Slack", discord: "Discord", teams: "Microsoft Teams", pagerduty: "PagerDuty", telegram: "Telegram", bark: "Bark (iOS)", ntfy: "ntfy", serverchan: t("channelsSection.serverchanWechat"), gotify: "Gotify", email: t("channelsSection.emailSmtp"), ...phoneLabels, webhook: t("channelsSection.genericWebhook") };
  const eventLabel: Record<string, string> = { "task.failed": t("channelsSection.taskFailed"), "task.success": t("channelsSection.taskSucceeded"), "alert.firing": t("channelsSection.alertFiring"), "alert.resolved": t("channelsSection.alertResolved"), security: t("channelsSection.securityAccountLock"), probe: t("channelsSection.probeAlertsAndRecoveries"), ai: t("channelsSection.aiAnalysesAndInspection") };
  const urlHelp: Record<string, string> = { dingtalk: "https://oapi.dingtalk.com/robot/send?access_token=…", wecom: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…", feishu: "https://open.feishu.cn/open-apis/bot/v2/hook/…", slack: "https://hooks.slack.com/services/T000/B000/XXXX", discord: "https://discord.com/api/webhooks/…", teams: "https://outlook.office.com/webhook/…", pagerduty: "https://events.pagerduty.com/v2/enqueue", telegram: "https://api.telegram.org", bark: "https://api.day.app/<device key>", ntfy: "https://ntfy.sh/<topic>", serverchan: "https://sctapi.ftqq.com", gotify: "https://gotify.example.com", webhook: "https://example.com/hooks/panel" };
  const reload = () => channelApi.list().then((r) => setChannels(r.channels || [])).catch((e) => toast(t("channelsSection.loadFailed"), text(e)));
  useEffect(() => { void reload(); }, []);
  if (!channels) return <LoadingState className="py-6" />;
  const update = (index: number, patch: Partial<Channel>) => setChannels((items) => items && items.map((item, i) => (i === index ? { ...item, ...patch } : item)));
  async function save() {
    setBusy("save");
    try {
      const result = await channelApi.save(channels || []);
      setChannels(result.channels);
      toast(t("channelsSection.channelsSaved"));
      // A channel is only trusted once a test arrived: every new or
      // re-addressed channel is tested right after saving (delivery plan 2.5).
      const untested = (result.channels || []).filter((item) => item.enabled && !item.lastStatus);
      if (untested.length) {
        setBusy("test");
        const failed: string[] = [];
        for (const item of untested) {
          try { await channelApi.test(item.id); } catch (e) { failed.push(`${item.name || item.type}: ${text(e)}`); }
        }
        if (failed.length) toast(t("channelsSection.theTestMessageDid"), failed.join(listSep()));
        else toast(t("channelsSection.testMessageSent"), t("channelsSection.checkThatItArrived"));
        await reload();
      }
    } catch (e) {
      toast(t("channelsSection.saveFailed"), text(e));
    } finally {
      setBusy("");
    }
  }
  return (
    <div className="space-y-4 rounded-lg border p-4">
      {confirmDialog}
      <div>
        <h3 className="flex items-center gap-2 font-medium"><Bell className="h-4 w-4" />{t("channelsSection.externalChannels")}</h3>
        <p className="mt-1 text-sm text-muted-foreground">{t("channelsSection.pushTaskResultsAlerts")}</p>
      </div>
      {channels.map((item, index) => (
        <div key={item.id || index} className="space-y-3 rounded-md border p-3">
          <div className="flex flex-wrap items-center gap-2">
            <Input className={`${field} max-w-[14rem]`} value={item.name} maxLength={64} onChange={(e) => update(index, { name: e.target.value })} placeholder={t("channelsSection.channelName")} aria-label={t("channelsSection.channelName")} />
            {item.type === "webpush" ? <Badge variant="secondary">{t("webPush.channelType")}</Badge> : (
              <Select className={`${field} max-w-[12rem]`} value={item.type} onChange={(e) => update(index, { type: e.target.value })} aria-label={t("channelsSection.type")}>
                {Object.keys(typeLabel).map((key) => <option key={key} value={key}>{typeLabel[key]}</option>)}
              </Select>
            )}
            <label className="flex items-center gap-1 text-sm"><Checkbox checked={item.enabled} onChange={(e) => update(index, { enabled: e.target.checked })} />{t("channelsSection.enabled")}</label>
            {item.lastStatus ? <Badge variant={item.lastStatus === "success" ? "success" : "danger"} title={item.lastError}>{item.lastStatus === "success" ? t("channelsSection.lastSendOk") : (item.failStreak || 0) > 1 ? t("channelsSection.sendsFailedInA", { n: item.failStreak || 0 }) : t("channelsSection.lastSendFailed")} · {formatTimestamp(item.lastAt)}</Badge> : item.id ? <Badge variant="warning">{t("channelsSection.untested")}</Badge> : null}
            {item.fallback && <Badge variant="secondary">{t("channelsSection.backupChannel")}</Badge>}
            {(item.type === "sms" || item.type === "voice") && item.id && <Badge variant="outline" title={t("channelsSection.monthSentHint")} data-testid="channel-month-sent">{t("channelsSection.monthSent", { n: item.monthSent || 0 })}</Badge>}
            <div className="ml-auto flex gap-1">
              <Button size="sm" variant="outline" disabled={!item.id || busy !== ""} title={!item.id ? t("channelsSection.saveBeforeTesting") : undefined} onClick={async () => {
                setBusy(item.id);
                try { await channelApi.test(item.id); toast(t("channelsSection.testMessageSent")); } catch (e) { toast(t("channelsSection.sendFailed"), text(e)); } finally { setBusy(""); void reload(); }
              }}>{busy === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5" />}{t("channelsSection.test")}</Button>
              <Button size="sm" variant="ghost" aria-label={t("channelsSection.removeChannel")} onClick={async () => { if (await confirm(t("channelsSection.removeChannelTakesEffect", { name: item.name || "—" }), { destructive: true })) setChannels((items) => items && items.filter((_, i) => i !== index)); }}><Trash2 className="h-3.5 w-3.5" /></Button>
            </div>
          </div>
          {item.lastStatus === "failed" && item.lastError && <p className="text-xs text-destructive">{item.lastError}</p>}
          {item.type === "telegram" && item.ackButton && item.ackError && <p className="text-xs text-warning" data-testid="channel-ack-error">{t("channelsSection.ackError", { error: item.ackError })}</p>}
          {item.type === "webpush" ? <p className="text-sm text-muted-foreground">{t("webPush.channelHint")}</p> : phoneChannelTypes.includes(item.type) ? <PhoneChannelFields item={item} update={(patch) => update(index, patch)} /> : item.type !== "email" ? (
            <div className="grid gap-2 md:grid-cols-2">
              <Field label={<>{item.type === "telegram" ? t("channelsSection.apiUrlOptionalOfficial") : item.type === "serverchan" ? t("channelsSection.serverUrlOptionalOfficial") : item.type === "gotify" ? t("channelsSection.gotifyServerUrl") : t("channelsSection.url")} {item.hasUrl && <span className="text-xs">（{t("channelsSection.saved")}: {item.urlHint}，{t("channelsSection.leaveEmptyToKeep")}）</span>}</>}><Input className={`${field} font-mono`} type="url" autoComplete="off" value={item.url || ""} onChange={(e) => update(index, { url: e.target.value })} placeholder={urlHelp[item.type]} /></Field>
              {(() => {
                const secret = secretField(item.type);
                return secret && <Field label={<>{tx(secret.zh, secret.en)} {item.hasSecret && <span className="text-xs">（{t("channelsSection.savedLeaveEmptyTo")}）</span>}</>}><Input className={`${field} font-mono`} type="password" autoComplete="off" value={item.secret || ""} onChange={(e) => update(index, { secret: e.target.value })} placeholder={secret.placeholder} /></Field>;
              })()}
              {item.type === "telegram" && <Field label="Chat ID"><Input className={`${field} font-mono`} autoComplete="off" value={item.chatId || ""} onChange={(e) => update(index, { chatId: e.target.value })} placeholder={t("channelsSection.numericIdOrChannel")} /></Field>}
              {item.type === "telegram" && <TelegramAckField item={item} update={(patch) => update(index, patch)} />}
            </div>
          ) : (
            <div className="grid gap-2 md:grid-cols-3">
              <Field label={<>SMTP {t("channelsSection.server")}</>}><Input className={`${field}`} value={item.smtpHost || ""} onChange={(e) => update(index, { smtpHost: e.target.value })} placeholder="smtp.example.com" /></Field>
              <Field label={t("channelsSection.port")}><Input className={`${field}`} type="number" value={item.smtpPort || ""} onChange={(e) => update(index, { smtpPort: Number(e.target.value) })} placeholder="587" /></Field>
              <Field label={t("channelsSection.security")}><Select className={`${field}`} value={item.smtpSecurity || "starttls"} onChange={(e) => update(index, { smtpSecurity: e.target.value })}><option value="starttls">STARTTLS (587)</option><option value="tls">SSL/TLS (465)</option><option value="none">{t("channelsSection.none")}</option></Select></Field>
              <Field label={t("channelsSection.username")}><Input className={`${field}`} autoComplete="off" value={item.smtpUser || ""} onChange={(e) => update(index, { smtpUser: e.target.value })} /></Field>
              <Field label={<>{t("channelsSection.password")} {item.hasSmtpPassword && <span className="text-xs">（{t("channelsSection.saved")}）</span>}</>}><Input className={`${field}`} type="password" autoComplete="new-password" value={item.smtpPassword || ""} onChange={(e) => update(index, { smtpPassword: e.target.value })} /></Field>
              <Field label={t("channelsSection.from")}><Input className={`${field}`} value={item.from || ""} onChange={(e) => update(index, { from: e.target.value })} placeholder="panel@example.com" /></Field>
              <Field label={t("channelsSection.recipientsCommaSeparated")} className="md:col-span-3"><Input className={`${field}`} value={(item.to || []).join(", ")} onChange={(e) => update(index, { to: e.target.value.split(/[,，;\s]+/).filter(Boolean) })} /></Field>
            </div>
          )}
          <div className="flex flex-wrap gap-3 text-sm">
            <span className="text-muted-foreground">{t("channelsSection.events")}</span>
            {Object.keys(eventLabel).map((kind) => (
              <label key={kind} className="flex items-center gap-1"><Checkbox checked={item.events.includes(kind)} onChange={() => update(index, { events: item.events.includes(kind) ? item.events.filter((e) => e !== kind) : [...item.events, kind] })} />{eventLabel[kind]}</label>
            ))}
          </div>
          <label className="flex items-start gap-2 text-sm"><Checkbox className="mt-0.5" checked={Boolean(item.fallback)} onChange={(e) => update(index, { fallback: e.target.checked })} /><span>{t("channelsSection.useAsTheBackup")}<span className="block text-xs text-muted-foreground">{t("channelsSection.whenAnotherChannelStill")}</span></span></label>
          <label className="flex flex-wrap items-center gap-2 text-sm">
            <span className="text-muted-foreground">{t("channelsSection.atLeast")}</span>
            <Select className="w-auto h-8 rounded-md border bg-background px-2 text-sm" value={item.minLevel || ""} onChange={(e) => update(index, { minLevel: e.target.value })}>
              <option value="">{t("channelsSection.everything")}</option>
              <option value="warning">{t("channelsSection.warningsAndUp")}</option>
              <option value="critical">{t("channelsSection.criticalOnly")}</option>
            </Select>
            <span className="text-xs text-muted-foreground">{t("channelsSection.forLoudChannelsSuch")}</span>
          </label>
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <span className="text-muted-foreground">{t("channelsSection.quietHours")}</span>
            <Input type="time" className="w-auto h-8 rounded-md border bg-background px-2 text-sm" aria-label={t("channelsSection.quietFrom")} value={item.quietFrom || ""} onChange={(e) => update(index, { quietFrom: e.target.value, quietZone: item.quietZone || browserZone() })} />
            <span>—</span>
            <Input type="time" className="w-auto h-8 rounded-md border bg-background px-2 text-sm" aria-label={t("channelsSection.quietUntil")} value={item.quietTo || ""} onChange={(e) => update(index, { quietTo: e.target.value, quietZone: item.quietZone || browserZone() })} />
            {(item.quietFrom || item.quietTo) && <>
              <span className="text-xs text-muted-foreground">{item.quietZone || browserZone()}</span>
              <Button size="sm" variant="ghost" onClick={() => update(index, { quietFrom: "", quietTo: "", quietZone: "" })}>{t("channelsSection.clear")}</Button>
            </>}
            <span className="text-xs text-muted-foreground">{t("channelsSection.onlyCriticalAlertsAnd")}</span>
          </div>
          <details className="text-sm" open={Boolean(item.template)}>
            <summary className="cursor-pointer text-muted-foreground">{t("channelsSection.messageTemplateOptional")}</summary>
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
            <p className="mt-1 text-xs text-muted-foreground">{t("channelsSection.clickAnyVariableChip")}</p>
          </details>
        </div>
      ))}
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" onClick={() => setChannels((items) => [...(items || []), { id: "", type: "dingtalk", name: "", enabled: true, events: ["task.failed", "alert.firing", "alert.resolved", "security", "probe"], smtpPort: 587, smtpSecurity: "starttls", to: [] }])}><Plus className="h-4 w-4" />{t("channelsSection.addChannel")}</Button>
        <Button onClick={() => void save()} disabled={busy !== ""}>{busy === "save" || busy === "test" ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{busy === "test" ? t("channelsSection.sendingTestMessages") : t("channelsSection.saveAndTest")}</Button>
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
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [items, setItems] = useState<Delivery[] | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [busy, setBusy] = useState("");
  const load = () => channelApi.deliveries().then((r) => { setItems(r.deliveries || []); setLoadError(null); }).catch((e) => { setLoadError(e); toast(t("channelsSection.couldNotLoadThe"), text(e)); });
  useEffect(() => { void load(); }, []);
  const sentCount = (items || []).filter((item) => item.status === "sent").length;
  const failed = (items || []).filter((item) => item.status === "failed").length;
  const rate = sentCount + failed > 0 ? Math.round((sentCount / (sentCount + failed)) * 100) : 100;
  const resend = async (item: Delivery) => {
    setBusy(item.id);
    try { await channelApi.resend(item.id); toast(t("channelsSection.queuedToSendAgain")); window.setTimeout(() => void load(), 3000); } catch (e) { toast(t("channelsSection.resendFailed"), text(e)); } finally { setBusy(""); }
  };
  const columns: DataColumn<Delivery>[] = [
    { key: "message", header: t("channelsSection.message"), required: true, width: 320, value: (item) => item.title || "", cell: (item) => <span className="whitespace-normal break-words">{item.title ? bilingualText(item.title) : "—"}{item.error && <span className="block break-words text-destructive">{item.error === "quiet hours" ? t("channelsSection.quietHours2") : item.error}</span>}</span> },
    { key: "at", header: t("channelsSection.time"), width: 170, value: (item) => item.at, cell: (item) => <span className="whitespace-nowrap text-muted-foreground">{formatTimestamp(item.at)}</span> },
    { key: "channel", header: t("channelsSection.channel"), value: (item) => item.channelName || item.channelId, cell: (item) => item.channelName || item.channelId },
    { key: "status", header: t("channelsSection.status"), value: (item) => item.status, cell: (item) => { const status = DELIVERY_STATUS[item.status] || DELIVERY_STATUS.sent; return <span className="whitespace-nowrap"><Badge variant={status.variant}>{tx(status.zh, status.en)}</Badge>{item.attempt > 1 && <span className="ml-1 text-muted-foreground">×{item.attempt}</span>}</span>; } },
    { key: "actions", header: "", align: "right", cell: (item) => item.status === "failed" ? <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => void resend(item)}>{busy === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5" />}{t("channelsSection.resend")}</Button> : null },
  ];
  return (
    <div className="space-y-2 border-t pt-3">
      <div className="flex flex-wrap items-center gap-2">
        <h4 className="text-sm font-medium">{t("channelsSection.deliveryLog")}</h4>
        {items && items.length > 0 && <Badge variant="secondary">{t("channelsSection.success", { r: rate })}</Badge>}
        {failed > 0 && <Badge variant="danger">{t("channelsSection.failed", { n: failed })}</Badge>}
      </div>
      <DataTable
        id="channel-deliveries"
        columns={columns}
        rows={items ?? undefined}
        rowKey={(item) => item.id}
        loading={!items && !loadError}
        error={items ? undefined : loadError}
        onRetry={() => void load()}
        emptyTitle={t("channelsSection.nothingSentYet")}
        searchPlaceholder={t("channelsSection.searchTitleOrError")}
        searchText={(item) => `${item.title || ""} ${item.error || ""} ${item.channelName || ""}`}
        filters={[
          { key: "channel", label: t("channelsSection.channels"), value: (item) => item.channelName || item.channelId },
          { key: "status", label: t("channelsSection.statuses"), options: (Object.keys(DELIVERY_STATUS) as Delivery["status"][]).map((key) => ({ value: key, label: tx(DELIVERY_STATUS[key].zh, DELIVERY_STATUS[key].en) })), value: (item) => item.status },
        ]}
        actions={<Button size="sm" variant="outline" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{t("channelsSection.refresh")}</Button>}
        initialSort={{ key: "at", direction: "desc" }}
        paged
      />
    </div>
  );
}
