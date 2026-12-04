// Terminals on this computer, run by the desktop client: a tab whose host is
// "local:<kind>" talks to the client instead of the panel.

export const LOCAL_SHELL_PREFIX = "local:";

export type LocalShell = "powershell" | "cmd" | "wsl";

/** Whether a tab runs on this computer (a local shell or an emergency SSH session) rather than through the panel. */
export function isLocalShell(hostId?: string | null): boolean {
  return Boolean(hostId && (hostId.startsWith(LOCAL_SHELL_PREFIX) || hostId.startsWith("ssh:")));
}

export function localShellName(hostId: string): string {
  if (hostId.startsWith("ssh:")) return `SSH ${emergencyNames.get(hostId.slice(4)) || hostId.slice(4, 12)}`;
  const kind = hostId.slice(LOCAL_SHELL_PREFIX.length);
  return kind === "cmd" ? "CMD" : kind === "wsl" ? "WSL" : kind === "powershell" ? "PowerShell" : kind;
}

export function parseLocalShells(value: unknown): LocalShell[] {
  const shells = (value as { shells?: unknown })?.shells;
  if (!Array.isArray(shells)) return [];
  return shells.filter((item): item is LocalShell => item === "powershell" || item === "cmd" || item === "wsl");
}

export async function fetchLocalShells(signal?: AbortSignal): Promise<LocalShell[]> {
  try {
    const response = await fetch("/__local/shells", { signal, credentials: "same-origin" });
    return response.ok ? parseLocalShells(await response.json()) : [];
  } catch {
    return [];
  }
}

// Emergency SSH (plan C-12): a tab whose host is "ssh:<id>" is a direct SSH
// session the desktop client opens without the panel, with a key kept only on
// this computer.
export const EMERGENCY_SSH_PREFIX = "ssh:";

export type EmergencyHost = { id: string; name: string; address: string; port: number; user: string; publicKey: string; fingerprint?: string; createdAt?: string; lastUsedAt?: string };

const emergencyNames = new Map<string, string>();

export function isEmergencySsh(hostId?: string | null): boolean {
  return Boolean(hostId && hostId.startsWith(EMERGENCY_SSH_PREFIX));
}

export function parseEmergencyHosts(value: unknown): EmergencyHost[] {
  const entries = (value as { entries?: unknown })?.entries;
  if (!Array.isArray(entries)) return [];
  return entries.filter((item): item is EmergencyHost => Boolean(item) && typeof item.id === "string" && typeof item.name === "string" && typeof item.address === "string");
}

async function emergencyCall(method: string, query: string, body?: object): Promise<unknown> {
  const response = await fetch(`/__local/emergency-ssh${query}`, { method, credentials: "same-origin", headers: body ? { "Content-Type": "application/json" } : undefined, body: body ? JSON.stringify(body) : undefined });
  const text = await response.text();
  let data: { error?: string } = {};
  try { data = JSON.parse(text); } catch { /* a plain refusal */ }
  if (!response.ok) throw new Error(data.error || text.trim() || `HTTP ${response.status}`);
  return data;
}

export async function fetchEmergencyHosts(signal?: AbortSignal): Promise<EmergencyHost[]> {
  try {
    const response = await fetch("/__local/emergency-ssh", { signal, credentials: "same-origin" });
    const hosts = response.ok ? parseEmergencyHosts(await response.json()) : [];
    for (const host of hosts) emergencyNames.set(host.id, host.name);
    return hosts;
  } catch {
    return [];
  }
}

export async function addEmergencyHost(input: { name: string; address: string; port: number; user: string; privateKey?: string; passphrase?: string }): Promise<EmergencyHost> {
  const data = (await emergencyCall("POST", "", input)) as { entry: EmergencyHost };
  emergencyNames.set(data.entry.id, data.entry.name);
  return data.entry;
}

export async function deleteEmergencyHost(id: string): Promise<void> {
  await emergencyCall("DELETE", `?id=${encodeURIComponent(id)}`);
  emergencyNames.delete(id);
}

export async function trustEmergencyHostAgain(id: string): Promise<void> {
  await emergencyCall("POST", `?id=${encodeURIComponent(id)}&action=forget`);
}

/** The line to run on the host so it accepts the client's key. */
export function authorizeCommand(publicKey: string): string {
  return `mkdir -p ~/.ssh && chmod 700 ~/.ssh && echo '${publicKey.replace(/'/g, "")}' >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys`;
}
