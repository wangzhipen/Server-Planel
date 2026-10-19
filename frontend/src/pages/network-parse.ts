// Parsers for the network page's command output. Linux hosts print `ip` and
// resolver text; Windows hosts print PowerShell Format-Table blocks. Each
// parser returns plain records the views render; anything unrecognised is
// left out so the view can fall back to the raw text.

export type NetAddress = { address: string; prefix: string; family: "ipv4" | "ipv6"; scope: string; dynamic: boolean };
export type NetInterface = {
  name: string;
  state: "up" | "down" | "unknown";
  kind: "physical" | "wireless" | "docker" | "bridge" | "virtual" | "vm" | "loopback" | "tunnel" | "other";
  mac: string;
  mtu: number;
  speed: string;
  description: string;
  altNames: string[];
  addresses: NetAddress[];
};
export type NetRoute = { destination: string; isDefault: boolean; gateway: string; device: string; source: string; metric: string; protocol: string; scope: string; family: "ipv4" | "ipv6"; linkDown: boolean };
export type DnsServer = { address: string; link: string; current: boolean };
export type DnsInfo = { source: "resolved" | "resolv.conf" | "windows" | "unknown"; servers: DnsServer[]; search: string[]; options: string[]; mode: string };

/** PowerShell Format-Table output: every table is a header line, a line of
 * dash runs that gives the column positions, and rows until a blank line. */
export function parsePowerShellTables(output: string): Array<Array<Record<string, string>>> {
  const lines = output.replace(/\r/g, "").split("\n");
  const tables: Array<Array<Record<string, string>>> = [];
  for (let index = 1; index < lines.length; index++) {
    const dashes = lines[index];
    if (!/^\s*-{2,}(\s+-{2,})*\s*$/.test(dashes)) continue;
    const header = lines[index - 1];
    const columns: Array<{ start: number; end: number; name: string }> = [];
    const pattern = /-+/g;
    let match: RegExpExecArray | null;
    while ((match = pattern.exec(dashes))) columns.push({ start: match.index, end: match.index + match[0].length, name: "" });
    columns.forEach((column, position) => {
      const next = columns[position + 1];
      column.name = header.slice(column.start, next ? next.start : undefined).trim();
    });
    const rows: Array<Record<string, string>> = [];
    let row = index + 1;
    for (; row < lines.length && lines[row].trim(); row++) {
      const line = lines[row];
      const record: Record<string, string> = {};
      columns.forEach((column, position) => {
        const next = columns[position + 1];
        record[column.name] = line.slice(column.start, next ? next.start : undefined).trim();
      });
      rows.push(record);
    }
    if (columns.every((column) => column.name)) tables.push(rows);
    index = row;
  }
  return tables;
}

function interfaceKind(name: string, flags: string, linkType: string, details: string): NetInterface["kind"] {
  if (linkType === "loopback" || flags.includes("LOOPBACK")) return "loopback";
  if (/^(docker|br-|veth)/.test(name)) return "docker";
  if (/^wl/.test(name)) return "wireless";
  // Virtual machines' tap devices print "tun type tap"; they are VM NICs, not VPNs.
  if (/^(vnet|tap)/.test(name) || /\btun type tap\b/.test(details)) return "vm";
  if (/^(tun|wg|ppp|ipip|gre|sit|tailscale|zt)/.test(name) || /\b(wireguard|tun|gre|ipip|vxlan)\b/.test(details)) return "tunnel";
  if (/^\s*bridge\b/m.test(details) || /^(br|virbr)/.test(name)) return "bridge";
  if (/\b(veth|macvlan|vlan|dummy|bond)\b/.test(details) || /^(virbr|vnet|cali|flannel|cni|kube)/.test(name)) return "virtual";
  if (/^(eth|en|em|eno|ens|enp|ib)/.test(name) || /parentbus/.test(details)) return "physical";
  return "other";
}

