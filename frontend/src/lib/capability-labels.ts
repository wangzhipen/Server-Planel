import type { Translator } from "@/i18n";

const capabilityLabels: Record<string, string> = {
  aiAppAssistant: "core.capabilityAiAssistant",
  globalSearch: "core.capabilityGlobalSearch",
  pluginFramework: "core.capabilityPluginFramework",
  monitoring: "core.capabilityMonitoring",
  terminal: "core.capabilityTerminal",
  files: "core.capabilityFiles",
  services: "core.capabilityServices",
  processes: "core.capabilityProcesses",
  network: "core.capabilityNetwork",
  docker: "core.capabilityDocker",
  database: "core.capabilityDatabase",
  website: "core.capabilityWebsite",
  cron: "core.capabilityCron",
  backup: "core.capabilityBackup",
};

export function capabilityDisplayName(value: string, t: Translator) {
  const key = capabilityLabels[value];
  return key ? t(key) : value;
}
