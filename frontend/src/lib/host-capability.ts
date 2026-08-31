import type { Translator } from "@/i18n";

export function capabilityUnavailableMessage(
  capability: string,
  connectionMode: string,
  t: Translator,
) {
  const normalized = capability.toLowerCase();
  if (connectionMode.toLowerCase() === "agent" && normalized === "cron")
    return t("core.agentCronUnavailable");
  if (connectionMode.toLowerCase() === "agent" && normalized === "website")
    return t("core.agentWebsiteUnavailable");
  return t("core.noCapability");
}
