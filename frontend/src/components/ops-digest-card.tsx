import { useEffect, useState } from "react";
import { CalendarClock, Loader2, Send } from "lucide-react";
import "@/i18n/pages/ops-digest";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Select } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";

type DigestSettings = {
  enabled: boolean;
  schedule: "daily" | "weekly";
  hour: number;
  weekday: number;
  channelIds: string[];
  lastSentAt?: string;
  lastError?: string;
};

type DigestSnapshot = {
  generatedAt: string;
  expiringHosts: Array<{ hostId: string; name: string; daysLeft: number; dueDate: string }>;
  expiringCerts: Array<{ domain: string; daysLeft: number; notAfter: string }>;
  firingAlerts: number;
  failedTasks24h: number;
  failedDrills: number;
  title: string;
  markdown: string;
};

type DigestResponse = {
  success: boolean;
  settings: DigestSettings;
  snapshot?: DigestSnapshot;
  message?: string;
};

export function OpsDigestCard() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [sending, setSending] = useState(false);
  const [settings, setSettings] = useState<DigestSettings>({
    enabled: false,
    schedule: "daily",
    hour: 9,
    weekday: 1,
    channelIds: [],
  });
  const [snapshot, setSnapshot] = useState<DigestSnapshot | null>(null);

  useEffect(() => {
    let active = true;
    v8Api
      .call<DigestResponse>("GET", "/api/v8/notifications/digest")
      .then((res) => {
        if (!active || !res?.settings) return;
        setSettings(res.settings);
        setSnapshot(res.snapshot ?? null);
      })
      .catch(() => undefined)
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, []);

  async function save() {
    setSaving(true);
    try {
      const res = await v8Api.call<DigestResponse>("PUT", "/api/v8/notifications/digest", settings);
      if (res.settings) setSettings(res.settings);
      if (res.snapshot) setSnapshot(res.snapshot);
      toast(t("opsDigest.saved"));
    } catch (error) {
      toast(t("opsDigest.title"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function sendNow() {
    setSending(true);
    try {
      const res = await v8Api.call<DigestResponse>("POST", "/api/v8/notifications/digest/send", {});
      if (res.settings) setSettings(res.settings);
      if (res.snapshot) setSnapshot(res.snapshot);
      toast(t("opsDigest.sent"));
    } catch (error) {
      toast(t("opsDigest.title"), errorMessage(error, t));
    } finally {
      setSending(false);
    }
  }

  if (loading) return null;

  const weekdays = [
    t("opsDigest.sun"),
    t("opsDigest.mon"),
    t("opsDigest.tue"),
    t("opsDigest.wed"),
    t("opsDigest.thu"),
    t("opsDigest.fri"),
    t("opsDigest.sat"),
  ];

  return (
    <Card>
      <CardHeader className="pb-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="space-y-1">
            <CardTitle className="flex items-center gap-2 text-base">
              <CalendarClock className="h-4 w-4 text-primary" />
              {t("opsDigest.title")}
            </CardTitle>
            <CardDescription>{t("opsDigest.description")}</CardDescription>
          </div>
          <label className="flex items-center gap-2 text-xs font-medium">
            <Switch
              checked={settings.enabled}
              onCheckedChange={(checked) => setSettings((cur) => ({ ...cur, enabled: checked }))}
            />
            {t("opsDigest.enabled")}
          </label>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-end gap-3">
          <div className="space-y-1">
            <p className="text-xs text-muted-foreground">{t("opsDigest.schedule")}</p>
            <Select
              value={settings.schedule}
              onChange={(e) => setSettings((cur) => ({ ...cur, schedule: e.target.value === "weekly" ? "weekly" : "daily" }))}
              className="h-9 w-28 text-xs"
            >
              <option value="daily">{t("opsDigest.daily")}</option>
              <option value="weekly">{t("opsDigest.weekly")}</option>
            </Select>
          </div>
          {settings.schedule === "weekly" && (
            <div className="space-y-1">
              <p className="text-xs text-muted-foreground">{t("opsDigest.weekday")}</p>
              <Select
                value={String(settings.weekday)}
                onChange={(e) => setSettings((cur) => ({ ...cur, weekday: Number(e.target.value) }))}
                className="h-9 w-24 text-xs"
              >
                {weekdays.map((label, idx) => (
                  <option key={idx} value={String(idx)}>
                    {label}
                  </option>
                ))}
              </Select>
            </div>
          )}
          <div className="space-y-1">
            <p className="text-xs text-muted-foreground">{t("opsDigest.hour")}</p>
            <Select
              value={String(settings.hour)}
              onChange={(e) => setSettings((cur) => ({ ...cur, hour: Number(e.target.value) }))}
              className="h-9 w-24 text-xs"
            >
              {Array.from({ length: 24 }, (_, h) => (
                <option key={h} value={String(h)}>
                  {String(h).padStart(2, "0")}:00
                </option>
              ))}
            </Select>
          </div>
          <div className="flex items-center gap-2">
            <Button type="button" size="sm" onClick={() => void save()} disabled={saving}>
              {saving && <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" />}
              {t("opsDigest.save")}
            </Button>
            <Button type="button" size="sm" variant="outline" onClick={() => void sendNow()} disabled={sending}>
              {sending ? <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" /> : <Send className="mr-1.5 h-3.5 w-3.5" />}
              {t("opsDigest.sendNow")}
            </Button>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span>
            {t("opsDigest.lastSent")}: {settings.lastSentAt ? formatTimestamp(settings.lastSentAt) : t("opsDigest.never")}
          </span>
          {settings.lastError && <Badge variant="danger">{settings.lastError}</Badge>}
        </div>

        {snapshot && (
          <div className="rounded-lg border bg-muted/30 p-3 space-y-2">
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <span className="font-medium">{t("opsDigest.preview")}</span>
              <Badge variant={snapshot.firingAlerts > 0 ? "danger" : "secondary"}>
                {t("opsDigest.firingAlerts")}: {snapshot.firingAlerts}
              </Badge>
              <Badge variant={snapshot.failedTasks24h > 0 ? "warning" : "secondary"}>
                {t("opsDigest.failedTasks")}: {snapshot.failedTasks24h}
              </Badge>
              <Badge variant={snapshot.expiringHosts.length > 0 ? "warning" : "secondary"}>
                {t("opsDigest.expiringHosts")}: {snapshot.expiringHosts.length}
              </Badge>
              <Badge variant={snapshot.expiringCerts.length > 0 ? "warning" : "secondary"}>
                {t("opsDigest.expiringCerts")}: {snapshot.expiringCerts.length}
              </Badge>
              <Badge variant={snapshot.failedDrills > 0 ? "danger" : "secondary"}>
                {t("opsDigest.failedDrills")}: {snapshot.failedDrills}
              </Badge>
            </div>
            <pre className="max-h-36 overflow-auto whitespace-pre-wrap rounded bg-background p-2 font-mono text-xs text-muted-foreground">
              {snapshot.markdown}
            </pre>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
