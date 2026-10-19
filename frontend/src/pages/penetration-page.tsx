import { useMemo, useState } from "react";
import { ArrowRight, Cable, CheckCircle2, Copy, Network, Plus, RefreshCw, ShieldCheck, Trash2, XCircle, Zap } from "lucide-react";
import { v8Api, type V8Host } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { localize, useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { copyText as copyToClipboard } from "@/lib/clipboard";

type JsonRecord = Record<string, unknown>;

interface Mapping {
  id: string;
  hostId: string;
  hostName: string;
  connectionMode: string;
  name: string;
  targetHost: string;
  targetPort: number;
  protocol?: string;
  listenPort: number;
  allowFrom: string[];
  enabled: boolean;
  listening: boolean;
  listenError?: string;
  active: number;
  total: number;
  rejected: number;
  bytesIn: number;
  bytesOut: number;
  lastError?: string;
  lastConnectedAt?: string;
}

interface TestResult { ok: boolean; latencyMs: number; banner?: string; error?: string; transport: string }

const PRESETS: Array<{ label: string; port: number }> = [
  { label: "SSH", port: 22 }, { label: "HTTP", port: 80 }, { label: "HTTPS", port: 443 }, { label: "MySQL", port: 3306 },
  { label: "PostgreSQL", port: 5432 }, { label: "Redis", port: 6379 }, { label: "RDP", port: 3389 }, { label: "VNC", port: 5900 },
];

function HostTunnel({ host }: { host: V8Host }) {
  const query = useV8Query((signal) => v8Api.getHostWorkspace(host.id, { signal }).then((value) => {
    if (!value.success || value.hostId !== host.id) throw new Error(localize("连接状态读取失败", "Failed to read the connection status"));
    return value;
  }), [host.id], { dedupKey: `workspace:${host.id}`, cacheTtlMs: 5000, enabled: host.enabled !== false });
  const connection = query.data?.connection;
  const authenticated = connection?.tunnelStatus === "AUTHENTICATED";
  const offline = connection?.tunnelStatus === "OFFLINE";
  const online = connection?.heartbeatStatus === "online";
  return <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b py-2 text-xs last:border-0" data-tunnel-host={host.id}>
    <span className="flex min-w-[10rem] items-center gap-2 font-medium"><span className={`h-2 w-2 rounded-full ${online ? "bg-emerald-500" : offline ? "bg-red-500" : "bg-slate-400"}`} />{host.name || host.address}</span>
    {host.enabled === false ? <span className="text-muted-foreground">{localize("主机已停用", "Host disabled")}</span> : query.error ? <span role="alert" className="text-destructive">{query.error.message}</span> : query.loading ? <span role="status" className="text-muted-foreground">{localize("正在读取…", "Loading…")}</span> : <>
      <span>{localize("心跳", "Heartbeat")} <Badge variant={online ? "success" : "secondary"}>{String(connection?.heartbeatStatus || localize("未知", "unknown"))}</Badge> <span className="text-muted-foreground">{formatTimestamp(connection?.lastHeartbeat)}</span></span>
      <span>{localize("通道", "Channel")} <Badge variant={authenticated ? "success" : offline ? "danger" : "secondary"}>{authenticated ? localize("已认证", "Authenticated") : offline ? localize("离线", "Offline") : localize("空闲", "Idle")}</Badge></span>
      <span className="text-muted-foreground">{localize("活动会话", "Sessions")} {typeof connection?.activeSessions === "number" ? connection.activeSessions : "—"}</span>
    </>}
    <Button size="sm" variant="ghost" className="ml-auto h-7" loading={query.refreshing} onClick={query.reload}><RefreshCw className="h-3.5 w-3.5" /></Button>
  </div>;
}

function MappingCard({ mapping, address, isAdmin, onChanged }: { mapping: Mapping; address: string; isAdmin: boolean; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState("");
  const [result, setResult] = useState<TestResult | null>(null);
  const endpoint = `${address}:${mapping.listenPort}`;
  const healthy = mapping.enabled && mapping.listening;
  const run = async (action: string, task: () => Promise<unknown>) => {
    setBusy(action);
    try { await task(); onChanged(); } catch (error) { toast(tx("操作失败", "Action failed"), errorMessage(error, t)); } finally { setBusy(""); }
  };
  const test = () => run("test", async () => {
    const response = await v8Api.testPortMapping(mapping.id) as unknown as JsonRecord;
    setResult((response.result || null) as TestResult | null);
  });
  return (
    <Card className={healthy ? "" : "opacity-90"} data-mapping-id={mapping.id}>
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <span className={`h-2.5 w-2.5 rounded-full ${!mapping.enabled ? "bg-slate-400" : mapping.listening ? "bg-emerald-500" : "bg-red-500"}`} />
          <p className="font-medium">{mapping.name}</p>
          <Badge variant="secondary">{mapping.connectionMode === "agent" ? "Agent" : "SSH"}</Badge>
          <span className="text-xs text-muted-foreground">{mapping.hostName || mapping.hostId}</span>
          <span className="ml-auto text-xs text-muted-foreground">{!mapping.enabled ? tx("已停用", "Disabled") : mapping.listening ? tx("监听中", "Listening") : tx("监听失败", "Listen failed")}</span>
        </div>
        <div className="flex flex-wrap items-center gap-2 rounded-lg bg-muted/40 px-3 py-2 font-mono text-sm">
          <span title={tx("在本机或允许的客户端上连接这个地址", "Connect to this address from an allowed client")}>{endpoint}</span>
          <ArrowRight className="h-4 w-4 text-muted-foreground" />
          <span>{mapping.hostName || mapping.hostId}</span>
          <span className="text-muted-foreground">→</span>
          <span>{mapping.targetHost}:{mapping.targetPort}</span>
          {mapping.protocol === "udp" ? <span className="rounded bg-sky-500/10 px-1.5 text-xs text-sky-600 dark:text-sky-400">UDP</span> : null}
          <Button size="sm" variant="ghost" className="ml-auto h-7" onClick={() => { void copyToClipboard(endpoint); toast(tx("已复制连接地址", "Address copied")); }} aria-label={tx("复制地址", "Copy address")}><Copy className="h-3.5 w-3.5" /></Button>
        </div>
        <div className="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
          <div><p className="text-muted-foreground">{tx("活动 / 累计连接", "Active / total")}</p><p className="font-medium tabular-nums">{mapping.active} / {mapping.total}</p></div>
          <div><p className="text-muted-foreground">{tx("上行 / 下行", "Up / down")}</p><p className="font-medium tabular-nums">{formatBytes(mapping.bytesIn)} / {formatBytes(mapping.bytesOut)}</p></div>
          <div><p className="text-muted-foreground">{tx("拒绝的来源", "Rejected clients")}</p><p className="font-medium tabular-nums">{mapping.rejected}</p></div>
          <div><p className="text-muted-foreground">{tx("最近连接", "Last connection")}</p><p className="font-medium">{mapping.lastConnectedAt ? formatTimestamp(mapping.lastConnectedAt) : "—"}</p></div>
        </div>
        <p className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground"><ShieldCheck className="h-3.5 w-3.5" />{tx("仅允许来源：", "Allowed clients: ")}{mapping.allowFrom.map((item) => <code key={item} className="rounded bg-muted px-1">{item}</code>)}</p>
        {mapping.listenError ? <p className="text-xs text-destructive">{tx("监听失败：", "Listen failed: ")}{mapping.listenError}</p> : null}
        {mapping.lastError ? <p className="text-xs text-amber-600 dark:text-amber-400">{tx("最近一次转发失败：", "Last relay error: ")}{mapping.lastError}</p> : null}
        {result ? (
          <div className={`flex items-start gap-2 rounded-md border px-3 py-2 text-xs ${result.ok ? "border-emerald-500/40 bg-emerald-500/5" : "border-red-500/40 bg-red-500/5"}`}>
            {result.ok ? <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600" /> : <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-red-600" />}
            <div className="min-w-0">
              <p className="font-medium">{result.ok ? tx("目标可达 · {ms} ms · 经 {via}", "Target reachable · {ms} ms · via {via}", { ms: result.latencyMs, via: result.transport === "agent" ? "Agent" : "SSH" }) : tx("目标不可达", "Target unreachable")}</p>
              {result.ok ? <p className="truncate font-mono text-muted-foreground">{result.banner ? tx("服务响应：{b}", "Service greeting: {b}", { b: result.banner }) : tx("已建立连接（该服务不主动发送欢迎信息）", "Connected (the service sends no greeting)")}</p> : <p className="break-all text-muted-foreground">{result.error}</p>}
            </div>
          </div>
        ) : null}
        {isAdmin ? (
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" loading={busy === "test"} onClick={() => void test()}><Zap className="h-4 w-4" />{tx("测试连通", "Test")}</Button>
            <Button size="sm" variant="outline" loading={busy === "toggle"} onClick={() => void run("toggle", () => v8Api.updatePortMapping(mapping.id, { enabled: !mapping.enabled }))}>{mapping.enabled ? tx("停用", "Disable") : tx("启用", "Enable")}</Button>
            <Button size="sm" variant="outline" className="ml-auto text-destructive" loading={busy === "delete"} onClick={() => { if (window.confirm(tx("删除映射 {n}？正在进行的连接会被断开。", "Delete mapping {n}? Open connections will be closed.", { n: mapping.name }))) void run("delete", () => v8Api.deletePortMapping(mapping.id)); }}><Trash2 className="h-4 w-4" />{tx("删除", "Delete")}</Button>
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

function CreateMapping({ hosts, clientAddress, onCreated }: { hosts: V8Host[]; clientAddress: string; onCreated: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [hostId, setHostId] = useState("");
  const [name, setName] = useState("");
  const [targetHost, setTargetHost] = useState("127.0.0.1");
  const [targetPort, setTargetPort] = useState("22");
  const [listenPort, setListenPort] = useState("");
  const [protocol, setProtocol] = useState("tcp");
  const [allowFrom, setAllowFrom] = useState("");
  const [busy, setBusy] = useState(false);
  const field = "h-9 w-full rounded-lg border border-border/80 bg-background px-2.5 text-sm";
  const allowValue = allowFrom || clientAddress;
  const submit = async () => {
    if (!hostId) { toast(tx("请选择主机", "Select a host")); return; }
    setBusy(true);
    try {
      await v8Api.createPortMapping({ hostId, name, targetHost, targetPort: Number(targetPort), protocol, listenPort: listenPort ? Number(listenPort) : 0, allowFrom: allowValue.split(/[\s,]+/).filter(Boolean), enabled: true });
      toast(tx("映射已创建", "Mapping created"));
      setName(""); setListenPort("");
      onCreated();
    } catch (error) {
      toast(tx("创建失败", "Create failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Card>
      <CardHeader className="pb-2"><CardTitle className="flex items-center gap-2 text-base"><Plus className="h-4 w-4" />{tx("新建端口映射", "New port mapping")}</CardTitle><CardDescription>{tx("面板监听一个端口，把连接经 Agent 隧道或 SSH 转发到主机本机或其内网中的服务。", "The panel listens on a port and relays connections through the Agent tunnel or SSH to a service on the host or its private network.")}</CardDescription></CardHeader>
      <CardContent className="space-y-3">
        <div className="grid gap-3 md:grid-cols-3">
          <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("主机", "Host")}</span><select className={field} value={hostId} onChange={(event) => setHostId(event.target.value)}><option value="">{tx("选择主机", "Select a host")}</option>{hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address} · {host.connectionMode === "agent" ? "Agent" : "SSH"}</option>)}</select></label>
          <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("目标地址（本机或内网 IP）", "Target (loopback or private IP)")}</span><input className={field} value={targetHost} onChange={(event) => setTargetHost(event.target.value)} /></label>
          <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("目标端口", "Target port")}</span><input className={field} inputMode="numeric" value={targetPort} onChange={(event) => setTargetPort(event.target.value.replace(/\D/g, ""))} /></label>
        </div>
        <div className="flex flex-wrap gap-1.5">
          {PRESETS.map((preset) => <button key={preset.label} type="button" onClick={() => { setTargetPort(String(preset.port)); if (!name) setName(preset.label); }} className={`rounded-full border px-2.5 py-0.5 text-xs transition-colors ${targetPort === String(preset.port) ? "border-primary bg-primary/10 text-primary" : "hover:bg-muted"}`}>{preset.label} {preset.port}</button>)}
        </div>
        <div className="grid gap-3 md:grid-cols-4">
          <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("协议", "Protocol")}</span><select className={field} value={protocol} onChange={(event) => setProtocol(event.target.value)}><option value="tcp">TCP</option><option value="udp" disabled={hosts.find((host) => host.id === hostId)?.connectionMode !== "agent" && hostId !== ""}>{tx("UDP（仅 Agent 主机）", "UDP (Agent hosts only)")}</option></select></label>
          <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("名称", "Name")}</span><input className={field} placeholder={tx("可选", "Optional")} value={name} onChange={(event) => setName(event.target.value)} /></label>
          <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("面板监听端口", "Panel listen port")}</span><input className={field} inputMode="numeric" placeholder={tx("自动分配", "Auto")} value={listenPort} onChange={(event) => setListenPort(event.target.value.replace(/\D/g, ""))} /></label>
          <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("允许的来源（IP 或 CIDR，逗号分隔）", "Allowed clients (IP or CIDR, comma separated)")}</span><input className={field} value={allowValue} onChange={(event) => setAllowFrom(event.target.value)} /></label>
        </div>
        {allowValue.split(/[\s,]+/).includes("0.0.0.0/0") ? <p className="text-xs text-amber-600 dark:text-amber-400">{tx("0.0.0.0/0 会让任何能访问面板的人连接该服务，请确认目标服务自身有认证。", "0.0.0.0/0 lets anyone who can reach the panel connect; make sure the target service authenticates.")}</p> : null}
        <Button loading={busy} onClick={() => void submit()}><Cable className="h-4 w-4" />{tx("创建并开始监听", "Create and listen")}</Button>
      </CardContent>
    </Card>
  );
}

export function PenetrationPage() {
  const { tx } = useI18n();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { dedupKey: "hosts-list" });
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user.role === "admin";
  const mappings = useV8Query((signal) => v8Api.listPortMappings({ signal }) as unknown as Promise<JsonRecord>, [], { passSignal: true });
  useTaskPolling({ enabled: true, intervalMs: 5000, onPoll: mappings.reload });
  const items = useMemo(() => ((mappings.data?.mappings as Mapping[] | undefined) || []), [mappings.data]);
  const allHosts = hosts.data?.hosts || [];
  const agentHosts = allHosts.filter((host) => host.connectionMode === "agent");
  const range = (mappings.data?.portRange || {}) as JsonRecord;
  const address = typeof window !== "undefined" ? window.location.hostname : "";
  const listening = items.filter((item) => item.enabled && item.listening).length;
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h1 className="flex items-center gap-2 text-lg font-semibold"><Network className="h-5 w-5 text-primary" />{tx("内网穿透", "Intranet tunnels")}</h1>
          <p className="text-xs text-muted-foreground">{tx("把主机本机或其内网中的服务映射到面板端口：Agent 主机走加密 Agent 隧道，SSH 主机走 SSH 转发，无需在主机上开放端口。", "Map services on a host, or on its private network, to a panel port. Agent hosts use the encrypted Agent tunnel and SSH hosts use SSH forwarding; nothing is opened on the host.")}</p>
        </div>
        <Button size="sm" variant="outline" loading={mappings.refreshing} onClick={mappings.reload}><RefreshCw className="h-4 w-4" />{tx("刷新", "Refresh")}</Button>
      </div>
      <div className="grid gap-3 sm:grid-cols-3">
        <Card><CardContent className="py-3"><p className="text-xs text-muted-foreground">{tx("映射规则", "Mappings")}</p><p className="text-2xl font-semibold tabular-nums">{items.length}</p></CardContent></Card>
        <Card><CardContent className="py-3"><p className="text-xs text-muted-foreground">{tx("正在监听", "Listening")}</p><p className="text-2xl font-semibold tabular-nums">{listening}</p></CardContent></Card>
        <Card><CardContent className="py-3"><p className="text-xs text-muted-foreground">{tx("你的来源地址 · 端口范围", "Your address · port range")}</p><p className="truncate text-sm font-medium">{String(mappings.data?.clientAddress || "—")} · {String(range.min ?? "—")}–{String(range.max ?? "—")}</p></CardContent></Card>
      </div>
      {isAdmin ? <CreateMapping hosts={allHosts} clientAddress={String(mappings.data?.clientAddress || "")} onCreated={mappings.reload} /> : null}
      {mappings.error ? <p role="alert" className="text-sm text-destructive">{mappings.error.message}</p> : null}
      {!mappings.loading && !items.length ? <Card><CardContent className="py-10 text-center text-sm text-muted-foreground">{tx("还没有端口映射。选择主机和目标端口即可创建第一条。", "No port mappings yet. Pick a host and a target port to create one.")}</CardContent></Card> : null}
      <div className="grid gap-3 xl:grid-cols-2">
        {items.map((item) => <MappingCard key={item.id} mapping={item} address={address} isAdmin={isAdmin} onChanged={mappings.reload} />)}
      </div>
      <Card>
        <CardHeader className="pb-1"><CardTitle className="text-sm">{tx("Agent 通道状态", "Agent channels")}</CardTitle><CardDescription>{tx("心跳、认证通道与你的活动会话。", "Heartbeat, authenticated channel and your active sessions.")}</CardDescription></CardHeader>
        <CardContent>
          {hosts.error ? <p role="alert" className="text-destructive">{hosts.error.message}</p> : null}
          {!hosts.loading && !agentHosts.length ? <p className="text-sm text-muted-foreground">{tx("暂无 Agent 主机。", "No Agent hosts.")}</p> : null}
          {agentHosts.map((host) => <HostTunnel key={host.id} host={host} />)}
        </CardContent>
      </Card>
    </div>
  );
}
