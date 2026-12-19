// An installed app's settings: reading, editing and applying them.
import { useConfirm } from "@/components/confirm-dialog";
import { useEffect, useState } from "react";
import { Loader2 } from "lucide-react";
import { v8Api, type V8AppInstance } from "@/api/v8";
import { errorMessage, responseError } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, localize } from "@/i18n";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { list, record, text } from "@/pages/apps/shared";
import { Input } from "@/components/ui/input";
import "@/i18n/pages/configuration-card";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-apps";

export function ConfigurationCard({
  instance,
  onUpdated,
}: {
  instance: V8AppInstance;
  onUpdated: () => void;
}) {
  const [confirm, confirmDialog] = useConfirm();
  const { t } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const current = record(instance.configuration);
  const publicValues = record(current.values);
  const secretKeys = list(current.secretKeys);
  const [values, setValues] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      Object.entries(publicValues).map(([key, value]) => [key, text(value)]),
    ),
  );
  const [ports, setPorts] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      (instance.ports || []).map((value) => {
        const item = record(value);
        return [text(item.name), text(item.hostPort)];
      }),
    ),
  );
  const [volumes, setVolumes] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      (instance.volumes || []).map((value) => {
        const item = record(value);
        return [text(item.name), text(item.hostPath)];
      }),
    ),
  );
  const template = useV8Query(
    (signal) => v8Api.getAppTemplate(instance.templateId, { signal }),
    [instance.templateId],
    {
      passSignal: true,
      dedupKey: `app-config-template:${instance.templateId}`,
    },
  );
  const fields = [
    ...(template.data?.template.variables || []),
    ...(template.data?.template.secrets || []),
  ]
    .map(record)
    .filter((field) => field.mutable !== false);
  const editablePorts = (template.data?.template.ports || [])
    .map(record)
    .filter((field) => field.mutable !== false);
  const editableVolumes = (template.data?.template.volumes || [])
    .map(record)
    .filter((field) => field.mutable !== false && Boolean(volumes[text(field.name)]));
  const hasEditable =
    fields.length > 0 || editablePorts.length > 0 || editableVolumes.length > 0;
  useEffect(() => {
    setValues(
      Object.fromEntries(
        Object.entries(publicValues).map(([key, value]) => [key, text(value)]),
      ),
    );
    setPorts(
      Object.fromEntries(
        (instance.ports || []).map((value) => {
          const item = record(value);
          return [text(item.name), text(item.hostPort)];
        }),
      ),
    );
    setVolumes(
      Object.fromEntries(
        (instance.volumes || []).map((value) => {
          const item = record(value);
          return [text(item.name), text(item.hostPath)];
        }),
      ),
    );
  }, [instance.id]);
  async function save() {
    if (!(await confirm(t("apps.confirmConfig"), { title: translate("configurationCard.saveConfiguration") }))) return;
    setBusy(true);
    try {
      const response = await v8Api.updateAppConfig(instance.id, {
        values,
        ports,
        volumes: Object.fromEntries(Object.entries(volumes).filter(([, value]) => value)),
        confirm: true,
      });
      if (response.success !== true) throw responseError(response, t);
      toast(t("common.actionSubmitted"), t("apps.configuration"));
      onUpdated();
    } catch (error) {
      toast(
        errorMessage(error, t),
        t("apps.configuration"),
      );
    } finally {
      setBusy(false);
    }
  }
  if (template.loading || template.error || !hasEditable) return null;
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle>{t("apps.configuration")}</CardTitle>
        <CardDescription>{t("apps.secretNeverShown")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {fields.map((field) => {
          const key = text(field.key);
          const secret = ["password", "secret", "token"].includes(
            text(field.type),
          );
          return (
            <label key={key} className="block space-y-1.5">
              <span className="text-sm font-medium">
                {text(field.label, key)}
              </span>
              <Input
                type={secret ? "password" : "text"}
                value={values[key] || ""}
                onChange={(event) =>
                  setValues((currentValue) => ({
                    ...currentValue,
                    [key]: event.target.value,
                  }))
                }
                placeholder={
                  secret && secretKeys.includes(key)
                    ? t("apps.secretConfigured")
                    : text(publicValues[key], text(field.default))
                }
                className="h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring"
              />
            </label>
          );
        })}
        {editablePorts.map((field) => {
          const key = text(field.name);
          return (
            <label key={`port-${key}`} className="block space-y-1.5">
              <span className="text-sm font-medium">
                {text(field.description, key)}
              </span>
              <Input
                inputMode="numeric"
                value={ports[key] || ""}
                onChange={(event) =>
                  setPorts((currentValue) => ({
                    ...currentValue,
                    [key]: event.target.value,
                  }))
                }
                className="h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring"
              />
            </label>
          );
        })}
        {editableVolumes.map((field) => {
          const key = text(field.name);
          return (
            <label key={`volume-${key}`} className="block space-y-1.5">
              <span className="text-sm font-medium">{key}</span>
              <Input
                value={volumes[key] || ""}
                onChange={(event) =>
                  setVolumes((currentValue) => ({
                    ...currentValue,
                    [key]: event.target.value,
                  }))
                }
                className="h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring"
              />
            </label>
          );
        })}
        <Button disabled={busy} onClick={save}>
          {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
          {translate("configurationCard.saveConfiguration2")}
        </Button>
      </CardContent>
    </Card>
  );
}
