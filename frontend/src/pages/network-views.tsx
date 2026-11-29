import { useMemo, useState } from "react";
import { ArrowRight, Cable, Globe2, Network, Route, Search, Server, Wifi } from "lucide-react";
import { DataTable } from "@/components/data-table";
import { useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { isWindowsOutput, parseLinuxDns, parseLinuxInterfaces, parseLinuxRoutes, parseWindowsDns, parseWindowsInterfaces, parseWindowsRoutes, type NetInterface, type NetRoute } from "@/pages/network-parse";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

const kindLabels: Record<NetInterface["kind"], [string, string]> = {
  physical: ["物理网卡", "Ethernet"], wireless: ["无线网卡", "Wireless"], docker: ["Docker 网络", "Docker"], bridge: ["网桥", "Bridge"],
  virtual: ["虚拟网卡", "Virtual"], vm: ["虚拟机网卡", "VM NIC"], loopback: ["本地回环", "Loopback"], tunnel: ["隧道 / VPN", "Tunnel / VPN"], other: ["其他", "Other"],
};

/** The raw text, folded away under the structured view. */
export function RawOutput({ output }: { output: string }) {
  const { tx } = useI18n();
  return (
    <details className="group rounded-lg border border-border/70 text-sm">
      <summary className="cursor-pointer select-none px-3 py-2 text-xs text-muted-foreground hover:text-foreground">{tx("查看原始命令输出", "Raw command output")}</summary>
      <pre className="max-h-80 overflow-auto border-t border-border/70 bg-muted/30 p-3 font-mono text-xs leading-relaxed">{output}</pre>
    </details>
  );
}

function Stat({ label, value, hint }: { label: string; value: string | number; hint?: string }) {
  return (
    <div className="rounded-xl border border-border/70 bg-muted/30 px-3 py-2.5">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className="mt-0.5 truncate text-sm font-semibold tabular-nums" title={String(value)}>{value}</p>
      {hint ? <p className="truncate text-micro text-muted-foreground">{hint}</p> : null}
    </div>
  );
}

function StateDot({ state, tx }: { state: NetInterface["state"]; tx: Tx }) {
  return (
    <span className="inline-flex items-center gap-1.5 text-xs">
      <span className={cn("h-2 w-2 rounded-full", state === "up" ? "bg-success" : state === "down" ? "bg-muted-foreground/40" : "bg-warning")} />
      {state === "up" ? tx("已连接", "Up") : state === "down" ? tx("未连接", "Down") : tx("未知", "Unknown")}
    </span>
  );
}

function KindIcon({ kind }: { kind: NetInterface["kind"] }) {
  const Icon = kind === "wireless" ? Wifi : kind === "docker" || kind === "bridge" || kind === "virtual" || kind === "vm" ? Network : kind === "tunnel" ? Globe2 : kind === "loopback" ? Server : Cable;
  return <Icon className="h-4 w-4" />;
}

/** One card per interface: state, type, addresses and link details. */
export function InterfacesView({ output }: { output: string }) {
  const { tx } = useI18n();
  const [showAll, setShowAll] = useState(false);
  const items = useMemo(() => (isWindowsOutput(output) ? parseWindowsInterfaces(output) : parseLinuxInterfaces(output)), [output]);
  if (!items.length) return <RawOutput output={output} />;
  // Docker's per-container veth pairs and the loopback rarely matter; they fold away.
  const minor = (item: NetInterface) => item.kind === "loopback" || (/^veth/.test(item.name) && !item.addresses.some((address) => address.family === "ipv4"));
  const visible = showAll ? items : items.filter((item) => !minor(item));
  const hidden = items.length - visible.length;
  const up = items.filter((item) => item.state === "up" && item.kind !== "loopback").length;
  const ipv4 = items.flatMap((item) => item.addresses.filter((address) => address.family === "ipv4" && address.scope !== "host")).length;
  return (
    <div className="space-y-4">
      <div className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(150px,1fr))]">
        <Stat label={tx("网卡总数", "Interfaces")} value={items.length} />
        <Stat label={tx("已连接", "Up")} value={up} />
        <Stat label={tx("IPv4 地址", "IPv4 addresses")} value={ipv4} />
        <Stat label={tx("物理 / 虚拟", "Physical / virtual")} value={`${items.filter((item) => item.kind === "physical" || item.kind === "wireless").length} / ${items.filter((item) => !["physical", "wireless", "loopback"].includes(item.kind)).length}`} />
      </div>
      <div className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(300px,1fr))]">
        {visible.map((item) => {
          const kind = kindLabels[item.kind];
          return (
            <div key={item.name} className={cn("rounded-xl border p-3.5 transition-colors", item.state === "up" ? "border-border/80 bg-card" : "border-border/60 bg-muted/20")}>
              <div className="flex items-start gap-2.5">
                <span className={cn("grid h-8 w-8 shrink-0 place-items-center rounded-lg", item.state === "up" ? "bg-primary/10 text-primary" : "bg-muted text-muted-foreground")}><KindIcon kind={item.kind} /></span>
                <div className="min-w-0 flex-1">
                  <p className="flex items-center gap-2"><span className="truncate font-mono text-sm font-semibold">{item.name}</span><span className="shrink-0 rounded-full bg-muted px-2 py-0.5 text-micro text-muted-foreground">{tx(kind[0], kind[1])}</span></p>
                  {item.description ? <p className="truncate text-xs text-muted-foreground" title={item.description}>{item.description}</p> : item.altNames.length ? <p className="truncate text-xs text-muted-foreground">{tx("别名", "Also")} {item.altNames.join(listSep())}</p> : null}
                </div>
                <StateDot state={item.state} tx={tx} />
              </div>
              <div className="mt-3 space-y-1">
                {item.addresses.length ? item.addresses.map((address) => (
                  <div key={`${address.address}/${address.prefix}`} className="flex items-center gap-2 text-xs">
                    <span className={cn("w-9 shrink-0 rounded px-1 py-0.5 text-center text-micro font-medium", address.family === "ipv4" ? "bg-primary/10 text-primary" : "bg-muted text-muted-foreground")}>{address.family === "ipv4" ? "IPv4" : "IPv6"}</span>
                    <span className="min-w-0 truncate font-mono" title={`${address.address}/${address.prefix}`}>{address.address}<span className="text-muted-foreground">/{address.prefix}</span></span>
                    <span className="ml-auto shrink-0 text-micro text-muted-foreground">{address.scope === "link" ? tx("链路本地", "Link-local") : address.scope === "host" ? tx("仅本机", "Host") : address.dynamic ? tx("DHCP 分配", "DHCP") : tx("静态", "Static")}</span>
                  </div>
                )) : <p className="text-xs text-muted-foreground">{tx("没有分配 IP 地址", "No IP address")}</p>}
              </div>
              {(item.mac || item.mtu || item.speed) ? (
                <div className="mt-3 flex flex-wrap gap-x-4 gap-y-1 border-t border-border/60 pt-2 text-micro text-muted-foreground">
                  {item.mac ? <span>MAC <span className="font-mono text-foreground/80">{item.mac}</span></span> : null}
                  {item.mtu ? <span>MTU <span className="tabular-nums text-foreground/80">{item.mtu}</span></span> : null}
                  {item.speed ? <span>{tx("速率", "Speed")} <span className="text-foreground/80">{item.speed}</span></span> : null}
                </div>
              ) : null}
            </div>
          );
        })}
      </div>
      {hidden > 0 || showAll ? <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setShowAll((value) => !value)}>{showAll ? tx("收起回环和容器虚拟网卡", "Hide loopback and container links") : tx("显示另外 {n} 个回环 / 容器虚拟网卡", "Show {n} more loopback / container links", { n: hidden })}</PlainButton> : null}
      <RawOutput output={output} />
    </div>
  );
}

