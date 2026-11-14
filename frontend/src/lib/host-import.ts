// Turning a pasted list of servers into hosts: CSV (with or without a header)
// or an OpenSSH client config. Kept free of React for testing.

export type ImportMode = "agent" | "direct";

export type ImportRow = {
  line: number;
  name: string;
  address: string;
  sshPort: number;
  mode?: ImportMode;
  group?: string;
  tags: string[];
  /** Why this row cannot be imported, or why it is skipped. */
  problem?: "address" | "port" | "duplicate" | "exists";
};

const HEADER_ALIASES: Record<string, keyof ImportRow | "port" | "tags"> = {
  name: "name", 名称: "name", 主机名: "name", 名字: "name", alias: "name",
  address: "address", 地址: "address", ip: "address", host: "address", hostname: "address", 主机: "address", "ip地址": "address",
  port: "port", 端口: "port", sshport: "port", ssh端口: "port",
  mode: "mode", 方式: "mode", 连接方式: "mode", connection: "mode",
  group: "group", 分组: "group", 组: "group",
  tags: "tags", tag: "tags", 标签: "tags",
};

/** Splits one CSV line, honouring double quotes. */
export function splitCsvLine(line: string, delimiter: string) {
  const cells: string[] = [];
  let cell = "";
  let quoted = false;
  for (let index = 0; index < line.length; index++) {
    const char = line[index];
    if (quoted) {
      if (char === '"' && line[index + 1] === '"') {
        cell += '"';
        index++;
      } else if (char === '"') quoted = false;
      else cell += char;
    } else if (char === '"' && cell.trim() === "") {
      quoted = true;
      cell = "";
    } else if (char === delimiter) {
      cells.push(cell.trim());
      cell = "";
    } else cell += char;
  }
  cells.push(cell.trim());
  return cells;
}

function detectDelimiter(lines: string[]) {
  const sample = lines.slice(0, 5).join("\n");
  const counts = [",", "\t", ";", "，"].map((delimiter) => [delimiter, sample.split(delimiter).length - 1] as const);
  const best = counts.sort((a, b) => b[1] - a[1])[0];
  return best[1] > 0 ? best[0] : ",";
}

