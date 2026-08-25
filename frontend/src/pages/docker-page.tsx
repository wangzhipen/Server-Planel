import { useEffect, useState } from "react";
import { Box, Container, FileText, Loader2, RefreshCw, Server, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Drawer, DrawerClose, DrawerContent } from "@/components/ui/drawer";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

export function DockerPage() {
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useAsync(v8Api.listHosts, []);
  useEffect(() => {
    if (!selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id);
  }, [hosts.data, selectedHostId, setSelectedHostId]);
  const snapshot = useAsync(() => selectedHostId ? v8Api.getDockerSnapshot(selectedHostId) : Promise.reject(new Error("请选择主机")), [selectedHostId]);
  const [logsContainer, setLogsContainer] = useState<string | null>(null);
  const logs = useAsync(() => logsContainer && selectedHostId ? v8Api.getDockerLogs(selectedHostId, { query: "?containerId=" + encodeURIComponent(logsContainer) + "&tail=100" }) : Promise.reject(new Error("未选择容器")), [logsContainer, selectedHostId]);
  const selectedHost = hosts.data?.hosts.find((host) => host.id === selectedHostId);
  const host = snapshot.data?.host;

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end"><div><p className="text-2xl font-semibold tracking-tight">Docker</p><p className="mt-1 text-sm text-muted-foreground">通过 V8 Docker Service 查看容器、镜像和只读日志。</p></div><div className="flex gap-2"><select value={selectedHostId} onChange={(event) => setSelectedHostId(event.target.value)} className="h-10 rounded-md border bg-background px-3 text-sm"><option value="">选择主机</option>{hosts.data?.hosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}</select><Button variant="outline" onClick={snapshot.reload}><RefreshCw className="h-4 w-4" />刷新</Button></div></div>
      <section className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4"><Summary icon={Server} label="主机" value={selectedHost?.name || "—"} /><Summary icon={Box} label="Docker 状态" value={host?.status || "—"} /><Summary icon={Container} label="容器" value={snapshot.data ? String(snapshot.data.containers.length) : "—"} /><Summary icon={FileText} label="镜像" value={snapshot.data ? String(snapshot.data.images.length) : "—"} /></section>
      <Card><CardHeader><div className="flex items-center justify-between"><div><CardTitle>容器</CardTitle><CardDescription>{selectedHost?.address || "请先选择主机"}</CardDescription></div>{host && <Badge variant={host.running ? "success" : "warning"}>{host.running ? "运行中" : "未运行"}</Badge>}</div></CardHeader><CardContent>{snapshot.loading ? <div className="flex justify-center py-12"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div> : snapshot.error ? <p className="py-10 text-sm text-muted-foreground">Docker 数据暂不可用：{snapshot.error.message}</p> : <Table><TableHeader><TableRow><TableHead>名称</TableHead><TableHead>镜像</TableHead><TableHead>状态</TableHead><TableHead>端口</TableHead><TableHead className="text-right">操作</TableHead></TableRow></TableHeader><TableBody>{snapshot.data?.containers.map((container) => <TableRow key={container.containerId}><TableCell><div className="flex items-center gap-2 font-medium"><Container className="h-4 w-4 text-primary" />{container.name || container.containerId}</div></TableCell><TableCell className="text-muted-foreground">{container.image}</TableCell><TableCell><Badge variant={container.status.toLowerCase().includes("up") ? "success" : "warning"}>{container.status}</Badge></TableCell><TableCell className="text-muted-foreground">{container.ports || "—"}</TableCell><TableCell className="text-right"><Button variant="ghost" size="sm" onClick={() => setLogsContainer(container.containerId)}><FileText className="h-4 w-4" />日志</Button></TableCell></TableRow>)}</TableBody></Table>}</CardContent></Card>
      <Card><CardHeader><CardTitle>镜像</CardTitle><CardDescription>仅展示 V8 API 返回的非敏感镜像信息。</CardDescription></CardHeader><CardContent><Table><TableHeader><TableRow><TableHead>仓库</TableHead><TableHead>标签</TableHead><TableHead>ID</TableHead><TableHead>大小</TableHead></TableRow></TableHeader><TableBody>{snapshot.data?.images.map((image) => <TableRow key={image.imageId}><TableCell className="font-medium">{image.repository}</TableCell><TableCell>{image.tag}</TableCell><TableCell className="font-mono text-xs text-muted-foreground">{image.imageId}</TableCell><TableCell className="text-muted-foreground">{image.size || "—"}</TableCell></TableRow>)}</TableBody></Table></CardContent></Card>
      <Drawer open={Boolean(logsContainer)} onOpenChange={(open) => !open && setLogsContainer(null)}><DrawerContent><div className="flex items-start justify-between"><div><p className="text-lg font-semibold">容器日志</p><p className="mt-1 text-sm text-muted-foreground">{logsContainer || "—"} · 只读</p></div><DrawerClose asChild><Button variant="ghost" size="icon"><X className="h-4 w-4" /></Button></DrawerClose></div><pre className="mt-6 max-h-[70vh] overflow-auto rounded-lg bg-slate-950 p-4 text-xs leading-6 text-slate-200">{logs.loading ? "加载中…" : logs.error ? logs.error.message : logs.data?.logs.join("\n") || "暂无日志"}</pre></DrawerContent></Drawer>
    </div>
  );
}

function Summary({ icon: Icon, label, value }: { icon: typeof Box; label: string; value: string }) {
  return <Card><CardContent className="flex items-center gap-4 pt-5"><div className="rounded-lg bg-accent p-2.5 text-primary"><Icon className="h-5 w-5" /></div><div className="min-w-0"><p className="text-sm text-muted-foreground">{label}</p><p className="mt-1 truncate text-lg font-semibold">{value}</p></div></CardContent></Card>;
}
