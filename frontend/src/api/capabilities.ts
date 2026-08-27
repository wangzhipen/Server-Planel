const capabilityAliases: Record<string, string[]> = {
  monitoring: ["monitoring", "monitor.realtime"],
  terminal: ["terminal", "terminal.open"],
  files: ["files", "files.list"],
  services: ["services", "systemd", "service.list"],
  processes: ["processes", "process.list"],
  network: ["network", "network.status", "network.ports"],
  software: ["software", "inventory", "software.list"],
  docker: ["docker", "docker_management", "docker.read"],
  website: ["website", "website.read"],
  database: ["database", "database_management", "database.read"],
  cron: ["cron", "cron.read"],
};

export function hasCapability(values: readonly string[] | undefined, required: string): boolean {
  if (!values) return false;
  const available = new Set(values.map((value) => value.toLowerCase()));
  const accepted = capabilityAliases[required.toLowerCase()] || [required];
  return accepted.some((value) => available.has(value.toLowerCase()));
}
