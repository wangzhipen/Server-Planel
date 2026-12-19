// Adding or editing a provider.
import { FormEvent } from "react";
import { KeyRound, Loader2, X } from "lucide-react";
import { useI18n } from "@/i18n";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { type ProviderForm } from "@/pages/providers/shared";
import "@/i18n/pages/shared-provider";

export function ProviderFormCard({
  form,
  editing,
  saving,
  onChange,
  onSubmit,
  onCancel,
  t,
}: {
  form: ProviderForm;
  editing: boolean;
  saving: boolean;
  onChange: (next: Partial<ProviderForm>) => void;
  onSubmit: (event: FormEvent) => void;
  onCancel: () => void;
  t: ReturnType<typeof useI18n>["t"];
}) {
  return (
    <Card data-testid="provider-form">
      <CardHeader>
        <div className="flex items-start justify-between gap-4">
          <div>
            <CardTitle>
              {editing ? t("provider.edit") : t("provider.add")}
            </CardTitle>
            <CardDescription>{t("provider.formDescription")}</CardDescription>
          </div>
          {editing && (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={t("common.close")}
              onClick={onCancel}
            >
              <X className="h-4 w-4" />
            </Button>
          )}
        </div>
      </CardHeader>
      <CardContent>
        <form className="grid gap-4 md:grid-cols-2" onSubmit={onSubmit}>
          <label className="space-y-1 text-sm">
            <span>{t("provider.name")}</span>
            <Input
              required
              value={form.name}
              onChange={(event) => onChange({ name: event.target.value })}
              className="h-10 w-full rounded-md border bg-background px-3"
              autoComplete="off"
            />
          </label>
          <label className="space-y-1 text-sm">
            <span>{t("provider.kind")}</span>
            <Select
              value={form.kind}
              onChange={(event) => onChange({ kind: event.target.value })}
              className="h-10 w-full rounded-md border bg-background px-3"
            >
              <option value="openai">OpenAI Compatible</option>
              <option value="dashscope">DashScope</option>
              <option value="custom">{t("provider.custom")}</option>
            </Select>
          </label>
          <label className="space-y-1 text-sm md:col-span-2">
            <span>{t("provider.baseUrl")}</span>
            <Input
              required
              type="url"
              value={form.baseUrl}
              onChange={(event) => onChange({ baseUrl: event.target.value })}
              placeholder="https://api.example.com/v1"
              className="h-10 w-full rounded-md border bg-background px-3 font-mono text-sm"
              autoComplete="url"
            />
          </label>
          <label className="space-y-1 text-sm">
            <span>{t("provider.model")}</span>
            <Input
              required
              value={form.model}
              onChange={(event) => onChange({ model: event.target.value })}
              className="h-10 w-full rounded-md border bg-background px-3 font-mono text-sm"
              autoComplete="off"
            />
          </label>
          <label className="space-y-1 text-sm">
            <span>{t("provider.credential")}</span>
            <Input
              type="password"
              value={form.apiKey}
              onChange={(event) => onChange({ apiKey: event.target.value })}
              placeholder={
                editing
                  ? t("provider.credentialKeep")
                  : t("provider.credentialPlaceholder")
              }
              className="h-10 w-full rounded-md border bg-background px-3 font-mono text-sm"
              autoComplete="new-password"
            />
            <span className="flex items-center gap-1 text-xs text-muted-foreground">
              <KeyRound className="h-3.5 w-3.5" />
              {t("provider.credentialHint")}
            </span>
          </label>
          <label className="flex items-center gap-3 text-sm md:col-span-2">
            <Checkbox
              checked={form.enabled}
              onChange={(event) => onChange({ enabled: event.target.checked })}
              className="h-4 w-4 rounded border"
            />
            <span>{t("provider.enabled")}</span>
          </label>
          <div className="flex justify-end gap-2 md:col-span-2">
            <Button
              type="button"
              variant="outline"
              onClick={onCancel}
              disabled={saving}
            >
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={saving}>
              {saving && <Loader2 className="h-4 w-4 animate-spin" />}
              {editing ? t("provider.saveChanges") : t("provider.add")}
            </Button>
          </div>
        </form>
      </CardContent>
    </Card>
  );
}
