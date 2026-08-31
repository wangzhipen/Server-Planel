import type { Translator } from "@/i18n";

/** A single host readiness vocabulary shared by host-dependent pages. */
export type HostAvailabilityState =
  | "NO_HOSTS"
  | "NO_HOST_SELECTED"
  | "HOST_OFFLINE"
  | "AGENT_OFFLINE"
  | "DIRECT_SSH_UNAVAILABLE"
  | "CAPABILITY_UNAVAILABLE"
  | "PERMISSION_DENIED"
  | "READY";

export interface HostAvailabilityInput {
  hostsLoaded?: boolean;
  hostsCount: number;
  selectedHostId?: string;
  selectedHostExists?: boolean;
  connectionMode?: string;
  hostStatus?: string;
  agentStatus?: string;
  capabilityReady?: boolean;
  capabilityKnown?: boolean;
  permissionDenied?: boolean;
}

export function resolveHostAvailability(
  input: HostAvailabilityInput,
): HostAvailabilityState {
  if (input.permissionDenied) return "PERMISSION_DENIED";
  if (input.hostsLoaded && input.hostsCount === 0) return "NO_HOSTS";
  if (!input.selectedHostId) return "NO_HOST_SELECTED";
  if (input.selectedHostExists === false) return "PERMISSION_DENIED";

  const hostStatus = String(input.hostStatus || "").toLowerCase();
  if (["offline", "unreachable", "disabled"].includes(hostStatus))
    return "HOST_OFFLINE";

  const mode = String(input.connectionMode || "agent").toLowerCase();
  const agentStatus = String(input.agentStatus || "").toLowerCase();
  if (mode === "direct") {
    if (input.capabilityKnown !== true && input.capabilityReady !== true)
      return "DIRECT_SSH_UNAVAILABLE";
  } else if (agentStatus && !["online", "ready", "connected"].includes(agentStatus)) {
    return "AGENT_OFFLINE";
  }
  if (input.capabilityKnown !== true || input.capabilityReady !== true)
    return "CAPABILITY_UNAVAILABLE";
  return "READY";
}

export function hostAvailabilityMessage(
  state: HostAvailabilityState,
  t: Translator,
  options: { isAdmin?: boolean; capability?: string } = {},
) {
  switch (state) {
    case "NO_HOSTS":
      return options.isAdmin ? t("hostAvailability.noHostsAdmin") : t("hostAvailability.noHostsMember");
    case "NO_HOST_SELECTED":
      return t("hostAvailability.noHostSelected");
    case "HOST_OFFLINE":
      return t("hostAvailability.hostOffline");
    case "AGENT_OFFLINE":
      return t("hostAvailability.agentOffline");
    case "DIRECT_SSH_UNAVAILABLE":
      return t("hostAvailability.directSSHUnavailable");
    case "CAPABILITY_UNAVAILABLE":
      return t("hostAvailability.capabilityUnavailable", { capability: options.capability || t("common.unknown") });
    case "PERMISSION_DENIED":
      return t("hostAvailability.permissionDenied");
    default:
      return "";
  }
}
