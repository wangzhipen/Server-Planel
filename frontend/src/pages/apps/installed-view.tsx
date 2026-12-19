// The installed apps: one card per instance.
import { useState } from "react";
import { ExternalLink, PackageCheck } from "lucide-react";
import { v8Api, type V8AppInstance } from "@/api/v8";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, localize } from "@/i18n";
import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { categories, categoryLabel, EmptyState, ErrorState, LoadingState, statusLabel, statusVariant, text } from "@/pages/apps/shared";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/installed-view";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-apps";

export function InstalledView({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const [hostId, setHostId] = useState("");
  const [status, setStatus] = useState("");
  const [category, setCategory] = useState("");
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], {
    passSignal: true,
    dedupKey: "hosts-list",
  });
  const query = new URLSearchParams();
  if (hostId) query.set("hostId", hostId);
  if (status) query.set("status", status);
  if (category) query.set("category", category);
  const queryString = query.toString();
  const instances = useV8Query(
    (signal) =>
      v8Api.listAppInstances({
        signal,
        query: queryString ? `?${queryString}` : "",
      }),
    [hostId, status, category],
    {
      passSignal: true,
      dedupKey: `app-instances:${hostId}:${status}:${category}`,
    },
  );
  const visibleInstances = (instances.data?.instances || []).filter((item) => status === "removed" || item.status !== "removed");
  return (
    <main className="space-y-5">
      <PageHeader
        title={t("apps.installed")}
        description={t("apps.description")}
        actions={
          <Button variant="outline" onClick={() => onNavigate("/apps")}>
            <PackageCheck className="h-4 w-4" />
            {t("apps.catalog")}
          </Button>
        }
      />
      <Card>
        <CardContent className="flex flex-wrap gap-3 p-4">
          <Select
            aria-label={t("apps.host")}
            value={hostId}
            onChange={(event) => setHostId(event.target.value)}
            className="h-10 min-w-48 rounded-md border bg-background px-3 text-sm"
          >
            <option value="">{t("apps.allHosts")}</option>
            {hosts.data?.hosts.map((host) => (
              <option key={host.id} value={host.id}>
                {host.name}
              </option>
            ))}
          </Select>
          <Select
            aria-label={t("apps.status")}
            value={status}
            onChange={(event) => setStatus(event.target.value)}
            className="h-10 min-w-40 rounded-md border bg-background px-3 text-sm"
          >
            <option value="">{t("apps.allStatuses")}</option>
            <option value="running">{t("apps.running")}</option>
            <option value="stopped">{t("apps.stopped")}</option>
            <option value="failed">{t("apps.failed")}</option>
            <option value="removed">{translate("installedView.removed")}</option>
          </Select>
          <Select
            aria-label={t("apps.category")}
            value={category}
            onChange={(event) => setCategory(event.target.value)}
            className="h-10 min-w-40 rounded-md border bg-background px-3 text-sm"
          >
            {categories.map((value) => (
              <option key={value || "all"} value={value}>
                {categoryLabel(value, t)}
              </option>
            ))}
          </Select>
        </CardContent>
      </Card>
      {instances.loading && <LoadingState />}
      {instances.error && (
        <ErrorState
          message={errorMessage(instances.error, t)}
          onRetry={() => instances.reload()}
        />
      )}
      {!instances.loading &&
        !instances.error &&
        !visibleInstances.length && (
          <EmptyState title={t("apps.noInstances")} />
        )}
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {visibleInstances.map((item) => (
          <InstanceCard
            key={item.id}
            item={item}
            onOpen={() =>
              onNavigate(`/apps/instances/${encodeURIComponent(item.id)}`)
            }
          />
        ))}
      </div>
    </main>
  );
}

function InstanceCard({
  item,
  onOpen,
}: {
  item: V8AppInstance;
  onOpen: () => void;
}) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader>
        <div className="flex items-start justify-between gap-2">
          <div>
            <CardTitle>{item.name}</CardTitle>
            <CardDescription>{t("apps.instanceDescription")}</CardDescription>
          </div>
          <Badge variant={statusVariant(item.status)}>
            {statusLabel(item.status, t)}
          </Badge>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="text-sm text-muted-foreground">
          {t("apps.healthStatus")}:{" "}
          {statusLabel(text(item.health?.status, "unknown"), t)}
        </div>
        <Button className="w-full" variant="outline" onClick={onOpen}>
          {t("apps.instance")}
          <ExternalLink className="h-4 w-4" />
        </Button>
      </CardContent>
    </Card>
  );
}
