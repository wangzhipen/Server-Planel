// Settings → Notifications → System mail: which e-mail channel sends
// account mail (verification links, password recovery, security notices).
import { useEffect, useState } from "react";
import { Loader2, MailCheck, Send } from "lucide-react";
import { systemMailApi } from "@/api/account";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import type { Channel } from "@/pages/system/channels-section";
import "@/i18n/pages/account-email";

export function SystemMailCard({ channels }: { channels: Channel[] }) {
  const { t } = useI18n();
  const mailChannels = channels.filter((item) => item.id && item.type === "email" && item.enabled);
  const [channelId, setChannelId] = useState<string | null>(null);
  const [to, setTo] = useState("");
  const [busy, setBusy] = useState("");
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    systemMailApi.get({ signal: controller.signal }).then((result) => setChannelId(result.channelId || "")).catch((error) => {
      if (!controller.signal.aborted) setMessage({ ok: false, text: errorMessage(error, t) });
    });
    return () => controller.abort();
  }, []);

  async function run(kind: "save" | "test") {
    setBusy(kind);
    setMessage(null);
    try {
      if (kind === "save") {
        const result = await systemMailApi.save(channelId || "");
        setChannelId(result.channelId || "");
        setMessage({ ok: true, text: t("systemMail.saved") });
      } else {
        await systemMailApi.test(to.trim());
        setMessage({ ok: true, text: t("systemMail.testSent") });
      }
    } catch (error) {
      setMessage({ ok: false, text: errorMessage(error, t) });
    } finally {
      setBusy("");
    }
  }

  return (
    <section className="space-y-3 rounded-lg border p-4">
      <div>
        <h3 className="flex items-center gap-2 font-medium"><MailCheck className="h-4 w-4" />{t("systemMail.title")}</h3>
        <p className="mt-1 text-sm text-muted-foreground">{t("systemMail.description")}</p>
      </div>
      {channelId === null ? <Loader2 className="h-4 w-4 animate-spin" /> : (
        <>
          {mailChannels.length === 0 && <p className="text-sm text-warning">{t("systemMail.noChannels")}</p>}
          <div className="flex flex-wrap items-end gap-3">
            <Field className="min-w-[220px]" label={t("systemMail.channel")}>
              <Select value={channelId} onChange={(event) => setChannelId(event.target.value)}>
                <option value="">{t("systemMail.off")}</option>
                {mailChannels.map((item) => <option key={item.id} value={item.id}>{item.name || item.from || item.id}</option>)}
                {channelId && !mailChannels.some((item) => item.id === channelId) && <option value={channelId}>{channelId}</option>}
              </Select>
            </Field>
            <Button disabled={busy !== ""} onClick={() => void run("save")}>{busy === "save" && <Loader2 className="h-4 w-4 animate-spin" />}{t("systemMail.save")}</Button>
          </div>
          <div className="flex flex-wrap items-end gap-3">
            <Field className="min-w-[220px]" label={t("systemMail.testTo")} hint={t("systemMail.testHint")}>
              <Input type="email" maxLength={254} value={to} onChange={(event) => setTo(event.target.value)} />
            </Field>
            <Button variant="outline" disabled={busy !== "" || !channelId} onClick={() => void run("test")}>{busy === "test" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-4 w-4" />}{t("systemMail.test")}</Button>
          </div>
        </>
      )}
      {message && <p role="status" className={`text-sm ${message.ok ? "text-success" : "text-destructive"}`}>{message.text}</p>}
    </section>
  );
}
