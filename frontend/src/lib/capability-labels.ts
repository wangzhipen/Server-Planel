import type { Translator } from "@/i18n";

export type CapabilityCategory = "host" | "runtime" | "admin" | "ai" | "extension";

export interface CapabilityMetadata {
  key: string;
  displayName: string;
  description: string;
  category: CapabilityCategory;
  statusLabel: string;
  technicalName?: string;
}

const definitions: Record<string, CapabilityMetadata> = {};

function define(key: string, category: CapabilityCategory, technicalName = key) {
  const suffix = key.replace(/(^|[-_])([a-z])/g, (_, _prefix, letter) => letter.toUpperCase());
  definitions[key] = {
    key,
    displayName: `core.capability${suffix}`,
    description: "core.capabilityDescription",
    category,
    statusLabel: "core.capabilityStatus",
    technicalName,
  };
}

["monitoring", "terminal", "files", "transfer", "software", "services", "processes", "cron", "network", "docker", "compose", "website", "database", "backup"].forEach((key) => define(key, "host"));
["runtimeConsistency", "multiHost", "hostGroups", "batchOperations", "notifications", "globalSearch", "quickActions", "hostSSE"].forEach((key) => define(key, "runtime"));
["users", "settings", "diagnostics", "updates", "backupPolicies"].forEach((key) => define(key, "admin"));
["ai", "aiHealthInspector", "aiIncidentAnalysis", "aiKnowledge", "aiMultiHost", "aiAppAssistant"].forEach((key) => define(key, "ai"));
["apps", "plugins", "pluginFramework", "appMarketplace", "appLifecycle", "pluginMarketplace", "pluginContract", "automation", "mcpConnectors"].forEach((key) => define(key, "extension"));

export const RUNTIME_CAPABILITY_KEYS = Object.freeze(Object.keys(definitions));

export function getCapabilityMetadata(value: string | undefined | null) {
  return value ? definitions[value] : undefined;
}

export function capabilityDisplayName(value: string, t: Translator) {
  const metadata = getCapabilityMetadata(value);
  return metadata ? t(metadata.displayName) : t("core.capabilityUnknown");
}

export function capabilityDescription(value: string, t: Translator) {
  const metadata = getCapabilityMetadata(value);
  return metadata ? t(metadata.description) : t("core.capabilityUnknown");
}

export function capabilityCategory(value: string) {
  return getCapabilityMetadata(value)?.category || "runtime";
}

export function capabilityEntries(features: Record<string, unknown> | undefined, t: Translator) {
  return Object.entries(features || {})
    .map(([key, raw]) => {
      const metadata = getCapabilityMetadata(key);
      if (!metadata) return undefined;
      const enabled = typeof raw === "boolean" ? raw : Boolean(raw && typeof raw === "object" && (raw as Record<string, unknown>).enabled === true);
      return { key, metadata, enabled, name: t(metadata.displayName) };
    })
    .filter((entry): entry is NonNullable<typeof entry> => Boolean(entry))
    .sort((left, right) => left.metadata.category.localeCompare(right.metadata.category) || left.name.localeCompare(right.name));
}
