const capabilityAliases: Record<string, string[]> = {
  monitoring: ["monitoring", "monitor.realtime"],
  "monitoring-deployment": ["monitoring-deployment", "monitoring_deployment"],
  terminal: ["terminal", "terminal.open"],
  files: ["files", "files.list"],
  transfers: ["transfers", "transfer"],
  services: ["services", "systemd", "service.list"],
  processes: ["processes", "process.list"],
  ports: ["ports", "network.ports"],
  network: ["network", "network.status", "network.ports"],
  inventory: ["inventory", "system.info"],
  // The Agent advertises its package inventory as "software.list".
  software: ["software", "software.list"],
  docker: ["docker", "docker_management", "docker.read"],
  compose: ["compose", "docker.compose"],
  website: ["website", "website.read"],
  websites: ["websites", "website", "website.read"],
  database: ["database", "database_management", "database.read"],
  databases: ["databases", "database", "database_management", "database.read"],
  cron: ["cron", "cron.read"],
  backup: ["backup"],
  restore: ["restore", "backup.restore"],
  applications: ["applications"],
  apps: ["apps", "applications"],
};

export function hasCapability(
  values: readonly string[] | undefined,
  required: string,
): boolean {
  if (!values) return false;
  const available = new Set(values.map((value) => value.toLowerCase()));
  const accepted = capabilityAliases[required.toLowerCase()] || [required];
  return accepted.some((value) => available.has(value.toLowerCase()));
}

export type CapabilityMatrixEntry = {
  name: string;
  status: string;
  source?: string;
  reason?: string;
};

/**
 * Uses the server-owned capability decision. A missing matrix is intentionally
 * not treated as support; this prevents Direct mode from turning an unknown
 * backend capability into an enabled UI action.
 */
export function hasCapabilityMatrix(
  values: readonly CapabilityMatrixEntry[] | undefined,
  required: string,
): boolean {
  if (!values) return false;
  const accepted = capabilityAliases[required.toLowerCase()] || [required];
  return values.some(
    (entry) =>
      entry &&
      String(entry.status).toUpperCase() === "SUPPORTED" &&
      accepted.some(
        (value) => String(entry.name).toLowerCase() === value.toLowerCase(),
      ),
  );
}

// Direct SSH has no Agent capability list. Use the server capability matrix for
// both transports; an unknown or denied probe must never enable a host tool.
export function hostCapabilityReady(
  connectionMode: string,
  data: { agent: { status: string }; capabilityMatrix?: readonly CapabilityMatrixEntry[] } | undefined,
  required: string,
): boolean {
  if (!data || !hasCapabilityMatrix(data.capabilityMatrix, required)) return false;
  return connectionMode.toLowerCase() === "direct" || data.agent.status.toLowerCase() === "online";
}
