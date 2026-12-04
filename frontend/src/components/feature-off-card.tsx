// What a turned-off advanced feature (lib/panel-modules.ts ADVANCED_FEATURES)
// shows in place of its section: one line and, for an administrator, a
// button that turns it on.
import { useState } from "react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import "@/i18n/pages/panel-modules";
import { errorMessage } from "@/errors";
import { Button } from "@/components/ui/button";
import { savePanelModules, usePanelModules, type AdvancedFeature } from "@/lib/panel-modules";

export function FeatureOffCard({ feature }: { feature: AdvancedFeature }) {
  const { t } = useI18n();
  const { modules } = usePanelModules();
  const session = useV8Query(() => v8Api.getCurrentSession(), [], { dedupKey: "current-session" });
  const admin = session.data?.user?.role === "admin";
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const name = t(`panelModules.name.${feature}`);
  const turnOn = async () => {
    setBusy(true);
    setFailure("");
    try {
      await savePanelModules({ ...modules, [feature]: true });
    } catch (error) {
      setFailure(errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div role="status" data-testid={`feature-off-${feature}`} className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-dashed px-4 py-3">
      <div className="min-w-0 space-y-0.5">
        <p className="text-sm font-medium">{t("panelModules.sectionOffTitle", { name })}</p>
        <p className="text-xs text-muted-foreground">{t(admin ? "panelModules.sectionOffAdmin" : "panelModules.sectionOffMember")}</p>
        {failure && <p role="alert" className="text-xs text-destructive">{failure}</p>}
      </div>
      {admin && <Button size="sm" variant="outline" onClick={() => void turnOn()} loading={busy}>{t("panelModules.turnOn")}</Button>}
    </div>
  );
}