/** `ip -details address` (Linux). */
export function parseLinuxInterfaces(output: string): NetInterface[] {
  const items: NetInterface[] = [];
  let current: (NetInterface & { details: string; flags: string; linkType: string }) | null = null;
  const flush = () => {
    if (!current) return;
    current.kind = interfaceKind(current.name, current.flags, current.linkType, current.details);
    const { details: _details, flags: _flags, linkType: _linkType, ...item } = current;
    items.push(item);
  };
  for (const raw of output.replace(/\r/g, "").split("\n")) {
    const head = /^\d+:\s+([^:@\s]+)(?:@[^:\s]+)?:\s+<([^>]*)>(.*)$/.exec(raw);
    if (head) {
      flush();
      const rest = head[3];
      const state = /\bstate\s+(\S+)/.exec(rest)?.[1] || "";
      const flags = head[2];
      current = {
        name: head[1], flags, linkType: "", details: "",
        state: state === "UP" || (state === "UNKNOWN" && flags.split(",").includes("UP") && flags.includes("LOWER_UP")) ? "up" : state === "DOWN" || flags.includes("NO-CARRIER") ? "down" : "unknown",
        kind: "other", mac: "", mtu: Number(/\bmtu\s+(\d+)/.exec(rest)?.[1] || 0), speed: "", description: "", altNames: [], addresses: [],
      };
      continue;
    }
    if (!current) continue;
    const line = raw.trim();
    const link = /^link\/(\S+)\s+([0-9a-f:]{11,})?/i.exec(line);
    if (link) {
      current.linkType = link[1];
      if (link[2] && link[2] !== "00:00:00:00:00:00") current.mac = link[2];
      current.details += ` ${line}`;
      continue;
    }
    const alt = /^altname\s+(\S+)/.exec(line);
    if (alt) {
      current.altNames.push(alt[1]);
      continue;
    }
    const inet = /^(inet6?)\s+([0-9a-fA-F.:]+)\/(\d+)(.*)$/.exec(line);
    if (inet) {
      current.addresses.push({ address: inet[2], prefix: inet[3], family: inet[1] === "inet6" ? "ipv6" : "ipv4", scope: /\bscope\s+(\S+)/.exec(inet[4])?.[1] || "", dynamic: /\bdynamic\b/.test(inet[4]) });
      continue;
    }
    if (!/^valid_lft/.test(line)) current.details += `\n${line}`;
  }
  flush();
  return items;
}

/** `Get-NetAdapter` and `Get-NetIPAddress` tables (Windows). */
export function parseWindowsInterfaces(output: string): NetInterface[] {
  const tables = parsePowerShellTables(output);
  const adapters = tables.find((table) => table[0] && "InterfaceDescription" in table[0]) || [];
  const addresses = tables.find((table) => table[0] && "IPAddress" in table[0]) || [];
  const byName = new Map<string, NetInterface>();
  for (const row of adapters) {
    const name = row.Name;
    const description = row.InterfaceDescription || "";
    byName.set(name, {
      name, description, state: /^up$/i.test(row.Status) ? "up" : /disconnected|down|disabled/i.test(row.Status) ? "down" : "unknown",
      kind: /wi-?fi|wireless|802\.11/i.test(`${name} ${description}`) ? "wireless" : /virtual|hyper-v|vmware|virtualbox|tap|vpn|wsl|loopback/i.test(description) ? "virtual" : "physical",
      mac: (row.MacAddress || "").replace(/-/g, ":").toLowerCase(), mtu: 0, speed: row.LinkSpeed || "", altNames: [], addresses: [],
    });
  }
  for (const row of addresses) {
    const name = row.InterfaceAlias;
    if (!byName.has(name)) byName.set(name, { name, description: "", state: "unknown", kind: /loopback/i.test(name) ? "loopback" : "other", mac: "", mtu: 0, speed: "", altNames: [], addresses: [] });
    byName.get(name)!.addresses.push({ address: row.IPAddress, prefix: row.PrefixLength, family: /ipv6/i.test(row.AddressFamily) || row.IPAddress.includes(":") ? "ipv6" : "ipv4", scope: row.IPAddress.toLowerCase().startsWith("fe80") ? "link" : "global", dynamic: /dhcp/i.test(row.PrefixOrigin || "") });
  }
  return [...byName.values()];
}

/** `ip route` (Linux), including `ip -6 route` lines. */
export function parseLinuxRoutes(output: string): NetRoute[] {
  const routes: NetRoute[] = [];
  for (const raw of output.replace(/\r/g, "").split("\n")) {
    const line = raw.trim();
    if (!line || line.startsWith("#")) continue;
    const words = line.split(/\s+/);
    let destination = words[0];
    if (["unreachable", "blackhole", "prohibit", "local", "broadcast", "multicast"].includes(destination)) destination = words[1] || destination;
    const field = (key: string) => { const position = words.indexOf(key); return position >= 0 ? words[position + 1] || "" : ""; };
    const isDefault = destination === "default";
    const family = destination.includes(":") || field("via").includes(":") ? "ipv6" : "ipv4";
    routes.push({ destination: isDefault ? (family === "ipv6" ? "::/0" : "0.0.0.0/0") : destination, isDefault, gateway: field("via"), device: field("dev"), source: field("src"), metric: field("metric"), protocol: field("proto"), scope: field("scope"), family, linkDown: words.includes("linkdown") });
  }
  return routes;
}

