import { useEffect, useState } from "react";
import { Check, Copy, Download, ExternalLink, MonitorDown, Package, ShieldCheck } from "lucide-react";
import "@/i18n/pages/install-client";
import { useI18n } from "@/i18n";
import { OFFLINE_PACKAGE_PATH, useOfflinePackage } from "@/lib/desktop-offline";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";

type DesktopUpdateMeta = {
  version?: string;
  size?: number;
};

const WEBVIEW2_BOOTSTRAPPER_URL = "https://go.microsoft.com/fwlink/p/?LinkId=2124703";
const SILENT_INSTALL_CMD = 'ServerPanel.exe --install --dir="D:\\ServerPanel" --autostart';

function formatBytesMB(bytes?: number) {
  if (!bytes || bytes <= 0) return "";
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function InstallClientDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useI18n();
  const [meta, setMeta] = useState<DesktopUpdateMeta | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const [copied, setCopied] = useState(false);
  const offline = useOfflinePackage(open);

  useEffect(() => {
    if (!open) return;
    let active = true;
    fetch("/desktop/update.json", { credentials: "same-origin" })
      .then((res) => (res.ok ? res.json() : null))
      .then((data: DesktopUpdateMeta | null) => {
        if (!active) return;
        if (data && typeof data === "object") {
          setMeta(data);
          setUnavailable(false);
        } else {
          setMeta(null);
          setUnavailable(true);
        }
      })
      .catch(() => {
        if (active) setUnavailable(true);
      });
    return () => {
      active = false;
    };
  }, [open]);

  function copyCommand() {
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(SILENT_INSTALL_CMD).then(() => {
        setCopied(true);
        window.setTimeout(() => setCopied(false), 1800);
      });
    }
  }

  const deepLink = typeof window !== "undefined" ? `serverpanel://open?panel=${encodeURIComponent(window.location.origin)}` : "serverpanel://";

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <MonitorDown className="h-5 w-5 text-primary" />
            {t("installClient.title")}
          </DialogTitle>
          <DialogDescription>{t("installClient.description")}</DialogDescription>
        </DialogHeader>

        <div className="space-y-3 pt-1">
          {unavailable && (
            <p className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
              {t("installClient.unavailable")}
            </p>
          )}

          <div className="rounded-lg border bg-card p-3.5">
            <div className="flex items-start justify-between gap-3">
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <p className="text-sm font-medium">{t("installClient.primaryTitle")}</p>
                  {meta?.version && (
                    <Badge variant="secondary" className="font-mono text-xs">
                      {t("installClient.versionLabel")} {meta.version}
                    </Badge>
                  )}
                  {meta?.size ? (
                    <Badge variant="outline" className="font-mono text-xs">
                      {formatBytesMB(meta.size)}
                    </Badge>
                  ) : null}
                </div>
                <p className="text-xs text-muted-foreground">{t("installClient.primarySubtitle")}</p>
              </div>
            </div>
            <div className="mt-3 flex flex-wrap gap-2">
              <a
                href="/desktop/ServerPanel.exe"
                className="inline-flex h-9 items-center gap-1.5 rounded-md bg-primary px-3.5 text-sm font-medium text-primary-foreground transition-opacity hover:opacity-90"
              >
                <Download className="h-4 w-4" />
                {t("installClient.downloadExe")}
              </a>
{offline && (
              <a
                href={OFFLINE_PACKAGE_PATH}
                className="inline-flex h-9 items-center gap-1.5 rounded-md border bg-background px-3 text-xs font-medium text-foreground hover:bg-accent"
              >
                <Package className="h-3.5 w-3.5" />
                {t("installClient.downloadOffline")}
              </a>
              )}
            </div>
          </div>

          <div className="rounded-lg border bg-muted/30 p-3">
            <div className="flex items-center gap-1.5 text-xs font-medium">
              <ShieldCheck className="h-4 w-4 text-primary" />
              {t("installClient.webviewTitle")}
            </div>
            <p className="mt-1 text-xs text-muted-foreground">{t("installClient.webviewDesc")}</p>
            <div className="mt-2">
              <a
                href={WEBVIEW2_BOOTSTRAPPER_URL}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 text-xs font-medium text-primary hover:underline"
              >
                {t("installClient.downloadWebview")}
                <ExternalLink className="h-3.5 w-3.5" />
              </a>
            </div>
          </div>

          <div className="rounded-lg border bg-background p-3 space-y-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs text-muted-foreground">{t("installClient.alreadyInstalled")}</span>
              <a
                href={deepLink}
                className="inline-flex h-7 items-center gap-1 rounded-md border px-2.5 text-xs font-medium hover:bg-accent"
              >
                <ExternalLink className="h-3.5 w-3.5" />
                {t("installClient.openInClient")}
              </a>
            </div>
            <div className="space-y-1">
              <p className="text-xs text-muted-foreground">{t("installClient.silentHint")}</p>
              <div className="flex items-center gap-1.5">
                <code className="min-w-0 flex-1 overflow-x-auto rounded border bg-muted/50 px-2 py-1 font-mono text-xs">
                  {SILENT_INSTALL_CMD}
                </code>
                <Button type="button" size="sm" variant="outline" className="h-7 shrink-0 px-2" onClick={copyCommand}>
                  {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                  <span className="ml-1 text-xs">{copied ? t("installClient.copied") : t("installClient.copy")}</span>
                </Button>
              </div>
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
