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
import "@/i18n/pages/ports-page";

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
  const { t } = useI18n();
  const scope = listenScope(address);
  const label = scope === "local" ? t("portsPage.localOnly") : scope === "all" ? t("portsPage.allInterfaces") : t("portsPage.specificAddress");
  const tone = scope === "local" ? "bg-muted text-muted-foreground" : scope === "all" ? "bg-warning/10 text-warning" : "bg-primary/10 text-primary";
  return <span className={`inline-flex rounded-full px-2 py-0.5 text-xs ${tone}`}>{label}</span>;
}

type PortRow = ReturnType<typeof normalizePortRow>;

/** Listening ports or connections as a table; shared by the ports and network pages. */
export function PortTable({ rows, connections, published, onProcess, toolbar }: { rows: PortRow[]; connections: boolean; toolbar?: ReactNode; published?: Map<string, string>; onProcess?: (pid: number) => void }) {
  const { t, tx } = useI18n();
  const serviceKeys: Record<string, string> = { "Mail (SMTP)": "svcMail", NTP: "svcNtp", "Container runtime": "svcRuntime", Printing: "svcPrinting", "Remote desktop": "svcRemoteDesktop" };
  const serviceLabel = (name: string) => serviceKeys[name] ? t(`usabilityFixes.${serviceKeys[name]}`) : name;
  const useLabel = (use: PortUse) => use.kind === "container" ? <PlainButton type="button" onClick={() => openAppPath("/docker")} className="text-primary hover:underline">{t("portsPage.container")}{use.name ? ` ${use.name}` : ""}</PlainButton> : use.kind === "site" ? <PlainButton type="button" onClick={() => openAppPath("/websites")} className="text-primary hover:underline">{t("portsPage.webServer")}</PlainButton> : use.kind === "service" ? <span>{serviceLabel(use.name)}</span> : <span>{t("portsPage.panelComponent")}</span>;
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
    { key: "protocol", header: t("portsPage.protocol"), value: (row) => row.protocol, className: "text-xs font-medium", cell: (row) => row.protocol },
    { key: "address", header: t("portsPage.localAddress"), value: (row) => row.address, className: "font-mono text-body-sm", cell: (row) => row.address || "*" },
    { key: "port", header: t("portsPage.port"), required: true, value: (row) => Number(row.port) || String(row.port), className: "font-mono text-body-sm font-semibold", cell: (row) => row.port || "—" },
    ...(connections ? [] : [{ key: "scope", header: t("portsPage.reachableFrom"), value: (row) => listenScope(row.address), cell: (row) => <><ScopeBadge address={row.address} />{exposedSensitive(row) && <span className="ml-1 inline-flex rounded-full bg-destructive/10 px-2 py-0.5 text-xs text-destructive" title={t("portsPage.usuallyShouldNotBe", { name: exposedSensitive(row) })}>{t("portsPage.check")}</span>}</> } satisfies DataColumn<PortRow>]),
    ...(published ? [{ key: "use", header: t("portsPage.usedBy"), className: "text-xs", cell: (row) => { const use = portUse(row, published); return use ? useLabel(use) : <span className="text-muted-foreground">—</span>; } } satisfies DataColumn<PortRow>] : []),
    ...(connections ? [{ key: "remote", header: t("portsPage.remoteAddress"), value: (row) => row.remoteAddress ? `${row.remoteAddress}:${row.remotePort || "*"}` : "", className: "font-mono text-body-sm", cell: (row) => row.remoteAddress ? `${row.remoteAddress}:${row.remotePort || "*"}` : "—" } satisfies DataColumn<PortRow>] : []),
    { key: "state", header: t("portsPage.state"), value: (row) => portStateLabel(row.state, tx), className: "text-xs", cell: (row) => portStateLabel(row.state, tx) },
    { key: "process", header: t("portsPage.process"), value: (row) => row.process, csv: (row) => `${row.process || ""}${row.pid ? ` (${row.pid})` : ""}`, className: "text-body-sm", cell: (row) => <>{row.process ? <span>{onProcess && row.pid ? <PlainButton type="button" className="text-primary hover:underline" title={t("portsPage.processDetails")} onClick={() => onProcess(row.pid)}>{row.process}</PlainButton> : row.process}<span className="ml-1 text-xs text-muted-foreground">PID {row.pid || "—"}</span></span> : <span className="text-xs text-muted-foreground">{t("portsPage.unknown")}</span>}</> },
  ];
  return (
    <DataTable
      id={connections ? "connections" : "ports"}
      columns={columns}
      rows={rows}
      rowKey={(row) => keys.get(row) || ""}
      searchPlaceholder={t("portsPage.searchPortAddressOr")}
      searchText={(row) => `${row.protocol} ${row.address} ${row.port} ${row.process} ${row.pid} ${row.remoteAddress}`}
      exportName={connections ? "connections" : "ports"}
      toolbar={toolbar}
    />
  );
}