const protocolLabels: Record<string, [string, string]> = { kernel: ["系统自动", "Kernel"], dhcp: ["DHCP", "DHCP"], static: ["手动配置", "Static"], boot: ["启动时配置", "Boot"], ra: ["路由通告", "Router advert"] };

function routeMeaning(route: NetRoute, tx: Tx) {
  if (route.isDefault) return tx("访问外网的出口", "Way out to the Internet");
  if (!route.gateway) return tx("同网段直接到达", "Directly attached network");
  return tx("经网关转发", "Through a gateway");
}

/** Routes as a table with the default route highlighted on top. */
export function RoutesView({ output }: { output: string }) {
  const { tx } = useI18n();
  const [family, setFamily] = useState<"all" | "ipv4" | "ipv6">("all");
  const routes = useMemo(() => {
    const parsed = isWindowsOutput(output) ? parseWindowsRoutes(output) : parseLinuxRoutes(output);
    return [...parsed].sort((left, right) => Number(right.isDefault) - Number(left.isDefault));
  }, [output]);
  if (!routes.length) return <RawOutput output={output} />;
  const defaults = routes.filter((route) => route.isDefault);
  const shown = routes.filter((route) => family === "all" || route.family === family);
  const hasV6 = routes.some((route) => route.family === "ipv6");
  return (
    <div className="space-y-4">
      {defaults.length ? (
        <div className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(280px,1fr))]">
          {defaults.map((route) => (
            <div key={`${route.destination}-${route.device}-${route.gateway}`} className="flex items-center gap-3 rounded-xl border border-primary/30 bg-primary/5 px-3.5 py-3">
              <span className="grid h-8 w-8 shrink-0 place-items-center rounded-lg bg-primary/15 text-primary"><Route className="h-4 w-4" /></span>
              <div className="min-w-0 text-sm">
                <p className="text-xs text-muted-foreground">{route.family === "ipv6" ? tx("默认路由（IPv6）", "Default route (IPv6)") : tx("默认路由", "Default route")}</p>
                <p className="flex items-center gap-1.5 font-mono font-semibold"><span>{route.device || "—"}</span><ArrowRight className="h-3.5 w-3.5 text-muted-foreground" /><span>{route.gateway || tx("直连", "direct")}</span></p>
              </div>
            </div>
          ))}
        </div>
      ) : <p className="rounded-lg border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{tx("没有默认路由：这台主机可能无法访问外网。", "No default route: this host may not reach the Internet.")}</p>}
      <div className="flex items-center justify-between gap-2">
        <p className="text-xs text-muted-foreground">{tx("共 {n} 条路由；数据包按“目标网段”匹配，越具体的网段越优先，相同时跃点数小的优先。", "{n} routes; packets match the most specific destination first, then the lowest metric.", { n: routes.length })}</p>
        {hasV6 ? (
          <div role="group" className="flex shrink-0 gap-0.5 rounded-lg bg-muted p-0.5 text-xs">
            {(["all", "ipv4", "ipv6"] as const).map((value) => <PlainButton key={value} type="button" aria-pressed={family === value} onClick={() => setFamily(value)} className={cn("h-7 rounded-md px-2.5", family === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{value === "all" ? tx("全部", "All") : value === "ipv4" ? "IPv4" : "IPv6"}</PlainButton>)}
          </div>
        ) : null}
      </div>
      <DataTable
        id="network-routes"
        rows={shown}
        rowKey={(route) => `${route.destination}-${route.device}-${route.gateway}-${routes.indexOf(route)}`}
        rowClassName={(route) => route.linkDown ? "opacity-60" : undefined}
        exportName="routes"
        columns={[
          { key: "destination", header: tx("目标网段", "Destination"), required: true, width: 200, value: (route) => route.destination, cell: (route) => <span className="font-mono text-body-sm">{route.isDefault ? <span className="font-semibold">{route.destination}<span className="ml-1.5 rounded-full bg-primary/10 px-1.5 py-0.5 font-sans text-micro text-primary">{tx("默认", "Default")}</span></span> : route.destination}</span> },
          { key: "gateway", header: tx("下一跳", "Next hop"), width: 150, value: (route) => route.gateway || "", cell: (route) => <span className="font-mono text-body-sm">{route.gateway || <span className="font-sans text-xs text-muted-foreground">{tx("直连", "Direct")}</span>}</span> },
          { key: "device", header: tx("网卡", "Interface"), width: 130, value: (route) => route.device || "", cell: (route) => <span className="font-mono text-body-sm">{route.device || "—"}{route.linkDown ? <span className="ml-1.5 font-sans text-micro text-muted-foreground">{tx("网卡未连接", "link down")}</span> : null}</span> },
          { key: "source", header: tx("源地址", "Source"), width: 140, value: (route) => route.source || "", cell: (route) => <span className="font-mono text-xs text-muted-foreground">{route.source || "—"}</span> },
          { key: "metric", header: tx("跃点数", "Metric"), width: 90, align: "right", value: (route) => Number(route.metric || 0), cell: (route) => <span className="text-xs tabular-nums">{route.metric || "—"}</span> },
          { key: "meaning", header: tx("说明", "Meaning"), width: 260, value: (route) => routeMeaning(route, tx), cell: (route) => { const protocol = protocolLabels[route.protocol]; return <span className="text-xs text-muted-foreground">{routeMeaning(route, tx)}{protocol ? ` · ${tx(protocol[0], protocol[1])}` : ""}</span>; } },
        ]}
      />
      <RawOutput output={output} />
    </div>
  );
}

const ali: [string, string] = ["阿里 DNS", "Alibaba DNS"];
const dnspod: [string, string] = ["腾讯 DNSPod", "Tencent DNSPod"];
const tencentCloud: [string, string] = ["腾讯云内网 DNS", "Tencent Cloud internal DNS"];
const aliCloud: [string, string] = ["阿里云内网 DNS", "Alibaba Cloud internal DNS"];
const publicResolvers: Record<string, [string, string]> = {
  "223.5.5.5": ali, "223.6.6.6": ali, "119.29.29.29": dnspod, "182.254.116.116": dnspod, "114.114.114.114": ["114 DNS", "114 DNS"], "114.114.115.115": ["114 DNS", "114 DNS"],
  "180.76.76.76": ["百度 DNS", "Baidu DNS"], "8.8.8.8": ["Google", "Google"], "8.8.4.4": ["Google", "Google"], "1.1.1.1": ["Cloudflare", "Cloudflare"], "1.0.0.1": ["Cloudflare", "Cloudflare"], "9.9.9.9": ["Quad9", "Quad9"], "127.0.0.53": ["systemd-resolved", "systemd-resolved"],
  "183.60.83.19": tencentCloud, "183.60.82.98": tencentCloud, "100.100.2.136": aliCloud, "100.100.2.138": aliCloud,
};

/** Resolvers in order of use, search domains and where the settings come from. */
export function DnsView({ output }: { output: string }) {
  const { tx } = useI18n();
  const info = useMemo(() => (isWindowsOutput(output) ? parseWindowsDns(output) : parseLinuxDns(output)), [output]);
  if (!info.servers.length && !info.search.length) return <RawOutput output={output} />;
  const source = info.source === "resolved" ? tx("systemd-resolved（resolvectl）", "systemd-resolved (resolvectl)") : info.source === "resolv.conf" ? "/etc/resolv.conf" : info.source === "windows" ? tx("Windows 网卡设置", "Windows adapter settings") : tx("未知", "Unknown");
  const links = [...new Set(info.servers.map((server) => server.link))];
  return (
    <div className="space-y-4">
      <div className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(180px,1fr))]">
        <Stat label={tx("DNS 服务器", "Resolvers")} value={info.servers.length} />
        <Stat label={tx("配置来源", "Configured by")} value={source} />
        <Stat label={tx("搜索域", "Search domains")} value={info.search.length ? info.search.join(listSep()) : tx("无", "None")} />
      </div>
      {info.mode === "stub" || info.servers.some((server) => server.address === "127.0.0.53") ? <p className="rounded-lg border border-border/70 bg-muted/30 px-3 py-2 text-xs text-muted-foreground">{tx("系统先把查询交给本机的 systemd-resolved（127.0.0.53），再由它转发给下面的上游服务器。", "Queries go to the local systemd-resolved (127.0.0.53) first, which forwards them to the upstream servers below.")}</p> : null}
      <div className="space-y-3">
        {links.map((link) => (
          <div key={link || "global"} className="rounded-xl border border-border/70">
            <p className="border-b border-border/60 px-3.5 py-2 text-xs font-medium text-muted-foreground">{link ? tx("网卡 {name}", "Interface {name}", { name: link }) : tx("全局设置", "System-wide")}</p>
            <ol className="divide-y divide-border/60">
              {info.servers.filter((server) => server.link === link).map((server, index) => (
                <li key={server.address} className="flex items-center gap-3 px-3.5 py-2.5 text-sm">
                  <span className={cn("grid h-6 w-6 shrink-0 place-items-center rounded-full text-micro font-semibold tabular-nums", index === 0 ? "bg-primary/15 text-primary" : "bg-muted text-muted-foreground")}>{index + 1}</span>
                  <span className="font-mono font-medium">{server.address}</span>
                  {publicResolvers[server.address] ? <span className="text-xs text-muted-foreground">{tx(publicResolvers[server.address][0], publicResolvers[server.address][1])}</span> : null}
                  <span className="ml-auto text-xs text-muted-foreground">{server.current ? <span className="text-success">{tx("正在使用", "In use")}</span> : index === 0 ? tx("首选", "Preferred") : tx("备用", "Fallback")}</span>
                </li>
              ))}
            </ol>
          </div>
        ))}
      </div>
      {info.options.length ? <p className="text-xs text-muted-foreground">{tx("解析选项：", "Options: ")}<span className="font-mono">{info.options.join(" ")}</span></p> : null}
      <RawOutput output={output} />
    </div>
  );
}

/** Filter box shared by the port and connection tables. */
export function TableFilter({ value, onChange, placeholder }: { value: string; onChange: (value: string) => void; placeholder: string }) {
  return (
    <label className="relative block">
      <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
      <Input value={value} onChange={(event) => onChange(event.target.value)} placeholder={placeholder} className="h-9 w-56 rounded-lg border bg-background pl-8 pr-2 text-sm" />
    </label>
  );
}