/** `Get-NetRoute` table (Windows). */
export function parseWindowsRoutes(output: string): NetRoute[] {
  const table = parsePowerShellTables(output).find((rows) => rows[0] && "DestinationPrefix" in rows[0]) || [];
  return table.map((row) => {
    const destination = row.DestinationPrefix;
    const gateway = row.NextHop && !/^(0\.0\.0\.0|::)$/.test(row.NextHop) ? row.NextHop : "";
    return { destination, isDefault: destination === "0.0.0.0/0" || destination === "::/0", gateway, device: row.InterfaceAlias || "", source: "", metric: row.RouteMetric || "", protocol: "", scope: gateway ? "" : "link", family: /ipv6/i.test(row.AddressFamily) || destination.includes(":") ? "ipv6" : "ipv4", linkDown: false };
  });
}

const ipLike = /^[0-9a-fA-F.:%]+(#\S+)?$/;

/** `resolvectl status` or `/etc/resolv.conf` (Linux). */
export function parseLinuxDns(output: string): DnsInfo {
  const text = output.replace(/\r/g, "");
  if (/^\s*(Global|Link \d+)/m.test(text) || /DNS Servers?:/.test(text)) {
    const info: DnsInfo = { source: "resolved", servers: [], search: [], options: [], mode: "" };
    let link = "";
    let currentServer = "";
    let collecting = "";
    for (const raw of text.split("\n")) {
      const line = raw.trim();
      if (!line) { collecting = ""; continue; }
      if (line === "Global") { link = ""; collecting = ""; continue; }
      const linkHead = /^Link \d+ \(([^)]+)\)/.exec(line);
      if (linkHead) { link = linkHead[1]; collecting = ""; currentServer = ""; continue; }
      const pair = /^([^:]+):\s*(.*)$/.exec(line);
      if (pair && !ipLike.test(line)) {
        const key = pair[1].trim();
        const value = pair[2].trim();
        collecting = "";
        if (/^Current DNS Server$/i.test(key)) currentServer = value.split("#")[0];
        else if (/^DNS Servers?$/i.test(key)) { collecting = "servers"; addServers(info, value, link, currentServer); }
        else if (/^DNS Domains?$/i.test(key)) { collecting = "domains"; info.search.push(...value.split(/\s+/).filter((item) => item && item !== "~.")); }
        else if (/resolv\.conf mode/i.test(key)) info.mode = value;
        continue;
      }
      if (collecting === "servers") addServers(info, line, link, currentServer);
      else if (collecting === "domains") info.search.push(...line.split(/\s+/).filter((item) => item && item !== "~."));
    }
    info.search = [...new Set(info.search)];
    return info;
  }
  const info: DnsInfo = { source: /nameserver|search|options/.test(text) ? "resolv.conf" : "unknown", servers: [], search: [], options: [], mode: "" };
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    if (!line || line.startsWith("#") || line.startsWith(";")) continue;
    const [key, ...values] = line.split(/\s+/);
    if (key === "nameserver" && values[0]) info.servers.push({ address: values[0], link: "", current: false });
    else if (key === "search" || key === "domain") info.search.push(...values);
    else if (key === "options") info.options.push(...values);
  }
  if (/127\.0\.0\.53/.test(text)) info.mode = "stub";
  return info;
}

function addServers(info: DnsInfo, value: string, link: string, currentServer: string) {
  for (const item of value.split(/\s+/)) {
    const address = item.split("#")[0];
    if (!address || !ipLike.test(address)) continue;
    if (!info.servers.some((server) => server.address === address && server.link === link)) info.servers.push({ address, link, current: address === currentServer });
  }
}

/** `Get-DnsClientServerAddress` table and the suffix list (Windows). */
export function parseWindowsDns(output: string): DnsInfo {
  const info: DnsInfo = { source: "windows", servers: [], search: [], options: [], mode: "" };
  const table = parsePowerShellTables(output).find((rows) => rows[0] && "ServerAddresses" in rows[0]) || [];
  for (const row of table) {
    for (const address of row.ServerAddresses.replace(/[{}]/g, "").split(/[,\s]+/).filter(Boolean)) {
      if (!info.servers.some((server) => server.address === address && server.link === row.InterfaceAlias)) info.servers.push({ address, link: row.InterfaceAlias, current: false });
    }
  }
  const suffix = /SuffixSearchList\s*:\s*\{?([^}\n]*)/.exec(output);
  if (suffix) info.search = suffix[1].split(/[,\s]+/).filter(Boolean);
  return info;
}

export function isWindowsOutput(output: string) {
  return /^\s*-{3,}\s+-{3,}/m.test(output) && /(InterfaceAlias|DestinationPrefix|ServerAddresses|InterfaceDescription)/.test(output);
}