/** The network page's port tabs: filter, exposure warning and the table. */
export function NetworkPorts({ result, output, connections }: { result: Record<string, unknown>; output: string; connections: boolean }) {
  const { t } = useI18n();
  const all = structuredRows(result.ports ?? result.Ports).map(normalizePortRow);
  const scoped = connections ? all.filter((row) => !["LISTEN", "UNCONN"].includes(row.state.toUpperCase())) : all.filter((row) => ["LISTEN", "UNCONN"].includes(row.state.toUpperCase()));
  const rows = sortPorts(scoped);
  const risky = connections ? [] : [...new Set(scoped.map((row) => exposedSensitive(row) ? `${exposedSensitive(row)} (${row.port})` : "").filter(Boolean))];
  if (!all.length) return <RawOutput output={output} />;
  const established = scoped.filter((row) => row.state.toUpperCase() === "ESTABLISHED").length;
  return (
    <div className="space-y-3">
      <p className="text-xs text-muted-foreground">{connections ? t("portsPage.connectionsEstablished", { n: scoped.length, e: established }) : t("portsPage.listeningPortsOpenOn", { n: scoped.length, o: scoped.filter((row) => listenScope(row.address) === "all").length })}</p>
      {risky.length > 0 && <p role="note" className="rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{t("portsPage.theseListenOnEvery", { list: risky.join(listSep()) })}</p>}
      {rows.length ? <PortTable rows={rows} connections={connections} /> : <EmptyState title={t("portsPage.nothingMatches")} className="py-6" />}
      <RawOutput output={output} />
    </div>
  );
}

export function PortsPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  return (
    <Shell
      area="ports"
      title={t("nav.ports.label")}
      description={t("portsPage.portsThisHostListens")}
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
                  <CardTitle>{connections ? t("portsPage.connections") : t("portsPage.listeningPorts")}</CardTitle>
                  <CardDescription>{t("portsPage.entries", { count: rows.length })}</CardDescription>
                </div>
                <div className="flex flex-wrap gap-2">
                  <div role="group" className="flex gap-0.5 rounded-lg bg-muted p-0.5">
                    <PlainButton type="button" aria-pressed={!connections} disabled={!state.ready || state.busy} onClick={() => void state.run("list")} className={`h-8 rounded-md px-3 text-xs ${!connections ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}>{t("portsPage.listening")}</PlainButton>
                    <PlainButton type="button" aria-pressed={connections} disabled={!state.ready || state.busy} onClick={() => void state.run("connections")} className={`h-8 rounded-md px-3 text-xs ${connections ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}>{t("portsPage.connections")}</PlainButton>
                  </div>
                  <PageActions><Button variant="outline" size="sm" onClick={() => void state.run(connections ? "connections" : "list")} disabled={!state.ready || state.busy}>
                    <RefreshCw className={`h-4 w-4 ${state.busy ? "animate-spin" : ""}`} />
                    {t("common.refresh")}
                  </Button></PageActions>
                </div>
              </div>
            </CardHeader>
            <CardContent className="space-y-3">
              {risky.length > 0 && <p role="note" className="rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{t("portsPage.theseListenOnEvery2", { list: risky.join(listSep()) })}</p>}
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
  const { t } = useI18n();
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
      {conflicts.length > 0 && <p role="note" className="rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{t("portsPage.differentProgramsListenOn", { list: conflicts.map((item) => `${item.protocol} ${item.port}（${item.processes.join(" / ")}）`).join(listSep()) })}</p>}
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <label className="flex items-center gap-2"><span className="text-xs text-muted-foreground">{t("portsPage.isAPortFree")}</span><Input value={check} onChange={(event) => setCheck(event.target.value.replace(/[^\d]/g, "").slice(0, 5))} inputMode="numeric" placeholder="8080" aria-label={t("portsPage.portToCheck")} className="h-8 w-24 rounded-md border bg-background px-2 font-mono text-sm" /></label>
        {validCheck && (holders.length
          ? <span className="text-warning">{t("portsPage.inUseBy", { list: [...new Set(holders.map((row) => `${row.process || t("portsPage.unknown2")}${row.pid ? ` (PID ${row.pid})` : ""} ${row.protocol} ${row.address || "*"}`))].join(listSep()) })}</span>
          : <span className="text-success">{t("portsPage.freeNothingListensOn", { port: String(checkPort) })}</span>)}
        {check && !validCheck && <span className="text-xs text-muted-foreground">{t("portsPage.portsRunFrom1")}</span>}
      </div>
      {hostId && validCheck && tcpHolders.length > 0 && <PortReach hostId={hostId} address={address} port={checkPort} localOnly={tcpHolders.every((row) => listenScope(row.address || "") === "local")} />}
      {rows.length ? <PortTable rows={rows} connections={false} published={published} onProcess={hostId ? setDetailPid : undefined} /> : <EmptyState title={t("portsPage.nothingMatches")} className="py-6" />}
      {detailPid !== null && hostId && <ProcessDetailDialog hostId={hostId} pid={detailPid} windowsHost={!linux} onClose={() => setDetailPid(null)} onOpen={setDetailPid} />}
    </div>
  );
}
