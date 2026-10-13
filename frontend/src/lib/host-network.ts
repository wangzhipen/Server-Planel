/** Readable views of the host network and socket listings. */

export type NetworkInterfaceRow = {
  name: string;
  kind: "physical" | "wireless" | "docker" | "virtual" | "loopback" | "other";
  state: "up" | "down" | "unknown";
  ipv4: string[];
  ipv6: string[];
};

export type NetworkStatus = {
  interfaces: NetworkInterfaceRow[];
  gateway?: { via: string; dev: string };
  routes: Array<{ destination: string; dev: string; via?: string; source?: string }>;
  dns: string[];
  search: string[];
};

const linkStates = new Set(["UP", "DOWN", "UNKNOWN", "LOWERLAYERDOWN", "DORMANT", "NOTPRESENT", "TESTING"]);

export function interfaceKind(name: string): NetworkInterfaceRow["kind"] {
  if (name === "lo") return "loopback";
  if (/^(docker\d*|br-[0-9a-f]+|veth)/.test(name)) return "docker";
  if (/^(wl|wlan|wlp)/.test(name)) return "wireless";
  if (/^(en|eth|em|eno|ens|enp|bond|team)/.test(name)) return "physical";
  if (/^(virbr|vnet|tap|tun|spv|vmbr|kube|cni|flannel|cali|wg|tailscale|zt|lxc|lxd|podman)/.test(name)) return "virtual";
  return "other";
}

const kindOrder: Record<NetworkInterfaceRow["kind"], number> = { physical: 0, wireless: 1, other: 2, virtual: 3, docker: 4, loopback: 5 };

/** Parses `ip -brief address; ip route; resolv.conf|resolvectl` output. */
export function parseNetworkStatus(output: string): NetworkStatus {
  const status: NetworkStatus = { interfaces: [], routes: [], dns: [], search: [] };
  for (const rawLine of output.replace(/\r/g, "").split("\n")) {
    const line = rawLine.trim();
    if (!line || line.startsWith("#")) continue;
    const fields = line.split(/\s+/);
    if (fields.length >= 2 && linkStates.has(fields[1]) && !line.includes(" via ") && !line.includes(" dev ")) {
      const name = fields[0].split("@")[0];
      const addresses = fields.slice(2);
      const state = fields[1] === "UP" ? "up" : fields[1] === "DOWN" || fields[1] === "LOWERLAYERDOWN" || fields[1] === "NOTPRESENT" ? "down" : addresses.length ? "up" : "unknown";
      status.interfaces.push({
        name,
        kind: interfaceKind(name),
        state,
        ipv4: addresses.filter((value) => value.includes(".")),
        ipv6: addresses.filter((value) => value.includes(":")),
      });
      continue;
    }
    if (fields[0] === "default" && fields[1] === "via") {
      const dev = fields[fields.indexOf("dev") + 1] || "";
      if (!status.gateway) status.gateway = { via: fields[2], dev };
      continue;
    }
    const devIndex = fields.indexOf("dev");
    if (devIndex > 0 && /^[0-9a-f.:]+(\/\d+)?$/i.test(fields[0])) {
      const viaIndex = fields.indexOf("via");
      const srcIndex = fields.indexOf("src");
      status.routes.push({ destination: fields[0], dev: fields[devIndex + 1] || "", via: viaIndex > 0 ? fields[viaIndex + 1] : undefined, source: srcIndex > 0 ? fields[srcIndex + 1] : undefined });
      continue;
    }
    const nameserver = /^nameserver\s+(\S+)/.exec(line);
    if (nameserver) {
      if (!status.dns.includes(nameserver[1])) status.dns.push(nameserver[1]);
      continue;
    }
    const resolved = /^(?:Current DNS Server|DNS Servers?):\s*(.+)$/.exec(line);
    if (resolved) {
      for (const value of resolved[1].split(/\s+/)) if (value && !status.dns.includes(value)) status.dns.push(value);
      continue;
    }
    const search = /^(?:search|DNS Domain:)\s+(.+)$/.exec(line);
    if (search) status.search.push(...search[1].split(/\s+/).filter(Boolean));
  }
  status.interfaces.sort((a, b) => kindOrder[a.kind] - kindOrder[b.kind] || a.name.localeCompare(b.name));
  return status;
}

/** First IPv4 on a physical/wireless interface: the host's LAN address. */
export function primaryAddress(status: NetworkStatus) {
  const preferred = status.gateway ? status.interfaces.find((item) => item.name === status.gateway?.dev) : undefined;
  const candidates = [preferred, ...status.interfaces.filter((item) => item.kind === "physical" || item.kind === "wireless")];
  for (const item of candidates) {
    const value = item?.ipv4[0];
    if (value) return value.split("/")[0];
  }
  return "";
}

export type PortRow = {
  protocol: string;
  address: string;
  port: number;
  state: string;
  process: string;
  pid: number;
  remoteAddress: string;
  remotePort: number;
};

/** "local" (loopback only), "all" (every interface) or "specific". */
export function listenScope(address: string): "local" | "all" | "specific" {
  const value = address.replace(/^\[|\]$/g, "").split("%")[0];
  if (value === "" || value === "*" || value === "0.0.0.0" || value === "::" || value === "::0") return "all";
  if (value.startsWith("127.") || value === "::1" || value === "localhost") return "local";
  return "specific";
}

/** Listings with a concrete local IP come first, then loopback-only, then
 * wildcard listeners; ports ascend within each group. */
export function sortPorts(rows: PortRow[]) {
  const rank = { specific: 0, local: 1, all: 2 } as const;
  return [...rows].sort((a, b) => rank[listenScope(a.address)] - rank[listenScope(b.address)] || a.port - b.port || a.protocol.localeCompare(b.protocol));
}

export function normalizePortRow(value: Record<string, unknown>): PortRow {
  const num = (input: unknown) => {
    const parsed = Number(input);
    return Number.isFinite(parsed) ? parsed : 0;
  };
  return {
    protocol: String(value.protocol ?? value.Protocol ?? "").toUpperCase(),
    address: String(value.localAddress ?? value.LocalAddress ?? ""),
    port: num(value.localPort ?? value.LocalPort),
    state: String(value.state ?? value.State ?? ""),
    process: String(value.process ?? value.Process ?? ""),
    pid: num(value.pid ?? value.PID),
    remoteAddress: String(value.remoteAddress ?? value.RemoteAddress ?? ""),
    remotePort: num(value.remotePort ?? value.RemotePort),
  };
}
