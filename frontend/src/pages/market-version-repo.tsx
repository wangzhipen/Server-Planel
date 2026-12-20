import { useMemo, useState } from "react";
import { Archive, CheckCircle2, Download, ExternalLink, History, Layers, Search, ShieldCheck, Sparkles } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { AppAvatar } from "@/pages/market-avatar";
import { kindLabel, type AppCheck, type Category, type MarketApp, type MarketLine } from "@/pages/market-types";
import "@/i18n/pages/market-enhancements";

type LifecycleFilter = "all" | "latest" | "lts" | "legacy";

export function MarketVersionRepo({
  apps,
  categories,
  checks,
  onSelectVersion,
}: {
  apps: MarketApp[];
  categories: Category[];
  checks: Map<string, AppCheck>;
  onSelectVersion: (app: MarketApp, lineId: string, version: string) => void;
}) {
  const { t, language } = useI18n();
  const en = language === "en-US";
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState("all");
  const [lifecycle, setLifecycle] = useState<LifecycleFilter>("all");

  // Prioritize versioned open-source software (binary / source / installer / multi-line packages & compose).
  const versionedApps = useMemo(() => {
    return apps
      .filter((app) => app.lines?.some((line) => line.versions?.length))
      .sort((a, b) => {
        const scoreA = a.lines.length > 1 ? 0 : 1;
        const scoreB = b.lines.length > 1 ? 0 : 1;
        if (scoreA !== scoreB) return scoreA - scoreB;
        return a.name.localeCompare(b.name);
      });
  }, [apps]);

  const stats = useMemo(() => {
    let lines = 0;
    let lts = 0;
    let legacy = 0;
    let versions = 0;
    for (const app of versionedApps) {
      for (const line of app.lines) {
        if (!line.versions?.length) continue;
        lines++;
        if (line.lts) lts++;
        if (line.eol) legacy++;
        versions += line.versions.length;
      }
    }
    return { apps: versionedApps.length, lines, lts, legacy, versions };
  }, [versionedApps]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    const out: Array<{ app: MarketApp; lines: Array<{ line: MarketLine; isLatest: boolean }> }> = [];
    for (const app of versionedApps) {
      if (category !== "all" && app.category !== category && !(app.tags || []).includes(category)) continue;
      const nonEmptyLines = app.lines.filter((line) => line.versions?.length);
      if (!nonEmptyLines.length) continue;
      const latestId = nonEmptyLines[nonEmptyLines.length - 1]?.id;
      const ordered = [...nonEmptyLines].reverse().map((line) => ({ line, isLatest: line.id === latestId }));

      const matchingLines = ordered.filter(({ line, isLatest }) => {
        if (lifecycle === "latest" && !isLatest) return false;
        if (lifecycle === "lts" && !line.lts) return false;
        if (lifecycle === "legacy" && !line.eol) return false;
        if (!q) return true;
        const appText = `${app.id} ${app.name} ${app.summary} ${app.summaryEn}`.toLowerCase();
        if (appText.includes(q)) return true;
        const lineText = `${line.id} ${line.label || ""} ${line.versions.join(" ")}`.toLowerCase();
        return lineText.includes(q);
      });

      if (matchingLines.length > 0) {
        out.push({ app, lines: matchingLines });
      }
    }
    return out;
  }, [versionedApps, category, lifecycle, query]);

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <p className="flex items-center gap-2 text-base font-semibold">
            <Archive className="h-4 w-4 text-primary" />
            {t("marketExt.repoTitle")}
          </p>
          <p className="mt-0.5 text-xs text-muted-foreground">{t("marketExt.repoSubtitle")}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2 text-xs">
          <Badge variant="secondary">{t("marketExt.repoStatApps")} {stats.apps}</Badge>
          <Badge variant="secondary">{t("marketExt.repoStatLines")} {stats.lines}</Badge>
          <Badge variant="success">{t("marketExt.repoStatLts")} {stats.lts}</Badge>
          <Badge variant="warning">{t("marketExt.repoStatLegacy")} {stats.legacy}</Badge>
          <Badge variant="outline">{t("marketExt.repoStatVersions")} {stats.versions}</Badge>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-[220px] flex-1">
          <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t("marketExt.searchRepo")}
            aria-label={t("marketExt.searchRepo")}
            className="h-10 w-full rounded-lg border bg-background pl-9 pr-3 text-sm"
          />
        </div>
        <Select
          aria-label={t("marketExt.repoAllCategories")}
          value={category}
          onChange={(e) => setCategory(e.target.value)}
          className="h-10 w-auto rounded-lg border bg-background px-3 text-sm"
        >
          <option value="all">{t("marketExt.repoAllCategories")}</option>
          {categories.map((item) => (
            <option key={item.id} value={item.id}>
              {en ? item.en : item.zh}
            </option>
          ))}
        </Select>
        <TabBar aria-label={t("marketExt.repoTitle")}>
          {(
            [
              ["all", t("marketExt.lifecycleAll"), Layers],
              ["latest", t("marketExt.lifecycleLatest"), Sparkles],
              ["lts", t("marketExt.lifecycleLts"), ShieldCheck],
              ["legacy", t("marketExt.lifecycleLegacy"), History],
            ] as const
          ).map(([id, label, Icon]) => (
            <TabBarItem key={id} active={lifecycle === id} onClick={() => setLifecycle(id)}>
              <Icon className="h-3.5 w-3.5" />
              {label}
            </TabBarItem>
          ))}
        </TabBar>
      </div>

      <div className="space-y-3">
        {filtered.map(({ app, lines }) => {
          const check = checks.get(app.id);
          const installed = new Set(check?.installed || []);
          return (
            <Card key={app.id} className="overflow-hidden">
              <CardContent className="space-y-3 p-4">
                <div className="flex flex-wrap items-start gap-3">
                  <AppAvatar id={app.id} name={app.name} small />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <p className="font-semibold">{app.name}</p>
                      <Badge variant="outline">{kindLabel(app.kind)}</Badge>
                      <Badge variant="secondary">{t("marketExt.linesCount", { n: lines.length })}</Badge>
                      {app.website && (
                        <a
                          href={app.website}
                          target="_blank"
                          rel="noreferrer noopener"
                          className="text-muted-foreground hover:text-primary"
                          aria-label={app.website}
                        >
                          <ExternalLink className="h-3.5 w-3.5" />
                        </a>
                      )}
                    </div>
                    <p className="mt-0.5 text-xs text-muted-foreground">{en ? app.summaryEn : app.summary}</p>
                    <div className="mt-1.5 flex flex-wrap items-center gap-x-4 gap-y-1 text-micro text-muted-foreground">
                      {app.sources?.length ? (
                        <span>
                          {t("marketExt.sourcesLabel")}: <span className="font-mono">{app.sources.join(", ")}</span>
                        </span>
                      ) : null}
                      <span>
                        {t("marketExt.checksumLabel")}: {app.checksum === "none" ? t("marketExt.checksumHttps") : app.checksum}
                      </span>
                    </div>
                  </div>
                </div>

                <div className="grid gap-2 md:grid-cols-2 xl:grid-cols-3">
                  {lines.map(({ line, isLatest }) => {
                    const lc = check?.lines.find((item) => item.line === line.id);
                    const dotColor =
                      lc?.status === "ok"
                        ? "bg-success"
                        : lc?.status === "warn" || lc?.status === "deps"
                          ? "bg-warning"
                          : lc?.status === "blocked"
                            ? "bg-destructive"
                            : "bg-muted-foreground/40";
                    const lineTitle = line.label && !/[一-鿿]/.test(line.label) ? line.label : line.id;
                    const primaryVersion = line.versions[0];
                    return (
                      <div
                        key={line.id}
                        className={cn(
                          "flex flex-col gap-2 rounded-lg border p-3 transition-colors",
                          isLatest ? "border-primary/30 bg-primary/[0.03]" : line.eol ? "border-warning/30 bg-warning/[0.02]" : "bg-card",
                        )}
                      >
                        <div className="flex items-center gap-2">
                          <span className={cn("h-2 w-2 shrink-0 rounded-full", dotColor)} />
                          <span className="font-semibold text-sm">{lineTitle}</span>
                          <div className="ml-auto flex flex-wrap items-center gap-1">
                            {isLatest && !line.eol && <Badge variant="default">{t("marketExt.badgeLatest")}</Badge>}
                            {line.lts && <Badge variant="success">{t("marketExt.badgeLts")}</Badge>}
                            {line.eol && <Badge variant="warning">{t("marketExt.badgeLegacy")}</Badge>}
                          </div>
                        </div>

                        <div className="flex flex-wrap items-center gap-1.5">
                          {line.versions.map((ver) => {
                            const isInst = installed.has(ver);
                            return (
                              <PlainButton
                                key={ver}
                                type="button"
                                onClick={() => onSelectVersion(app, line.id, ver)}
                                className={cn(
                                  "inline-flex items-center gap-1 rounded-md border px-2 py-0.5 font-mono text-xs transition-colors hover:border-primary hover:bg-primary/10 hover:text-primary",
                                  isInst ? "border-success/40 bg-success/10 text-success" : "bg-background text-foreground",
                                )}
                                title={t("marketExt.installVersion", { version: ver })}
                              >
                                {isInst && <CheckCircle2 className="h-3 w-3 shrink-0" />}
                                <span>{ver}</span>
                              </PlainButton>
                            );
                          })}
                          <Button
                            size="sm"
                            variant="ghost"
                            className="ml-auto h-7 px-2 text-xs"
                            onClick={() => onSelectVersion(app, line.id, primaryVersion)}
                          >
                            <Download className="h-3.5 w-3.5" />
                            {t("marketExt.installPick")}
                          </Button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </CardContent>
            </Card>
          );
        })}

        {!filtered.length && (
          <p className="rounded-lg border border-dashed p-8 text-center text-sm text-muted-foreground">
            {t("marketExt.noMatchingRepo")}
          </p>
        )}
      </div>
    </div>
  );
}
