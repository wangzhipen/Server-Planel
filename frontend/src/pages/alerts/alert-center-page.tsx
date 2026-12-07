// The alert center and its tabs.
import { ModuleTabs } from "@/components/ui/module-tabs";
import { NotifyHealthBanner } from "@/pages/notify-health";
import { PageActions } from "@/components/page-shell";
import { useMemo, useState } from "react";
import { RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { NoiseCard } from "@/pages/alert-remedy";
import { AutopilotSettings } from "@/pages/aiops-autopilot";
import { CapacityReport } from "@/pages/capacity-report";
import { AlertStats } from "@/pages/alert-stats";
import { FatigueCard } from "@/pages/alert-tuning";
import { alertHostName, type HostOption } from "@/pages/alerts/shared";
import "@/i18n/pages/alert-hosts";
import { EventsTab } from "@/pages/alerts/events-tab";
import { InsightsTab } from "@/pages/alerts/insights-tab";
import { RulesTab } from "@/pages/alerts/rules-tab";
import { WatchesCard } from "@/pages/alerts/watches";
import { SilencesTab } from "@/pages/alerts/silences-tab";
import { PoliciesTab } from "@/pages/alerts/policies-tab";
import "@/i18n/pages/alert-center-page";

type AlertTab = "events" | "insights" | "stats" | "rules" | "silences" | "policies" | "autopilot";

export function AlertCenterPage({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t, tx } = useI18n();
  const [tab, setTabState] = useState<AlertTab>(() => linkedTab(new URLSearchParams(window.location.search).get("tab")));
  const setTab = (next: AlertTab) => {
    setTabState(next);
    try {
      const url = new URL(window.location.href);
      if (next === "events") url.searchParams.delete("tab");
      else url.searchParams.set("tab", next);
      window.history.replaceState(null, "", url.pathname + url.search + url.hash);
    } catch { /* ignore history errors */ }
  };
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
  const [refresh, setRefresh] = useState(0);
  const reload = () => setRefresh((value) => value + 1);
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const hostOptions = useMemo(() => ((hosts.data?.hosts || []) as HostOption[]), [hosts.data]);
  const hostName = (id?: string) => alertHostName(id, hosts.data ? hostOptions : undefined, (shortId) => t("alertHosts.deleted", { id: shortId }));
  return (
    <div className="space-y-6">
      {isAdmin && <NotifyHealthBanner onNavigate={onNavigate} />}
      <PageActions><Button variant="outline" size="sm" onClick={reload}><RefreshCw className="h-4 w-4" />{t("alertCenterPage.refresh")}</Button></PageActions>
      <ModuleTabs label={t("alertCenterPage.view")} value={tab} onValueChange={setTab} items={[
            { value: "events", label: t("alertCenterPage.alerts") },
            { value: "insights", label: t("alertCenterPage.trends") },
            { value: "stats", label: t("alertCenterPage.statistics") },
            { value: "rules", label: t("alertCenterPage.hostRules") },
            { value: "silences", label: t("alertCenterPage.silencesWindows") },
            ...(isAdmin ? [{ value: "policies" as const, label: t("alertCenterPage.routingPolicies") }, { value: "autopilot" as const, label: t("alertCenterPage.briefAutopilot") }] : []),
          ]} />
      <p className="text-sm text-muted-foreground">{t("alertCenterPage.alertsFromHostMonitoring")}</p>
      {tab === "events" && <EventsTab tx={tx} refresh={refresh} reload={reload} hosts={hostOptions} hostName={hostName} onNavigate={onNavigate} onSilences={() => setTab("silences")} />}
      {tab === "insights" && <div className="space-y-4"><NoiseCard refresh={refresh} hostName={hostName} onRules={() => setTab("rules")} onChanged={reload} /><InsightsTab tx={tx} refresh={refresh} hostName={hostName} /><CapacityReport refresh={refresh} onNavigate={onNavigate} /></div>}
      {tab === "stats" && <div className="space-y-4"><AlertStats refresh={refresh} hostName={hostName} /><FatigueCard refresh={refresh} hostName={hostName} /></div>}
      {tab === "rules" && <div className="space-y-4"><RulesTab tx={tx} refresh={refresh} reload={reload} hosts={hostOptions} hostName={hostName} onNavigate={onNavigate} />{isAdmin && <WatchesCard hosts={hostOptions} hostName={hostName} />}</div>}
      {tab === "silences" && <SilencesTab tx={tx} refresh={refresh} reload={reload} hosts={hostOptions} hostName={hostName} />}
      {tab === "policies" && isAdmin && <PoliciesTab tx={tx} refresh={refresh} hosts={hostOptions} />}
      {tab === "autopilot" && isAdmin && <AutopilotSettings hosts={hostOptions} hostName={hostName} />}
    </div>
  );
}

/** The tab a link (?tab=…) opens. */
function linkedTab(value: string | null): AlertTab {
  if (value === "insights" || value === "stats" || value === "rules" || value === "silences" || value === "policies" || value === "autopilot") return value;
  return "events";
}
