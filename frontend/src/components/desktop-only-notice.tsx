// What the address of a page only the Windows client has (the code editor,
// lib/panel-modules DESKTOP_ONLY_ROUTES) shows in a browser or on a phone.
import { lazy, Suspense, useState } from "react";
import { MonitorDown } from "lucide-react";
import { useI18n } from "@/i18n";
import "@/i18n/pages/panel-modules";
import { Button } from "@/components/ui/button";

const InstallClientDialog = lazy(() => import("@/components/install-client-dialog").then((module) => ({ default: module.InstallClientDialog })));

export function DesktopOnlyNotice() {
  const { t } = useI18n();
  const [installing, setInstalling] = useState(false);
  return (
    <div role="status" data-testid="desktop-only-notice" className="mx-auto flex max-w-lg flex-col items-center gap-3 py-16 text-center">
      <MonitorDown className="h-8 w-8 text-muted-foreground" />
      <p className="text-base font-semibold">{t("panelModules.desktopOnlyTitle")}</p>
      <p className="text-sm text-muted-foreground">{t("panelModules.desktopOnlyBody")}</p>
      <Button onClick={() => setInstalling(true)}>{t("panelModules.installClient")}</Button>
      {installing && (
        <Suspense fallback={null}>
          <InstallClientDialog open={installing} onOpenChange={setInstalling} />
        </Suspense>
      )}
    </div>
  );
}
