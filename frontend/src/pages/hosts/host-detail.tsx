// One host's details: its system, services, software, assets, timeline and
// what depends on it.
import { ErrorNotice } from "@/components/error-notice";
import { HostProfileCard } from "@/pages/host-profile";
import { HostAssetChanges } from "@/pages/host-assets";
import { AgentDiagnosePanel } from "@/pages/agent-diagnose";
import { Loader2 } from "lucide-react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { localize } from "@/i18n";
import { HostImpact, HostTimeline } from "@/pages/host-story";
import { EmptyState, ServiceTable, SoftwareTable, SystemOverview } from "@/pages/hosts/shared";
import type { HostsController } from "@/pages/hosts-page";

export function HostDetail({ fm }: { fm: HostsController }) {
  const { capabilities, isAdmin, onNavigate, selectedHost, selectedHostId, system, t } = fm;
  return (
    <div className="space-y-4">
      {selectedHost?.id && selectedHost.enabled !== false && selectedHost.connectionMode === "agent" && !capabilities.loading && (capabilities.error || capabilities.data?.agent.status !== "online") && <AgentDiagnosePanel hostId={selectedHost.id} />}
      {selectedHost?.enabled === false ? (<div role="status" className="rounded-md border p-3 text-sm">{localize("主机已停用：管理员可编辑元数据、重新启用；业务访问继续被拒绝。地址：{address} · 连接方式：{mode} · 未检测连接状态", "The host is disabled: admins can edit its details or re-enable it; access stays refused. Address: {address} · connection: {mode} · connection not checked", { address: selectedHost.address, mode: String(selectedHost.connectionMode) })}</div>) : !selectedHostId ? (
        <EmptyState label={t("common.chooseHost")} />
      ) : capabilities.loading ? (
        <div className="flex justify-center py-12">
          <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
        </div>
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
              {localize("资产", "Assets")}
            </TabsTrigger>
            <TabsTrigger value="timeline">
              {localize("时间线", "Timeline")}
            </TabsTrigger>
            <TabsTrigger value="impact">
              {localize("影响面", "Impact")}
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
