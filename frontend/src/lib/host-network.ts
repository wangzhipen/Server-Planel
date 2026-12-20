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
  // Windows adapters: Hyper-V/WSL, VMware, VirtualBox and proxy TUN adapters are virtual.
  if (/^(vethernet|vmware|virtualbox|hyper-v|loopback pseudo|meta|mihomo|clash|wintun|npcap)/i.test(name)) return "virtual";
  if (/^(wl|wlan|wlp)/.test(name) || /^(wlan|wi-?fi|无线)/i.test(name)) return "wireless";
  if (/^(ethernet|以太网)/i.test(name)) return "physical";
  if (/^(en|eth|em|eno|ens|enp|bond|team)/.test(name)) return "physical";
  if (/^(virbr|vnet|tap|tun|spv|vmbr|kube|cni|flannel|cali|wg|tailscale|zt|lxc|lxd|podman)/.test(name)) return "virtual";
  return "other";
}

const kindOrder: Record<NetworkInterfaceRow["kind"], number> = { physical: 0, wireless: 1, other: 2, virtual: 3, docker: 4, loopback: 5 };

/** PowerShell Format-Table parser for Windows network status blocks. */
function parsePsTables(output: string): Array<Array<Record<string, string>>> {
  const lines = output.replace(/\r/g, "").split("\n");
  const tables: Array<Array<Record<string, string>>> = [];
  for (let index = 1; index < lines.length; index++) {
    const dashes = lines[index];
    if (!/^\s*-{2,}(\s+-{2,})*\s*$/.test(dashes)) continue;
    const header = lines[index - 1];
    const columns: Array<{ start: number; name: string }> = [];
    const pattern = /-+/g;
    let match: RegExpExecArray | null;
    while ((match = pattern.exec(dashes))) columns.push({ start: match.index, name: "" });
    columns.forEach((column, pos) => {
      const next = columns[pos + 1];
      column.name = header.slice(column.start, next ? next.start : undefined).trim();
    });
    const rows: Array<Record<string, string>> = [];
    let row = index + 1;
    for (; row < lines.length && lines[row].trim(); row++) {
      const line = lines[row];
      const record: Record<string, string> = {};
      columns.forEach((column, pos) => {
        const next = columns[pos + 1];
        record[column.name] = line.slice(column.start, next ? next.start : undefined).trim();
      });
      rows.push(record);
    }
    if (columns.every((column) => column.name)) tables.push(rows);
    index = row;
  }
  return tables;
}

function parseWindowsNetworkStatus(output: string): NetworkStatus {
  const status: NetworkStatus = { interfaces: [], routes: [], dns: [], search: [] };
  const tables = parsePsTables(output);
  const adapterState = new Map<string, NetworkInterfaceRow["state"]>();
  for (const table of tables) {
    if (!table.length) continue;
    const first = table[0];
    if ("Name" in first && "Status" in first && !("IPAddress" in first)) {
      for (const row of table) {
        if (!row.Name) continue;
        const st = /^up$/i.test(row.Status) ? "up" : /disconnected|down|disabled/i.test(row.Status) ? "down" : "unknown";
        adapterState.set(row.Name, st);
      }
    }
  }
  const byName = new Map<string, NetworkInterfaceRow>();
  const ensure = (name: string) => {
    let item = byName.get(name);
    if (!item) {
      item = {
        name,
        kind: /loopback/i.test(name) ? "loopback" : interfaceKind(name),
        state: adapterState.get(name) ?? "up",
        ipv4: [],
        ipv6: [],
      };
      byName.set(name, item);
    }
    return item;
  };
  for (const [name, state] of adapterState.entries()) {
    byName.set(name, { name, kind: /loopback/i.test(name) ? "loopback" : interfaceKind(name), state, ipv4: [], ipv6: [] });
  }
  for (const table of tables) {
    if (!table.length) continue;
    const first = table[0];
    if ("InterfaceAlias" in first && "IPAddress" in first) {
      for (const row of table) {
        const name = row.InterfaceAlias;
        const ip = row.IPAddress;
        if (!name || !ip) continue;
        const entry = ensure(name);
        const cidr = row.PrefixLength ? `${ip}/${row.PrefixLength}` : ip;
        if (/ipv6/i.test(row.AddressFamily || "") || ip.includes(":")) {
          if (!entry.ipv6.includes(cidr)) entry.ipv6.push(cidr);
        } else {
          if (!entry.ipv4.includes(cidr)) entry.ipv4.push(cidr);
        }
      }
      continue;
    }
    if ("DestinationPrefix" in first && "NextHop" in first) {
      for (const row of table) {
        const dest = row.DestinationPrefix;
        const via = row.NextHop && !/^(0\.0\.0\.0|::)$/.test(row.NextHop) ? row.NextHop : undefined;
        const dev = row.InterfaceAlias || "";
        if (!dest) continue;
        status.routes.push({ destination: dest, dev, via });
        if ((dest === "0.0.0.0/0" || dest === "::/0") && via) {
          if (!status.gateway || (dest === "0.0.0.0/0" && status.gateway.via.includes(":"))) {
            status.gateway = { via, dev };
          }
        }
      }
      continue;
    }
    if ("ServerAddresses" in first) {
      for (const row of table) {
        for (const addr of (row.ServerAddresses || "").replace(/[{}]/g, "").split(/[,\s]+/).filter(Boolean)) {
          if (!status.dns.includes(addr)) status.dns.push(addr);
        }
      }
    }
  }
  status.interfaces = [...byName.values()].sort((a, b) => kindOrder[a.kind] - kindOrder[b.kind] || a.name.localeCompare(b.name));
  return status;
}

