import { BellOff } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import type { Channel } from "./system-settings";
import "@/i18n/pages/notify-health";

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

/** What is wrong with the notification channels, or nothing: an enabled
 * channel whose last delivery failed, no working channel at all, or no
 * backup channel behind a failing one (delivery plan 2.5). */
export function notifyProblems(channels: Channel[], tx: Tx): string[] {
  const enabled = channels.filter((item) => item.enabled);
  if (!enabled.length) return [];
  const failing = enabled.filter((item) => item.lastStatus === "failed");
  const problems = failing.map((item) => (item.failStreak || 0) > 1
    ? tx("「{name}」连续 {n} 次发送失败：{error}", "{name} failed {n} times in a row: {error}", { name: item.name || item.type, n: item.failStreak || 0, error: item.lastError || "—" })
    : tx("「{name}」最近一次发送失败：{error}", "{name} failed its last send: {error}", { name: item.name || item.type, error: item.lastError || "—" }));
  if (failing.length && !enabled.some((item) => item.lastStatus === "success")) problems.unshift(tx("没有一个渠道最近发送成功，告警可能没人收到。", "No channel delivered recently; alerts may reach no one."));
  else if (failing.length && !enabled.some((item) => item.fallback && item.lastStatus !== "failed")) problems.push(tx("没有可用的备用渠道，失败的消息不会转发。", "There is no working backup channel, so failed messages are not passed on."));
  return problems;
}

/** A banner for administrators while a notification channel is failing. It
 * shows nothing to anyone who cannot read the channels. */
export function NotifyHealthBanner({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t, tx } = useI18n();
  const channels = useV8Query((signal) => v8Api.call<{ channels: Channel[] }>("GET", "/api/v8/notifications/channels", undefined, { signal }), [], { passSignal: true, dedupKey: "notification-channels" });
  const problems = channels.data ? notifyProblems(channels.data.channels || [], tx) : [];
  if (!problems.length) return null;
  return (
    <div role="alert" className="flex flex-wrap items-start gap-3 rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm">
      <BellOff className="mt-0.5 h-4 w-4 shrink-0 text-destructive" />
      <div className="min-w-0 flex-1 space-y-0.5">
        <p className="font-medium text-destructive">{t("notifyHealth.notificationsAreFailing")}</p>
        {problems.slice(0, 4).map((problem) => <p key={problem} className="break-words text-muted-foreground">{problem}</p>)}
      </div>
      <Button size="sm" variant="outline" onClick={() => onNavigate("/settings/notifications")}>{t("notifyHealth.checkChannels")}</Button>
    </div>
  );
}
