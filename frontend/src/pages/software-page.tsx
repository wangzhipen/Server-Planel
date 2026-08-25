import { useEffect } from "react";
import { Box, Loader2, RefreshCw, Server, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

export function SoftwarePage() {
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useAsync(v8Api.listHosts, []);
  useEffect(() => { if (!selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id); }, [hosts.data, selectedHostId, setSelectedHostId]);
  const capabilities = useAsync(() => selectedHostId ? v8Api.getHostCapabilities(selectedHostId) : Promise.reject(new Error("请选择主机")), [selectedHostId]);
  const selectedHost = hosts.data?.hosts.find((host) => host.id === selectedHostId);

  return <div className="space-y-6">
    <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end"><div><p className="text-2xl font-semibold tracking-tight">Software Inventory</p><p className="mt-1 text-sm text-muted-foreground">展示 Agent Capability 发现的软件、版本与来源。</p></div><div className="flex gap-2"><select value={selectedHostId} onChange={(event) => setSelectedHostId(event.target.value)} className="h-10 rounded-md border bg-background px-3 text-sm"><option value="">选择主机</option>{hosts.data?.hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</select><Button variant="outline" onClick={capabilities.reload}><RefreshCw className="h-4 w-4" />刷新</Button></div></div>
    <section className="grid gap-4 sm:grid-cols-3"><Summary icon={Server} label="主机" value={selectedHost?.name || "—"} /><Summary icon={ShieldCheck} label="Agent" value={capabilities.data?.agent.status || "—"} /><Summary icon={Box} label="发现软件" value={capabilities.data ? String(capabilities.data.software.length) : "—"} /></section>
    <Card><CardHeader><CardTitle>软件清单</CardTitle><CardDescription>版本可能由 Agent 本机可执行文件报告；缺失时保持为空，不推测版本。</CardDescription></CardHeader><CardContent>{capabilities.loading ? <div className="flex justify-center py-12"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div> : capabilities.error ? <p className="py-10 text-sm text-muted-foreground">软件能力暂不可用：{capabilities.error.message}</p> : <Table><TableHeader><TableRow><TableHead>软件</TableHead><TableHead>版本</TableHead><TableHead>来源</TableHead><TableHead>安装</TableHead><TableHead>状态</TableHead></TableRow></TableHeader><TableBody>{capabilities.data?.software.map((software) => <TableRow key={software.name}><TableCell className="font-medium">{software.name}</TableCell><TableCell className="font-mono text-xs">{software.version || "—"}</TableCell><TableCell className="text-xs text-muted-foreground">{software.source || "agent-inventory"}</TableCell><TableCell><Badge variant={software.installed ? "success" : "secondary"}>{software.installed ? "已安装" : "未发现"}</Badge></TableCell><TableCell className="text-sm text-muted-foreground">{software.status || "—"}</TableCell></TableRow>)}</TableBody></Table>}</CardContent></Card>
  </div>;
}

function Summary({ icon: Icon, label, value }: { icon: typeof Box; label: string; value: string }) {
  return <Card><CardContent className="flex items-center gap-4 pt-5"><div className="rounded-lg bg-accent p-2.5 text-primary"><Icon className="h-5 w-5" /></div><div className="min-w-0"><p className="text-sm text-muted-foreground">{label}</p><p className="mt-1 truncate text-lg font-semibold">{value}</p></div></CardContent></Card>;
}
