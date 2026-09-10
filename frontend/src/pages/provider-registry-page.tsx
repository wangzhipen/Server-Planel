import { FormEvent, useMemo, useState } from "react";
import {
  KeyRound,
  Loader2,
  Pencil,
  PlugZap,
  Power,
  Radar,
  RefreshCw,
  ShieldCheck,
  Trash2,
  X,
} from "lucide-react";
import { errorMessage } from "@/errors";
import {
  v8Api,
  providerID,
  providerIsEnabled,
  providerModel,
  type V8AIProviderInput,
  type V8AIProviderRecord,
} from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";

interface ProviderForm {
  name: string;
  kind: string;
  baseUrl: string;
  model: string;
  reasoning: boolean;
  apiKey: string;
  enabled: boolean;
}

const EMPTY_FORM: ProviderForm = {
  name: "",
  kind: "openai",
  baseUrl: "",
  model: "",
  reasoning: false,
  apiKey: "",
  enabled: true,
};

function asRecord(value: unknown): V8AIProviderRecord {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as V8AIProviderRecord)
    : {};
}

function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function providerList(
  data: { managed?: unknown[]; providers?: unknown[] } | undefined,
) {
  const seen = new Set<string>();
  // The same provider may be exposed by the shell runtime and the managed
  // registry. Prefer the managed projection because it carries browser-safe
  // fields such as hasKey, baseUrl and capability state.
  return [...(data?.managed || []), ...(data?.providers || [])]
    .map(asRecord)
    .filter((provider) => {
      const id = providerID(provider);
      if (!id || seen.has(id)) return false;
      seen.add(id);
      return true;
    });
}

function capabilityValue(
  provider: V8AIProviderRecord,
  key: string,
): boolean | undefined {
  const capabilities = asRecord(provider.capabilities);
  return typeof capabilities[key] === "boolean"
    ? (capabilities[key] as boolean)
    : undefined;
}

function capabilityLabel(
  value: boolean | undefined,
  t: ReturnType<typeof useI18n>["t"],
) {
  if (value === true)
    return { text: t("provider.supported"), variant: "success" as const };
  if (value === false)
    return { text: t("provider.unsupported"), variant: "secondary" as const };
  return { text: t("provider.notDetected"), variant: "outline" as const };
}

function formFromProvider(provider: V8AIProviderRecord): ProviderForm {
  return {
    name: String(provider.name || provider.Name || ""),
    kind: String(provider.kind || provider.Kind || "openai"),
    baseUrl: String(provider.baseUrl || provider.BaseURL || ""),
    model: providerModel(provider),
    reasoning: provider.reasoning === true,
    apiKey: "",
    enabled: providerIsEnabled(provider),
  };
}

