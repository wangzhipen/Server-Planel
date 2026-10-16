import type { Translator } from "@/i18n";

export function capabilityUnavailableMessage(
  capability: string,
  connectionMode: string,
  t: Translator,
  reason = "",
  os = "",
) {
  const normalized = capability.toLowerCase();
  if (/windows/i.test(os) && (normalized === "docker" || normalized === "compose"))
    return t("hostAvailability.dockerMissingWindows");
  if (
    connectionMode.toLowerCase() === "direct" &&
    normalized === "files" &&
    reason.toLowerCase().includes("direct sftp roots are not configured")
  )
    return t("core.directFileRootsUnavailable");
  if (connectionMode.toLowerCase() === "agent" && normalized === "cron")
    return t("core.agentCronUnavailable");
  if (connectionMode.toLowerCase() === "agent" && normalized === "website")
    return t("core.agentWebsiteUnavailable");
  return t("core.noCapability");
}
