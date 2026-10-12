import { RefreshCw } from "lucide-react";
import { v8Api, type V8Host } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { formatTimestamp } from "@/lib/formatters";
import { localize } from "@/i18n";

function HostTunnel({ host }: { host: V8Host }) {
  const query = useV8Query((signal) => v8Api.getHostWorkspace(host.id, { signal }).then((value) => {
    if (!value.success || value.hostId !== host.id) throw new Error(localize("连接状态读取失败", "Failed to read the connection status"));
    return value;
  }), [host.id], { dedupKey: `workspace:${host.id}`, cacheTtlMs: 5000 });
  const connection = query.data?.connection;
  const authenticated = connection?.tunnelStatus === "AUTHENTICATED";
  const offline = connection?.tunnelStatus === "OFFLINE";
  return <section className="rounded-lg border bg-card p-3" data-tunnel-host={host.id}>
    <div className="flex flex-wrap items-center justify-between gap-2"><h2 className="min-w-0 truncate text-sm font-medium" title={host.name || host.address}>{host.name || host.address}</h2><Button size="sm" variant="outline" loading={query.loading || query.refreshing} onClick={query.reload}>{localize("刷新状态", "Refresh status")}</Button></div>
    <p className="mt-1 text-xs text-muted-foreground">{host.address} · {localize("管理", "management ")}{host.enabled ? localize("已启用", "enabled") : localize("已停用", "disabled")}</p>
    {query.error ? <p role="alert" className="mt-3 text-sm text-destructive">{query.error.message}{localize("，请重试；权限错误请联系管理员。", "; retry, or contact an admin for permission errors.")}</p> : query.loading ? <p role="status" className="mt-3 text-sm">{localize("正在读取授权连接状态…", "Reading the connection status…")}</p> : <div className="mt-3 flex flex-wrap gap-3 text-xs">
      <span>{localize("心跳：", "Heartbeat: ")}<Badge variant={connection?.heartbeatStatus === "online" ? "success" : "secondary"}>{String(connection?.heartbeatStatus || localize("未知", "unknown"))}</Badge> {formatTimestamp(connection?.lastHeartbeat)}</span>
      <span>{localize("通道：", "Channel: ")}<Badge variant={authenticated ? "success" : offline ? "danger" : "secondary"}>{authenticated ? localize("认证连接已核实", "Authenticated connection verified") : offline ? localize("Agent离线", "Agent offline") : localize("无活动通道，等待业务验证", "No active channel; waiting for use")}</Badge></span>
      <span>{localize("当前账号活动会话：", "Your active sessions: ")}{typeof connection?.activeSessions === "number" ? connection.activeSessions : localize("未知", "unknown")}</span>
      <span>{localize("检查：", "Checked: ")}{formatTimestamp(connection?.checkedAt)}</span>
    </div>}
    {!query.loading && !query.error && !authenticated && !offline && <p className="mt-2 text-xs text-muted-foreground">{localize("没有业务会话是正常空闲状态。心跳和配置不能单独证明Relay认证连接；进入终端后刷新核实。不会自动重新注册Agent。", "No sessions is a normal idle state. A heartbeat and config alone do not prove an authenticated relay connection; open a terminal and refresh to verify. The Agent is never re-registered automatically.")}</p>}
    <a href={`/app/hosts/${encodeURIComponent(host.id)}/terminal`} className="mt-3 inline-block text-xs text-primary underline">{localize("进入此主机终端", "Open this host's terminal")}</a>
  </section>;
}
export function PenetrationPage() {
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { dedupKey: "hosts-list" });
  const items = (hosts.data?.hosts || []).filter((host) => host.connectionMode === "agent");
  return <div className="space-y-3"><div className="flex items-center justify-between gap-2"><div><h1 className="text-lg font-semibold">Agent Tunnel</h1><p className="text-xs text-muted-foreground">{localize("授权主机的心跳、认证通道与当前账号业务会话分别展示。", "Heartbeat, authenticated channel and your sessions are shown separately for each authorized host.")}</p></div><Button size="sm" variant="outline" loading={hosts.loading || hosts.refreshing} onClick={hosts.reload}><RefreshCw className="h-4 w-4" />{localize("刷新主机", "Refresh hosts")}</Button></div>
    {hosts.error && <p role="alert" className="text-destructive">{localize("主机读取失败：{message}", "Failed to load hosts: {message}", { message: hosts.error.message })}{localize("。请重试。", ". Please retry.")}</p>}
    {hosts.loading && <p role="status">{localize("正在读取主机…", "Loading hosts…")}</p>}
    {!hosts.loading && !hosts.error && !items.length && <p className="rounded border border-dashed p-6 text-sm text-muted-foreground">{localize("暂无有权访问的Agent主机；Direct SSH主机不属于此列表。", "No Agent hosts you can access; direct SSH hosts are not listed here.")}</p>}
    {items.map((host) => <HostTunnel key={host.id} host={host} />)}</div>;
}
