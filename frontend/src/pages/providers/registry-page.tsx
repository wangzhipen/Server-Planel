// The provider registry page.
import { PageActions } from "@/components/page-shell";
import { ErrorNotice } from "@/components/error-notice";
import { FormEvent, useMemo, useState } from "react";
import { Loader2, PlugZap, RefreshCw, ShieldCheck } from "lucide-react";
import { errorMessage } from "@/errors";
import { v8Api, providerID, providerIsEnabled, providerModel, type V8AIProviderInput, type V8AIProviderRecord } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { EMPTY_FORM, formFromProvider, type ProviderForm, providerList, requireSuccess } from "@/pages/providers/shared";
import { ProviderFormCard } from "@/pages/providers/provider-form";
import { ProviderCard } from "@/pages/providers/provider-card";
import "@/i18n/pages/shared-provider";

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
        <PageActions primary={<Button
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
          </Button>}>
          <Button variant="outline" onClick={providers.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </PageActions>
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
        <ErrorNotice error={providers.error} onRetry={providers.reload} compact />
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
