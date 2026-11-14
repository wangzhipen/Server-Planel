// Helpers shared by the host workspace, the monitoring page and settings.
import { useWorkbenchFocused } from "@/layouts/workbench-context";
import { useEffect } from "react";
import { Loader2 } from "lucide-react";
import { v8Api, type V8Host } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { hasCapability } from "@/api/capabilities";
import { ErrorNotice } from "@/components/error-notice";
import { hostAvailabilityMessage, resolveHostAvailability, readHostStatus } from "@/lib/host-availability";
import { capabilityUnavailableMessage } from "@/lib/host-capability";
import { Select } from "@/components/ui/select";
import { useDefaultHost } from "@/lib/use-default-host";

export type JsonRecord = Record<string, unknown>;

type HostPageProps = { hostId?: string };

export type HostReadyProps = HostPageProps & {
  hostReady?: boolean;
  hostReadyMessage?: string;
};

function isAdminRole(role: unknown) {
  return ["admin", "administrator", "owner", "superadmin", "super_admin"].includes(
    String(role || "").trim().toLowerCase(),
  );
}

export function record(value: unknown): JsonRecord {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as JsonRecord)
    : {};
}

export function monitorStateText(value: unknown, fallback: string, tx: (zh: string, en: string) => string) {
  const state = String(value ?? "").toLowerCase();
  const words: Record<string, string> = { available: tx("可用", "Available"), running: tx("运行中", "Running"), degraded: tx("部分可用", "Degraded"), unavailable: tx("不可用", "Unavailable"), not_configured: tx("未配置", "Not configured") };
  return words[state] || stringValue(value, fallback);
}

export function stringValue(value: unknown, fallback = "—") {
  if (value === undefined || value === null || value === "") return fallback;
  if (typeof value === "string") return value.trim() || fallback;
  if (typeof value === "object") return fallback;
  return String(value);
}

export function arrayValue(value: unknown): JsonRecord[] {
  return Array.isArray(value) ? value.map(record) : [];
}

export function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function normalizeV8Hosts(response: Awaited<ReturnType<typeof v8Api.listHosts>>): V8Host[] {
  return response.hosts.map((host) => ({ ...host })) as V8Host[];
}

export function useV8Hosts(preferredHostId?: string) {
  const focused = useWorkbenchFocused();
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          ({
            ...requireSuccess(response, t("core.operationFailed")),
            hosts: normalizeV8Hosts(response),
          }),
        ),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const session = useV8Query(
    (signal) =>
      v8Api
        .getCurrentSession({ signal })
        .then((response) =>
          requireSuccess(response, t("header.sessionUnavailable")),
        ),
    [],
    { passSignal: true, dedupKey: "current-session" },
  );
  const isAdmin = isAdminRole(session.data?.user?.role);
  const activeHostId = preferredHostId || selectedHostId;
  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  useEffect(() => {
    if (!focused) return;
    if (preferredHostId && preferredHostId !== selectedHostId)
      setSelectedHostId(preferredHostId, { syncUrl: false });
    else if (!activeHostId && fallbackHost)
      setSelectedHostId(fallbackHost.id, { syncUrl: false });
  }, [
    fallbackHost,
    focused,
    activeHostId,
    hosts.data,
    preferredHostId,
    selectedHostId,
    setSelectedHostId,
  ]);
  const host = hosts.data?.hosts.find((item) => item.id === activeHostId);
  const capabilities = useV8Query(
    (signal) =>
      activeHostId && host
        ? v8Api
            .getHostCapabilities(activeHostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [activeHostId, Boolean(host)],
    {
      enabled: Boolean(activeHostId && hosts.data && host),
      passSignal: true,
      dedupKey: activeHostId ? `host-capabilities:${activeHostId}` : undefined,
      cacheTtlMs: 5000,
    },
  );
  const connectionMode = String(host?.connectionMode || "agent").toLowerCase();
  const agent = capabilities.data?.agent;
  const hostReady = Boolean(
    activeHostId &&
    capabilities.data &&
    !capabilities.error &&
    (connectionMode === "direct" || agent?.status === "online"),
  );
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId: activeHostId,
    selectedHostExists: Boolean(host),
    connectionMode,
    hostStatus: readHostStatus(host),
    agentStatus: agent?.status,
    capabilityReady: hostReady,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const canUseCapability = (name: string) =>
    connectionMode === "direct"
      ? hostReady &&
        (name.toLowerCase() !== "files" ||
          capabilities.data?.capabilityMatrix?.some(
            (item) => item.name.toLowerCase() === "files" && item.status === "SUPPORTED",
          ) === true)
      : hostReady && hasCapability(agent?.capabilities, name);
  const hostReadyMessage = capabilities.loading
    ? t("core.loading")
    : capabilities.error
      ? hostAvailabilityMessage(availabilityState, t, { isAdmin, connectionMode }) || errorMessage(capabilities.error, t)
      : hostAvailabilityMessage(availabilityState, t, { isAdmin, connectionMode });
  return {
    hosts,
    host,
    hostId: activeHostId,
    setSelectedHostId,
    capabilities,
    hostReady,
    canUseCapability,
    hostReadyMessage,
    hostAvailabilityState: availabilityState,
    isAdmin,
    session: session.data?.user as { username?: string; role?: string } | undefined,
    readinessMessage: (name: string) => {
      if (capabilities.loading) return t("core.loading");
      if (capabilities.error) return hostAvailabilityMessage(availabilityState, t, { isAdmin, capability: name, connectionMode }) || errorMessage(capabilities.error, t);
      if (!hostReady) return hostAvailabilityMessage(availabilityState, t, { isAdmin, capability: name, connectionMode });
      if (canUseCapability(name)) return "";
      const reason = capabilities.data?.capabilityMatrix?.find(
        (item) => item.name.toLowerCase() === name.toLowerCase(),
      )?.reason || "";
      const capabilityMessage = capabilityUnavailableMessage(name, connectionMode, t, reason, String((capabilities.data as { system?: { os?: string } } | undefined)?.system?.os ?? ""));
      return capabilityMessage || hostAvailabilityMessage("CAPABILITY_UNAVAILABLE", t, { capability: name });
    },
  };
}

export function HostPicker({
  hostId,
  onChange,
  hosts,
}: {
  hostId: string;
  onChange: (id: string) => void;
  hosts: V8Host[];
}) {
  const { t } = useI18n();
  return (
    <Select
      aria-label={t("common.selectHost")}
      value={hostId}
      onChange={(event) => onChange(event.target.value)}
      className="h-10 w-auto px-3"
    >
      <option value="">{t("common.selectHost")}</option>
      {hosts.map((host) => (
        <option key={host.id} value={host.id}>
          {host.name || host.address}
        </option>
      ))}
    </Select>
  );
}

export function ErrorCard({ error }: { error: unknown }) {
  return <ErrorNotice error={error} />;
}

export function Loading() {
  const { t } = useI18n();
  return (
    <div className="flex justify-center py-12">
      <Loader2
        aria-label={t("core.loading")}
        className="h-5 w-5 animate-spin text-muted-foreground"
      />
    </div>
  );
}
