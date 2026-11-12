// The top of the hosts page: counts, filters and the add buttons.
import { ErrorNotice } from "@/components/error-notice";
import { BookOpen, RefreshCw, Plus, Upload } from "lucide-react";
import { Button } from "@/components/ui/button";
import { localize } from "@/i18n";
import { AgentUpgradePanel } from "@/pages/agent-upgrade";
import type { HostsController } from "@/pages/hosts-page";

export function HostsHeader({ fm }: { fm: HostsController }) {
  const { hosts, isAdmin, onNavigate, setBackupConfig, setDraft, setEditing, setFormOpen, setImportOpen, t } = fm;
  return (
    <>
      <div className="flex flex-wrap items-center gap-3">
        <p className="text-sm text-muted-foreground">
          {hosts.loading ? t("core.loading") : localize("共 {count} 台服务器", "{count} servers", { count: hosts.data?.hosts.length || 0 })}
        </p>
        <div className="ml-auto flex gap-2">
          <Button variant="outline" onClick={() => onNavigate("/agent-guide")}>
            <BookOpen className="h-4 w-4" />
            {localize("Agent 接入指南", "Agent setup guide")}
          </Button>
          {isAdmin && (
            <Button onClick={() => { setEditing(null); setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "", enabled: true }); setBackupConfig(true); setFormOpen(true); }}>
              <Plus className="h-4 w-4" />
              {localize("添加主机", "Add host")}
            </Button>
          )}
          {isAdmin && (
            <Button variant="outline" onClick={() => setImportOpen(true)}>
              <Upload className="h-4 w-4" />
              {localize("批量导入", "Import")}
            </Button>
          )}
          <Button variant="outline" onClick={hosts.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("hosts.refresh")}
          </Button>
        </div>
      </div>
      {hosts.error && (
        <ErrorNotice error={hosts.error} onRetry={hosts.reload} compact />
      )}
      {isAdmin && <AgentUpgradePanel />}
    </>
  );
}
