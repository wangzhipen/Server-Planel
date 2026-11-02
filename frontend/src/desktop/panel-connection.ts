// What the client tells someone about how it reaches a panel. Pure, so it can be
// tested without one.

/** A proxy the client accepts: http, https or socks5, with no password, path or query. */
export function isProxyAddress(text: string): boolean {
  try {
    const parsed = new URL(text);
    return ["http:", "https:", "socks5:"].includes(parsed.protocol) && parsed.hostname !== "" && !parsed.username && !parsed.password
      && (parsed.pathname === "" || parsed.pathname === "/") && !parsed.search && !parsed.hash;
  } catch {
    return false;
  }
}

export function isPlainHttp(url: string) {
  return url.startsWith("http://");
}

/** An address only reachable inside a private network or over a VPN. */
export function isPrivateAddress(url: string) {
  let host: string;
  try {
    host = new URL(url).hostname.toLowerCase().replace(/^\[|\]$/g, "");
  } catch {
    return false;
  }
  if (host === "localhost" || !host.includes(".") && !host.includes(":")) return true;
  if (/\.(lan|local|internal|intranet|home\.arpa)$/.test(host)) return true;
  if (host.includes(":")) return host === "::1" || /^f[cd]/.test(host) || /^fe[89ab]/.test(host);
  const parts = host.split(".").map(Number);
  if (parts.length !== 4 || parts.some((part) => !Number.isInteger(part))) return false;
  const [a, b] = parts;
  return a === 10 || a === 127 || (a === 192 && b === 168) || (a === 172 && b >= 16 && b <= 31) || (a === 169 && b === 254) || (a === 100 && b >= 64 && b <= 127);
}

/** The form openssl prints, so it can be compared with the server's at a glance. */
export function formatFingerprint(fingerprint: string) {
  return (fingerprint.toUpperCase().match(/.{1,2}/g) || []).join(":");
}

export type PanelCompat =
  | { kind: "same" }
  | { kind: "panelOlder" | "clientOlder"; panel: string; client: string }
  | { kind: "different" };

const panelBuild = (version: string) => Number(/-r(\d+)$/.exec(version)?.[1] || 0);
const clientBuild = (version: string) => Number(/\.(\d+)$/.exec(version)?.[1] || 0);

/**
 * The interface is inside the program, so one client can meet a panel of any age.
 * Only a different API contract matters; the build numbers then say which side to
 * upgrade, when both have one.
 */
export function comparePanel(panel: { version?: string; contract?: string }, client: { version: string; contract: string }): PanelCompat {
  if (!panel.contract || panel.contract === client.contract) return { kind: "same" };
  const ofPanel = panelBuild(panel.version || "");
  const ofClient = clientBuild(client.version);
  if (!ofPanel || !ofClient || ofPanel === ofClient) return { kind: "different" };
  return { kind: ofPanel < ofClient ? "panelOlder" : "clientOlder", panel: `r${ofPanel}`, client: `r${ofClient}` };
}
