import { useEffect, useState } from "react";
import { FileText, Loader2, RefreshCw, RotateCcw, Server, ShieldCheck, Square, Play } from "lucide-react";
import { v8Api, type V8ServiceActionRequest } from "@/api/v8";
import { coreApi } from "@/api/core";
import { useAsync } from "@/hooks/use-async";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Drawer, DrawerClose, DrawerContent } from "@/components/ui/drawer";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { actionLabel, statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { hasCapability } from "@/api/capabilities";

function statusVariant(status?: string) {
  if (status === "active" || status === "running") return "success" as const;
  if (status === "failed" || status === "dead") return "danger" as const;
  return "warning" as const;
}

export function ServicesPage({ hostId: preferredHostId, locked = false, hostReady: requestedHostReady, hostReadyMessage: requestedHostReadyMessage }: { hostId?: string; locked?: boolean; hostReady?: boolean; hostReadyMessage?: string } = {}) {
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const activeHostId = preferredHostId || selectedHostId;
  const { toast } = useToast();
  const hosts = useAsync(v8Api.listHosts, []);
  useEffect(() => { if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id); }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  const services = useAsync(() => activeHostId ? v8Api.listHostServices(activeHostId) : Promise.reject(new Error(t("common.chooseHost"))), [activeHostId, t]);
  const capabilities = useAsync(() => activeHostId ? v8Api.getHostCapabilities(activeHostId) : Promise.resolve(undefined), [activeHostId]);
  const selectedHost = hosts.data?.hosts.find((host) => host.id === activeHostId);
  const connectionMode = String(selectedHost?.connectionMode || "agent").toLowerCase();
  const agent = capabilities.data?.agent;
  const capabilityReady = Boolean(activeHostId && capabilities.data && !capabilities.error && (connectionMode === "direct" || agent?.status === "online") && (connectionMode === "direct" || hasCapability(agent?.capabilities, "services")));
  const effectiveHostReady = requestedHostReady ?? capabilityReady;
  const effectiveHostReadyMessage = requestedHostReadyMessage || (capabilities.loading ? t("core.loading") : capabilities.error ? errorMessage(capabilities.error, t) : capabilityReady ? "" : capabilities.data ? t("core.noCapability") : t("core.offlineHint"));
  const [logsService, setLogsService] = useState<string | null>(null);
  const logs = useAsync(() => logsService && activeHostId ? v8Api.getServiceLogs(activeHostId, logsService) : Promise.reject(new Error(t("services.noService"))), [logsService, activeHostId, t]);
  const [pending, setPending] = useState<{ service: string; action: V8ServiceActionRequest["action"] | "reload" | "enable" | "disable" } | null>(null);
  const [advancedService, setAdvancedService] = useState("");
  const [acting, setActing] = useState(false);

  async function confirmAction() {
    if (!pending || !activeHostId || !effectiveHostReady) return;
    setActing(true);
    try {
      if (["start", "stop", "restart"].includes(pending.action)) {
        await v8Api.serviceAction(activeHostId, pending.service, { action: pending.action, confirm: true });
      } else {
        await coreApi.runOperation(activeHostId, "services", { area: "services", action: pending.action, name: pending.service, confirm: true });
      }
      toast(t("services.operationSubmitted"), t("services.operationSubmittedDescription", { service: pending.service, action: actionLabel(pending.action, t) }));
      setPending(null);
      services.reload();
    } catch (error) {
      toast(t("services.operationFailed"), errorMessage(error, t));
    } finally {
      setActing(false);
    }
  }

  return <div className="space-y-6">
    <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end"><div><p className="text-2xl font-semibold tracking-tight">{t("services.title")}</p><p className="mt-1 text-sm text-muted-foreground">{t("services.description")}</p></div><div className="flex gap-2">{!locked && <select aria-label={t("common.selectHost")} value={activeHostId} onChange={(event) => setSelectedHostId(event.target.value)} className="h-10 rounded-md border bg-background px-3 text-sm"><option value="">{t("common.selectHost")}</option>{hosts.data?.hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</select>}<Button variant="outline" onClick={services.reload}><RefreshCw className="h-4 w-4" />{t("common.refresh")}</Button></div></div>
    {!effectiveHostReady && <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30"><CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">{effectiveHostReadyMessage}</CardContent></Card>}
    <Card><CardHeader><CardTitle>高级服务动作</CardTitle><CardDescription>重新加载和开机启动设置沿用受控 Operations 接口，并由后端再次校验权限。</CardDescription></CardHeader><CardContent className="flex flex-wrap gap-2"><select aria-label="选择服务" value={advancedService} onChange={(event) => setAdvancedService(event.target.value)} className="h-10 rounded-md border bg-background px-3 text-sm"><option value="">选择服务</option>{services.data?.services.map((service) => <option key={service.name} value={service.name}>{service.name}</option>)}</select>{["reload", "enable", "disable"].map((action) => <Button key={action} size="sm" variant="outline" disabled={!effectiveHostReady || !advancedService || acting || !services.data?.services.find((service) => service.name === advancedService)?.canRestart} onClick={() => setPending({ service: advancedService, action: action as "reload" | "enable" | "disable" })}>{actionLabel(action, t)}</Button>)}</CardContent></Card>
    <Card><CardHeader><div className="flex items-center justify-between"><div><CardTitle>{t("services.directory")}</CardTitle><CardDescription>{t("services.capabilityCount", { count: services.data?.services.length ?? 0 })}</CardDescription></div><Badge variant="outline"><ShieldCheck className="mr-1 h-3.5 w-3.5" />{t("common.permission")} + {t("common.audit")}</Badge></div></CardHeader><CardContent>{services.loading ? <div className="flex justify-center py-12"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div> : services.error ? <p className="py-10 text-sm text-muted-foreground">{t("services.dataUnavailable", { message: errorMessage(services.error, t) })}</p> : <Table><TableHeader><TableRow><TableHead>{t("common.service")}</TableHead><TableHead>{t("common.status")}</TableHead><TableHead>{t("common.permission")}</TableHead><TableHead className="text-right">{t("common.operation")}</TableHead></TableRow></TableHeader><TableBody>{services.data?.services.map((service) => { const name = service.name; const serviceStatus = service.status || "unknown"; return <TableRow key={name}><TableCell className="font-medium">{name}</TableCell><TableCell><Badge variant={statusVariant(serviceStatus)}>{statusLabel(serviceStatus, t)}</Badge></TableCell><TableCell className="text-xs text-muted-foreground">{service.canViewLogs ? t("common.readLog") : t("common.noLogPermission")}{service.canRestart ? " · " + t("common.canChange") : " · " + t("common.readOnlyPermission")}</TableCell><TableCell><div className="flex justify-end gap-1"><Button variant="ghost" size="sm" disabled={!effectiveHostReady || !service.canViewLogs} onClick={() => setLogsService(name)}><FileText className="h-4 w-4" />{t("common.logs")}</Button><Button variant="ghost" size="sm" disabled={!effectiveHostReady || !service.canStart} onClick={() => setPending({ service: name, action: "start" })}><Play className="h-4 w-4" />{t("common.start")}</Button><Button variant="ghost" size="sm" disabled={!effectiveHostReady || !service.canStop} onClick={() => setPending({ service: name, action: "stop" })}><Square className="h-4 w-4" />{t("common.stop")}</Button><Button variant="ghost" size="sm" disabled={!effectiveHostReady || !service.canRestart} onClick={() => setPending({ service: name, action: "restart" })}><RotateCcw className="h-4 w-4" />{t("common.restart")}</Button></div></TableCell></TableRow>; })}</TableBody></Table>}</CardContent></Card>
    <Dialog open={Boolean(pending)} onOpenChange={(open) => !open && setPending(null)}><DialogContent><DialogHeader><DialogTitle>{t("services.confirmTitle")}</DialogTitle><DialogDescription>{t("services.confirmDescription", { service: pending?.service || t("common.service"), action: actionLabel(pending?.action, t) })}</DialogDescription></DialogHeader><div className="flex justify-end gap-2"><Button variant="outline" onClick={() => setPending(null)}>{t("common.cancel")}</Button><Button variant={pending?.action === "stop" ? "destructive" : "default"} disabled={acting} onClick={confirmAction}>{acting && <Loader2 className="h-4 w-4 animate-spin" />}{t("common.confirm")}</Button></div></DialogContent></Dialog>
    <Drawer open={Boolean(logsService)} onOpenChange={(open) => !open && setLogsService(null)}><DrawerContent><div className="flex items-start justify-between"><div><p className="text-lg font-semibold">{t("services.logsTitle")}</p><p className="mt-1 text-sm text-muted-foreground">{t("services.logsDescription", { service: logsService || "—" })}</p></div><DrawerClose asChild><Button variant="ghost" size="icon" aria-label={t("common.close")}>×</Button></DrawerClose></div><pre className="mt-6 max-h-[70vh] overflow-auto rounded-lg bg-slate-950 p-4 text-xs leading-6 text-slate-200">{logs.loading ? t("common.loading") : logs.error ? errorMessage(logs.error, t) : logs.data?.lines.join("\n") || t("docker.noLogs")}</pre></DrawerContent></Drawer>
    <Card className="bg-muted/30"><CardContent className="flex items-center gap-3 pt-5 text-sm text-muted-foreground"><Server className="h-4 w-4 text-primary" />{t("services.stateAndLogs")}</CardContent></Card>
  </div>;
}
