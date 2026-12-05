// Turn push on or off for the device this page is open on (plan P-12).
import "@/i18n/pages/web-push";
import { useEffect, useState } from "react";
import { BellRing, Loader2, Send, ShieldCheck, Smartphone } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { text } from "@/pages/system/shared";
import { currentSubscription, deviceLabel, insecureRegistration, pushApi, pushSupport, subscribe, untrustedPanel, type PushSupport } from "@/pages/system/web-push";
import { httpsApi } from "@/pages/system/panel-https";
import { appPath } from "@/app/routes";
import { openAppPath } from "@/lib/app-navigate";

export function WebPushCard({ onChanged }: { onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [support, setSupport] = useState<PushSupport>(() => pushSupport());
  const [endpoint, setEndpoint] = useState("");
  const [busy, setBusy] = useState("");

  // A self-signed panel certificate makes the browser refuse the push worker:
  // say so before the button is pressed, with the way to a trusted one.
  useEffect(() => {
    if (support !== "ok") return;
    httpsApi.get().then((value) => { if (untrustedPanel(value.https?.certificate, window.location.hostname)) setSupport("insecure"); }).catch(() => undefined);
  }, [support]);

  useEffect(() => {
    if (support !== "ok") return;
    currentSubscription().then((subscription) => setEndpoint(subscription?.endpoint || "")).catch(() => setEndpoint(""));
  }, [support]);

  async function enable() {
    setBusy("enable");
    try {
      const permission = await Notification.requestPermission();
      if (permission !== "granted") {
        toast(t("webPush.failed"), t("webPush.denied"));
        return;
      }
      const name = t("webPush.deviceName", { browser: deviceLabel(navigator.userAgent), date: new Date().toLocaleDateString() });
      const { subscription } = await subscribe(name);
      setEndpoint(subscription.endpoint);
      toast(t("webPush.enabled"), t("webPush.enabledDetail"));
      onChanged();
    } catch (error) {
      if (insecureRegistration(error)) setSupport("insecure");
      toast(t("webPush.failed"), insecureRegistration(error) ? t("webPush.insecure") : text(error));
    } finally {
      setBusy("");
    }
  }

  async function disable() {
    setBusy("disable");
    try {
      const subscription = await currentSubscription();
      if (subscription) {
        await pushApi.remove(subscription.endpoint);
        await subscription.unsubscribe();
      }
      setEndpoint("");
      toast(t("webPush.disabled"));
      onChanged();
    } catch (error) {
      toast(t("webPush.failed"), text(error));
    } finally {
      setBusy("");
    }
  }

  async function test() {
    setBusy("test");
    try {
      // Registering again refreshes the keys and returns the channel to test.
      const { channelId } = await subscribe(t("webPush.deviceName", { browser: deviceLabel(navigator.userAgent), date: new Date().toLocaleDateString() }));
      await pushApi.test(channelId);
      toast(t("webPush.testSent"));
    } catch (error) {
      toast(t("webPush.failed"), text(error));
    } finally {
      setBusy("");
      onChanged();
    }
  }

  return (
    <div className="space-y-2 rounded-md border p-3" data-testid="web-push-card">
      <div className="flex flex-wrap items-center gap-2">
        <Smartphone className="h-4 w-4 text-primary" />
        <span className="font-medium">{t("webPush.title")}</span>
        {support === "ok" && <Badge variant={endpoint ? "success" : "secondary"}>{endpoint ? t("webPush.on") : t("webPush.off")}</Badge>}
      </div>
      <p className="text-sm text-muted-foreground">{t("webPush.intro")}</p>
      {support === "insecure" && (
        <div className="space-y-2">
          <p className="text-sm text-warning">{t("webPush.insecure")}</p>
          <Button size="sm" variant="outline" onClick={() => openAppPath(appPath("/settings/system"))}><ShieldCheck className="h-3.5 w-3.5" />{t("webPush.fixCertificate")}</Button>
        </div>
      )}
      {support === "unsupported" && <p className="text-sm text-warning">{t("webPush.unsupported")}</p>}
      {support === "ok" && (
        <div className="flex flex-wrap gap-2">
          {endpoint ? (
            <>
              <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => void test()}>{busy === "test" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5" />}{t("webPush.test")}</Button>
              <Button size="sm" variant="ghost" disabled={busy !== ""} onClick={() => void disable()}>{busy === "disable" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t("webPush.disable")}</Button>
            </>
          ) : (
            <Button size="sm" disabled={busy !== ""} onClick={() => void enable()}>{busy === "enable" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <BellRing className="h-3.5 w-3.5" />}{t("webPush.enable")}</Button>
          )}
        </div>
      )}
    </div>
  );
}
