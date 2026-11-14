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

/** Canonical connection vocabulary consumed by every host-dependent surface. */
export type HostConnectionStatus =
  | "CONNECTING"
  | "ONLINE"
  | "DEGRADED"
  | "OFFLINE"
  | "AUTH_FAILED"
  | "HOST_KEY_FAILED"
  | "TIMEOUT"
  | "AGENT_OFFLINE"
  | "SSH_UNAVAILABLE"
  | "PERMISSION_DENIED";

export interface HostConnectionSnapshot {
  status: HostConnectionStatus;
  availability: HostAvailabilityState;
  reason?: string;
}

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

/** Read connection state without coupling pages to one host DTO spelling. */
export function readHostStatus(value: unknown): string | undefined {
  if (!value || typeof value !== "object") return undefined;
  const host = value as Record<string, unknown>;
  if (host.enabled === false) return "disabled";
  for (const key of ["status", "connectionStatus", "availability", "state"]) {
    if (typeof host[key] === "string" && host[key]) return host[key] as string;
  }
  return undefined;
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

/** Translate transport/capability inputs into one stable host state. */
export function deriveHostConnection(
  input: HostAvailabilityInput & {
    loading?: boolean;
    error?: unknown;
  },
): HostConnectionSnapshot {
  const availability = resolveHostAvailability(input);
  if (input.loading) return { status: "CONNECTING", availability };
  const message = String(input.error instanceof Error ? input.error.message : input.error || "").toLowerCase();
  if (message.includes("host key")) return { status: "HOST_KEY_FAILED", availability, reason: String(input.error) };
  if (message.includes("auth")) return { status: "AUTH_FAILED", availability, reason: String(input.error) };
  if (message.includes("timeout") || message.includes("timed out")) return { status: "TIMEOUT", availability, reason: String(input.error) };
  switch (availability) {
    case "READY":
      return { status: "ONLINE", availability };
    case "AGENT_OFFLINE":
      return { status: "AGENT_OFFLINE", availability };
    case "DIRECT_SSH_UNAVAILABLE":
      return { status: "SSH_UNAVAILABLE", availability };
    case "HOST_OFFLINE":
    case "NO_HOSTS":
    case "NO_HOST_SELECTED":
      return { status: "OFFLINE", availability };
    case "PERMISSION_DENIED":
      return { status: "PERMISSION_DENIED", availability };
    default:
      return { status: "DEGRADED", availability };
  }
}

export function hostAvailabilityMessage(
  state: HostAvailabilityState,
  t: Translator,
  options: { isAdmin?: boolean; capability?: string; connectionMode?: string; os?: string } = {},
) {
  if (state === "CAPABILITY_UNAVAILABLE" && options.capability === "docker" && /windows/i.test(options.os || "")) {
    return t("hostAvailability.dockerMissingWindows");
  }
  switch (state) {
    case "NO_HOSTS":
      return options.isAdmin
        ? t("hostAvailability.noHostsDescription")
        : t("hostAvailability.noHostsMemberDescription");
    case "NO_HOST_SELECTED":
      return t("hostAvailability.noHostSelected");
    case "HOST_OFFLINE":
      return String(options.connectionMode || "").toLowerCase() === "direct"
        ? t("hostAvailability.hostOfflineDirect")
        : t("hostAvailability.hostOfflineAgent");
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

/** The host a page opens on when none is chosen: the first enabled one
 * that is online (statuses by host id, from the monitoring overview), so a
 * page does not start on a host it cannot reach. */
export function defaultHost<T extends { id: string; enabled?: boolean }>(hosts: readonly T[] | undefined, statuses: Record<string, string> = {}): T | undefined {
  if (!hosts?.length) return undefined;
  const online = (host: T) => host.enabled !== false && ["online", "ready", "connected"].includes(String(statuses[host.id] || readHostStatus(host) || "").toLowerCase());
  return hosts.find(online) ?? hosts[0];
}
