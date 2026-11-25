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

export function visibleHostTabs({
  windows,
  agentCapabilities,
}: {
  windows: boolean;
  /** Undefined while unknown: nothing is hidden then. */
  agentCapabilities?: readonly string[];
}): HostTab[] {
  if (!windows) return hostModuleTabs;
  return hostModuleTabs
    // Disks, LVM and mounts are Linux tools; Windows drives are on the overview and in monitoring.
    .filter(([key]) => key !== "storage")
    // Windows sign-in accounts live with the remote desktop; FTP and sudo are Linux.
    .filter(([key]) => key !== "accounts")
    .filter(([key]) => !agentCapabilities || !windowsCapabilityTabs[key] || hasCapability(agentCapabilities, windowsCapabilityTabs[key]))
    .map(([key, label]): HostTab => [key, windowsLabels[key] ?? label]);
}
