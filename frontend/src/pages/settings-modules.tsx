// Settings → Advanced → Modules: which optional modules the panel shows
// (lib/panel-modules.ts). Administrators only; the switch is panel-wide.
import { useState } from "react";
import { Boxes } from "lucide-react";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import "@/i18n/pages/panel-modules";
import { ADVANCED_FEATURES, OPTIONAL_MODULES, savePanelModules, usePanelModules, type AdvancedFeature, type OptionalModule } from "@/lib/panel-modules";

export function ModuleSettings() {
  const { t } = useI18n();
  const { toast } = useToast();
  const { modules, ready } = usePanelModules();
  const [saving, setSaving] = useState<OptionalModule | AdvancedFeature | "">("");
  const toggle = async (module: OptionalModule | AdvancedFeature, on: boolean) => {
    setSaving(module);
    try {
      await savePanelModules({ ...modules, [module]: on });
      toast(t("core.saveSuccess"));
    } catch (error) {
      toast(t("panelModules.saveFailed"), errorMessage(error, t));
    } finally {
      setSaving("");
    }
  };
  return (
    <Card id="modules">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Boxes className="h-4 w-4" />{t("panelModules.settingsTitle")}</CardTitle>
        <CardDescription>{t("panelModules.settingsDescription")}</CardDescription>
      </CardHeader>
      <CardContent className="divide-y">
        {[...OPTIONAL_MODULES, ...ADVANCED_FEATURES].map((module) => {
          const label = t(`panelModules.name.${module}`);
          return (
            <div key={module} className="flex items-center justify-between gap-4 py-3 first:pt-0 last:pb-0">
              <div className="min-w-0">
                <p className="text-sm font-medium">{label}</p>
                <p className="text-xs text-muted-foreground">{t(`panelModules.about.${module}`)}</p>
              </div>
              <Switch
                checked={modules[module]}
                disabled={!ready || Boolean(saving)}
                aria-label={t("panelModules.show", { name: label })}
                data-testid={`module-switch-${module}`}
                onCheckedChange={(on) => void toggle(module, on)}
              />
            </div>
          );
        })}
      </CardContent>
    </Card>
  );
}
