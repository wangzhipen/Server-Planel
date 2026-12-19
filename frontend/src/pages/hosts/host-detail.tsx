// One host's details: its system, services, software, assets, timeline and
// what depends on it.
import { EmptyState, LoadingState } from "@/components/ui/states";
import { ErrorNotice } from "@/components/error-notice";
import { HostProfileCard } from "@/pages/host-profile";
import { HostAssetChanges } from "@/pages/host-assets";
import { AgentDiagnosePanel } from "@/pages/agent-diagnose";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { localize } from "@/i18n";
import { HostImpact, HostTimeline } from "@/pages/host-story";
import { ServiceTable, SoftwareTable, SystemOverview } from "@/pages/hosts/shared";
import type { HostsController } from "@/pages/hosts-page";
import "@/i18n/pages/host-detail";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-hosts";

export function HostDetail({ fm }: { fm: HostsController }) {
  const { capabilities, isAdmin, onNavigate, selectedHost, selectedHostId, system, t } = fm;
  return (
    <div className="space-y-4">
      {selectedHost?.id && selectedHost.enabled !== false && selectedHost.connectionMode === "agent" && !capabilities.loading && (capabilities.error || capabilities.data?.agent.status !== "online") && <AgentDiagnosePanel hostId={selectedHost.id} canRepair={isAdmin && !/windows/i.test(String(selectedHost.os ?? ""))} />}
      {selectedHost?.enabled === false ? (<div role="status" className="rounded-md border p-3 text-sm">{translate("hostDetail.theHostIsDisabled", { address: selectedHost.address, mode: String(selectedHost.connectionMode) })}</div>) : !selectedHostId ? (
        <EmptyState title={t("common.chooseHost")} />
      ) : capabilities.loading ? (
        <LoadingState />
      ) : capabilities.error ? (
        <ErrorNotice error={capabilities.error} onRetry={capabilities.reload} compact className="my-6" />
      ) : (
        <Tabs defaultValue={typeof window !== "undefined" && new URLSearchParams(window.location.search).get("detail") === "assets" ? "assets" : "system"}>
          <TabsList className="max-w-full justify-start overflow-x-auto overflow-y-hidden [&>button]:shrink-0 [&>button]:whitespace-nowrap">
            <TabsTrigger value="system">
              {t("hosts.systemOverview")}
            </TabsTrigger>
            <TabsTrigger value="services">
              {t("hosts.serviceCapabilities")}
            </TabsTrigger>
            <TabsTrigger value="software">
              {t("hosts.softwareDiscovery")}
            </TabsTrigger>
            <TabsTrigger value="assets">
              {translate("hostDetail.assets")}
            </TabsTrigger>
            <TabsTrigger value="timeline">
              {translate("hostDetail.timeline")}
            </TabsTrigger>
            <TabsTrigger value="impact">
              {translate("hostDetail.impact")}
            </TabsTrigger>
          </TabsList>
          <TabsContent value="system">
            <SystemOverview
              capabilities={capabilities.data}
              system={system}
              hostId={selectedHostId}
              isAdmin={isAdmin}
            />
          </TabsContent>
          <TabsContent value="services">
            <ServiceTable capabilities={capabilities.data} />
          </TabsContent>
          <TabsContent value="software">
            <SoftwareTable capabilities={capabilities.data} />
          </TabsContent>
          <TabsContent value="assets">
            <div className="space-y-4">
              <HostProfileCard hostId={selectedHostId} isAdmin={isAdmin} />
              <HostAssetChanges hostId={selectedHostId} isAdmin={isAdmin} />
            </div>
          </TabsContent>
          <TabsContent value="timeline">
            <HostTimeline hostId={selectedHostId} hostName={selectedHost?.name || selectedHostId} onNavigate={onNavigate} />
          </TabsContent>
          <TabsContent value="impact">
            <HostImpact hostId={selectedHostId} onNavigate={onNavigate} />
          </TabsContent>
        </Tabs>
      )}
    </div>
  );
}
