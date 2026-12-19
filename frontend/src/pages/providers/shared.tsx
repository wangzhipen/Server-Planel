// What the provider views share: the form, reading providers and capabilities.
import { providerID, providerIsEnabled, providerModel, type V8AIProviderRecord } from "@/api/v8";
import { useI18n } from "@/i18n";
import "@/i18n/pages/shared-provider";

export interface ProviderForm {
  name: string;
  kind: string;
  baseUrl: string;
  model: string;
  reasoning: boolean;
  apiKey: string;
  enabled: boolean;
}

export const EMPTY_FORM: ProviderForm = {
  name: "",
  kind: "openai",
  baseUrl: "",
  model: "",
  reasoning: false,
  apiKey: "",
  enabled: true,
};

function asRecord(value: unknown): V8AIProviderRecord {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as V8AIProviderRecord)
    : {};
}

export function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function providerList(
  data: { managed?: unknown[]; providers?: unknown[] } | undefined,
) {
  const seen = new Set<string>();
  // The same provider may be exposed by the shell runtime and the managed
  // registry. Prefer the managed projection because it carries browser-safe
  // fields such as hasKey, baseUrl and capability state.
  return [...(data?.managed || []), ...(data?.providers || [])]
    .map(asRecord)
    .filter((provider) => {
      const id = providerID(provider);
      if (!id || seen.has(id)) return false;
      seen.add(id);
      return true;
    });
}

export function capabilityValue(
  provider: V8AIProviderRecord,
  key: string,
): boolean | undefined {
  const capabilities = asRecord(provider.capabilities);
  return typeof capabilities[key] === "boolean"
    ? (capabilities[key] as boolean)
    : undefined;
}

export function capabilityLabel(
  value: boolean | undefined,
  t: ReturnType<typeof useI18n>["t"],
) {
  if (value === true)
    return { text: t("provider.supported"), variant: "success" as const };
  if (value === false)
    return { text: t("provider.unsupported"), variant: "secondary" as const };
  return { text: t("provider.notDetected"), variant: "outline" as const };
}

export function formFromProvider(provider: V8AIProviderRecord): ProviderForm {
  return {
    name: String(provider.name || provider.Name || ""),
    kind: String(provider.kind || provider.Kind || "openai"),
    baseUrl: String(provider.baseUrl || provider.BaseURL || ""),
    model: providerModel(provider),
    reasoning: provider.reasoning === true,
    apiKey: "",
    enabled: providerIsEnabled(provider),
  };
}
