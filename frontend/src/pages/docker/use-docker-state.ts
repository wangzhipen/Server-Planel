// The Docker page's state: the host and whether it is ready, the snapshot,
// live stats, logs and the open dialogs.
import { useEffect, useRef, useState } from "react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { hasCapability } from "@/api/capabilities";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { useDefaultHost } from "@/lib/use-default-host";
import { type ContainerStat, requireSuccess } from "@/pages/docker/shared";
import type { DockerPageProps } from "@/pages/docker-page";
import "@/i18n/pages/shared-docker";

export function useDockerState(props: DockerPageProps) {
  const {
    hostId: preferredHostId,
    locked = false,
    hostReady: requestedHostReady,
    hostReadyMessage: requestedHostReadyMessage,
  } = props;
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [filesContainer, setFilesContainer] = useState<{ id: string; name: string } | null>(null);
  const [limitsContainer, setLimitsContainer] = useState<{ id: string; name: string } | null>(null);
  const [networkContainer, setNetworkContainer] = useState<{ id: string; name: string } | null>(null);
  const [cleanupOpen, setCleanupOpen] = useState(false);
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const activeHostId = preferredHostId || selectedHostId;
  const activeHostIdRef = useRef(activeHostId);
  useEffect(() => {
    activeHostIdRef.current = activeHostId;
  }, [activeHostId]);
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    {
      passSignal: true,
      dedupKey: "hosts-list",
    },
  );
  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && fallbackHost)
      setSelectedHostId(fallbackHost.id, { syncUrl: false });
  }, [fallbackHost, hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  const [logsContainer, setLogsContainer] = useState<string | null>(null);
  const [pendingAction, setPendingAction] = useState<{
    action: string;
    containerId?: string;
	containerName?: string;
	imageRef?: string;
	commandProfile?: string;
	cpuMilli?: number;
	memoryMiB?: number;
    command?: string[];
    ports?: string[];
    dataTarget?: string;
    imageId?: string;
    networkId?: string;
    networkName?: string;
    networkDriver?: string;
  } | null>(null);
  const [inspect, setInspect] = useState("");
  const [volumes, setVolumes] = useState("");
  const [networkDetail, setNetworkDetail] = useState("");
  const [selectedImage, setSelectedImage] = useState("");
  const [composeFile, setComposeFile] = useState("");
  const [acceptanceName, setAcceptanceName] = useState("");
	const [acceptanceImage, setAcceptanceImage] = useState("");
  const [acceptanceCPU, setAcceptanceCPU] = useState(100);
  const [acceptanceMemory, setAcceptanceMemory] = useState(64);
  const [containerCommand, setContainerCommand] = useState("[]");
  const [containerPorts, setContainerPorts] = useState("");
  const [createMode, setCreateMode] = useState<"custom" | "managed">("custom");
  const [dataTarget, setDataTarget] = useState("");
  const [createError, setCreateError] = useState("");
  const actionLock = useRef(false);
  const [activeTaskId, setActiveTaskId] = useState("");
  const [activeTaskHostId, setActiveTaskHostId] = useState("");
  const [taskUnresolved, setTaskUnresolved] = useState(false);
  const [acting, setActing] = useState(false);
  const logs = useV8Query(
    (signal) =>
      logsContainer && activeHostId
        ? v8Api
            .getDockerLogs(activeHostId, {
              query:
                "?containerId=" +
                encodeURIComponent(logsContainer) +
                "&tail=100",
              signal,
            })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [logsContainer, activeHostId, t],
    {
      enabled: Boolean(logsContainer && activeHostId),
      passSignal: true,
      dedupKey:
        logsContainer && activeHostId
          ? "docker-logs-" + activeHostId + "-" + logsContainer
          : undefined,
    },
  );
  const selectedHost = hosts.data?.hosts.find(
    (host) => host.id === activeHostId,
  );
  const hostCapabilities = useV8Query(
    (signal) =>
      activeHostId
        ? v8Api
            .getHostCapabilities(activeHostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [activeHostId, t],
    {
      enabled: Boolean(activeHostId && hosts.data && selectedHost),
      passSignal: true,
      dedupKey: activeHostId
        ? "docker-capabilities-" + activeHostId
        : undefined,
      cacheTtlMs: 5000,
    },
  );
  const connectionMode = String(
    selectedHost?.connectionMode || "agent",
  ).toLowerCase();
  const agent = hostCapabilities.data?.agent;
  const capabilityReady = Boolean(
    activeHostId &&
    hostCapabilities.data &&
    !hostCapabilities.error &&
    (connectionMode === "direct" || agent?.status === "online") &&
    (connectionMode === "direct" ||
      hasCapability(agent?.capabilities, "docker")),
  );
  const effectiveHostReady = requestedHostReady ?? capabilityReady;
  const availabilityState = resolveHostAvailability({
    hostsLoaded: hosts.data !== undefined,
    hostsCount: hosts.data?.hosts.length ?? 0,
    selectedHostId: activeHostId,
    selectedHostExists: activeHostId ? Boolean(selectedHost) : undefined,
    connectionMode,
    hostStatus: readHostStatus(selectedHost),
    agentStatus: agent?.status,
    capabilityReady: effectiveHostReady,
    capabilityKnown: Boolean(hostCapabilities.data && !hostCapabilities.error),
  });
  const effectiveHostReadyMessage =
    requestedHostReadyMessage ||
    (hostCapabilities.loading
      ? t("core.loading")
      : hostCapabilities.error
        ? errorMessage(hostCapabilities.error, t)
        : hostAvailabilityMessage(availabilityState, t, {
            isAdmin: true,
            capability: "docker",
            connectionMode,
            os: String((hostCapabilities.data as { system?: { os?: string } } | undefined)?.system?.os ?? ""),
          }));
  // Snapshot loading is capability-gated as well as action-gated. In
  // particular, do not issue an initial Docker request while capabilities
  // are still loading: that used to turn an offline host into a transient
  // 500/error state before the gate had settled.
  const snapshot = useV8Query(
    (signal) =>
      activeHostId && effectiveHostReady
        ? v8Api
            .getDockerSnapshot(activeHostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [activeHostId, effectiveHostReady, t],
    {
      enabled: Boolean(activeHostId && effectiveHostReady),
      passSignal: true,
      dedupKey: activeHostId ? "docker-snapshot-" + activeHostId : undefined,
    },
  );
  // Live CPU and memory per running container, sampled every 5 seconds
  // while the page is visible.
  const [stats, setStats] = useState<Record<string, ContainerStat>>({});
  const [statsError, setStatsError] = useState("");
  useEffect(() => {
    if (!activeHostId || !effectiveHostReady || !snapshot.data?.host?.running) {
      setStats({});
      setStatsError("");
      return;
    }
    let stopped = false;
    let inFlight = false;
    let failures = 0;
    let timer = 0;
    const sample = async () => {
      // One sample at a time: a slow host must not pile up requests.
      if (document.hidden || inFlight) return;
      inFlight = true;
      try {
        const response = await v8Api.call<{ stats: ContainerStat[] }>("POST", "/api/v8/docker/stats", { hostId: activeHostId });
        if (stopped) return;
        const next: Record<string, ContainerStat> = {};
        for (const item of response.stats || []) {
          next[item.id] = item;
          next[item.name] = item;
        }
        failures = 0;
        setStats(next);
        setStatsError("");
      } catch (error) {
        if (stopped) return;
        const message = errorMessage(error, t);
        failures += 1;
        // A host without Docker access answers the same way every time;
        // stop asking after a lasting failure instead of every 5 seconds.
        if (failures >= 3 || /not installed|cannot read docker|unavailable/i.test(message)) {
          window.clearInterval(timer);
          setStatsError(`${message}（${t("docker.statsPaused")}）`);
        } else {
          setStatsError(message);
        }
      } finally {
        inFlight = false;
      }
    };
    void sample();
    timer = window.setInterval(() => void sample(), 5000);
    return () => { stopped = true; window.clearInterval(timer); };
  }, [activeHostId, effectiveHostReady, snapshot.data?.host?.running, t]);
  const containerLabel = (id: string) => {
    const found = (snapshot.data?.containers || []).find((item) => item.containerId === id);
    return String(found?.name || id).replace(/^\//, "");
  };
  const statFor = (container: { containerId: string; name?: string }) => stats[container.containerId.slice(0, 12)] || stats[container.containerId] || (container.name ? stats[container.name.replace(/^\//, "")] : undefined);
  const host = snapshot.data?.host;
  // Volumes, limits, cleanup, events and container files run the docker CLI
  // through the host command channel: Linux hosts only.
  const dockerTools = Boolean(activeHostId && host?.installed && !/windows/i.test(String(selectedHost?.os || "")));
  // Agent hosts take image, network and Compose changes through the Docker
  // broker once it reports itself ready, just like container changes.
  const canMutateAny = connectionMode === "direct"
    ? Boolean(host?.running)
    : Boolean(host?.running && host?.writeReady);
  const canManagePanelContainers = canMutateAny;
  // Every container can be managed except the panel's own infrastructure
  // (server-panel-* containers it did not create).
  const panelInfrastructure = (container: { managed?: boolean; name?: string }) => !container.managed && String(container.name || "").replace(/^\//, "").startsWith("server-panel");
  const canManageContainer = (container: { managed?: boolean; name?: string }) =>
    (canMutateAny || canManagePanelContainers) && !panelInfrastructure(container);
  const localImages = (snapshot.data?.images || []).flatMap((image) => String(image.tag || "").split(/,\s*/).filter((tag) => tag && tag !== "<none>").map((tag) => tag.includes(":") ? tag : `${image.repository}:${tag}`));
  return { preferredHostId, locked, requestedHostReady, requestedHostReadyMessage, t, toast, confirm, confirmDialog, filesContainer, setFilesContainer, limitsContainer, setLimitsContainer, networkContainer, setNetworkContainer, cleanupOpen, setCleanupOpen, selectedHostId, setSelectedHostId, activeHostId, activeHostIdRef, hosts, logsContainer, setLogsContainer, pendingAction, setPendingAction, inspect, setInspect, volumes, setVolumes, networkDetail, setNetworkDetail, selectedImage, setSelectedImage, composeFile, setComposeFile, acceptanceName, setAcceptanceName, acceptanceImage, setAcceptanceImage, acceptanceCPU, setAcceptanceCPU, acceptanceMemory, setAcceptanceMemory, containerCommand, setContainerCommand, containerPorts, setContainerPorts, createMode, setCreateMode, dataTarget, setDataTarget, createError, setCreateError, actionLock, activeTaskId, setActiveTaskId, activeTaskHostId, setActiveTaskHostId, taskUnresolved, setTaskUnresolved, acting, setActing, logs, selectedHost, hostCapabilities, connectionMode, agent, capabilityReady, effectiveHostReady, availabilityState, effectiveHostReadyMessage, snapshot, stats, setStats, statsError, setStatsError, containerLabel, statFor, host, dockerTools, canMutateAny, canManagePanelContainers, panelInfrastructure, canManageContainer, localImages };
}
