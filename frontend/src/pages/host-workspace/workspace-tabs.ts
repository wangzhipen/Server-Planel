// Which host module tabs a host shows. Linux keeps every tab; a Windows
// Agent host hides what it cannot serve, by the capabilities it reports.
import { hasCapability } from "@/api/capabilities";

export type HostTab = [key: string, label: string];

/** Host modules in the order of the resource tree; shown as the host header tabs. */
export const hostModuleTabs: HostTab[] = [
  ["overview", "core.overview"],
  ["monitoring", "nav.monitor.label"],
  ["terminal", "core.terminal"],
  ["files", "core.files"],
  ["services", "nav.services.label"],
  ["accounts", "hostWorkspace.accounts"],
  ["processes", "nav.processes.label"],
  ["cron", "nav.cron.label"],
  ["ports", "nav.ports.label"],
  ["network", "nav.network.label"],
  ["storage", "nav.storage.label"],
  ["software", "nav.software.label"],
  ["docker", "nav.docker.label"],
  ["compose", "nav.compose.label"],
  ["websites", "nav.websites.label"],
  ["database", "nav.database.label"],
  ["backups", "core.backup"],
  ["remote-desktop", "remoteDesktop.title"],
];

/** Labels a Windows host names differently. */
const windowsLabels: Record<string, string> = {
  services: "hostWorkspace.windowsServices",
  software: "hostWorkspace.installedPrograms",
  storage: "hostWorkspace.windowsStorage",
  accounts: "hostWorkspace.windowsAccounts",
};

/** Tabs a Windows host shows only when its Agent reports the capability. */
const windowsCapabilityTabs: Record<string, string> = {
  docker: "docker",
  compose: "docker",
  database: "database",
};

export function isWindowsHost(...values: unknown[]) {
  return values.some((value) => /windows/i.test(String(value ?? "")));
}

export function hostModuleLabel(section: string, fallback: string, windows: boolean): string {
  return windows && windowsLabels[section] ? windowsLabels[section] : fallback;
}

export function isHostModuleVisible(
  section: string,
  {
    windows,
    agentCapabilities,
  }: {
    windows: boolean;
    /** Undefined while unknown: nothing is hidden then. */
    agentCapabilities?: readonly string[];
  },
): boolean {
  if (!windows) return true;
  if (!agentCapabilities) return true;
  const required = windowsCapabilityTabs[section];
  return !required || hasCapability(agentCapabilities, required);
}

export function visibleHostTabs({
  windows,
  agentCapabilities,
}: {
  windows: boolean;
  /** Undefined while unknown: nothing is hidden then. */
  agentCapabilities?: readonly string[];
}): HostTab[] {
  if (!windows) return hostModuleTabs;
  const filtered = hostModuleTabs
    .filter(([key]) => isHostModuleVisible(key, { windows, agentCapabilities }))
    .map(([key, label]): HostTab => [key, hostModuleLabel(key, label, true)]);
  // Promote Remote Desktop right after Files on Windows hosts so the #1 daily action is never buried.
  const desktopIndex = filtered.findIndex(([key]) => key === "remote-desktop");
  const filesIndex = filtered.findIndex(([key]) => key === "files");
  if (desktopIndex > filesIndex + 1 && filesIndex >= 0) {
    const [desktopTab] = filtered.splice(desktopIndex, 1);
    filtered.splice(filesIndex + 1, 0, desktopTab);
  }
  return filtered;
}