/** Parses `ip -brief address; ip route; resolv.conf|resolvectl` output (Linux) or PowerShell Format-Table blocks (Windows). */
export function parseNetworkStatus(output: string): NetworkStatus {
  if (/^\s*-{3,}\s+-{3,}/m.test(output) && /(InterfaceAlias|DestinationPrefix|ServerAddresses|InterfaceDescription)/.test(output)) {
    return parseWindowsNetworkStatus(output);
  }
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

/** "tcp" or "udp" for TCP, TCP6, tcp4 and the like. */
function portFamily(protocol: string) {
  return protocol.toLowerCase().startsWith("udp") ? "udp" : "tcp";
}

/**
 * The host ports running containers publish, keyed "tcp:8080", from docker's
 * "0.0.0.0:8080->80/tcp, [::]:8080->80/tcp, 9000/tcp" lists.
 */
export function publishedContainerPorts(containers: Array<{ name: string; ports: string; status: string }>) {
  const published = new Map<string, string>();
  for (const container of containers) {
    if (!/^up\b/i.test(container.status.trim())) continue;
    for (const part of container.ports.split(",")) {
      const match = /:(\d+)(?:-(\d+))?->\d+(?:-\d+)?\/(tcp|udp)/.exec(part.trim());
      if (!match) continue;
      const first = Number(match[1]);
      const last = Math.min(Number(match[2] || match[1]), first + 1000);
      for (let port = first; port <= last; port += 1) published.set(`${match[3]}:${port}`, container.name.replace(/^\//, ""));
    }
  }
  return published;
}

export type PortUse = { kind: "container" | "site" | "panel" | "service"; name: string };

// Well-known programs, by process name: what a person would call them.
const knownServices: Array<[RegExp, string]> = [
  [/^(mysqld|mariadbd|mariadb)$/, "MySQL / MariaDB"],
  [/^(postgres|postmaster)$/, "PostgreSQL"],
  [/^redis-server$/, "Redis"],
  [/^mongod$/, "MongoDB"],
  [/^(sshd|dropbear)$/, "SSH"],
  [/^(master|postfix|smtpd|exim4?|sendmail)$/, "Mail (SMTP)"],
  [/^(chronyd|ntpd)$/, "NTP"],
  [/^(k3s-server|k3s-agent|kube-apiserver|kubelet|kube-proxy)$/, "Kubernetes"],
  [/^(containerd|dockerd)$/, "Container runtime"],
  [/^(systemd-resolve|systemd-resolved|dnsmasq|named|unbound)$/, "DNS"],
  [/^php-fpm/, "PHP-FPM"],
  [/^(vsftpd|proftpd|pure-ftpd)$/, "FTP"],
  [/^(memcached)$/, "Memcached"],
  [/^(rpcbind)$/, "RPC"],
  [/^(cupsd)$/, "Printing"],
  [/^(xrdp|xrdp-sesman)$/, "Remote desktop"],
  [/^(minio)$/, "MinIO"],
  [/^(etcd)$/, "etcd"],
];

/** What a listening port is for, as far as the panel can tell. */
export function portUse(row: Pick<PortRow, "protocol" | "port" | "process">, published: Map<string, string>): PortUse | undefined {
  const container = published.get(`${portFamily(row.protocol)}:${row.port}`);
  if (container) return { kind: "container", name: container };
  const process = row.process.toLowerCase();
  if (/^docker-proxy$/.test(process)) return { kind: "container", name: "" };
  if (/^(nginx|openresty|caddy|httpd|apache2|lighttpd|traefik|haproxy)$/.test(process)) return { kind: "site", name: row.process };
  if (/^server-panel/.test(process)) return { kind: "panel", name: row.process };
  const known = knownServices.find(([pattern]) => pattern.test(process));
  if (known) return { kind: "service", name: known[1] };
  return undefined;
}

/** Two addresses that would collide when both bind the same port. */
function overlapping(a: string, b: string) {
  if (listenScope(a) === "all" || listenScope(b) === "all") return true;
  return a.replace(/^\[|\]$/g, "") === b.replace(/^\[|\]$/g, "");
}

export type PortConflict = { protocol: string; port: number; processes: string[] };

/**
 * Ports that different programs listen on over overlapping addresses. Only one
 * of them gets each connection (or one has taken the other's place), which is
 * usually a misconfiguration; the same program on IPv4 and IPv6 is not.
 */
export function portConflicts(rows: PortRow[]): PortConflict[] {
  const groups = new Map<string, PortRow[]>();
  for (const row of rows) {
    if (!row.port || !["LISTEN", "UNCONN"].includes(row.state.toUpperCase())) continue;
    const key = `${portFamily(row.protocol)}:${row.port}`;
    groups.set(key, [...(groups.get(key) || []), row]);
  }
  const conflicts: PortConflict[] = [];
  for (const [key, list] of groups) {
    const names = new Set<string>();
    for (let i = 0; i < list.length; i += 1) {
      for (let j = i + 1; j < list.length; j += 1) {
        const a = list[i], b = list[j];
        const sameProgram = (a.process && a.process === b.process) || (a.pid && a.pid === b.pid);
        if (!sameProgram && a.process && b.process && overlapping(a.address, b.address)) { names.add(a.process); names.add(b.process); }
      }
    }
    if (names.size > 1) conflicts.push({ protocol: key.split(":")[0].toUpperCase(), port: list[0].port, processes: [...names].sort() });
  }
  return conflicts.sort((a, b) => a.port - b.port);
}

/** Who holds a port now, for "is this port free?". */
export function portHolders(rows: PortRow[], port: number) {
  return rows.filter((row) => row.port === port && ["LISTEN", "UNCONN"].includes(row.state.toUpperCase()));
}
