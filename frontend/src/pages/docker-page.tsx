import { useEffect, useState } from "react";
import { Box, Container, FileText, Loader2, RefreshCw, Server, ShieldCheck, X } from "lucide-react";
import { v8Api, type V8DockerAction } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Drawer, DrawerClose, DrawerContent } from "@/components/ui/drawer";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { hasCapability } from "@/api/capabilities";

export function DockerPage({ hostId: preferredHostId, locked = false, hostReady: requestedHostReady, hostReadyMessage: requestedHostReadyMessage }: { hostId?: string; locked?: boolean; hostReady?: boolean; hostReadyMessage?: string } = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const activeHostId = preferredHostId || selectedHostId;
  const hosts = useAsync(v8Api.listHosts, []);
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id);
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  const snapshot = useAsync(() => activeHostId ? v8Api.getDockerSnapshot(activeHostId) : Promise.reject(new Error(t("common.chooseHost"))), [activeHostId, t]);
  const [logsContainer, setLogsContainer] = useState<string | null>(null);
  const [pendingAction, setPendingAction] = useState<{ action: string; containerId?: string; imageId?: string } | null>(null);
  const [inspect, setInspect] = useState("");
  const [volumes, setVolumes] = useState("");
  const [selectedImage, setSelectedImage] = useState("");
  const [composeFile, setComposeFile] = useState("");
  const [acting, setActing] = useState(false);
  const logs = useAsync(() => logsContainer && activeHostId ? v8Api.getDockerLogs(activeHostId, { query: "?containerId=" + encodeURIComponent(logsContainer) + "&tail=100" }) : Promise.reject(new Error(t("docker.noContainer"))), [logsContainer, activeHostId, t]);
  const selectedHost = hosts.data?.hosts.find((host) => host.id === activeHostId);
  const host = snapshot.data?.host;
  const hostCapabilities = useAsync(() => activeHostId ? v8Api.getHostCapabilities(activeHostId) : Promise.resolve(undefined), [activeHostId]);
  const connectionMode = String(selectedHost?.connectionMode || "agent").toLowerCase();
  const agent = hostCapabilities.data?.agent;
  const capabilityReady = Boolean(activeHostId && hostCapabilities.data && !hostCapabilities.error && (connectionMode === "direct" || agent?.status === "online") && (connectionMode === "direct" || hasCapability(agent?.capabilities, "docker")));
  const effectiveHostReady = requestedHostReady ?? capabilityReady;
  const effectiveHostReadyMessage = requestedHostReadyMessage || (hostCapabilities.loading ? t("core.loading") : hostCapabilities.error ? errorMessage(hostCapabilities.error, t) : capabilityReady ? "" : hostCapabilities.data ? t("core.noCapability") : t("core.offlineHint"));

  async function runDockerAction(action: string, identifiers: { containerId?: string; imageId?: string } = {}, confirm = false) {
    if (!activeHostId || !effectiveHostReady) return;
    setActing(true);
    try {
      const payload: V8DockerAction = { action, containerId: identifiers.containerId || "", imageId: identifiers.imageId || "", composeFile, confirm, tail: 100, volumeName: "" };
      const result = await v8Api.dockerAction(activeHostId, payload);
      const response = result.response as Record<string, unknown> | undefined;
      if (action === "inspect") setInspect(JSON.stringify(response || result, null, 2));
      if (action === "volumes") setVolumes(JSON.stringify(response || result, null, 2));
      toast(t("core.operationSuccess"));
      snapshot.reload();
    } catch (error) { toast(t("core.operationFailed"), errorMessage(error, t)); }
    finally { setActing(false); setPendingAction(null); }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end"><div><p className="text-2xl font-semibold tracking-tight">{t("docker.title")}</p><p className="mt-1 text-sm text-muted-foreground">{t("docker.description")}</p></div><div className="flex gap-2">{!locked && <select aria-label={t("common.selectHost")} value={activeHostId} onChange={(event) => setSelectedHostId(event.target.value)} className="h-10 rounded-md border bg-background px-3 text-sm"><option value="">{t("common.selectHost")}</option>{hosts.data?.hosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}</select>}<Button variant="outline" onClick={snapshot.reload} disabled={!effectiveHostReady}><RefreshCw className="h-4 w-4" />{t("common.refresh")}</Button></div></div>
      {!effectiveHostReady && <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30"><CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">{effectiveHostReadyMessage}</CardContent></Card>}
      <section className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4"><Summary icon={Server} label={t("common.host")} value={selectedHost?.name || "—"} /><Summary icon={Box} label={t("docker.dockerStatus")} value={host ? statusLabel(host.status, t) : "—"} /><Summary icon={Container} label={t("docker.containers")} value={snapshot.data ? String(snapshot.data.containers.length) : "—"} /><Summary icon={FileText} label={t("docker.images")} value={snapshot.data ? String(snapshot.data.images.length) : "—"} /></section>
      <Card><CardHeader><div className="flex items-center justify-between"><div><CardTitle>{t("docker.container")}</CardTitle><CardDescription>{selectedHost?.address || t("common.chooseHost")}</CardDescription></div>{host && <Badge variant={host.running ? "success" : "warning"}>{host.running ? t("docker.running") : t("docker.notRunning")}</Badge>}</div></CardHeader><CardContent>{snapshot.loading ? <div className="flex justify-center py-12"><Loader2 className="h-5 w-5 animate-spin" /></div> : snapshot.error ? <p className="py-10 text-sm text-muted-foreground">{t("docker.dataUnavailable", { message: errorMessage(snapshot.error, t) })}</p> : <Table><TableHeader><TableRow><TableHead>{t("docker.containerName")}</TableHead><TableHead>{t("docker.image")}</TableHead><TableHead>{t("common.status")}</TableHead><TableHead>{t("docker.ports")}</TableHead><TableHead className="text-right">{t("common.operation")}</TableHead></TableRow></TableHeader><TableBody>{snapshot.data?.containers.map((container) => <TableRow key={container.containerId}><TableCell><div className="flex items-center gap-2 font-medium"><Container className="h-4 w-4 text-primary" />{container.name || container.containerId}</div></TableCell><TableCell className="text-muted-foreground">{container.image}</TableCell><TableCell><Badge variant={container.status.toLowerCase().includes("up") ? "success" : "warning"}>{statusLabel(container.status, t)}</Badge></TableCell><TableCell className="text-muted-foreground">{container.ports || "—"}</TableCell><TableCell><div className="flex justify-end gap-1"><Button variant="ghost" size="sm" onClick={() => setLogsContainer(container.containerId)}><FileText className="h-4 w-4" />{t("common.logs")}</Button><Button variant="ghost" size="sm" disabled={!effectiveHostReady || acting} onClick={() => void runDockerAction("inspect", { containerId: container.containerId })}><ShieldCheck className="h-4 w-4" />查看详情</Button><Button variant="outline" size="sm" disabled={!effectiveHostReady || acting} onClick={() => setPendingAction({ action: "start", containerId: container.containerId })}>启动</Button><Button variant="outline" size="sm" disabled={!effectiveHostReady || acting} onClick={() => setPendingAction({ action: "restart", containerId: container.containerId })}>重启</Button><Button variant="destructive" size="sm" disabled={!effectiveHostReady || acting} onClick={() => setPendingAction({ action: "remove", containerId: container.containerId })}>删除</Button></div></TableCell></TableRow>)}</TableBody></Table>}</CardContent></Card>
      <Card><CardHeader><CardTitle>{t("docker.images")}</CardTitle><CardDescription>{t("docker.imageDescription")}</CardDescription></CardHeader><CardContent><Table><TableHeader><TableRow><TableHead>{t("docker.repository")}</TableHead><TableHead>{t("docker.tag")}</TableHead><TableHead>{t("docker.id")}</TableHead><TableHead>{t("docker.size")}</TableHead></TableRow></TableHeader><TableBody>{snapshot.data?.images.map((image) => <TableRow key={image.imageId}><TableCell className="font-medium">{image.repository}</TableCell><TableCell>{image.tag}</TableCell><TableCell className="font-mono text-xs text-muted-foreground">{image.imageId}</TableCell><TableCell className="text-muted-foreground">{image.size || "—"}</TableCell></TableRow>)}</TableBody></Table></CardContent></Card>
      <Card><CardHeader><CardTitle>镜像维护</CardTitle><CardDescription>镜像删除使用现有 Docker Controller，并在服务端再次执行存在性、权限和审计检查。</CardDescription></CardHeader><CardContent className="flex flex-wrap gap-2"><select aria-label="选择镜像" value={selectedImage} onChange={(event) => setSelectedImage(event.target.value)} className="h-10 min-w-64 rounded-md border bg-background px-3 text-sm"><option value="">选择镜像</option>{snapshot.data?.images.map((image) => <option key={image.imageId} value={image.imageId}>{image.repository}:{image.tag}</option>)}</select><Button variant="destructive" disabled={!effectiveHostReady || !selectedImage || acting} onClick={() => setPendingAction({ action: "image_remove", imageId: selectedImage })}>删除镜像</Button></CardContent></Card>
      <Card><CardHeader><div className="flex items-center justify-between"><div><CardTitle>Docker 数据卷</CardTitle><CardDescription>通过 Agent 获取真实数据；敏感字段由服务端过滤。</CardDescription></div><Button variant="outline" onClick={() => void runDockerAction("volumes")} disabled={!effectiveHostReady || acting}><RefreshCw className="h-4 w-4" />刷新</Button></div></CardHeader><CardContent><Output value={volumes} placeholder="暂无数据卷信息" /></CardContent></Card>
      <Card><CardHeader><CardTitle>Compose 工作台</CardTitle><CardDescription>仅允许受控 Compose 根目录中的文件，所有变更通过 Agent 协议执行。</CardDescription></CardHeader><CardContent className="space-y-3"><div className="flex flex-col gap-2 md:flex-row"><input value={composeFile} onChange={(event) => setComposeFile(event.target.value)} placeholder="/opt/server-panel/compose/app/compose.yml" className="h-10 flex-1 rounded-md border bg-background px-3 font-mono text-sm" /><Button variant="outline" disabled={!effectiveHostReady || !composeFile || acting} onClick={() => void runDockerAction("compose_validate")}>校验配置</Button><Button variant="outline" disabled={!effectiveHostReady || !composeFile || acting} onClick={() => void runDockerAction("compose_ps")}>查看状态</Button><Button disabled={!effectiveHostReady || !composeFile || acting} onClick={() => setPendingAction({ action: "compose_up" })}>启动 Compose</Button><Button variant="destructive" disabled={!effectiveHostReady || !composeFile || acting} onClick={() => setPendingAction({ action: "compose_down" })}>停止 Compose</Button></div>{inspect && <pre className="max-h-80 overflow-auto rounded-lg bg-muted/40 p-4 text-xs">{inspect}</pre>}</CardContent></Card>
      <Drawer open={Boolean(logsContainer)} onOpenChange={(open) => !open && setLogsContainer(null)}><DrawerContent><div className="flex items-start justify-between"><div><p className="text-lg font-semibold">{t("docker.logsTitle")}</p><p className="mt-1 text-sm text-muted-foreground">{t("docker.logsDescription", { container: logsContainer || "—" })}</p></div><DrawerClose asChild><Button variant="ghost" size="icon" aria-label={t("common.close")}><X className="h-4 w-4" /></Button></DrawerClose></div><pre className="mt-6 max-h-[70vh] overflow-auto rounded-lg bg-slate-950 p-4 text-xs leading-6 text-slate-200">{logs.loading ? t("common.loading") : logs.error ? errorMessage(logs.error, t) : logs.data?.logs.join("\n") || t("docker.noLogs")}</pre></DrawerContent></Drawer>
      <Dialog open={Boolean(pendingAction)} onOpenChange={(open) => !open && setPendingAction(null)}><DialogContent><DialogHeader><DialogTitle>{t("core.confirmAction")}</DialogTitle><DialogDescription>该 Docker 操作会改变目标主机状态，后端将再次校验权限并写入审计。</DialogDescription></DialogHeader><div className="flex justify-end gap-2"><Button variant="outline" onClick={() => setPendingAction(null)}>{t("common.cancel")}</Button><Button variant="destructive" disabled={acting} onClick={() => pendingAction && void runDockerAction(pendingAction.action, { containerId: pendingAction.containerId, imageId: pendingAction.imageId }, true)}>{t("common.confirm")}</Button></div></DialogContent></Dialog>
    </div>
  );
}

function Summary({ icon: Icon, label, value }: { icon: typeof Box; label: string; value: string }) {
  return <Card><CardContent className="flex items-center gap-4 pt-5"><div className="rounded-lg bg-accent p-2.5 text-primary"><Icon className="h-5 w-5" /></div><div className="min-w-0"><p className="text-sm text-muted-foreground">{label}</p><p className="mt-1 truncate text-lg font-semibold">{value}</p></div></CardContent></Card>;
}

function Output({ value, placeholder }: { value: string; placeholder: string }) {
  return <pre className="min-h-24 max-h-72 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-4 text-xs">{value || placeholder}</pre>;
}
