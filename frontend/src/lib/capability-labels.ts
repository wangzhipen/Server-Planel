import type { Translator } from "@/i18n";

export type CapabilityCategory =
  | "host"
  | "operations"
  | "containers"
  | "backup"
  | "ai"
  | "plugins"
  | "system";
export type CapabilityState = "enabled" | "disabled" | "unavailable" | "experimental";

export interface CapabilityMetadata {
  key: string;
  displayName: string;
  description: string;
  category: CapabilityCategory;
  statusLabel: string;
  technicalName?: string;
}

const definitions: Record<string, CapabilityMetadata> = {};

function define(key: string, category: CapabilityCategory, technicalName = key, displayName?: string) {
  const suffix = key.replace(/(^|[-_])([a-z])/g, (_, _prefix, letter) => letter.toUpperCase());
  definitions[key] = {
    key,
    displayName: displayName || `core.capability${suffix}`,
    description: `core.capabilityDescriptions.${key}`,
    category,
    statusLabel: "core.capabilityStatus",
    technicalName,
  };
}

["monitoring", "terminal", "files", "transfer", "software", "services", "processes", "cron", "network", "website", "database"].forEach((key) => define(key, "operations"));
["docker", "compose"].forEach((key) => define(key, "containers"));
["backup", "backupPolicies"].forEach((key) => define(key, "backup"));
["runtimeConsistency", "multiHost", "hostGroups", "batchOperations", "notifications", "globalSearch", "quickActions", "hostSSE", "users", "settings", "diagnostics", "updates"].forEach((key) => define(key, "system"));
["ai", "aiHealthInspector", "aiIncidentAnalysis", "aiKnowledge", "aiMultiHost", "aiAppAssistant", "mcpConnectors"].forEach((key) => define(key, "ai", key, key === "ai" ? "core.capabilityAiAssistant" : undefined));
["apps", "plugins", "pluginFramework", "appMarketplace", "appLifecycle", "pluginMarketplace", "pluginContract", "automation"].forEach((key) => define(key, "plugins"));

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
  return getCapabilityMetadata(value)?.category || "system";
}

export function capabilityCategoryLabel(value: CapabilityCategory, t: Translator) {
  return t(`core.capabilityCategories.${value}`);
}

function capabilityState(raw: unknown): CapabilityState {
  if (raw && typeof raw === "object") {
    const value = raw as Record<string, unknown>;
    const status = String(value.status || "").toLowerCase();
    if (["experimental", "beta", "preview"].includes(status)) return "experimental";
    if (["unavailable", "unsupported"].includes(status) || value.available === false) return "unavailable";
    if (value.enabled === false) return "disabled";
    return "enabled";
  }
  return raw === true ? "enabled" : "disabled";
}

export function capabilityStateLabel(value: CapabilityState, t: Translator) {
  return t(`core.capabilityStates.${value}`);
}

export function capabilityEntries(features: Record<string, unknown> | undefined, t: Translator) {
  return Object.entries(features || {})
    .map(([key, raw]) => {
      const metadata = getCapabilityMetadata(key);
      if (!metadata) return undefined;
      const state = capabilityState(raw);
      return { key, metadata, state, enabled: state === "enabled", name: t(metadata.displayName) };
    })
    .filter((entry): entry is NonNullable<typeof entry> => Boolean(entry))
    .sort((left, right) => left.metadata.category.localeCompare(right.metadata.category) || left.name.localeCompare(right.name));
}
