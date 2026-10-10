import { RefreshCw } from "lucide-react";
import { v8Api, type V8Host } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { formatTimestamp } from "@/lib/formatters";

function HostTunnel({ host }: { host: V8Host }) {
  const query = useV8Query((signal) => v8Api.getHostWorkspace(host.id, { signal }).then((value) => {
    if (!value.success || value.hostId !== host.id) throw new Error("连接状态读取失败");
    return value;
  }), [host.id], { dedupKey: `workspace:${host.id}`, cacheTtlMs: 5000 });
  const connection = query.data?.connection;
  const authenticated = connection?.tunnelStatus === "AUTHENTICATED";
  const offline = connection?.tunnelStatus === "OFFLINE";
  return <section className="rounded-lg border bg-card p-3" data-tunnel-host={host.id}>
    <div className="flex flex-wrap items-center justify-between gap-2"><h2 className="min-w-0 truncate text-sm font-medium" title={host.name || host.address}>{host.name || host.address}</h2><Button size="sm" variant="outline" loading={query.loading || query.refreshing} onClick={query.reload}>刷新状态</Button></div>
    <p className="mt-1 text-xs text-muted-foreground">{host.address} · 管理{host.enabled ? "已启用" : "已停用"}</p>
    {query.error ? <p role="alert" className="mt-3 text-sm text-destructive">{query.error.message}，请重试；权限错误请联系管理员。</p> : query.loading ? <p role="status" className="mt-3 text-sm">正在读取授权连接状态…</p> : <div className="mt-3 flex flex-wrap gap-3 text-xs">
      <span>心跳：<Badge variant={connection?.heartbeatStatus === "online" ? "success" : "secondary"}>{String(connection?.heartbeatStatus || "未知")}</Badge> {formatTimestamp(connection?.lastHeartbeat)}</span>
      <span>通道：<Badge variant={authenticated ? "success" : offline ? "danger" : "secondary"}>{authenticated ? "认证连接已核实" : offline ? "Agent离线" : "无活动通道，等待业务验证"}</Badge></span>
      <span>当前账号活动会话：{typeof connection?.activeSessions === "number" ? connection.activeSessions : "未知"}</span>
      <span>检查：{formatTimestamp(connection?.checkedAt)}</span>
    </div>}
    {!query.loading && !query.error && !authenticated && !offline && <p className="mt-2 text-xs text-muted-foreground">没有业务会话是正常空闲状态。心跳和配置不能单独证明Relay认证连接；进入终端后刷新核实。不会自动重新注册Agent。</p>}
    <a href={`/app/hosts/${encodeURIComponent(host.id)}/terminal`} className="mt-3 inline-block text-xs text-primary underline">进入此主机终端</a>
  </section>;
}
export function PenetrationPage() {
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { dedupKey: "hosts-list" });
  const items = (hosts.data?.hosts || []).filter((host) => host.connectionMode === "agent");
  return <div className="space-y-3"><div className="flex items-center justify-between gap-2"><div><h1 className="text-lg font-semibold">Agent Tunnel</h1><p className="text-xs text-muted-foreground">授权主机的心跳、认证通道与当前账号业务会话分别展示。</p></div><Button size="sm" variant="outline" loading={hosts.loading || hosts.refreshing} onClick={hosts.reload}><RefreshCw className="h-4 w-4" />刷新主机</Button></div>
    {hosts.error && <p role="alert" className="text-destructive">主机读取失败：{hosts.error.message}。请重试。</p>}
    {hosts.loading && <p role="status">正在读取主机…</p>}
    {!hosts.loading && !hosts.error && !items.length && <p className="rounded border border-dashed p-6 text-sm text-muted-foreground">暂无有权访问的Agent主机；Direct SSH主机不属于此列表。</p>}
    {items.map((host) => <HostTunnel key={host.id} host={host} />)}</div>;
}
