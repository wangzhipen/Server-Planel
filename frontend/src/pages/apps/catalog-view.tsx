// The app catalog: templates by category, searchable.
import { useRemembered } from "@/lib/remembered";
import { ExternalLink, PackageCheck, RefreshCw, Search } from "lucide-react";
import { v8Api } from "@/api/v8";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { AppsSwitch } from "@/pages/application-center-page";
import { categories, categoryLabel, EmptyState, ErrorState, LoadingState } from "@/pages/apps/shared";
import { Input } from "@/components/ui/input";
import "@/i18n/pages/shared-apps";

export function CatalogView({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const [query, setQuery] = useRemembered("apps.query", "");
  const [category, setCategory] = useRemembered("apps.category", "");
  const catalog = useV8Query(
    (signal) =>
      v8Api.listAppTemplates({
        signal,
        query:
          query || category
            ? `?q=${encodeURIComponent(query)}&category=${encodeURIComponent(category)}`
            : "",
      }),
    [query, category],
    { passSignal: true, dedupKey: `app-catalog:${query}:${category}` },
  );
  return (
    <main className="space-y-5">
      <AppsSwitch active="apps" onNavigate={onNavigate} />
      <PageHeader
        title={t("apps.title")}
        description={t("apps.description")}
        actions={
          <>
            <Button
              variant="outline"
              size="sm"
              onClick={() => onNavigate("/apps/installed")}
            >
              <PackageCheck className="h-4 w-4" />
              {t("apps.installed")}
            </Button>
            <Button variant="ghost" size="sm" onClick={() => catalog.reload()}>
              <RefreshCw className="h-4 w-4" />
              {t("common.refresh")}
            </Button>
          </>
        }
      />
      <Card>
        <CardContent className="flex flex-col gap-3 p-4 md:flex-row">
          <label className="relative min-w-0 flex-1">
            <Search className="absolute left-3 top-2.5 h-4 w-4 text-muted-foreground" />
            <Input
              aria-label={t("apps.searchPlaceholder")}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t("apps.searchPlaceholder")}
              className="h-10 w-full rounded-md border bg-background pl-9 pr-3 text-sm outline-none focus:ring-2 focus:ring-ring"
            />
          </label>
          <div className="flex flex-wrap gap-2">
            {categories.map((item) => (
              <Button
                key={item || "all"}
                size="sm"
                variant={category === item ? "default" : "outline"}
                onClick={() => setCategory(item)}
              >
                {categoryLabel(item, t)}
              </Button>
            ))}
          </div>
        </CardContent>
      </Card>
      {catalog.loading && <LoadingState />}
      {catalog.error && (
        <ErrorState
          message={errorMessage(catalog.error, t)}
          onRetry={() => catalog.reload()}
        />
      )}
      {!catalog.loading &&
        !catalog.error &&
        !catalog.data?.templates.length && (
          <EmptyState title={t("apps.noTemplates")} />
        )}
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {catalog.data?.templates.map((item) => (
          <Card key={item.id} className="flex flex-col">
            <CardHeader>
              <div className="flex items-start justify-between gap-3">
                <div>
                  <CardTitle>{item.name}</CardTitle>
                  <CardDescription className="mt-1">
                    {item.description}
                  </CardDescription>
                </div>
                <Badge variant="success">{t("apps.official")}</Badge>
              </div>
            </CardHeader>
            <CardContent className="mt-auto space-y-3">
              <div className="grid grid-cols-2 gap-2 text-xs text-muted-foreground">
                <span>
                  {t("common.version")}: {item.version}
                </span>
                <span>
                  {t("apps.runtime")}: {item.runtimeType}
                </span>
                <span>
                  {t("apps.instances")}: {item.installedCount}{" "}
                  {t("apps.instances")}
                </span>
                <span>{item.publisher}</span>
              </div>
              <Button
                className="w-full"
                variant="outline"
                onClick={() =>
                  onNavigate(`/apps/${encodeURIComponent(item.id)}`)
                }
              >
                {t("apps.detailHint")}
                <ExternalLink className="h-4 w-4" />
              </Button>
            </CardContent>
          </Card>
        ))}
      </div>
    </main>
  );
}
