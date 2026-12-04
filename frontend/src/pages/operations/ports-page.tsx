// Listening ports and connections, with the sensitive ones flagged.
import { EmptyState } from "@/components/ui/states";
import { DataTable, type DataColumn } from "@/components/data-table";
import { PageActions } from "@/components/page-shell";
import { listenScope, normalizePortRow, portConflicts, portHolders, portUse, publishedContainerPorts, sortPorts, type PortUse } from "@/lib/host-network";
import { openAppPath } from "@/lib/app-navigate";
import { useMemo, useState, type ReactNode } from "react";
import { RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { RawOutput } from "@/pages/network-views";
import { ProcessDetailDialog } from "@/pages/process-detail";
import { PortReach } from "@/pages/port-reach";
import { Busy, Output, type ReadyProps, Shell, structuredRows } from "@/pages/operations/shared";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/usability-fixes";

const portStateLabels: Record<string, [string, string]> = {
  LISTEN: ["监听中", "Listening"],
  UNCONN: ["监听中", "Listening"],
  ESTAB: ["已连接", "Established"],
  ESTABLISHED: ["已连接", "Established"],
  "TIME-WAIT": ["等待关闭", "Time wait"],
  TIME_WAIT: ["等待关闭", "Time wait"],
  "CLOSE-WAIT": ["待关闭", "Close wait"],
  CLOSE_WAIT: ["待关闭", "Close wait"],
  "SYN-SENT": ["连接中", "Connecting"],
  "SYN-RECV": ["连接中", "Connecting"],
  "FIN-WAIT-1": ["关闭中", "Closing"],
  "FIN-WAIT-2": ["关闭中", "Closing"],
};

function portStateLabel(state: string, tx: (zh: string, en: string) => string) {
  const label = portStateLabels[state.toUpperCase()];
  return label ? tx(label[0], label[1]) : state || "—";
}

// Services that should normally only be reached locally or through a
// firewall rule; listening on every interface is worth a look.
const sensitivePorts: Record<string, string> = {
  "21": "FTP", "23": "Telnet", "111": "rpcbind", "445": "SMB", "1433": "SQL Server", "2375": "Docker API", "2379": "etcd", "3306": "MySQL", "3389": "RDP", "5432": "PostgreSQL", "5601": "Kibana", "5900": "VNC", "5984": "CouchDB", "6379": "Redis", "8086": "InfluxDB", "9000": "MinIO/PHP-FPM", "9090": "Prometheus", "9200": "Elasticsearch", "11211": "Memcached", "15672": "RabbitMQ", "27017": "MongoDB", "50070": "HDFS",
};

export function exposedSensitive(row: { address: string; port: string | number }) {
  return listenScope(row.address) === "all" ? sensitivePorts[String(row.port)] || "" : "";
}

function ScopeBadge({ address }: { address: string }) {
  const { tx } = useI18n();
  const scope = listenScope(address);
  const label = scope === "local" ? tx("仅本机", "Local only") : scope === "all" ? tx("所有网卡", "All interfaces") : tx("指定地址", "Specific address");
  const tone = scope === "local" ? "bg-muted text-muted-foreground" : scope === "all" ? "bg-warning/10 text-warning" : "bg-primary/10 text-primary";
  return <span className={`inline-flex rounded-full px-2 py-0.5 text-xs ${tone}`}>{label}</span>;
}

type PortRow = ReturnType<typeof normalizePortRow>;

/** Listening ports or connections as a table; shared by the ports and network pages. */
export function PortTable({ rows, connections, published, onProcess, toolbar }: { rows: PortRow[]; connections: boolean; toolbar?: ReactNode; published?: Map<string, string>; onProcess?: (pid: number) => void }) {
  const { t, tx } = useI18n();
  const serviceKeys: Record<string, string> = { "Mail (SMTP)": "svcMail", NTP: "svcNtp", "Container runtime": "svcRuntime", Printing: "svcPrinting", "Remote desktop": "svcRemoteDesktop" };
  const serviceLabel = (name: string) => serviceKeys[name] ? t(`usabilityFixes.${serviceKeys[name]}`) : name;
  const useLabel = (use: PortUse) => use.kind === "container" ? <PlainButton type="button" onClick={() => openAppPath("/docker")} className="text-primary hover:underline">{tx("容器", "Container")}{use.name ? ` ${use.name}` : ""}</PlainButton> : use.kind === "site" ? <PlainButton type="button" onClick={() => openAppPath("/websites")} className="text-primary hover:underline">{tx("网站服务", "Web server")}</PlainButton> : use.kind === "service" ? <span>{serviceLabel(use.name)}</span> : <span>{tx("面板组件", "Panel component")}</span>;
  // Rows have no name of their own; the same socket can be listed twice.
  const keys = useMemo(() => {
    const seen = new Map<string, number>();
    return new Map(rows.map((row) => {
      const key = `${row.protocol}-${row.address}-${row.port}-${row.remoteAddress}-${row.remotePort}-${row.pid}`;
      const again = seen.get(key) || 0;
      seen.set(key, again + 1);
      return [row, again ? `${key}-${again}` : key];
    }));
  }, [rows]);
  const columns: DataColumn<PortRow>[] = [
    { key: "protocol", header: tx("协议", "Protocol"), value: (row) => row.protocol, className: "text-xs font-medium", cell: (row) => row.protocol },
    { key: "address", header: tx("本地地址", "Local address"), value: (row) => row.address, className: "font-mono text-body-sm", cell: (row) => row.address || "*" },
    { key: "port", header: tx("端口", "Port"), required: true, value: (row) => Number(row.port) || String(row.port), className: "font-mono text-body-sm font-semibold", cell: (row) => row.port || "—" },
    ...(connections ? [] : [{ key: "scope", header: tx("访问范围", "Reachable from"), value: (row) => listenScope(row.address), cell: (row) => <><ScopeBadge address={row.address} />{exposedSensitive(row) && <span className="ml-1 inline-flex rounded-full bg-destructive/10 px-2 py-0.5 text-xs text-destructive" title={tx("{name} 通常不应直接对外开放", "{name} usually should not be exposed", { name: exposedSensitive(row) })}>{tx("注意", "Check")}</span>}</> } satisfies DataColumn<PortRow>]),
    ...(published ? [{ key: "use", header: tx("用途", "Used by"), className: "text-xs", cell: (row) => { const use = portUse(row, published); return use ? useLabel(use) : <span className="text-muted-foreground">—</span>; } } satisfies DataColumn<PortRow>] : []),
    ...(connections ? [{ key: "remote", header: tx("远端地址", "Remote address"), value: (row) => row.remoteAddress ? `${row.remoteAddress}:${row.remotePort || "*"}` : "", className: "font-mono text-body-sm", cell: (row) => row.remoteAddress ? `${row.remoteAddress}:${row.remotePort || "*"}` : "—" } satisfies DataColumn<PortRow>] : []),
    { key: "state", header: tx("状态", "State"), value: (row) => portStateLabel(row.state, tx), className: "text-xs", cell: (row) => portStateLabel(row.state, tx) },
    { key: "process", header: tx("进程", "Process"), value: (row) => row.process, csv: (row) => `${row.process || ""}${row.pid ? ` (${row.pid})` : ""}`, className: "text-body-sm", cell: (row) => <>{row.process ? <span>{onProcess && row.pid ? <PlainButton type="button" className="text-primary hover:underline" title={tx("查看进程详情", "Process details")} onClick={() => onProcess(row.pid)}>{row.process}</PlainButton> : row.process}<span className="ml-1 text-xs text-muted-foreground">PID {row.pid || "—"}</span></span> : <span className="text-xs text-muted-foreground">{tx("未知", "Unknown")}</span>}</> },
  ];
  return (
    <DataTable
      id={connections ? "connections" : "ports"}
      columns={columns}
      rows={rows}
      rowKey={(row) => keys.get(row) || ""}
      searchPlaceholder={tx("搜索端口、地址或进程", "Search port, address or process")}
      searchText={(row) => `${row.protocol} ${row.address} ${row.port} ${row.process} ${row.pid} ${row.remoteAddress}`}
      exportName={connections ? "connections" : "ports"}
      toolbar={toolbar}
    />
  );
}

/** The network page's port tabs: filter, exposure warning and the table. */
export function NetworkPorts({ result, output, connections }: { result: Record<string, unknown>; output: string; connections: boolean }) {
  const { tx } = useI18n();
  const all = structuredRows(result.ports ?? result.Ports).map(normalizePortRow);
  const scoped = connections ? all.filter((row) => !["LISTEN", "UNCONN"].includes(row.state.toUpperCase())) : all.filter((row) => ["LISTEN", "UNCONN"].includes(row.state.toUpperCase()));
  const rows = sortPorts(scoped);
  const risky = connections ? [] : [...new Set(scoped.map((row) => exposedSensitive(row) ? `${exposedSensitive(row)} (${row.port})` : "").filter(Boolean))];
  if (!all.length) return <RawOutput output={output} />;
  const established = scoped.filter((row) => row.state.toUpperCase() === "ESTABLISHED").length;
  return (
    <div className="space-y-3">
      <p className="text-xs text-muted-foreground">{connections ? tx("共 {n} 条连接，其中 {e} 条已建立", "{n} connections, {e} established", { n: scoped.length, e: established }) : tx("共 {n} 个监听端口，其中 {o} 个对所有网卡开放", "{n} listening ports, {o} open on every interface", { n: scoped.length, o: scoped.filter((row) => listenScope(row.address) === "all").length })}</p>
      {risky.length > 0 && <p role="note" className="rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{tx("这些服务监听在所有网卡上：{list}。如果没有用防火墙或云安全组限制来源，外网也能访问。", "These listen on every interface: {list}. Unless a firewall or security group limits the source, they are reachable from the Internet.", { list: risky.join(listSep()) })}</p>}
      {rows.length ? <PortTable rows={rows} connections={connections} /> : <EmptyState title={tx("没有匹配的条目", "Nothing matches")} className="py-6" />}
      <RawOutput output={output} />
    </div>
  );
}

export function PortsPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t, tx } = useI18n();
  return (
    <Shell
      area="ports"
      title={t("nav.ports.label")}
      description={tx("本机正在监听的端口与对应进程；绑定具体 IP 的服务排在最前。", "Ports this host listens on and their processes; services bound to a specific IP come first.")}
      preferredHostId={hostId}
      capability="network"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
      initialAction="list"
    >
      {(state) => {
        const connections = state.lastAction === "connections";
        const all = structuredRows(state.result.ports ?? state.result.Ports).map(normalizePortRow);
        const scoped = connections ? all.filter((row) => !["LISTEN", "UNCONN"].includes(row.state.toUpperCase())) : all.filter((row) => ["LISTEN", "UNCONN"].includes(row.state.toUpperCase()));
        const rows = sortPorts(scoped);
        const risky = connections ? [] : [...new Set(scoped.map((row) => exposedSensitive(row) ? `${exposedSensitive(row)} (${row.port})` : "").filter(Boolean))];
        return (
          <Card>
            <CardHeader>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <CardTitle>{connections ? tx("当前连接", "Connections") : tx("监听端口", "Listening ports")}</CardTitle>
                  <CardDescription>{tx("共 {count} 条", "{count} entries", { count: rows.length })}</CardDescription>
                </div>
                <div className="flex flex-wrap gap-2">
                  <div role="group" className="flex gap-0.5 rounded-lg bg-muted p-0.5">
                    <PlainButton type="button" aria-pressed={!connections} disabled={!state.ready || state.busy} onClick={() => void state.run("list")} className={`h-8 rounded-md px-3 text-xs ${!connections ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}>{tx("监听端口", "Listening")}</PlainButton>
                    <PlainButton type="button" aria-pressed={connections} disabled={!state.ready || state.busy} onClick={() => void state.run("connections")} className={`h-8 rounded-md px-3 text-xs ${connections ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}>{tx("当前连接", "Connections")}</PlainButton>
                  </div>
                  <PageActions><Button variant="outline" size="sm" onClick={() => void state.run(connections ? "connections" : "list")} disabled={!state.ready || state.busy}>
                    <RefreshCw className={`h-4 w-4 ${state.busy ? "animate-spin" : ""}`} />
                    {t("common.refresh")}
                  </Button></PageActions>
                </div>
              </div>
            </CardHeader>
            <CardContent className="space-y-3">
              {risky.length > 0 && <p role="note" className="rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{tx("这些服务监听在所有网卡上：{list}。如果没有用防火墙或云安全组限制来源，外网也能访问，建议改为只监听 127.0.0.1 或限制来源 IP。", "These listen on every interface: {list}. Unless a firewall or cloud security group limits who can connect, they are reachable from the Internet; bind them to 127.0.0.1 or restrict the source.", { list: risky.join(listSep()) })}</p>}
              {state.error ? (
                <p className="text-sm text-destructive">{errorMessage(state.error, t)}</p>
              ) : state.busy && !all.length ? (
                <Busy />
              ) : rows.length || (!connections && all.length) ? (
                connections ? <PortTable rows={rows} connections /> : <ListeningPorts hostId={state.hostId} address={state.host?.address || ""} linux={Boolean(state.hostId) && !/windows/i.test(state.host?.os || "")} rows={rows} all={scoped} />
              ) : (
                <Output value={all.length ? "" : state.output} busy={state.busy} placeholder={t("core.noData")} />
              )}
            </CardContent>
          </Card>
        );
      }}
    </Shell>
  );
}

/** Listening ports with what each is for, port clashes, a free-port check and process details. */
function ListeningPorts({ hostId, address, linux, rows, all }: { hostId?: string; address: string; linux: boolean; rows: PortRow[]; all: PortRow[] }) {
  const { tx } = useI18n();
  const [detailPid, setDetailPid] = useState<number | null>(null);
  const [check, setCheck] = useState("");
  // Containers are optional: a host without Docker just shows no container uses.
  const docker = useV8Query((signal) => hostId ? v8Api.getDockerSnapshot(hostId, { signal }).catch(() => undefined) : Promise.resolve(undefined), [hostId], { passSignal: true });
  const published = publishedContainerPorts(docker.data?.containers || []);
  const conflicts = portConflicts(all);
  const checkPort = Number(check);
  const validCheck = /^\d+$/.test(check.trim()) && checkPort > 0 && checkPort < 65536;
  const holders = validCheck ? portHolders(all, checkPort) : [];
  const tcpHolders = holders.filter((row) => /tcp/i.test(row.protocol));
  return (
    <div className="space-y-3">
      {conflicts.length > 0 && <p role="note" className="rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{tx("这些端口有不同的程序同时监听：{list}。通常只有一个能收到连接，或其中一个已顶替另一个，请确认是否配置冲突。", "Different programs listen on these ports: {list}. Usually only one gets the connections, or one has taken the other's place; check for a configuration clash.", { list: conflicts.map((item) => `${item.protocol} ${item.port}（${item.processes.join(" / ")}）`).join(listSep()) })}</p>}
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <label className="flex items-center gap-2"><span className="text-xs text-muted-foreground">{tx("端口是否空闲", "Is a port free")}</span><Input value={check} onChange={(event) => setCheck(event.target.value.replace(/[^\d]/g, "").slice(0, 5))} inputMode="numeric" placeholder="8080" aria-label={tx("要检查的端口", "Port to check")} className="h-8 w-24 rounded-md border bg-background px-2 font-mono text-sm" /></label>
        {validCheck && (holders.length
          ? <span className="text-warning">{tx("已被占用：{list}", "In use by {list}", { list: [...new Set(holders.map((row) => `${row.process || tx("未知进程", "unknown")}${row.pid ? ` (PID ${row.pid})` : ""} ${row.protocol} ${row.address || "*"}`))].join(listSep()) })}</span>
          : <span className="text-success">{tx("空闲，没有程序监听 {port}", "Free: nothing listens on {port}", { port: String(checkPort) })}</span>)}
        {check && !validCheck && <span className="text-xs text-muted-foreground">{tx("端口为 1–65535", "Ports run from 1 to 65535")}</span>}
      </div>
      {hostId && validCheck && tcpHolders.length > 0 && <PortReach hostId={hostId} address={address} port={checkPort} localOnly={tcpHolders.every((row) => listenScope(row.address || "") === "local")} />}
      {rows.length ? <PortTable rows={rows} connections={false} published={published} onProcess={linux ? setDetailPid : undefined} /> : <EmptyState title={tx("没有匹配的条目", "Nothing matches")} className="py-6" />}
      {detailPid !== null && hostId && <ProcessDetailDialog hostId={hostId} pid={detailPid} onClose={() => setDetailPid(null)} onOpen={setDetailPid} />}
    </div>
  );
}
