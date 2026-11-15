// A Linux Agent host without a graphical session: the page only named the
// reason. It now walks through installing Xfce + xrdp, creating an account
// and connecting over RDP (r391 optimisation 12).
import "@/i18n/pages/linux-desktop-guide";
import { useCallback, useEffect, useState } from "react";
import { CheckCircle2, Loader2, MonitorDown } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { usePolling } from "@/hooks/use-polling";
import { useI18n } from "@/i18n";

type Desktop = { session: string; xrdp: boolean; install?: "running" | "done" | "failed" | ""; installTail?: string; fullDesktop: boolean; installAvailable: boolean };

export type GuideStage = "install" | "installing" | "done" | "failed";

/** Where the host is on the way to a desktop. */
export function guideStage(desktop: Desktop | undefined): GuideStage {
  if (desktop?.install === "running") return "installing";
  if (desktop?.install === "failed") return "failed";
  if (desktop?.install === "done" && desktop.xrdp && desktop.fullDesktop) return "done";
  return "install";
}

export function LinuxDesktopGuide({ hostId, onReady }: { hostId: string; onReady: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [desktop, setDesktop] = useState<Desktop | undefined>();
  const [error, setError] = useState("");
  const [starting, setStarting] = useState(false);
  const load = useCallback(async () => {
    try {
      const response = await v8Api.call<{ overview: { platform: string; desktop?: Desktop } }>("POST", "/api/v8/desktop/accounts", { hostId });
      setDesktop(response.overview.desktop);
      setError("");
    } catch (value) {
      setError(errorMessage(value, t));
    }
  }, [hostId, t]);
  useEffect(() => { setDesktop(undefined); void load(); }, [load]);
  const stage = guideStage(desktop);
  usePolling(load, stage === "installing", 8000);
  // The Agent reconnects after the install; the page status follows it.
  usePolling(onReady, stage === "done", 8000);
  const install = async () => {
    if (!await confirm(t("linuxDesktopGuide.installAsk"), { title: t("linuxDesktopGuide.installTitle"), confirmLabel: t("linuxDesktopGuide.install") })) return;
    setStarting(true);
    try {
      await v8Api.call("POST", "/api/v8/desktop/desktop-install", { hostId });
      toast(t("linuxDesktopGuide.started"));
      await load();
    } catch (value) {
      toast(t("linuxDesktopGuide.installTitle"), errorMessage(value, t));
    } finally { setStarting(false); }
  };
  return (
    <div className="space-y-2 rounded-lg border border-primary/30 bg-primary/5 p-3 text-xs" data-ai-avoid-ai>
      {confirmDialog}
      <p className="flex items-center gap-2 text-sm font-medium"><MonitorDown className="h-4 w-4 text-primary" />{t("linuxDesktopGuide.title")}</p>
      <p className="text-muted-foreground">{t("linuxDesktopGuide.body")}</p>
      <ol className="list-decimal space-y-0.5 pl-5">
        <li>{t("linuxDesktopGuide.step1")}{desktop?.fullDesktop && !desktop.xrdp ? ` · ${t("linuxDesktopGuide.xrdpOnly")}` : ""}</li>
        <li>{t("linuxDesktopGuide.step2")}</li>
        <li>{t("linuxDesktopGuide.step3")}</li>
      </ol>
      {error ? <p className="text-destructive" role="alert">{error}</p> : null}
      {stage === "installing" ? <p className="flex items-center gap-2"><Loader2 className="h-3.5 w-3.5 animate-spin" />{t("linuxDesktopGuide.installing")}<span className="truncate font-mono text-muted-foreground">{desktop?.installTail}</span></p>
        : stage === "done" ? <p className="flex items-center gap-2 text-success"><CheckCircle2 className="h-3.5 w-3.5" />{t("linuxDesktopGuide.done")}</p>
          : <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" disabled={starting || !desktop} onClick={() => void install()}>{starting && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{stage === "failed" ? t("linuxDesktopGuide.retry") : t("linuxDesktopGuide.install")}</Button>
            {stage === "failed" ? <span className="text-destructive">{t("linuxDesktopGuide.failed", { line: desktop?.installTail || "—" })}</span> : null}
          </div>}
    </div>
  );
}
