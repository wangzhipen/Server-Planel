import { PageBarActions } from "@/components/page-bar-actions";
import { useEffect, useMemo, useState } from "react";
import { ArrowUpRight, Loader2, RefreshCw, Search } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { usePanelModules } from "@/lib/panel-modules";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/shared-search";

type SearchItem = {
  id: string;
  title: string;
  detail: string;
  type: "host" | "task" | "deployment" | "plugin" | "service" | "website" | "app-template" | "app-instance";
  path: string;
  searchable: string;
};

type SearchSource = { label: string; items: SearchItem[]; error?: unknown };

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function text(value: unknown, fallback = "—") {
  return value === undefined || value === null || value === ""
    ? fallback
    : String(value);
}

function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function item(
  type: SearchItem["type"],
  id: unknown,
  title: unknown,
  detail: unknown,
  path: string,
): SearchItem {
  const normalizedTitle = text(title);
  const normalizedDetail = text(detail, "");
  return {
    id: text(id, normalizedTitle),
    title: normalizedTitle,
    detail: normalizedDetail,
    type,
    path,
    searchable: `${normalizedTitle} ${normalizedDetail}`.toLowerCase(),
  };
}

export function GlobalSearchPage({
  onNavigate,
}: {
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const { selectedHostId } = useAppStore();
  const showPlugins = usePanelModules().modules.plugins;
  const [query, setQuery] = useState(
    () => new URLSearchParams(window.location.search).get("q") || "",
  );
  const snapshot = useV8Query(
    async (signal) => {
      // Host-scoped sources (services, websites, app instances) only run
      // against an online selected host; an offline Agent would only fail.
      const liveHostId = selectedHostId
        ? await v8Api.getHostWorkspace(selectedHostId, { signal }).then((workspace) => {
            const connection = workspace?.connection as { heartbeatStatus?: string; status?: string } | undefined;
            const status = String(connection?.heartbeatStatus || connection?.status || "").toLowerCase();
            return ["online", "ready", "connected", "active"].includes(status) ? selectedHostId : "";
          }).catch(() => "")
        : "";
      const [hosts, tasks, deployments, plugins, services, appTemplates, appInstances, websites] =
        await Promise.allSettled([
          v8Api
            .listHosts({ signal })
            .then((response) =>
              requireSuccess(response, t("search.sourceFailed")),
            ),
          v8Api
            .listTasks({ signal })
            .then((response) =>
              requireSuccess(response, t("search.sourceFailed")),
            ),
          v8Api
            .listDeployments({ signal })
            .then((response) =>
              requireSuccess(response, t("search.sourceFailed")),
            ),
          // Plugins are an optional module; while it is off they are not searched.
          showPlugins
            ? v8Api
                .listPlugins({ signal })
                .then((response) =>
                  requireSuccess(response, t("search.sourceFailed")),
                )
            : Promise.resolve({ success: true, plugins: [] }),
          liveHostId
            ? v8Api
                .listHostServices(liveHostId, { signal })
                .then((response) =>
                  requireSuccess(response, t("search.sourceFailed")),
                )
            : Promise.resolve(undefined),
          v8Api.listAppTemplates({ signal }).then((response) => requireSuccess(response, t("search.sourceFailed"))),
          v8Api.listAppInstances({ signal, query: selectedHostId ? `?hostId=${encodeURIComponent(selectedHostId)}` : "" }).then((response) => requireSuccess(response, t("search.sourceFailed"))),
          liveHostId
            ? v8Api
                .runHostOperation(
                  liveHostId,
                  "website",
                  { area: "website", action: "list" },
                  { signal },
                )
                .then((response) =>
                  requireSuccess(response, t("search.sourceFailed")),
                )
            : Promise.resolve(undefined),
        ]);

      const source = (
        label: string,
        result: PromiseSettledResult<unknown>,
        items: SearchItem[],
      ): SearchSource => ({
        label,
        items,
        error:
          result.status === "rejected" && !signal.aborted
            ? result.reason
            : undefined,
      });
      const hostItems =
        hosts.status === "fulfilled"
          ? hosts.value.hosts.map((host) =>
              item(
                "host",
                host.id,
                host.name || host.address,
                host.address,
                "/hosts",
              ),
            )
          : [];
      const taskItems =
        tasks.status === "fulfilled"
          ? tasks.value.tasks.map((task) => {
              const data = record(task);
              return item(
                "task",
                data.id ?? data.ID,
                data.name ?? data.title ?? data.id ?? data.ID,
                data.status ?? data.message,
                "/tasks",
              );
            })
          : [];
      const deploymentItems =
        deployments.status === "fulfilled"
          ? deployments.value.tasks.map((task) => {
              const data = record(task);
              return item(
                "deployment",
                data.id ?? data.ID,
                data.name ?? data.project ?? data.id ?? data.ID,
                data.status ?? data.phase,
                "/apps/deployments",
              );
            })
          : [];
      const pluginItems =
        plugins.status === "fulfilled"
          ? plugins.value.plugins.map((plugin) =>
              item(
                "plugin",
                plugin.id,
                plugin.name || plugin.id,
                plugin.version || plugin.description,
                "/plugins",
              ),
            )
          : [];
      const serviceItems =
        services.status === "fulfilled" && services.value
          ? services.value.services.map((service) =>
              item(
                "service",
                service.name,
                service.name,
                service.status,
                "/services",
              ),
            )
          : [];
      const websiteResult =
        websites.status === "fulfilled" ? record(websites.value) : {};
      const websiteValues = Array.isArray(websiteResult.items)
        ? websiteResult.items
        : Array.isArray(websiteResult.websites)
          ? websiteResult.websites
          : [];
      const websiteItems =
        websites.status === "fulfilled"
          ? websiteValues.map((value) => {
              const data = record(value);
              return item(
                "website",
                data.id ?? data.domain,
                data.domain ?? data.name ?? data.id,
                data.status ?? data.sslStatus,
                "/websites",
              );
            })
          : [];
      const appTemplateItems = appTemplates.status === "fulfilled"
        ? appTemplates.value.templates.map((template) => item("app-template", template.id, template.name, template.description, `/apps/${encodeURIComponent(template.id)}`))
        : [];
      const appInstanceItems = appInstances.status === "fulfilled"
        ? appInstances.value.instances.map((instance) => item("app-instance", instance.id, instance.name, instance.status, `/apps/instances/${encodeURIComponent(instance.id)}`))
        : [];
      return [
        source(t("search.hosts"), hosts, hostItems),
        source(t("search.tasks"), tasks, taskItems),
        source(t("search.deployments"), deployments, deploymentItems),
        ...(showPlugins ? [source(t("search.plugins"), plugins, pluginItems)] : []),
        source(t("search.services"), services, serviceItems),
        source(t("search.websites"), websites, websiteItems),
        source(t("search.appTemplates"), appTemplates, appTemplateItems),
        source(t("search.appInstances"), appInstances, appInstanceItems),
      ] satisfies SearchSource[];
    },
    [selectedHostId, showPlugins],
    { passSignal: true, dedupKey: `global-search:${selectedHostId || "all"}:${showPlugins ? "plugins" : "-"}` },
  );
  const normalizedQuery = query.trim().toLowerCase();
  const groups = useMemo(
    () =>
      (snapshot.data || []).map((group) => ({
        ...group,
        items: group.items.filter(
          (entry) =>
            !normalizedQuery || entry.searchable.includes(normalizedQuery),
        ),
      })),
    [normalizedQuery, snapshot.data],
  );
  const total = groups.reduce((count, group) => count + group.items.length, 0);

  useEffect(() => {
    const next = new URL(window.location.href);
    if (query.trim()) next.searchParams.set("q", query.trim());
    else next.searchParams.delete("q");
    window.history.replaceState({}, "", next.toString());
  }, [query]);

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("search.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("search.description")}
          </p>
        </div>
        <PageBarActions>
          <Button variant="outline" onClick={snapshot.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </PageBarActions>
      </div>
      <Card>
        <CardContent className="pt-5">
          <label className="sr-only" htmlFor="global-search">
            {t("search.inputLabel")}
          </label>
          <div className="relative">
            <Search className="absolute left-3 top-2.5 h-4 w-4 text-muted-foreground" />
            <Input
              id="global-search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t("search.placeholder")}
              className="h-10 w-full rounded-md border bg-background pl-9 pr-3 text-sm"
              autoFocus
            />
          </div>
          <p className="mt-2 text-xs text-muted-foreground">
            {snapshot.loading ? t("core.loading") : t("search.resultCount", { count: total })}
          </p>
        </CardContent>
      </Card>
      {snapshot.loading && (
        <div className="flex justify-center py-10">
          <Loader2
            aria-label={t("core.loading")}
            className="h-6 w-6 animate-spin text-muted-foreground"
          />
        </div>
      )}
      {snapshot.error && (
        <Card className="border-red-200 bg-red-50 dark:border-red-900 dark:bg-red-950/30">
          <CardContent className="pt-5 text-sm text-red-700 dark:text-red-200">
            {errorMessage(snapshot.error, t)}
          </CardContent>
        </Card>
      )}
      {!snapshot.loading && !snapshot.error && total === 0 && (
        <Card>
          <CardContent className="pt-6 text-sm text-muted-foreground">
            {normalizedQuery ? t("search.noMatches") : t("search.noData")}
          </CardContent>
        </Card>
      )}
      <div className="grid gap-4 lg:grid-cols-2">
        {groups.filter((group) => !normalizedQuery || group.items.length > 0 || group.error).map((group) => (
          <Card key={group.label}>
            <CardHeader>
              <div className="flex items-center justify-between gap-3">
                <div>
                  <CardTitle className="text-base">{group.label}</CardTitle>
                  <CardDescription>{group.items.length}</CardDescription>
                </div>
                {group.error ? (
                  <Badge variant="danger">
                    {t("search.sourceUnavailable")}
                  </Badge>
                ) : null}
              </div>
            </CardHeader>
            <CardContent className="space-y-2">
              {group.error ? (
                <p className="text-xs text-amber-700 dark:text-amber-300">
                  {errorMessage(group.error, t)}
                </p>
              ) : null}
              {group.items.map((entry) => (
                <PlainButton
                  key={`${entry.type}:${entry.id}`}
                  type="button"
                  onClick={() => onNavigate(entry.path)}
                  className="flex min-h-12 w-full items-center justify-between gap-3 rounded-lg border p-3 text-left transition-colors hover:bg-muted"
                >
                  <span className="min-w-0">
                    <span className="block truncate text-sm font-medium">
                      {entry.title}
                    </span>
                    <span className="block truncate text-xs text-muted-foreground">
                      {entry.detail}
                    </span>
                  </span>
                  <ArrowUpRight className="h-4 w-4 shrink-0 text-muted-foreground" />
                </PlainButton>
              ))}
              {!group.error && group.items.length === 0 && (
                <p className="text-sm text-muted-foreground">
                  {t("search.noMatches")}
                </p>
              )}
            </CardContent>
          </Card>
        ))}
      </div>
    </div>
  );
}