const IPV4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;
const HOSTNAME = /^(?=.{1,253}$)([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$/;

export function validAddress(value: string) {
  const address = value.trim().replace(/^\[(.*)\]$/, "$1");
  if (!address) return false;
  if (IPV4.test(address)) return true;
  if (address.includes(":")) return /^[0-9a-fA-F:.]+$/.test(address) && address.split(":").length >= 3;
  // Something like 300.1.1.1 is a mistyped address, not a host name.
  if (/^[\d.]+$/.test(address)) return false;
  return HOSTNAME.test(address);
}

function parseMode(value: string | undefined): ImportMode | undefined {
  const text = (value || "").trim().toLowerCase();
  if (!text) return undefined;
  if (["agent", "代理", "agent模式"].includes(text)) return "agent";
  if (["direct", "ssh", "直连", "winrm"].includes(text)) return "direct";
  return undefined;
}

function parsePort(value: string | undefined) {
  const text = (value || "").trim();
  if (!text) return { port: 22, ok: true };
  const port = Number(text);
  return { port: Number.isInteger(port) ? port : 0, ok: Number.isInteger(port) && port >= 1 && port <= 65535 };
}

function splitTags(value: string | undefined) {
  return (value || "").split(/[|、/;；]+/).map((tag) => tag.trim()).filter(Boolean);
}

/** An address may carry its port: 10.0.0.1:2222 or [fe80::1]:2222. */
function splitHostPort(value: string) {
  const text = value.trim();
  const bracketed = /^\[([^\]]+)\]:(\d+)$/.exec(text);
  if (bracketed) return { address: bracketed[1], port: bracketed[2] };
  const plain = /^([^:]+):(\d+)$/.exec(text);
  if (plain) return { address: plain[1], port: plain[2] };
  return { address: text.replace(/^\[(.*)\]$/, "$1"), port: "" };
}

/**
 * CSV: a header row (name, address, port, mode, group, tags, in English or
 * Chinese) or, without one, address[,name[,port]] per line. Blank lines and
 * lines starting with # are skipped.
 */
export function parseHostCsv(text: string): ImportRow[] {
  const lines = text.replace(/^﻿/, "").split(/\r?\n/).map((line, index) => ({ line, number: index + 1 })).filter(({ line }) => line.trim() && !line.trim().startsWith("#"));
  if (!lines.length) return [];
  const delimiter = detectDelimiter(lines.map(({ line }) => line));
  const first = splitCsvLine(lines[0].line, delimiter).map((cell) => cell.toLowerCase().replace(/\s+/g, ""));
  const mapped = first.map((cell) => HEADER_ALIASES[cell]);
  const hasHeader = mapped.includes("address");
  const columns = hasHeader ? mapped : ["address", "name", "port"];
  const body = hasHeader ? lines.slice(1) : lines;
  return body.map(({ line, number }) => {
    const cells = splitCsvLine(line, delimiter);
    const get = (key: string) => {
      const index = columns.indexOf(key as never);
      return index >= 0 ? cells[index] : undefined;
    };
    const hostPort = splitHostPort(get("address") || "");
    const port = parsePort(get("port") || hostPort.port);
    const address = hostPort.address;
    const row: ImportRow = { line: number, name: (get("name") || "").trim() || address, address, sshPort: port.port, mode: parseMode(get("mode")), group: (get("group") || "").trim() || undefined, tags: splitTags(get("tags")) };
    if (!validAddress(address)) row.problem = "address";
    else if (!port.ok) row.problem = "port";
    return row;
  });
}

/**
 * OpenSSH client config: every Host block without wildcards becomes a host
 * named by its first alias, at its HostName (or the alias) and Port.
 */
export function parseSshConfig(text: string): ImportRow[] {
  const rows: ImportRow[] = [];
  let current: ImportRow | null = null;
  const flush = () => {
    if (current) {
      if (!validAddress(current.address)) current.problem = "address";
      else if (current.sshPort < 1 || current.sshPort > 65535) current.problem = "port";
      rows.push(current);
    }
    current = null;
  };
  text.split(/\r?\n/).forEach((raw, index) => {
    const line = raw.replace(/#.*$/, "").trim();
    if (!line) return;
    const match = /^([^\s=]+)\s*=?\s*(.*)$/.exec(line);
    if (!match) return;
    const keyword = match[1].toLowerCase();
    const value = match[2].trim().replace(/^"(.*)"$/, "$1");
    if (keyword === "host" || keyword === "match") {
      flush();
      if (keyword === "match") return;
      const alias = value.split(/\s+/).find((name) => !/[*?!]/.test(name));
      if (!alias) return;
      current = { line: index + 1, name: alias, address: alias, sshPort: 22, mode: "direct", tags: [] };
      return;
    }
    if (!current) return;
    if (keyword === "hostname") current.address = value;
    else if (keyword === "port") current.sshPort = Number.isInteger(Number(value)) ? Number(value) : 0;
  });
  flush();
  return rows;
}

/** Marks repeats within the list and hosts the panel already has (same address and port). */
export function markDuplicates(rows: ImportRow[], existing: Array<{ address: string; sshPort?: number }>) {
  const known = new Set(existing.map((host) => `${host.address.trim().toLowerCase()}:${host.sshPort || 22}`));
  const seen = new Set<string>();
  return rows.map((row) => {
    if (row.problem) return row;
    const key = `${row.address.trim().toLowerCase()}:${row.sshPort}`;
    if (known.has(key)) return { ...row, problem: "exists" as const };
    if (seen.has(key)) return { ...row, problem: "duplicate" as const };
    seen.add(key);
    return row;
  });
}

/** Detects which of the two formats a paste is. */
export function looksLikeSshConfig(text: string) {
  return /^\s*Host\s+\S+/im.test(text) && /^\s*(HostName|Port|User|IdentityFile)\s+/im.test(text);
}

/** A host the desktop client found in another SSH tool (plan C6). */
export type ImportedHost = { name: string; address: string; port: number; group?: string };

/** Turns hosts found by the client into CSV the import dialog reads back. */
export function importedHostsToCsv(hosts: readonly ImportedHost[]) {
  const cell = (value: string | number | undefined) => {
    const text = String(value ?? "");
    return /[",\n\t;|]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
  };
  return ["name,address,port,group", ...hosts.map((host) => [host.name, host.address, host.port || "", host.group].map(cell).join(","))].join("\n");
}
