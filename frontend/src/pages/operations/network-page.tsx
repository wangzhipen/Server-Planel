// A host's network: interfaces, routes and the network actions.
import { useState } from "react";
import { Checkbox } from "@/components/ui/checkbox";
import "@/i18n/pages/usability-fixes";
import { PageActions } from "@/components/page-shell";
import { parseNetworkStatus, primaryAddress } from "@/lib/host-network";
import { RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { DataTable } from "@/components/data-table";
import { FirewallPanel, NetworkToolsPanel } from "@/pages/network-tools";
import { useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { DnsView, InterfacesView, RawOutput, RoutesView } from "@/pages/network-views";
import { DnsCompare, FirewallHits, NetworkTrends, SpeedTest } from "@/pages/network-depth";
import { Output, type ReadyProps, Shell } from "@/pages/operations/shared";
import { NetworkPorts } from "@/pages/operations/ports-page";
import { useSession } from "@/pages/k8s/k8s-data";
import { WireGuardCard } from "@/pages/wireguard-card";

const interfaceKindLabels: Record<string, [string, string]> = {
  physical: ["物理网卡", "Ethernet"],
  wireless: ["无线网卡", "Wireless"],
  docker: ["Docker 网桥", "Docker bridge"],
  virtual: ["虚拟网卡", "Virtual"],
  loopback: ["本地回环", "Loopback"],
  other: ["其他", "Other"],
};

// Per-container and overlay interfaces: dozens on a Docker or Kubernetes host.
const virtualInterface = /^(veth|cali|cni|flannel|docker\d|br-|virbr|vnet|tap|tun|kube-|cilium|vxlan|weave|lxc)/;

function NetworkOverview({ output }: { output: string }) {
  const { t, tx } = useI18n();
  const [showVirtual, setShowVirtual] = useState(false);
  const status = parseNetworkStatus(output);
  const primary = primaryAddress(status);
  const virtualCount = status.interfaces.filter((item) => virtualInterface.test(item.name) && item.name !== status.gateway?.dev).length;
  const shown = showVirtual ? status.interfaces : status.interfaces.filter((item) => !virtualInterface.test(item.name) || item.name === status.gateway?.dev);
  if (!status.interfaces.length) return <Output value={output} busy={false} placeholder={tx("暂无数据", "No data")} />;
  return (
    <div className="space-y-4">
      <div className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(180px,1fr))]">
        <div className="rounded-xl border border-border/70 bg-muted/30 p-3"><p className="text-xs text-muted-foreground">{tx("主机地址", "Host address")}</p><p className="mt-1 font-mono text-sm font-semibold">{primary || "—"}</p></div>
        <div className="rounded-xl border border-border/70 bg-muted/30 p-3"><p className="text-xs text-muted-foreground">{tx("默认网关", "Default gateway")}</p><p className="mt-1 font-mono text-sm font-semibold">{status.gateway ? `${status.gateway.via}` : "—"}</p>{status.gateway && <p className="text-xs text-muted-foreground">{tx("经由 {dev}", "via {dev}", { dev: status.gateway.dev })}</p>}</div>
        <div className="rounded-xl border border-border/70 bg-muted/30 p-3"><p className="text-xs text-muted-foreground">{tx("DNS 服务器", "DNS servers")}</p><p className="mt-1 font-mono text-sm font-semibold">{status.dns.join(listSep()) || "—"}</p></div>
        <div className="rounded-xl border border-border/70 bg-muted/30 p-3"><p className="text-xs text-muted-foreground">{tx("网卡", "Interfaces")}</p><p className="mt-1 text-sm font-semibold">{tx("{up} 个已连接 / 共 {total} 个", "{up} up of {total}", { up: status.interfaces.filter((item) => item.state === "up").length, total: status.interfaces.length })}</p></div>
      </div>
      {virtualCount > 0 && (
        <label className="flex items-center gap-2 text-sm text-muted-foreground">
          <Checkbox checked={showVirtual} onChange={(event) => setShowVirtual(event.target.checked)} />
          {t("usabilityFixes.showVirtual", { n: virtualCount })}
        </label>
      )}
      <DataTable
        id="network-interfaces"
        rows={shown}
        rowKey={(item) => item.name}
        searchable={shown.length > 8}
        columns={[
          { key: "name", header: tx("网卡名称", "Interface"), required: true, width: 190, value: (item) => item.name, cell: (item) => <span className="font-mono text-body-sm font-semibold">{item.name}{item.name === status.gateway?.dev && <span className="ml-2 rounded-full bg-primary/10 px-2 py-0.5 font-sans text-micro font-normal text-primary">{tx("默认出口", "Default route")}</span>}</span> },
          { key: "type", header: tx("类型", "Type"), width: 130, value: (item) => item.kind, cell: (item) => tx(...interfaceKindLabels[item.kind]) },
          { key: "state", header: tx("状态", "State"), width: 110, value: (item) => item.state, cell: (item) => <span className="inline-flex items-center gap-1.5 text-body-sm"><span className={`h-2 w-2 rounded-full ${item.state === "up" ? "bg-success" : item.state === "down" ? "bg-muted-foreground/40" : "bg-warning"}`} />{item.state === "up" ? tx("已连接", "Up") : item.state === "down" ? tx("未连接", "Down") : tx("未知", "Unknown")}</span> },
          { key: "ipv4", header: tx("IPv4 地址", "IPv4"), width: 190, value: (item) => item.ipv4.join(" "), cell: (item) => <div className="font-mono text-body-sm">{item.ipv4.length ? item.ipv4.map((value) => <div key={value}>{value}</div>) : <span className="text-muted-foreground">—</span>}</div> },
          { key: "ipv6", header: tx("IPv6 地址", "IPv6"), width: 260, value: (item) => item.ipv6.join(" "), cell: (item) => <div className="font-mono text-xs text-muted-foreground">{item.ipv6.length ? item.ipv6.map((value) => <div key={value} className="truncate" title={value}>{value}</div>) : "—"}</div> },
        ]}
      />
      <details className="rounded-lg border border-border/70 p-3 text-sm">
        <summary className="cursor-pointer text-muted-foreground">{tx("查看原始输出", "Raw output")}</summary>
        <Output value={output} busy={false} placeholder="" />
      </details>
    </div>
  );
}

