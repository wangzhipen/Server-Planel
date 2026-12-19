// One provider's card.
import { Loader2, Pencil, PlugZap, Power, Radar, Trash2 } from "lucide-react";
import { providerID, providerIsEnabled, providerModel, type V8AIProviderRecord } from "@/api/v8";
import { useI18n } from "@/i18n";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { capabilityLabel, capabilityValue } from "@/pages/providers/shared";
import "@/i18n/pages/shared-provider";

export function ProviderCard({
  provider,
  busy,
  onEdit,
  onToggle,
  onTest,
  onProbe,
  onDelete,
  t,
}: {
  provider: V8AIProviderRecord;
  busy: string;
  onEdit: () => void;
  onToggle: () => void;
  onTest: () => void;
  onProbe: () => void;
  onDelete: () => void;
  t: ReturnType<typeof useI18n>["t"];
}) {
  const id = providerID(provider);
  const enabled = providerIsEnabled(provider);
  const capabilityKeys = [
    { key: "chat", label: t("provider.chat") },
    { key: "stream", label: t("provider.stream") },
    { key: "tools", label: t("provider.tools") },
    { key: "jsonMode", label: t("provider.jsonMode") },
    { key: "vision", label: t("provider.vision") },
  ];
  return (
    <Card data-testid={`provider-${id}`}>
      <CardHeader>
        <div className="flex items-start justify-between gap-4">
          <div className="min-w-0">
            <CardTitle className="truncate">
              {String(provider.name || provider.Name || t("provider.unnamed"))}
            </CardTitle>
            <CardDescription className="mt-1 truncate font-mono text-xs">
              {String(provider.baseUrl || provider.BaseURL || "—")}
            </CardDescription>
          </div>
          <div className="flex shrink-0 gap-2">
            <Badge variant={enabled ? "success" : "secondary"}>
              {enabled ? t("provider.enabled") : t("provider.disabled")}
            </Badge>
            <Badge variant={provider.hasKey ? "outline" : "warning"}>
              {provider.hasKey
                ? t("provider.credentialConfigured")
                : t("provider.credentialMissing")}
            </Badge>
          </div>
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="grid gap-3 text-sm sm:grid-cols-2">
          <div>
            <span className="text-muted-foreground">{t("provider.model")}</span>
            <p className="font-mono">{providerModel(provider) || "—"}</p>
          </div>
          <div>
            <span className="text-muted-foreground">{t("provider.kind")}</span>
            <p>{String(provider.kind || provider.Kind || "openai")}</p>
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          {capabilityKeys.map(({ key, label }) => {
            const state = capabilityLabel(capabilityValue(provider, key), t);
            return (
              <Badge key={key} variant={state.variant}>
                {label} · {state.text}
              </Badge>
            );
          })}
        </div>
        <div className="flex flex-wrap justify-end gap-2 border-t pt-4">
          <Button
            size="sm"
            variant="outline"
            disabled={busy === `test:${id}` || !enabled}
            onClick={onTest}
          >
            {busy === `test:${id}` ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <PlugZap className="h-4 w-4" />
            )}
            {t("provider.test")}
          </Button>
          <Button
            size="sm"
            variant="outline"
            disabled={busy === `probe:${id}` || !enabled}
            onClick={onProbe}
          >
            {busy === `probe:${id}` ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <Radar className="h-4 w-4" />
            )}
            {t("provider.probe")}
          </Button>
          <Button size="sm" variant="ghost" onClick={onEdit}>
            <Pencil className="h-4 w-4" />
            {t("common.edit")}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            disabled={busy === `toggle:${id}`}
            onClick={onToggle}
          >
            {busy === `toggle:${id}` ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <Power className="h-4 w-4" />
            )}
            {enabled ? t("provider.disable") : t("provider.enable")}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            className="text-red-600 hover:text-red-700"
            onClick={onDelete}
          >
            <Trash2 className="h-4 w-4" />
            {t("common.delete")}
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}
