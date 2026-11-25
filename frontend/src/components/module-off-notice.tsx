// What a turned-off optional module's address shows (ModuleGate). Loaded
// only when needed, so it stays out of the first-screen script.
import { useState } from "react";
import { PackageX } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import "@/i18n/pages/panel-modules";
import { errorMessage } from "@/errors";
import { Button } from "@/components/ui/button";
import { MODULE_SETTINGS_PATH, savePanelModules, usePanelModules, type OptionalModule } from "@/lib/panel-modules";

export function ModuleOffNotice({ module, onNavigate }: { module: OptionalModule; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const { modules } = usePanelModules();
  const session = useV8Query(() => v8Api.getCurrentSession(), [], { dedupKey: "current-session" });
  const admin = session.data?.user?.role === "admin";
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const name = t(`panelModules.name.${module}`);
  const turnOn = async () => {
    setBusy(true);
    setFailure("");
    try {
      await savePanelModules({ ...modules, [module]: true });
    } catch (error) {
      setFailure(errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div role="status" data-testid="module-off-notice" className="mx-auto flex max-w-lg flex-col items-center gap-3 py-16 text-center">
      <PackageX className="h-8 w-8 text-muted-foreground" />
      <p className="text-base font-semibold">{t("panelModules.offTitle", { name })}</p>
      <p className="text-sm text-muted-foreground">{t(admin ? "panelModules.offAdmin" : "panelModules.offMember")}</p>
      {admin && (
        <div className="flex flex-wrap justify-center gap-2">
          <Button onClick={() => void turnOn()} loading={busy}>{t("panelModules.turnOn")}</Button>
          <Button variant="outline" onClick={() => onNavigate(MODULE_SETTINGS_PATH)}>{t("panelModules.openSettings")}</Button>
        </div>
      )}
      {failure && <p role="alert" className="text-sm text-destructive">{failure}</p>}
    </div>
  );
}