function NetworkOutputPage({
  area,
  titleKey,
  description,
  capability,
  hostId,
  hostReady,
  hostReadyMessage,
  actions,
}: ReadyProps & {
  area: string;
  titleKey: string;
  description: string;
  capability: string;
  actions: string[];
}) {
  const { t, tx } = useI18n();
  const session = useSession();
  const isAdmin = (session.data as { user?: { role?: string } } | undefined)?.user?.role === "admin";
  return (
    <Shell
      area={area}
      title={t(titleKey)}
      description={description}
      preferredHostId={hostId}
      capability={capability}
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
      initialAction={actions[0]}
    >
      {(state) => {
        return (
          <>
          <Card>
            <CardHeader>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <CardTitle>{networkActionLabel(state.lastAction || actions[0], tx) || t(titleKey)}</CardTitle>
                  <CardDescription>
                    {tx("网卡、地址、路由与 DNS", "Interfaces, addresses, routes and DNS")}
                  </CardDescription>
                </div>
                <div className="flex flex-wrap gap-2 max-md:order-last max-md:-mx-1 max-md:w-full max-md:flex-nowrap max-md:overflow-x-auto max-md:px-1 max-md:pb-1 max-md:[&>button]:shrink-0">
                  {actions.map((action) => (
                    <Button
                      key={action}
                      size="sm"
                      variant={
                        (state.lastAction || actions[0]) === action
                          ? "default"
                          : "outline"
                      }
                      disabled={!state.ready || state.busy}
                      onClick={() => void state.run(action)}
                    >
                    {networkActionLabel(action, tx) || (action === "connections" ? t("core.connections") : t("core.list"))}
                    </Button>
                  ))}
                </div>
                <PageActions><Button
                    variant="outline"
                    onClick={() => void state.run(actions[0])}
                    disabled={!state.ready || state.busy}
                  >
                    <RefreshCw className="h-4 w-4" />
                    {t("core.refreshData")}
                  </Button></PageActions>
              </div>
            </CardHeader>
            <CardContent>
              {state.error ? (
                <p className="text-sm text-destructive">{errorMessage(state.error, t)}</p>
              ) : area === "network" && !state.busy && state.output ? (
                <NetworkActionView action={state.lastAction || actions[0]} output={state.output} result={state.result} />
              ) : (
                <Output
                  value={state.output}
                  busy={state.busy}
                  placeholder={t("core.noData")}
                />
              )}
            </CardContent>
          </Card>
          {area === "network" ? <>
            <NetworkToolsPanel hostId={state.hostId} enabled={state.ready} />
            <FirewallPanel hostId={state.hostId} enabled={state.ready} />
            {state.hostId && state.ready && <NetworkTrends hostId={state.hostId} />}
            {/* Counters, resolver comparison and speed tests run Linux tools on the host. */}
            {state.hostId && state.ready && !/windows/i.test(state.host?.os || "") && <>
              <FirewallHits hostId={state.hostId} />
              <DnsCompare hostId={state.hostId} />
              <SpeedTest hostId={state.hostId} />
              {isAdmin && <WireGuardCard hostId={state.hostId} hostAddress={state.host?.address} />}
            </>}
          </> : null}
          </>
        );
      }}
    </Shell>
  );
}

/** Each network tab as a structured view; the raw text stays one click away. */
function NetworkActionView({ action, output, result }: { action: string; output: string; result: Record<string, unknown> }) {
  if (action === "status") return <NetworkOverview output={output} />;
  if (action === "interfaces") return <InterfacesView output={output} />;
  if (action === "routes") return <RoutesView output={output} />;
  if (action === "dns") return <DnsView output={output} />;
  if (action === "ports" || action === "connections") return <NetworkPorts result={result} output={output} connections={action === "connections"} />;
  return <RawOutput output={output} />;
}

function networkActionLabel(action: string, tx: (zh: string, en: string) => string) {
  const labels: Record<string, [string, string]> = { status: ["概览", "Overview"], interfaces: ["网卡", "Interfaces"], routes: ["路由", "Routes"], dns: ["DNS", "DNS"], ports: ["监听端口", "Listening ports"], connections: ["连接", "Connections"] };
  const label = labels[action];
  return label ? tx(label[0], label[1]) : "";
}

export function NetworkPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  return (
    <NetworkOutputPage
      area="network"
      titleKey="nav.network.label"
      description={t("core.networkDescription")}
      capability="network"
      hostId={hostId}
      hostReady={hostReady}
      hostReadyMessage={hostReadyMessage}
      actions={[
        "status",
        "interfaces",
        "routes",
        "dns",
        "ports",
        "connections",
      ]}
    />
  );
}
