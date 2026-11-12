import { ErrorNotice } from "@/components/error-notice";
import { PageBarActions } from "@/components/page-bar-actions";
import { useEffect, useState, type ReactNode } from "react";
import {
  KeyRound,
  CheckCircle2,
  Code2,
  Loader2,
  Package,
  Puzzle,
  RefreshCw,
  ShieldCheck,
  Trash2,
  Wrench,
  XCircle,
} from "lucide-react";
import {
  v8Api,
  type V8Plugin,
  type V8PluginContract,
  type V8PluginInstallRequest,
  type V8PluginList,
  type V8PluginResult,
} from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { PermissionList, PluginInstallDialog } from "@/pages/plugin-install";
import { SignerBadge, TrustedPublishersDialog } from "@/pages/plugin-signing";
import type { V8PluginTrust } from "@/api/generated/v8";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { useToast } from "@/components/ui/toast";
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
import { PlainButton } from "@/components/ui/plain-button";

export function PluginsPage() {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const plugins = useV8Query<V8PluginList>(
    (signal) => v8Api.listPlugins({ signal }),
    [],
    { passSignal: true, dedupKey: "plugins-list" },
  );
  const [selectedId, setSelectedId] = useState("");
  const [acting, setActing] = useState(false);
  const [installing, setInstalling] = useState(false);
  const [trusting, setTrusting] = useState(false);
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
  const trust = useV8Query<V8PluginTrust>((signal) => v8Api.call("GET", "/api/v8/plugin-trust", undefined, { signal }), [], { passSignal: true, enabled: isAdmin, dedupKey: "plugin-trust" });
  const [pendingUninstall, setPendingUninstall] = useState<V8Plugin | null>(
    null,
  );
  const selected =
    plugins.data?.plugins.find((item) => item.id === selectedId) ||
    plugins.data?.plugins[0];
  const contract = useV8Query<V8PluginContract | undefined>(
    (signal) =>
      selected
        ? v8Api.getPluginContract(selected.id, { signal })
        : Promise.resolve(undefined),
    [selected?.id],
    {
      passSignal: true,
      dedupKey: selected ? "plugin-contract-" + selected.id : undefined,
    },
  );

  useEffect(() => {
    if (!selectedId && plugins.data?.plugins[0])
      setSelectedId(plugins.data.plugins[0].id);
    if (
      selectedId &&
      plugins.data &&
      !plugins.data.plugins.some((item) => item.id === selectedId)
    )
      setSelectedId(plugins.data.plugins[0]?.id || "");
  }, [plugins.data, selectedId]);

  async function installExample() {
    const payload: V8PluginInstallRequest = {
      manifest: {
        id: "metrics-example",
        name: t("plugins.exampleName"),
        version: "1.0.0",
        description: t("plugins.exampleDescription"),
        type: "monitoring",
        frontend: false,
        backend: false,
        permissions: ["host.read"],
      },
    };
    setActing(true);
    try {
      const response = await v8Api.installPlugin(payload);
      const item = unwrapPlugin(response);
      if (!item) throw new Error("plugin install response is invalid");
      toast(t("plugins.installSuccess"), item.name);
      setSelectedId(item.id);
      plugins.reload();
    } catch (error) {
      toast(t("errors.api"), errorMessage(error, t));
    } finally {
      setActing(false);
    }
  }

  async function setEnabled(item: V8Plugin, enabled: boolean) {
    setActing(true);
    try {
      const response = await v8Api.updatePluginState(item.id, { enabled });
      const result = unwrapPlugin(response);
      if (!result) throw new Error("plugin state response is invalid");
      toast(t("plugins.stateSuccess"), result.name);
      plugins.reload();
      setSelectedId(result.id);
    } catch (error) {
      toast(t("errors.api"), errorMessage(error, t));
    } finally {
      setActing(false);
    }
  }

  async function uninstall(item: V8Plugin) {
    setActing(true);
    try {
      const response = await v8Api.uninstallPlugin(item.id);
      if (response.success !== true) throw new Error("plugin uninstall failed");
      toast(t("plugins.uninstallSuccess"), item.name);
      setSelectedId("");
      plugins.reload();
    } catch (error) {
      toast(t("errors.api"), errorMessage(error, t));
    } finally {
      setActing(false);
      setPendingUninstall(null);
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("plugins.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("plugins.description")}
          </p>
        </div>
        <PageBarActions>
          <Button variant="outline" onClick={plugins.reload} disabled={acting}>
            <RefreshCw className="h-4 w-4" />
            {t("plugins.refresh")}
          </Button>
          <Button variant="outline" onClick={() => void installExample()} disabled={acting}>
            <Package className="h-4 w-4" />
            {t("plugins.installExample")}
          </Button>
          {isAdmin && (
            <Button variant="outline" onClick={() => setTrusting(true)} disabled={acting}>
              <KeyRound className="h-4 w-4" />
              {t("pluginSigning.manage")}
            </Button>
          )}
          <Button onClick={() => setInstalling(true)} disabled={acting}>
            <Package className="h-4 w-4" />
            {tx("安装或更新…", "Install or update…")}
          </Button>
        </PageBarActions>
      </div>
      {plugins.error && <ErrorNotice error={plugins.error} onRetry={plugins.reload} compact />}
      <section className="grid gap-6 xl:grid-cols-[.8fr_1.2fr]">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Puzzle className="h-4 w-4 text-primary" />
              {t("plugins.listTitle")}
            </CardTitle>
            <CardDescription>
              {t("plugins.count", { count: plugins.data?.plugins.length ?? 0 })}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-2">
            {plugins.loading ? (
              <div className="flex justify-center py-12">
                <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
              </div>
            ) : plugins.data?.plugins.length ? (
              plugins.data.plugins.map((item) => (
                <PlainButton
                  type="button"
                  key={item.id}
                  onClick={() => setSelectedId(item.id)}
                  className={`w-full rounded-lg border p-3 text-left transition-colors hover:bg-accent ${selected?.id === item.id ? "border-primary bg-accent/60" : ""}`}
                >
                  <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0">
                      <p className="truncate text-sm font-medium">
                        {item.name}
                      </p>
                      <p className="mt-1 text-xs text-muted-foreground">
                        {item.id} · {item.version}
                      </p>
                    </div>
                    <StatusBadge status={item.status} t={t} />
                  </div>
                </PlainButton>
              ))
            ) : (
              <p className="py-10 text-center text-sm text-muted-foreground">
                {t("plugins.noPlugins")}
              </p>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <div className="flex items-start justify-between gap-4">
              <div>
                <CardTitle className="flex items-center gap-2">
                  <Wrench className="h-4 w-4 text-primary" />
                  {t("plugins.detailTitle")}
                </CardTitle>
                <CardDescription>
                  {t("plugins.detailDescription")}
                </CardDescription>
              </div>
              {selected && <StatusBadge status={selected.status} t={t} />}
            </div>
          </CardHeader>
          <CardContent>
            {!selected ? (
              <p className="py-10 text-center text-sm text-muted-foreground">
                {t("plugins.selectHint")}
              </p>
            ) : (
              <PluginDetail
                item={selected}
                contract={contract.data}
                contractLoading={contract.loading}
                busy={acting}
                onToggle={() => void setEnabled(selected, !selected.enabled)}
                onUninstall={() => setPendingUninstall(selected)}
                t={t}
              />
            )}
          </CardContent>
        </Card>
      </section>
      <PluginInstallDialog open={installing} onOpenChange={setInstalling} onInstalled={(item) => { setSelectedId(item.id); plugins.reload(); }} requireSigned={Boolean(trust.data?.requireSigned)} />
      <TrustedPublishersDialog open={trusting} onOpenChange={setTrusting} trust={trust.data} onSaved={() => trust.reload()} />
      <Dialog
        open={Boolean(pendingUninstall)}
        onOpenChange={(open) => !open && setPendingUninstall(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>
              {pendingUninstall?.name}: {t("ai.pluginUninstallDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button
              variant="outline"
              onClick={() => setPendingUninstall(null)}
              disabled={acting}
            >
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              onClick={() =>
                pendingUninstall && void uninstall(pendingUninstall)
              }
              disabled={acting}
            >
              {t("plugins.uninstall")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function PluginDetail({
  item,
  contract,
  contractLoading,
  busy,
  onToggle,
  onUninstall,
  t,
}: {
  item: V8Plugin;
  contract?: V8PluginContract;
  contractLoading: boolean;
  busy: boolean;
  onToggle: () => void;
  onUninstall: () => void;
  t: ReturnType<typeof useI18n>["t"];
}) {
  const stateAction = item.enabled ? t("plugins.disable") : t("plugins.enable");
  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant="outline">{item.version}</Badge>
        <SignerBadge signer={item.signer} />
        <Badge variant="secondary">
          {item.builtIn ? t("plugins.builtIn") : t("plugins.declarative")}
        </Badge>
        {item.frontend && (
          <Badge variant="outline">
            <Code2 className="mr-1 h-3 w-3" />
            {t("plugins.frontend")}
          </Badge>
        )}
        {item.backend && (
          <Badge variant="outline">
            <Wrench className="mr-1 h-3 w-3" />
            {t("plugins.backend")}
          </Badge>
        )}
      </div>
      <p className="text-sm leading-6 text-muted-foreground">
        {item.description}
      </p>
      <div className="grid gap-3 sm:grid-cols-2">
        <Info
          label={t("plugins.permissions")}
          value={<PermissionList permissions={item.permissions} />}
          icon={ShieldCheck}
        />
        <Info
          label={t("plugins.tools")}
          value={
            item.tools.length
              ? item.tools.map((tool) => tool.name).join(" · ")
              : t("plugins.noTools")
          }
          icon={Puzzle}
        />
      </div>
      <div className="rounded-lg border bg-muted/30 p-4">
        <div className="mb-3 flex items-center gap-2 text-sm font-medium">
          <ShieldCheck className="h-4 w-4 text-emerald-600" />
          {t("plugins.contract")}
        </div>
        {contractLoading ? (
          <p className="text-sm text-muted-foreground">{t("common.loading")}</p>
        ) : (
          <dl className="grid gap-2 text-sm sm:grid-cols-2">
            <dt className="text-muted-foreground">{t("plugins.route")}</dt>
            <dd className="font-mono text-xs">
              {contract?.frontendRoute || "—"}
            </dd>
            <dt className="text-muted-foreground">{t("plugins.entry")}</dt>
            <dd className="font-mono text-xs">
              {contract?.frontendEntry || "—"}
            </dd>
            <dt className="text-muted-foreground">
              {t("plugins.backendRuntime")}
            </dt>
            <dd>
              {contract?.backendEnabled
                ? t("plugins.enabled")
                : t("plugins.disabled")}
            </dd>
          </dl>
        )}
      </div>
      <p className="text-xs leading-5 text-muted-foreground">
        {t("plugins.lifecycleNote")}
      </p>
      {!item.builtIn && (
        <div className="flex flex-wrap gap-2">
          <Button
            onClick={onToggle}
            disabled={busy}
            variant={item.enabled ? "outline" : "default"}
          >
            {busy ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : item.enabled ? (
              <XCircle className="h-4 w-4" />
            ) : (
              <CheckCircle2 className="h-4 w-4" />
            )}
            {stateAction}
          </Button>
          <Button onClick={onUninstall} disabled={busy} variant="destructive">
            <Trash2 className="h-4 w-4" />
            {t("plugins.uninstall")}
          </Button>
        </div>
      )}
    </div>
  );
}

function Info({
  label,
  value,
  icon: Icon,
}: {
  label: string;
  value: ReactNode;
  icon: typeof ShieldCheck;
}) {
  return (
    <div className="rounded-lg border p-3">
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <Icon className="h-3.5 w-3.5" />
        {label}
      </div>
      <div className="mt-2 break-words text-sm">{value}</div>
    </div>
  );
}

function StatusBadge({
  status,
  t,
}: {
  status: string;
  t: ReturnType<typeof useI18n>["t"];
}) {
  const value = status.toLowerCase();
  const variant =
    value === "enabled"
      ? "success"
      : value === "error"
        ? "danger"
        : value === "disabled"
          ? "secondary"
          : "outline";
  return <Badge variant={variant}>{statusLabel(status, t)}</Badge>;
}

function unwrapPlugin(response: V8PluginResult) {
  return response.success === true ? response.plugin : undefined;
}
