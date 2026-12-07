import { useState } from "react";
import { CalendarRange, Eye, Loader2, Send } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { Checkbox } from "@/components/ui/checkbox";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/aiops-weekly";

/* The weekly report: the last seven days of alerts, security, backups,
   certificates, capacity and failed tasks, pushed on a chosen weekday. */

export type WeeklySettings = { enabled: boolean; weekday: number; hour: number; channels: string[] };
type Channel = { id: string; name: string };

export const DEFAULT_WEEKLY: WeeklySettings = { enabled: false, weekday: 1, hour: 9, channels: [] };

const hours = Array.from({ length: 24 }, (_, hour) => hour);

export function WeeklyReportCard({ value, channels, onChange }: { value: WeeklySettings; channels: Channel[]; onChange: (next: WeeklySettings) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [preview, setPreview] = useState<{ title: string; text: string } | null>(null);
  const [busy, setBusy] = useState<"" | "preview" | "send">("");
  const days = [t("aiopsWeekly.sunday"), t("aiopsWeekly.monday"), t("aiopsWeekly.tuesday"), t("aiopsWeekly.wednesday"), t("aiopsWeekly.thursday"), t("aiopsWeekly.friday"), t("aiopsWeekly.saturday")];
  const field = "h-9 rounded-md border bg-background px-2 text-sm";
  const run = async (kind: "preview" | "send") => {
    setBusy(kind);
    try {
      const response = kind === "preview"
        ? await v8Api.call<{ title: string; text: string }>("GET", "/api/v8/aiops/weekly")
        : await v8Api.call<{ title: string; text: string; sent?: number }>("POST", "/api/v8/aiops/weekly/send");
      setPreview({ title: response.title, text: response.text });
      if (kind === "send") {
        const sent = (response as { sent?: number }).sent || 0;
        toast(sent ? t("aiopsWeekly.sent") : t("aiopsWeekly.noChannelToSend"), sent ? t("aiopsWeekly.theReportWentTo", { n: sent }) : t("aiopsWeekly.addAChannelUnder"));
      }
    } catch (error) {
      toast(t("aiopsWeekly.failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><CalendarRange className="h-4 w-4 text-primary" />{t("aiopsWeekly.weeklyReport")}</CardTitle>
        <CardDescription>{t("aiopsWeekly.onceAWeekThe")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <label className="flex flex-wrap items-center gap-2 text-sm">
          <Checkbox checked={value.enabled} onChange={(event) => onChange({ ...value, enabled: event.target.checked })} />{t("aiopsWeekly.every")}
          <Select className={`w-auto ${field}`} value={value.weekday} disabled={!value.enabled} aria-label={t("aiopsWeekly.day")} onChange={(event) => onChange({ ...value, weekday: Number(event.target.value) })}>{days.map((day, index) => <option key={index} value={index}>{day}</option>)}</Select>
          <Select className={`w-auto ${field}`} value={value.hour} disabled={!value.enabled} aria-label={t("aiopsWeekly.time")} onChange={(event) => onChange({ ...value, hour: Number(event.target.value) })}>{hours.map((hour) => <option key={hour} value={hour}>{String(hour).padStart(2, "0")}:00</option>)}</Select>
          {t("aiopsWeekly.sendTheWeeklyReport")}
        </label>
        <div className="space-y-1.5">
          <p className="text-xs text-muted-foreground">{t("aiopsWeekly.sendToNonePicked")}</p>
          <div className="flex flex-wrap gap-2">
            {channels.map((channel) => (
              <label key={channel.id} className="flex items-center gap-1.5 rounded-md border px-2 py-1 text-sm"><Checkbox checked={value.channels.includes(channel.id)} onChange={(event) => onChange({ ...value, channels: event.target.checked ? [...value.channels, channel.id] : value.channels.filter((id) => id !== channel.id) })} />{channel.name}</label>
            ))}
            {!channels.length && <p className="text-sm text-muted-foreground">{t("aiopsWeekly.noChannelsYetAdd")}</p>}
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void run("preview")}>{busy === "preview" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Eye className="h-4 w-4" />}{t("aiopsWeekly.previewThisWeek")}</Button>
          <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void run("send")}>{busy === "send" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-4 w-4" />}{t("aiopsWeekly.sendOneNow")}</Button>
        </div>
        {preview && (
          <div className="rounded-lg border bg-muted/30 p-3">
            <p className="text-sm font-medium">{preview.title}</p>
            <pre className="mt-2 max-h-80 overflow-auto whitespace-pre-wrap font-sans text-xs leading-relaxed text-muted-foreground">{preview.text}</pre>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
