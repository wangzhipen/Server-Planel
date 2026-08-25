import { useEffect, useState } from "react";
import { FileText, Loader2, RefreshCw, RotateCcw, Server, ShieldCheck, Square, Play } from "lucide-react";
import { v8Api, type V8ServiceActionRequest } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Drawer, DrawerClose, DrawerContent } from "@/components/ui/drawer";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";

function statusVariant(status?: string) {
  if (status === "active" || status === "running") return "success" as const;
  if (status === "failed" || status === "dead") return "danger" as const;
  return "warning" as const;
}

export function ServicesPage() {
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const { toast } = useToast();
  const hosts = useAsync(v8Api.listHosts, []);
  useEffect(() => { if (!selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id); }, [hosts.data, selectedHostId, setSelectedHostId]);
  const services = useAsync(() => selectedHostId ? v8Api.listHostServices(selectedHostId) : Promise.reject(new Error("请选择主机")), [selectedHostId]);
  const [logsService, setLogsService] = useState<string | null>(null);
  const logs = useAsync(() => logsService && selectedHostId ? v8Api.getServiceLogs(selectedHostId, logsService) : Promise.reject(new Error("未选择服务")), [logsService, selectedHostId]);
  const [pending, setPending] = useState<{ service: string; action: V8ServiceActionRequest["action"] } | null>(null);
  const [acting, setActing] = useState(false);

  async function confirmAction() {
    if (!pending || !selectedHostId) return;
    setActing(true);
    try {
      await v8Api.serviceAction(selectedHostId, pending.service, { action: pending.action, confirm: true });
      toast("服务操作已提交", `${pending.service} · ${pending.action} 已通过权限检查并写入 Audit。`);
      setPending(null);
      services.reload();
    } catch (error) {
      toast("服务操作失败", error instanceof Error ? error.message : "请求失败");
    } finally {
      setActing(false);
    }
  }

  return <div className="space-y-6">
    <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end"><div><p className="text-2xl font-semibold tracking-tight">Services</p><p className="mt-1 text-sm text-muted-foreground">统一查看服务状态、日志和受保护的生命周期操作。</p></div><div className="flex gap-2"><select value={selectedHostId} onChange={(event) => setSelectedHostId(event.target.value)} className="h-10 rounded-md border bg-background px-3 text-sm"><option value="">选择主机</option>{hosts.data?.hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</select><Button variant="outline" onClick={services.reload}><RefreshCw className="h-4 w-4" />刷新</Button></div></div>
    <Card><CardHeader><div className="flex items-center justify-between"><div><CardTitle>服务目录</CardTitle><CardDescription>{services.data?.services.length ?? 0} 项 Agent capability</CardDescription></div><Badge variant="outline"><ShieldCheck className="mr-1 h-3.5 w-3.5" />Permission + Audit</Badge></div></CardHeader><CardContent>{services.loading ? <div className="flex justify-center py-12"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div> : services.error ? <p className="py-10 text-sm text-muted-foreground">服务数据暂不可用：{services.error.message}</p> : <Table><TableHeader><TableRow><TableHead>服务</TableHead><TableHead>状态</TableHead><TableHead>权限</TableHead><TableHead className="text-right">操作</TableHead></TableRow></TableHeader><TableBody>{services.data?.services.map((service) => { const name = service.name; const serviceStatus = service.status || "unknown"; return <TableRow key={name}><TableCell className="font-medium">{name}</TableCell><TableCell><Badge variant={statusVariant(serviceStatus)}>{serviceStatus}</Badge></TableCell><TableCell className="text-xs text-muted-foreground">{service.canViewLogs ? "可读日志" : "无日志权限"}{service.canRestart ? " · 可变更" : " · 只读"}</TableCell><TableCell><div className="flex justify-end gap-1"><Button variant="ghost" size="sm" disabled={!service.canViewLogs} onClick={() => setLogsService(name)}><FileText className="h-4 w-4" />日志</Button><Button variant="ghost" size="sm" disabled={!service.canStart} onClick={() => setPending({ service: name, action: "start" })}><Play className="h-4 w-4" />启动</Button><Button variant="ghost" size="sm" disabled={!service.canStop} onClick={() => setPending({ service: name, action: "stop" })}><Square className="h-4 w-4" />停止</Button><Button variant="ghost" size="sm" disabled={!service.canRestart} onClick={() => setPending({ service: name, action: "restart" })}><RotateCcw className="h-4 w-4" />重启</Button></div></TableCell></TableRow>; })}</TableBody></Table>}</CardContent></Card>
    <Dialog open={Boolean(pending)} onOpenChange={(open) => !open && setPending(null)}><DialogContent><DialogHeader><DialogTitle>确认服务操作</DialogTitle><DialogDescription>即将对 {pending?.service || "服务"} 执行 {pending?.action || "操作"}。后端会再次检查 Host、Module、Action 权限并写入 Audit。</DialogDescription></DialogHeader><div className="flex justify-end gap-2"><Button variant="outline" onClick={() => setPending(null)}>取消</Button><Button variant={pending?.action === "stop" ? "destructive" : "default"} disabled={acting} onClick={confirmAction}>{acting && <Loader2 className="h-4 w-4 animate-spin" />}确认执行</Button></div></DialogContent></Dialog>
    <Drawer open={Boolean(logsService)} onOpenChange={(open) => !open && setLogsService(null)}><DrawerContent><div className="flex items-start justify-between"><div><p className="text-lg font-semibold">服务日志</p><p className="mt-1 text-sm text-muted-foreground">{logsService || "—"} · 只读</p></div><DrawerClose asChild><Button variant="ghost" size="icon">×</Button></DrawerClose></div><pre className="mt-6 max-h-[70vh] overflow-auto rounded-lg bg-slate-950 p-4 text-xs leading-6 text-slate-200">{logs.loading ? "加载中…" : logs.error ? logs.error.message : logs.data?.lines.join("\n") || "暂无日志"}</pre></DrawerContent></Drawer>
    <Card className="bg-muted/30"><CardContent className="flex items-center gap-3 pt-5 text-sm text-muted-foreground"><Server className="h-4 w-4 text-primary" />服务状态与日志来自 Agent；变更动作只通过现有 V8 Operations 和 Audit 边界。</CardContent></Card>
  </div>;
}
