// Turns an "AI fill" draft into a structured form's values (plan I4). The
// model writes text; these parsers decide whether it fits the form, so a
// draft that does not is never filled in.

export type ThresholdRule = { metric: string; operator: string; threshold: number; durationSeconds: number };

const OPERATORS = [">=", "<=", "==", ">", "<"];

function seconds(value: string, unit: string) {
  const amount = Number(value);
  if (!Number.isFinite(amount) || amount < 0) return undefined;
  const scale = unit.startsWith("h") ? 3600 : unit.startsWith("m") ? 60 : 1;
  return Math.round(amount * scale);
}

/** Reads "<metric> <operator> <value>[%] [for <n>s|m|h]" for one of the known metrics. */
export function parseThresholdLine(text: string, metrics: readonly string[]): ThresholdRule | undefined {
  const line = text.split(/\r?\n/).map((item) => item.trim()).find(Boolean);
  if (!line) return undefined;
  const match = /^([a-z0-9_]+)\s*(>=|<=|==|>|<)\s*(-?\d+(?:\.\d+)?)\s*%?\s*(?:for\s+(\d+(?:\.\d+)?)\s*(s|sec|secs|seconds?|m|min|mins|minutes?|h|hours?))?\s*$/i.exec(line);
  if (!match) return undefined;
  const metric = match[1].toLowerCase();
  if (!metrics.includes(metric) || !OPERATORS.includes(match[2])) return undefined;
  const threshold = Number(match[3]);
  const durationSeconds = match[4] ? seconds(match[4], match[5].toLowerCase()) : 300;
  if (!Number.isFinite(threshold) || durationSeconds === undefined || durationSeconds > 86400) return undefined;
  return { metric, operator: match[2], threshold, durationSeconds };
}

export type FirewallLine = { port: string; proto: "tcp" | "udp"; source: string; action: "allow" | "close" };

// SSH and the panel's own ports are never closed by a draft.
const PROTECTED_PORTS = new Set(["22", "8443", "8080"]);

function validPort(port: string) {
  const parts = port.split("-");
  if (parts.length > 2 || parts.some((part) => !/^\d{1,5}$/.test(part) || Number(part) < 1 || Number(part) > 65535)) return false;
  return parts.length === 1 || Number(parts[0]) < Number(parts[1]);
}

function coversProtected(port: string) {
  const [low, high = low] = port.split("-").map(Number);
  return [...PROTECTED_PORTS].some((item) => Number(item) >= low && Number(item) <= high);
}

/** Reads "allow|deny <port>[/tcp|/udp] [from <address or CIDR>]" lines; any line that does not fit refuses the whole draft. */
export function parseFirewallLines(text: string): FirewallLine[] | undefined {
  const lines = text.split(/\r?\n/).map((item) => item.trim()).filter((item) => item && !item.startsWith("#"));
  if (!lines.length || lines.length > 50) return undefined;
  const rules: FirewallLine[] = [];
  for (const line of lines) {
    const match = /^(allow|deny|close)\s+(\d{1,5}(?:-\d{1,5})?)(?:\/(tcp|udp))?(?:\s+from\s+([0-9a-fA-F:.]+(?:\/\d{1,3})?))?$/i.exec(line);
    if (!match || !validPort(match[2])) return undefined;
    const action = match[1].toLowerCase() === "allow" ? "allow" : "close";
    if (action === "close" && coversProtected(match[2])) return undefined;
    rules.push({ port: match[2], proto: (match[3]?.toLowerCase() as "tcp" | "udp") || "tcp", source: match[4] || "", action });
  }
  return rules;
}