function ProviderFormCard({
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
            <input
              required
              value={form.name}
              onChange={(event) => onChange({ name: event.target.value })}
              className="h-10 w-full rounded-md border bg-background px-3"
              autoComplete="off"
            />
          </label>
          <label className="space-y-1 text-sm">
            <span>{t("provider.kind")}</span>
            <select
              value={form.kind}
              onChange={(event) => onChange({ kind: event.target.value })}
              className="h-10 w-full rounded-md border bg-background px-3"
            >
              <option value="openai">OpenAI Compatible</option>
              <option value="dashscope">DashScope</option>
              <option value="custom">{t("provider.custom")}</option>
            </select>
          </label>
          <label className="space-y-1 text-sm md:col-span-2">
            <span>{t("provider.baseUrl")}</span>
            <input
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
            <input
              required
              value={form.model}
              onChange={(event) => onChange({ model: event.target.value })}
              className="h-10 w-full rounded-md border bg-background px-3 font-mono text-sm"
              autoComplete="off"
            />
          </label>
          <label className="space-y-1 text-sm">
            <span>{t("provider.credential")}</span>
            <input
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
            <input
              type="checkbox"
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

export function ProviderRegistryPage() {
  const { t } = useI18n();
  const { toast } = useToast();
  const providers = useV8Query(
    (signal) =>
      v8Api
        .listAIProviders({ signal })
        .then((response) => requireSuccess(response, t("provider.saveFailed"))),
    [],
    { passSignal: true, dedupKey: "provider-registry" },
  );
  const [form, setForm] = useState<ProviderForm>(EMPTY_FORM);
  const [editing, setEditing] = useState<V8AIProviderRecord | null>(null);
  const [saving, setSaving] = useState(false);
  const [busy, setBusy] = useState("");
  const [pendingDelete, setPendingDelete] = useState<V8AIProviderRecord | null>(
    null,
  );
  const items = useMemo(() => providerList(providers.data), [providers.data]);
  const providerAdminDenied =
    Number((providers.error as { status?: unknown } | undefined)?.status) ===
    403;

  function resetForm() {
    setEditing(null);
    setForm(EMPTY_FORM);
  }

  function editProvider(provider: V8AIProviderRecord) {
    setEditing(provider);
    setForm(formFromProvider(provider));
  }

  async function save(event: FormEvent) {
    event.preventDefault();
    setSaving(true);
    try {
      const payload: V8AIProviderInput = { ...form };
      if (editing)
        requireSuccess(
          await v8Api.updateAIProvider(providerID(editing), payload),
          t("provider.saveFailed"),
        );
      else
        requireSuccess(
          await v8Api.createAIProvider(payload),
          t("provider.saveFailed"),
        );
      toast(t("provider.saved"), t("provider.savedDescription"));
      resetForm();
      providers.reload();
    } catch (error) {
      toast(t("provider.saveFailed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function toggleProvider(provider: V8AIProviderRecord) {
    const id = providerID(provider);
    if (!id) return;
    setBusy(`toggle:${id}`);
    try {
      requireSuccess(
        await v8Api.updateAIProvider(id, {
          ...formFromProvider(provider),
          apiKey: "",
          enabled: !providerIsEnabled(provider),
        }),
        t("provider.statusFailed"),
      );
      toast(
        t("provider.statusUpdated"),
        t("provider.statusUpdatedDescription"),
      );
      providers.reload();
    } catch (error) {
      toast(t("provider.statusFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function testConnection(provider: V8AIProviderRecord) {
    const id = providerID(provider);
    if (!id) return;
    setBusy(`test:${id}`);
    try {
      requireSuccess(
        await v8Api.testAIProvider(id, { model: providerModel(provider) }),
        t("provider.connectionFailed"),
      );
      toast(
        t("provider.connectionSuccess"),
        t("provider.connectionSuccessDescription"),
      );
    } catch (error) {
      toast(t("provider.connectionFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function probe(provider: V8AIProviderRecord) {
    const id = providerID(provider);
    if (!id) return;
    setBusy(`probe:${id}`);
    try {
      requireSuccess(
        await v8Api.testAICapability(id, { model: providerModel(provider) }),
        t("provider.probeFailed"),
      );
      toast(t("provider.probeSuccess"), t("provider.probeSuccessDescription"));
      providers.reload();
    } catch (error) {
      toast(t("provider.probeFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function deleteProvider() {
    if (!pendingDelete) return;
    const id = providerID(pendingDelete);
    setBusy(`delete:${id}`);
    try {
      requireSuccess(
        await v8Api.deleteAIProvider(id),
        t("provider.deleteFailed"),
      );
      toast(t("provider.deleted"), t("provider.deletedDescription"));
      if (editing && providerID(editing) === id) resetForm();
      setPendingDelete(null);
      providers.reload();
    } catch (error) {
      toast(t("provider.deleteFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  if (providerAdminDenied) {
    return (
      <section className="space-y-6" data-testid="provider-registry">
        <div>
          <h2 className="text-xl font-semibold tracking-tight">
            {t("provider.title")}
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("provider.description")}
          </p>
        </div>
        <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30">
          <CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">
            {t("provider.adminOnly")}
          </CardContent>
        </Card>
      </section>
    );
  }

  return (
    <section className="space-y-6" data-testid="provider-registry">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h2 className="text-xl font-semibold tracking-tight">
            {t("provider.title")}
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("provider.description")}
          </p>
        </div>
        <div className="flex gap-2">
          <Button variant="outline" onClick={providers.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
          <Button
            onClick={() => {
              resetForm();
              window.setTimeout(
                () =>
                  document
                    .querySelector('[data-testid="provider-form"]')
                    ?.scrollIntoView({ behavior: "smooth", block: "start" }),
                0,
              );
            }}
          >
            <PlugZap className="h-4 w-4" />
            {t("provider.add")}
          </Button>
        </div>
      </div>
      <Card className="border-primary/20 bg-primary/5">
        <CardContent className="flex gap-3 pt-5 text-sm text-muted-foreground">
          <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-primary" />
          <span>{t("provider.securityNote")}</span>
        </CardContent>
      </Card>
      <ProviderFormCard
        form={form}
        editing={Boolean(editing)}
        saving={saving}
        onChange={(next) => setForm((current) => ({ ...current, ...next }))}
        onSubmit={save}
        onCancel={resetForm}
        t={t}
      />
      {providers.loading ? (
        <Card>
          <CardContent className="flex justify-center py-12">
            <Loader2
              aria-label={t("common.loading")}
              className="h-5 w-5 animate-spin text-muted-foreground"
            />
          </CardContent>
        </Card>
      ) : providers.error ? (
        <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30">
          <CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">
            {errorMessage(providers.error, t)}
          </CardContent>
        </Card>
      ) : !items.length ? (
        <Card>
          <CardContent className="py-12 text-center text-sm text-muted-foreground">
            {t("provider.empty")}
          </CardContent>
        </Card>
      ) : (
        <div className="grid gap-4 xl:grid-cols-2">
          {items.map((provider) => (
            <ProviderCard
              key={providerID(provider)}
              provider={provider}
              busy={busy}
              onEdit={() => editProvider(provider)}
              onToggle={() => void toggleProvider(provider)}
              onTest={() => void testConnection(provider)}
              onProbe={() => void probe(provider)}
              onDelete={() => setPendingDelete(provider)}
              t={t}
            />
          ))}
        </div>
      )}
      <Dialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => !open && setPendingDelete(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("provider.deleteTitle")}</DialogTitle>
            <DialogDescription>
              {t("provider.deleteDescription", {
                name: String(pendingDelete?.name || pendingDelete?.Name || ""),
              })}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingDelete(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              disabled={busy.startsWith("delete:")}
              onClick={() => void deleteProvider()}
            >
              {busy.startsWith("delete:") && (
                <Loader2 className="h-4 w-4 animate-spin" />
              )}
              {t("common.delete")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </section>
  );
}

function ProviderCard({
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
