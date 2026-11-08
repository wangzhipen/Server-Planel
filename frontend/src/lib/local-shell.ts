// Terminals on this computer, run by the desktop client: a tab whose host is
// "local:<kind>" talks to the client instead of the panel.

export const LOCAL_SHELL_PREFIX = "local:";

export type LocalShell = "powershell" | "cmd" | "wsl";

export function isLocalShell(hostId?: string | null): boolean {
  return Boolean(hostId && hostId.startsWith(LOCAL_SHELL_PREFIX));
}

export function localShellName(hostId: string): string {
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
