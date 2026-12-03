// The fields of SMS and phone-call channels (internal/notification/
// cloudmsg.go) and Telegram's acknowledge button.
import { useI18n } from "@/i18n";
import { Checkbox } from "@/components/ui/checkbox";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { field } from "@/pages/system/shared";
import "@/i18n/pages/notify-phone";

export type PhoneChannel = {
  type: string; secret?: string; hasSecret?: boolean;
  provider?: string; accessKeyId?: string; signName?: string; templateId?: string; appId?: string; region?: string; callerNumber?: string; phones?: string[];
  ackButton?: boolean;
};

export const phoneChannelTypes = ["sms", "voice"];

export function usePhoneTypeLabels(): Record<string, string> {
  const { t } = useI18n();
  return { sms: t("notifyPhone.sms"), voice: t("notifyPhone.voice") };
}

export function PhoneChannelFields({ item, update }: { item: PhoneChannel; update: (patch: Partial<PhoneChannel>) => void }) {
  const { t } = useI18n();
  const provider = item.provider || "aliyun";
  const hint = item.type === "sms" ? (provider === "aliyun" ? t("notifyPhone.hintSmsAliyun") : t("notifyPhone.hintSmsTencent")) : (provider === "aliyun" ? t("notifyPhone.hintVoiceAliyun") : t("notifyPhone.hintVoiceTencent"));
  return (
    <div className="space-y-2">
      <div className="grid gap-2 md:grid-cols-3">
        <Field label={t("notifyPhone.provider")}><Select className={field} value={provider} onChange={(e) => update({ provider: e.target.value })}><option value="aliyun">{t("notifyPhone.aliyun")}</option><option value="tencent">{t("notifyPhone.tencent")}</option></Select></Field>
        <Field label={t("notifyPhone.accessKeyId")}><Input className={`${field} font-mono`} autoComplete="off" value={item.accessKeyId || ""} onChange={(e) => update({ accessKeyId: e.target.value })} /></Field>
        <Field label={<>{t("notifyPhone.accessKeySecret")} {item.hasSecret && <span className="text-xs">（{t("notifyPhone.saved")}）</span>}</>}><Input className={`${field} font-mono`} type="password" autoComplete="new-password" value={item.secret || ""} onChange={(e) => update({ secret: e.target.value })} /></Field>
        {item.type === "sms" && <Field label={t("notifyPhone.signName")}><Input className={field} value={item.signName || ""} onChange={(e) => update({ signName: e.target.value })} /></Field>}
        <Field label={item.type === "sms" ? t("notifyPhone.templateSms") : t("notifyPhone.templateVoice")}><Input className={`${field} font-mono`} value={item.templateId || ""} onChange={(e) => update({ templateId: e.target.value })} placeholder={provider === "aliyun" ? (item.type === "sms" ? "SMS_123456789" : "TTS_123456789") : "123456"} /></Field>
        {provider === "tencent" && <Field label={t("notifyPhone.appId")}><Input className={`${field} font-mono`} value={item.appId || ""} onChange={(e) => update({ appId: e.target.value })} placeholder="1400000000" /></Field>}
        {provider === "tencent" && <Field label={t("notifyPhone.region")}><Input className={`${field} font-mono`} value={item.region || ""} onChange={(e) => update({ region: e.target.value })} placeholder="ap-guangzhou" /></Field>}
        {provider === "aliyun" && item.type === "voice" && <Field label={t("notifyPhone.caller")}><Input className={`${field} font-mono`} value={item.callerNumber || ""} onChange={(e) => update({ callerNumber: e.target.value })} /></Field>}
        <Field label={t("notifyPhone.phones")} className="md:col-span-3"><Input className={`${field} font-mono`} value={(item.phones || []).join(", ")} onChange={(e) => update({ phones: e.target.value.split(/[,，;\s]+/).filter(Boolean) })} placeholder="13800000000, +85291234567" /></Field>
      </div>
      <p className="text-xs text-muted-foreground">{hint}</p>
    </div>
  );
}

export function TelegramAckField({ item, update }: { item: PhoneChannel; update: (patch: Partial<PhoneChannel>) => void }) {
  const { t } = useI18n();
  return <label className="flex items-start gap-2 text-sm md:col-span-2"><Checkbox className="mt-0.5" checked={Boolean(item.ackButton)} onChange={(e) => update({ ackButton: e.target.checked })} /><span>{t("notifyPhone.ackButton")}<span className="block text-xs text-muted-foreground">{t("notifyPhone.ackHint")}</span></span></label>;
}
