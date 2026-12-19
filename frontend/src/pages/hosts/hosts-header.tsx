// The top of the hosts page: counts, filters and the add buttons.
import { PageActions } from "@/components/page-shell";
import { Suspense, lazy, useState } from "react";
import { ErrorNotice } from "@/components/error-notice";
import { BookOpen, Cloud, RefreshCw, Plus, Upload } from "lucide-react";
import "@/i18n/pages/cloud-sync";
import { Button } from "@/components/ui/button";
import { localize } from "@/i18n";
import { AgentUpgradePanel } from "@/pages/agent-upgrade";
import { LongOfflineNotice } from "@/pages/hosts/long-offline";
import type { HostsController } from "@/pages/hosts-page";
import "@/i18n/pages/hosts-header";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-hosts";

const CloudSyncDialog = lazy(() => import("@/pages/hosts/cloud-sync-dialog"));

export function HostsHeader({ fm }: { fm: HostsController }) {
  const { hosts, isAdmin, onNavigate, setBackupConfig, setDraft, setEditing, setFormOpen, setImportOpen, t } = fm;
  const [cloudSyncOpen, setCloudSyncOpen] = useState(false);
  return (
    <>
      <div className="flex flex-wrap items-center gap-3">
        <p className="text-sm text-muted-foreground">
          {hosts.loading ? t("core.loading") : translate("hostsHeader.servers", { count: hosts.data?.hosts.length || 0 })}
        </p>
        <PageActions primary={isAdmin && (
            <Button onClick={() => { setEditing(null); setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "", enabled: true }); setBackupConfig(true); setFormOpen(true); }}>
              <Plus className="h-4 w-4" />
              {translate("hostsHeader.addHost")}
            </Button>
          )}>
          <Button variant="outline" onClick={hosts.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("hosts.refresh")}
          </Button>
          {isAdmin && (
            <Button variant="outline" onClick={() => setImportOpen(true)}>
              <Upload className="h-4 w-4" />
              {translate("hostsHeader.import")}
            </Button>
          )}
          {isAdmin && (
            <Button variant="outline" onClick={() => setCloudSyncOpen(true)}>
              <Cloud className="h-4 w-4" />
              {t("cloudSync.button")}
            </Button>
          )}
          <Button variant="outline" onClick={() => onNavigate("/agent-guide")}>
            <BookOpen className="h-4 w-4" />
            {translate("hostsHeader.agentSetupGuide")}
          </Button>
        </PageActions>
      </div>
      {hosts.error && (
        <ErrorNotice error={hosts.error} onRetry={hosts.reload} compact />
      )}
      {isAdmin && <AgentUpgradePanel />}
      <LongOfflineNotice fm={fm} />
      {isAdmin && cloudSyncOpen && (
        <Suspense fallback={null}>
          <CloudSyncDialog open={cloudSyncOpen} onOpenChange={setCloudSyncOpen} onSynced={hosts.reload} />
        </Suspense>
      )}
    </>
  );
}
