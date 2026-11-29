// A host's name, time zone and time synchronisation, for administrators.
import { ErrorNotice } from "@/components/error-notice";
import "@/i18n/pages/host-clock";
import { useEffect, useMemo, useState } from "react";
import { Clock3 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-message-lookup";
import { useConfirm } from "@/components/confirm-dialog";
import { Field } from "@/components/ui/field";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";

export type HostClockState = {
  hostname: string;
  timezone: string;
  localTime: string;
  epoch: number;
  ntp: boolean;
  synced: boolean;
  service: string;
  active: boolean;
  servers: string[];
  offset?: string;
  timezones: string[];
};

/** Seconds the host's clock is ahead of this computer's (negative: behind), when it is off by more than 2 s. */
export function clockSkew(epoch: number, readAt: number) {
  if (!epoch || !readAt) return 0;
  const skew = Math.round(epoch - readAt / 1000);
  return Math.abs(skew) > 2 ? skew : 0;
}

export function parseServers(text: string) {
  return text.split(/[\s,，]+/).map((item) => item.trim()).filter(Boolean);
}

export function HostClockCard({ hostId }: { hostId: string }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [readAt, setReadAt] = useState(0);
  const query = useV8Query<HostClockState>(
    (signal) => v8Api.call<{ clock: HostClockState }>("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/clock`, undefined, { signal }).then((response) => {
      setReadAt(Date.now());
      return response.clock;
    }),
    [hostId],
    { passSignal: true, enabled: Boolean(hostId) },
  );
  const clock = query.data;
  const [hostname, setHostname] = useState("");
  const [zone, setZone] = useState("");
  const [servers, setServers] = useState("");
  const [busy, setBusy] = useState("");
  useEffect(() => {
    if (!clock) return;
    setHostname(clock.hostname);
    setZone(clock.timezone);
    setServers(clock.servers.join("\n"));
  }, [clock]);
  const zones = useMemo(() => {
    const list = clock?.timezones.length ? clock.timezones : ["UTC", "Asia/Shanghai"];
    return clock?.timezone && !list.includes(clock.timezone) ? [clock.timezone, ...list] : list;
  }, [clock]);
  const say = (message: string) => (language === "en-US" ? englishServerMessage(message) || message : message);
  const change = async (key: string, method: string, path: string, body?: unknown) => {
    setBusy(key);
    try {
      const response = await v8Api.call<{ result: { message: string } }>(method, `/api/v8/hosts/${encodeURIComponent(hostId)}/clock${path}`, body ?? {});
      toast(say(response.result.message));
      query.reload();
    } catch (failure) {
      toast(errorMessage(failure, t));
    } finally {
      setBusy("");
    }
  };
  const skew = clock ? clockSkew(clock.epoch, readAt) : 0;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Clock3 className="h-4 w-4" />{t("hostClock.title")}</CardTitle>
        <CardDescription>{t("hostClock.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        {!clock && !query.error && <p className="text-sm text-muted-foreground">{t("hostClock.loading")}</p>}
        {query.error && <ErrorNotice error={query.error} onRetry={query.reload} compact />}
        {clock && (
          <>
            <div className="grid gap-4 md:grid-cols-2">
              <form
                className="flex flex-wrap items-end gap-2"
                onSubmit={async (event) => {
                  event.preventDefault();
                  const name = hostname.trim();
                  if (await confirm(t("hostClock.hostnameConfirm", { name }), { confirmLabel: t("hostClock.saveHostname") })) await change("hostname", "PUT", "/hostname", { hostname: name });
                }}
              >
                <Field label={t("hostClock.hostname")} hint={t("hostClock.hostnameHint")} className="w-full max-w-sm">
                  <Input value={hostname} maxLength={253} onChange={(event) => setHostname(event.target.value)} />
                </Field>
                <Button type="submit" variant="outline" loading={busy === "hostname"} disabled={!hostname.trim() || hostname.trim() === clock.hostname}>{t("hostClock.saveHostname")}</Button>
              </form>
              <form
                className="flex flex-wrap items-end gap-2"
                onSubmit={async (event) => {
                  event.preventDefault();
                  if (await confirm(t("hostClock.timezoneConfirm", { zone }), { confirmLabel: t("hostClock.saveTimezone") })) await change("timezone", "PUT", "/timezone", { timezone: zone });
                }}
              >
                <Field label={t("hostClock.timezone")} hint={t("hostClock.timezoneHint", { time: clock.localTime })} className="w-full max-w-sm">
                  <Select value={zone} onChange={(event) => setZone(event.target.value)}>
                    {zones.map((item) => <option key={item} value={item}>{item}</option>)}
                  </Select>
                </Field>
                <Button type="submit" variant="outline" loading={busy === "timezone"} disabled={!zone || zone === clock.timezone}>{t("hostClock.saveTimezone")}</Button>
              </form>
            </div>
            <div className="space-y-3 rounded-lg border p-4">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-medium">{t("hostClock.ntp")}</span>
                <Badge variant={clock.ntp ? "success" : "warning"}>{clock.ntp ? t("hostClock.ntpOn") : t("hostClock.ntpOff")}</Badge>
                {clock.ntp && <Badge variant={clock.synced ? "outline" : "warning"}>{clock.synced ? t("hostClock.synced") : t("hostClock.notSynced")}</Badge>}
                <span className="text-xs text-muted-foreground">{clock.service === "none" ? t("hostClock.noService") : t("hostClock.service", { name: clock.service })}</span>
                {clock.offset && <span className="text-xs text-muted-foreground">{t("hostClock.offset", { value: clock.offset })}</span>}
              </div>
              {skew !== 0 && <p role="status" className="text-xs text-warning">{skew > 0 ? t("hostClock.skewAhead", { seconds: skew }) : t("hostClock.skewBehind", { seconds: -skew })}</p>}
              <Field label={t("hostClock.servers")} hint={t("hostClock.serversHint")} className="max-w-md">
                <Textarea rows={3} value={servers} onChange={(event) => setServers(event.target.value)} placeholder="ntp.aliyun.com" />
              </Field>
              <div className="flex flex-wrap gap-2">
                <Button variant="outline" loading={busy === "ntp"} onClick={() => void change("ntp", "PUT", "/ntp", { enabled: true, servers: parseServers(servers) })}>{t("hostClock.saveNtp")}</Button>
                {clock.ntp && <Button variant="ghost" loading={busy === "sync"} onClick={() => void change("sync", "POST", "/sync")}>{t("hostClock.syncNow")}</Button>}
                {clock.ntp && (
                  <Button
                    variant="ghost"
                    loading={busy === "off"}
                    onClick={async () => {
                      if (await confirm(t("hostClock.disableConfirm"), { confirmLabel: t("hostClock.disableNtp") })) await change("off", "PUT", "/ntp", { enabled: false });
                    }}
                  >
                    {t("hostClock.disableNtp")}
                  </Button>
                )}
              </div>
            </div>
          </>
        )}
        {confirmDialog}
      </CardContent>
    </Card>
  );
}
