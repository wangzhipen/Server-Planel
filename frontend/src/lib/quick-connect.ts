// Quick connect: where a server chosen in the search opens, and the servers
// starred to sit at the top of it.

export type HostOpen = "terminal" | "files" | "desktop" | "overview";

export function hostTarget(hostId: string, how: HostOpen) {
  return `/hosts/${encodeURIComponent(hostId)}/${how === "desktop" ? "remote-desktop" : how}`;
}

const KEY = "server-panel:favourite-hosts";
const LIMIT = 12;

export function readFavouriteHosts(): string[] {
  try {
    const value = JSON.parse(localStorage.getItem(KEY) || "[]");
    return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string").slice(0, LIMIT) : [];
  } catch {
    return [];
  }
}

export function toggleFavouriteHost(hostId: string): string[] {
  const current = readFavouriteHosts();
  const next = current.includes(hostId) ? current.filter((item) => item !== hostId) : [...current, hostId].slice(-LIMIT);
  try {
    localStorage.setItem(KEY, JSON.stringify(next));
  } catch {
    // Not kept past this run.
  }
  return next;
}
