import { useEffect } from "react";
import { Activity, Cpu, HardDrive, Loader2, MemoryStick, RefreshCw, Server, Sparkles } from "lucide-react";
import { v8Api, type V8HostCapabilities } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

function statusVariant(status?: string) {
  if (status === "online" || status === "active" || status === "running") return "success" as const;
  if (status === "offline" || status === "failed") return "danger" as const;
  return "warning" as const;
}

export function HostsPage({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useAsync(v8Api.listHosts, []);
  useEffect(() => {
    if (!selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id);
  }, [hosts.data, selectedHostId, setSelectedHostId]);
  const capabilities = useAsync(() => selectedHostId ? v8Api.getHostCapabilities(selectedHostId) : Promise.reject(new Error("请选择主机")), [selectedHostId]);
  const selectedHost = hosts.data?.hosts.find((host) => host.id === selectedHostId);
  const system = capabilities.data?.system;

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end"><div><p className="text-2xl font-semibold tracking-tight">主机工作区</p><p className="mt-1 text-sm text-muted-foreground">查看 Agent、系统信息与服务能力。</p></div><div className="flex gap-2"><Button variant="secondary" disabled={!selectedHostId} onClick={() => onNavigate("/diagnostic")}><Sparkles className="h-4 w-4" />AI Diagnose</Button><Button variant="outline" onClick={hosts.reload}><RefreshCw className="h-4 w-4" />刷新主机</Button></div></div>
      {hosts.error && <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30"><CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">主机列表暂不可用：{hosts.error.message}</CardContent></Card>}
      <div className="grid gap-6 xl:grid-cols-[.8fr_1.2fr]">
        <Card>
          <CardHeader><CardTitle>主机列表</CardTitle><CardDescription>{hosts.data?.hosts.length || 0} 台已接入主机</CardDescription></CardHeader>
          <CardContent className="space-y-2">
            {hosts.loading && <Loader2 className="mx-auto h-5 w-5 animate-spin text-muted-foreground" />}
            {hosts.data?.hosts.map((host) => <button type="button" key={host.id} onClick={() => setSelectedHostId(host.id)} className={"flex w-full items-center gap-3 rounded-lg border p-3 text-left transition-colors " + (host.id === selectedHostId ? "border-primary bg-accent/70" : "hover:bg-muted/60")}><div className="grid h-10 w-10 place-items-center rounded-lg bg-muted"><Server className="h-4 w-4" /></div><div className="min-w-0 flex-1"><p className="truncate text-sm font-medium">{host.name || host.address}</p><p className="mt-1 truncate text-xs text-muted-foreground">{host.address} · {host.os || "未知系统"}</p></div><Badge variant={host.enabled ? "success" : "warning"}>{host.enabled ? "已启用" : "已停用"}</Badge></button>)}
            {!hosts.loading && !hosts.data?.hosts.length && <p className="py-8 text-center text-sm text-muted-foreground">暂无主机数据。</p>}
          </CardContent>
        </Card>
        <Card>
          <CardHeader><div className="flex items-start justify-between gap-3"><div><CardTitle>{selectedHost?.name || "选择一台主机"}</CardTitle><CardDescription>{selectedHost?.address || "从左侧选择主机以查看能力"}</CardDescription></div>{capabilities.data && <Badge variant={statusVariant(capabilities.data.agent.status)}>{capabilities.data.agent.status || "unknown"}</Badge>}</div></CardHeader>
          <CardContent>
            {!selectedHostId ? <EmptyState label="请选择主机" /> : capabilities.loading ? <div className="flex justify-center py-12"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div> : capabilities.error ? <p className="py-10 text-sm text-muted-foreground">能力信息暂不可用：{capabilities.error.message}</p> : <Tabs defaultValue="system"><TabsList><TabsTrigger value="system">系统概览</TabsTrigger><TabsTrigger value="services">服务能力</TabsTrigger><TabsTrigger value="software">软件发现</TabsTrigger></TabsList><TabsContent value="system"><SystemOverview capabilities={capabilities.data} system={system} /></TabsContent><TabsContent value="services"><ServiceTable capabilities={capabilities.data} /></TabsContent><TabsContent value="software"><SoftwareTable capabilities={capabilities.data} /></TabsContent></Tabs>}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

function SystemOverview({ capabilities, system }: { capabilities?: V8HostCapabilities; system?: V8HostCapabilities["system"] }) {
  return <div className="space-y-5"><div className="grid gap-3 sm:grid-cols-3"><Info icon={Cpu} label="CPU 型号" value={system?.cpuModel || "—"} /><Info icon={MemoryStick} label="内存信息" value={system?.memory ? "已采集" : "—"} /><Info icon={HardDrive} label="磁盘信息" value={system?.disks?.length ? String(system.disks.length) + " 个挂载点" : "—"} /></div><div className="grid gap-3 sm:grid-cols-2"><Detail label="主机名" value={system?.hostname} /><Detail label="系统版本" value={(system?.os || "—") + " " + (system?.osVersion || "")} /><Detail label="Kernel" value={system?.kernel} /><Detail label="架构" value={system?.architecture} /><Detail label="Agent" value={capabilities?.agent.version || "—"} /><Detail label="最后心跳" value={capabilities?.agent.lastHeartbeat || "—"} /></div></div>;
}
function ServiceTable({ capabilities }: { capabilities?: V8HostCapabilities }) {
  return <Table><TableHeader><TableRow><TableHead>服务</TableHead><TableHead>状态</TableHead><TableHead>能力</TableHead></TableRow></TableHeader><TableBody>{capabilities?.services?.map((service) => <TableRow key={service.name}><TableCell className="font-medium">{service.name}</TableCell><TableCell><Badge variant={statusVariant(service.status)}>{service.status}</Badge></TableCell><TableCell className="text-xs text-muted-foreground">{service.canViewLogs ? "可读日志" : "无日志权限"}{service.canRestart ? " · 可重启" : ""}</TableCell></TableRow>)}</TableBody></Table>;
}
function SoftwareTable({ capabilities }: { capabilities?: V8HostCapabilities }) {
  return <Table><TableHeader><TableRow><TableHead>软件</TableHead><TableHead>安装</TableHead><TableHead>状态</TableHead></TableRow></TableHeader><TableBody>{capabilities?.software?.map((software) => <TableRow key={software.name}><TableCell className="font-medium">{software.name}</TableCell><TableCell><Badge variant={software.installed ? "success" : "secondary"}>{software.installed ? "已安装" : "未发现"}</Badge></TableCell><TableCell className="text-sm text-muted-foreground">{software.status || "—"}</TableCell></TableRow>)}</TableBody></Table>;
}
function Info({ icon: Icon, label, value }: { icon: typeof Activity; label: string; value: string }) {
  return <div className="rounded-lg border bg-muted/30 p-4"><Icon className="h-4 w-4 text-primary" /><p className="mt-3 text-xs text-muted-foreground">{label}</p><p className="mt-1 truncate text-sm font-medium">{value}</p></div>;
}
function Detail({ label, value }: { label: string; value?: string }) {
  return <div className="flex items-center justify-between border-b py-3 text-sm last:border-0"><span className="text-muted-foreground">{label}</span><span className="max-w-[60%] truncate font-medium">{value || "—"}</span></div>;
}
function EmptyState({ label }: { label: string }) {
  return <div className="flex flex-col items-center justify-center py-12 text-sm text-muted-foreground"><Activity className="mb-3 h-6 w-6" />{label}</div>;
}
