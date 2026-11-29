import { ErrorNotice } from "@/components/error-notice";
import { useState } from "react";

import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { errorMessage, responseError } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import "@/i18n/pages/k8s-api-audit";
import { formatBytes } from "@/lib/utils";
import type { K8sCluster } from "./k8s-format";
import { TaskView } from "./k8s-storage-ops";

type AuditServer = { hostId: string; name: string; enabled: boolean; logBytes: number; error?: string };
export type ApiAuditInfo = { supported: boolean; reason?: string; enabled: boolean; servers: AuditServer[] };

/** state is the cluster's overall audit state from its servers. */
export function auditState(info: ApiAuditInfo): "on" | "off" | "partly" {
  const on = info.servers.filter((server) => server.enabled).length;
  if (on === 0) return "off";
  return on === info.servers.length ? "on" : "partly";
}

/** The cluster's API Server audit log (log audit LA6). */
export function ClusterApiAudit({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [taskId, setTaskId] = useState("");
  const managed = cluster.mode === "agent" && cluster.platform === "K3s";
  const info = useV8Query(`k8s-api-audit:${cluster.id}`, async () => {
    const response = await v8Api.call<{ success: boolean; info?: ApiAuditInfo; message?: string }>("GET", `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/api-audit`);
    if (!response.success || !response.info) throw responseError(response, t);
    return response.info;
  }, [cluster.id], { enabled: open && managed, retry: 0 });
  const data = info.data;
  const apply = async (enable: boolean) => {
    const n = data?.servers.length || 0;
    const ok = await confirm(t(enable ? "k8sApiAudit.confirmEnable" : "k8sApiAudit.confirmDisable", { n }), { title: t(enable ? "k8sApiAudit.confirmEnableTitle" : "k8sApiAudit.confirmDisableTitle"), confirmLabel: t("k8sApiAudit.start") });
    if (!ok) return;
    setBusy(true);
    try {
      const response = await v8Api.call<{ success: boolean; task?: { id: string }; message?: string }>("POST", `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/api-audit`, { enable });
      if (!response.success || !response.task) throw responseError(response, t);
      setTaskId(response.task.id);
      toast(t("k8sApiAudit.started"));
    } catch (reason) {
      toast(t("k8sApiAudit.failed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const state = data ? auditState(data) : "off";
  return (
    <section className="space-y-2">
      <p className="font-medium">{t("k8sApiAudit.title")}</p>
      <p className="text-xs text-muted-foreground">{t("k8sApiAudit.intro")}</p>
      {!managed ? (
        <p className="rounded-md bg-muted/40 px-3 py-2 text-xs text-muted-foreground">{t("k8sApiAudit.imported")}</p>
      ) : !open ? (
        <Button size="sm" variant="outline" onClick={() => setOpen(true)}>{t("k8sApiAudit.check")}</Button>
      ) : info.error ? (
        <ErrorNotice error={info.error} onRetry={info.reload} compact />
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{t("k8sApiAudit.loading")}</p>
      ) : (
        <div className="space-y-2 text-xs">
          <ul className="divide-y rounded-md border">
            {data.servers.map((server) => (
              <li key={server.hostId} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                <span className="min-w-0 truncate font-medium">{server.name}</span>
                {server.error ? (
                  <span className="text-destructive">{server.error}</span>
                ) : (
                  <span className="flex items-center gap-2 text-muted-foreground">
                    {server.logBytes > 0 && <span>{t("k8sApiAudit.logSize", { size: formatBytes(server.logBytes) })}</span>}
                    <Badge variant={server.enabled ? "success" : "secondary"}>{t(server.enabled ? "k8sApiAudit.on" : "k8sApiAudit.off")}</Badge>
                  </span>
                )}
              </li>
            ))}
          </ul>
          <div className="flex flex-wrap items-center gap-2">
            {state !== "on" && <Button size="sm" disabled={busy || Boolean(taskId)} onClick={() => void apply(true)}>{t("k8sApiAudit.enable")}</Button>}
            {state !== "off" && <Button size="sm" variant="outline" disabled={busy || Boolean(taskId)} onClick={() => void apply(false)}>{t("k8sApiAudit.disable")}</Button>}
            {state === "partly" && <Badge variant="warning">{t("k8sApiAudit.partly")}</Badge>}
          </div>
          <p className="text-muted-foreground">{t("k8sApiAudit.newInstalls")}</p>
        </div>
      )}
      {taskId && <div className="rounded-md border p-3 text-sm"><TaskView cluster={cluster} taskId={taskId} /></div>}
      {confirmDialog}
    </section>
  );
}
