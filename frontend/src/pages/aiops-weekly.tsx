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

/* The weekly report: the last seven days of alerts, security, backups,
   certificates, capacity and failed tasks, pushed on a chosen weekday. */

export type WeeklySettings = { enabled: boolean; weekday: number; hour: number; channels: string[] };
type Channel = { id: string; name: string };

export const DEFAULT_WEEKLY: WeeklySettings = { enabled: false, weekday: 1, hour: 9, channels: [] };

const hours = Array.from({ length: 24 }, (_, hour) => hour);

export function WeeklyReportCard({ value, channels, onChange }: { value: WeeklySettings; channels: Channel[]; onChange: (next: WeeklySettings) => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [preview, setPreview] = useState<{ title: string; text: string } | null>(null);
  const [busy, setBusy] = useState<"" | "preview" | "send">("");
  const days = [tx("周日", "Sunday"), tx("周一", "Monday"), tx("周二", "Tuesday"), tx("周三", "Wednesday"), tx("周四", "Thursday"), tx("周五", "Friday"), tx("周六", "Saturday")];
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
        toast(sent ? tx("已推送", "Sent") : tx("没有可用的通知渠道", "No channel to send to"), sent ? tx("周报已发到 {n} 个渠道", "The report went to {n} channels", { n: sent }) : tx("在「系统设置 → 通知」里添加渠道并订阅 AI 消息", "Add a channel under Settings → Notifications and subscribe it to AI messages"));
      }
    } catch (error) {
      toast(tx("操作失败", "Failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><CalendarRange className="h-4 w-4 text-primary" />{tx("每周报告", "Weekly report")}</CardTitle>
        <CardDescription>{tx("每周固定时间推送过去 7 天的汇总：告警数量与最吵的主机、安全评分、备份是否按计划完成、30 天内到期的证书、容量与磁盘、失败的任务。", "Once a week, the last 7 days: alerts and the noisiest hosts, the security score, whether backups kept to schedule, certificates expiring within 30 days, capacity and disks, failed tasks.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <label className="flex flex-wrap items-center gap-2 text-sm">
          <Checkbox checked={value.enabled} onChange={(event) => onChange({ ...value, enabled: event.target.checked })} />{tx("每", "Every")}
          <Select className={`w-auto ${field}`} value={value.weekday} disabled={!value.enabled} aria-label={tx("星期", "Day")} onChange={(event) => onChange({ ...value, weekday: Number(event.target.value) })}>{days.map((day, index) => <option key={index} value={index}>{day}</option>)}</Select>
          <Select className={`w-auto ${field}`} value={value.hour} disabled={!value.enabled} aria-label={tx("时间", "Time")} onChange={(event) => onChange({ ...value, hour: Number(event.target.value) })}>{hours.map((hour) => <option key={hour} value={hour}>{String(hour).padStart(2, "0")}:00</option>)}</Select>
          {tx("推送周报", "send the weekly report")}
        </label>
        <div className="space-y-1.5">
          <p className="text-xs text-muted-foreground">{tx("推送到（不选则用每日简报的渠道）", "Send to (none picked: the daily brief's channels)")}</p>
          <div className="flex flex-wrap gap-2">
            {channels.map((channel) => (
              <label key={channel.id} className="flex items-center gap-1.5 rounded-md border px-2 py-1 text-sm"><Checkbox checked={value.channels.includes(channel.id)} onChange={(event) => onChange({ ...value, channels: event.target.checked ? [...value.channels, channel.id] : value.channels.filter((id) => id !== channel.id) })} />{channel.name}</label>
            ))}
            {!channels.length && <p className="text-sm text-muted-foreground">{tx("还没有通知渠道，在「系统设置 → 通知」里添加。", "No channels yet; add one under Settings → Notifications.")}</p>}
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void run("preview")}>{busy === "preview" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Eye className="h-4 w-4" />}{tx("预览本周报告", "Preview this week")}</Button>
          <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void run("send")}>{busy === "send" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-4 w-4" />}{tx("立即推送一次", "Send one now")}</Button>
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
