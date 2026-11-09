import { ErrorNotice } from "@/components/error-notice";
import { PageBarActions } from "@/components/page-bar-actions";
import { useEffect, useRef, useState } from "react";
import {
  ArrowUpCircle,
  Box,
  Container,
  FileText,
  Loader2,
  RefreshCw,
  Server,
  ShieldCheck,
  SquareTerminal,
  X,
} from "lucide-react";
import { openTerminalWith } from "@/lib/terminal-run";
import { v8Api, type V8DockerAction } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { dockerFailure } from "@/pages/docker-failures";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { useConfirm } from "@/components/confirm-dialog";
import { DataTable } from "@/components/data-table";
import { ContainerFilesDialog, ContainerFilesIcon, ContainerLimitsDialog, ContainerLimitsIcon, ContainerNetworkDialog, ContainerNetworkIcon, DockerCleanupDialog, DockerCleanupIcon, DockerEventsCard, DockerVolumesCard } from "@/pages/docker-tools";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Drawer, DrawerClose, DrawerContent } from "@/components/ui/drawer";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { DockerRegistryPanel } from "./docker-registry";
import { CustomContainerForm, type CustomContainerSpec } from "./docker-custom-create";
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { hasCapability } from "@/api/capabilities";
import { openContextMenu } from "@/lib/context-menu";
import { copyItem } from "@/lib/entity-menus";
import {
  hostAvailabilityMessage,
  readHostStatus,
  resolveHostAvailability,
} from "@/lib/host-availability";

function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

type ContainerStat = { id: string; name: string; cpuPercent: number; memUsage: string; memPercent: number; netIO: string; blockIO: string; pids: number };

/** docker exec into a container with bash when it has one, sh otherwise;
 * through sudo when the terminal account is not root. */
export function containerShellCommand(containerId: string) {
  const id = containerId.replace(/[^A-Za-z0-9_.-]/g, "");
  return `S=""; [ "$(id -u)" = 0 ] || S="sudo"; $S docker exec -it ${id} sh -c 'command -v bash >/dev/null 2>&1 && exec bash || exec sh'`;
}

// The host's answer is one JSON string inside the panel's response.
function inspectText(value: unknown) {
  const output = (value as { docker?: { output?: unknown } })?.docker?.output;
  if (typeof output !== "string" || !output) return JSON.stringify(value, null, 2);
  try {
    return JSON.stringify(JSON.parse(output), null, 2);
  } catch {
    return output;
  }
}

function containerActionText(action: string | undefined, name: string) {
  switch (action) {
    case "start": return localize("启动容器 {name}。", "Start container {name}.", { name });
    case "stop": return localize("停止容器 {name}，它提供的服务会中断，直到再次启动。", "Stop container {name}. What it serves is down until it starts again.", { name });
    case "restart": return localize("重启容器 {name}，它提供的服务会短暂中断。", "Restart container {name}. What it serves is briefly down.", { name });
    case "remove": return localize("删除容器 {name}。没有挂载到目录或数据卷的数据会一起丢失，不可恢复。", "Delete container {name}. Data not on a mount or volume is lost for good.", { name });
    default: return "";
  }
}

export function DockerPage({
  hostId: preferredHostId,
  locked = false,
  hostReady: requestedHostReady,
  hostReadyMessage: requestedHostReadyMessage,
}: {
  hostId?: string;
  locked?: boolean;
  hostReady?: boolean;
  hostReadyMessage?: string;
} = {}) {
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
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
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
    if (!activeHostId || !effectiveHostReady || !snapshot.data?.host?.running) return;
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
  const canMutateAny = connectionMode === "direct" && Boolean(host?.running);
  const canManagePanelContainers = connectionMode === "direct"
    ? Boolean(host?.running)
    : Boolean(host?.writeReady);
  // Every container can be managed except the panel's own infrastructure
  // (server-panel-* containers it did not create).
  const panelInfrastructure = (container: { managed?: boolean; name?: string }) => !container.managed && String(container.name || "").replace(/^\//, "").startsWith("server-panel");
  const canManageContainer = (container: { managed?: boolean; name?: string }) =>
    (canMutateAny || canManagePanelContainers) && !panelInfrastructure(container);
  const localImages = (snapshot.data?.images || []).flatMap((image) => String(image.tag || "").split(/,\s*/).filter((tag) => tag && tag !== "<none>").map((tag) => tag.includes(":") ? tag : `${image.repository}:${tag}`));
  async function createCustom(spec: CustomContainerSpec) {
    setCreateError("");
    const wanted = spec.imageRef.includes(":") || spec.imageRef.includes("@") ? spec.imageRef : `${spec.imageRef}:latest`;
    const present = localImages.some((image) => image === wanted || image.endsWith("/" + wanted) || image.replace(/^docker\.io\/(library\/)?/, "") === wanted);
    if (!present && !(await runDockerAction("image_pull", { imageRef: wanted }, true))) return false;
    return runDockerAction("create", { ...spec, imageRef: wanted, commandProfile: "custom" }, true);
  }
  const containerPolicy = useV8Query(async signal => {
    const response = requireSuccess(await v8Api.dockerAction(activeHostId, {
      action: "project_policy_get", containerId: "", containerName: "", imageRef: "", commandProfile: "", cpuMilli: 0, memoryMiB: 0, imageId: "", volumeName: "", networkId: "", networkName: "", networkDriver: "", composeFile: "", tail: 0, confirm: false,
    }, { signal }), t("core.operationFailed"));
    const envelope = response.response as { docker?: { output?: string; success?: boolean } };
    if (!envelope?.docker?.success || !envelope.docker.output) throw new Error(localize("镜像与资源策略未返回", "The image and resource policy was not returned"));
    const policy = JSON.parse(envelope.docker.output) as { images: string[]; cpuMilli: number; memoryMiB: number; portMin: number; portMax: number };
    if (!Array.isArray(policy.images) || policy.images.some(image => typeof image !== "string") || !Number.isFinite(policy.cpuMilli) || !Number.isFinite(policy.memoryMiB)) throw new Error(localize("镜像与资源策略不可用", "The image and resource policy is unavailable"));
    return { hostId: activeHostId, policy };
  }, [activeHostId, effectiveHostReady], { enabled: Boolean(activeHostId && effectiveHostReady), passSignal: true });
  const createPolicy = containerPolicy.data?.hostId === activeHostId ? containerPolicy.data.policy : undefined;
  // Image updates: the registry's digest for each tag against the local one.
  const [imageUpdates, setImageUpdates] = useState<{ hostId: string; items: Record<string, { update: boolean; error?: string }> } | null>(null);
  const [checkingUpdates, setCheckingUpdates] = useState(false);
  async function checkImageUpdates() {
    if (!activeHostId) return;
    setCheckingUpdates(true);
    try {
      const response = requireSuccess(await v8Api.dockerAction(activeHostId, {
        action: "image_updates", containerId: "", containerName: "", imageRef: "", commandProfile: "", cpuMilli: 0, memoryMiB: 0, imageId: "", volumeName: "", networkId: "", networkName: "", networkDriver: "", composeFile: "", tail: 0, confirm: false,
      }), t("core.operationFailed"));
      const output = (response.response as { docker?: { output?: string } })?.docker?.output || "[]";
      const items: Record<string, { update: boolean; error?: string }> = {};
      for (const item of JSON.parse(output) as Array<{ image: string; update: boolean; error?: string }>) items[item.image] = { update: item.update, error: item.error };
      setImageUpdates({ hostId: activeHostId, items });
      const count = Object.values(items).filter((item) => item.update).length;
      toast(count ? localize("{n} 个镜像有新版本", "{n} images have a newer version", { n: count }) : localize("镜像都是最新的", "All images are up to date"));
    } catch (error) {
      toast(localize("检查失败", "Check failed"), errorMessage(error, t));
    } finally {
      setCheckingUpdates(false);
    }
  }
  const updateFor = (image: string) => {
    if (imageUpdates?.hostId !== activeHostId) return undefined;
    const name = image.trim();
    return imageUpdates.items[name] || imageUpdates.items[name.includes(":") && name.lastIndexOf(":") > name.lastIndexOf("/") ? name : `${name}:latest`];
  };
  useEffect(() => { setPendingAction(null); setCreateError(""); }, [activeHostId]);
  useEffect(() => {
    if (createPolicy && !createPolicy.images.includes(acceptanceImage)) setAcceptanceImage(createPolicy.images[0] || "");
  }, [createPolicy, acceptanceImage]);
  function prepareContainer() {
    try {
      const command = JSON.parse(containerCommand);
      if (!Array.isArray(command) || command.some(value => typeof value !== "string") || command.length > 32) throw new Error(localize("启动命令须为不超过32项的JSON字符串数组；留空数组使用镜像默认命令", "The command must be a JSON array of at most 32 strings; an empty array uses the image default"));
      setCreateError("");
      setPendingAction({ action: "create", containerName: acceptanceName.trim(), imageRef: acceptanceImage, commandProfile: "managed-default", cpuMilli: acceptanceCPU, memoryMiB: acceptanceMemory, command, ports: containerPorts.split(/\r?\n/).map(value => value.trim()).filter(Boolean), dataTarget });
    } catch (error) { setCreateError(errorMessage(error, t)); }
  }

  const networks = useV8Query(
    (signal) =>
      activeHostId && effectiveHostReady
        ? v8Api
            .dockerAction(
              activeHostId,
              {
                action: "networks",
                containerId: "",
				containerName: "",
				imageRef: "",
				commandProfile: "",
				cpuMilli: 0,
				memoryMiB: 0,
                imageId: "",
                networkId: "",
                networkName: "",
                networkDriver: "",
                composeFile: "",
                confirm: false,
                tail: 100,
                volumeName: "",
              },
              { signal },
            )
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [activeHostId, effectiveHostReady, t],
    {
      enabled: Boolean(activeHostId && effectiveHostReady),
      passSignal: true,
      dedupKey: activeHostId ? "docker-networks-" + activeHostId : undefined,
    },
  );
  const networkItems = (
    (networks.data?.response as Record<string, unknown> | undefined)?.docker as
      Record<string, unknown> | undefined
  )?.networks as Array<Record<string, unknown>> | undefined;
  async function runDockerAction(
    action: string,
    identifiers: {
      containerId?: string;
		containerName?: string;
		imageRef?: string;
		commandProfile?: string;
		cpuMilli?: number;
		memoryMiB?: number;
      command?: string[];
      ports?: string[];
      dataTarget?: string;
      env?: string[];
      binds?: string[];
      restartPolicy?: string;
      imageId?: string;
      networkId?: string;
      networkName?: string;
      networkDriver?: string;
    } = {},
    confirm = false,
  ): Promise<boolean> {
    if (!activeHostId || !effectiveHostReady || actionLock.current || taskUnresolved && activeTaskHostId === activeHostId) return false;
    actionLock.current = true;
    const operationHostId = activeHostId;
    setActing(true);
    if (action === "create") setCreateError("");
    try {
      const payload: V8DockerAction = {
        action,
        containerId: identifiers.containerId || "",
		containerName: identifiers.containerName || "",
		imageRef: identifiers.imageRef || "",
		commandProfile: identifiers.commandProfile || "",
		cpuMilli: identifiers.cpuMilli || 0,
		memoryMiB: identifiers.memoryMiB || 0,
        command: identifiers.command,
        ports: identifiers.ports,
        dataTarget: identifiers.dataTarget,
        env: identifiers.env,
        binds: identifiers.binds,
        restartPolicy: identifiers.restartPolicy,
        imageId: identifiers.imageId || "",
        networkId: identifiers.networkId || "",
        networkName: identifiers.networkName || "",
        networkDriver: identifiers.networkDriver || "",
        composeFile,
        confirm,
        tail: 100,
        volumeName: "",
      };
      const result = requireSuccess(
        await v8Api.dockerAction(operationHostId, payload),
        t("core.operationFailed"),
      );
      const response = result.response as Record<string, unknown> | undefined;
      if (action === "inspect")
        setInspect(inspectText(response || result));
      if (action === "volumes")
        setVolumes(JSON.stringify(response || result, null, 2));
      if (action === "network_inspect")
        setNetworkDetail(JSON.stringify(response || result, null, 2));
      const taskID = String(
        (result.task as { id?: unknown } | undefined)?.id || "",
      );
      if (taskID) {
        setActiveTaskId(taskID);
        setActiveTaskHostId(operationHostId);
        setTaskUnresolved(true);
        toast(t("docker.taskSubmitted"), t("docker.taskSubmittedHint"));
        let completed;
        try {
          completed = await waitForDockerTask(taskID, operationHostId);
        } catch (error) {
          toast(t("docker.taskStatusUnknown"), errorMessage(error, t));
          return false;
        }
        if (completed.status === "pending") {
          toast(t("docker.taskStillRunning"), taskID);
          return false;
        }
        setTaskUnresolved(false);
        if (completed.status !== "success")
          throw new Error(
            dockerFailure(completed.errorMessage || completed.message || t("core.operationFailed")),
          );
        toast(t("core.operationSuccess"));
      } else {
        toast(t("core.operationSuccess"));
      }
      if (activeHostIdRef.current === operationHostId)
        await Promise.resolve(snapshot.reload());
      if (action === "network_create" || action === "network_remove")
        await Promise.resolve(networks.reload());
      return true;
    } catch (error) {
      if ((action === "create" || action === "image_pull") && activeHostIdRef.current === operationHostId) setCreateError(error instanceof Error ? error.message : errorMessage(error, t));
      toast(t("core.operationFailed"), errorMessage(error, t));
      return false;
    } finally {
      actionLock.current = false;
      setActing(false);
      setPendingAction(null);
    }
  }

  async function resumeTask() {
    if (!activeTaskId || activeTaskHostId !== activeHostId || actionLock.current) return;
    actionLock.current = true; setActing(true);
    try {
      const result = await waitForDockerTask(activeTaskId, activeTaskHostId);
      if (result.status === "pending") { setCreateError(localize("原任务仍在执行；继续查询原任务，不会重新提交写操作", "The original task is still running; keep checking it. The change will not be resubmitted")); return; }
      setTaskUnresolved(false);
      setCreateError(result.status === "success" ? "" : dockerFailure(result.errorMessage || result.message || t("core.operationFailed")));
      snapshot.reload();
    } catch (error) {setCreateError(errorMessage(error, t));}
    finally {actionLock.current = false; setActing(false);}
  }

  async function waitForDockerTask(
    taskID: string,
    hostId: string,
  ): Promise<{ status: string; message?: string; errorMessage?: string }> {
    const deadline = Date.now() + 150_000;
    for (;;) {
      const result = await v8Api.getTask(taskID);
      const task = result.task as {
        id?: string;
        source?: string;
        hostId?: string;
        status?: string;
        message?: string;
        errorMessage?: string;
      };
      if (
        result.success !== true ||
        task?.id !== taskID ||
        task?.source !== "docker" ||
        task?.hostId !== hostId
      ) {
        throw new Error(t("docker.taskStatusUnknown"));
      }
      const status = String(task.status || "").toLowerCase();
      if (["success", "failed", "cancelled", "interrupted"].includes(status))
        return {
          status,
          message: String(task.message || ""),
          errorMessage: String(task.errorMessage || ""),
        };
      if (Date.now() >= deadline) return { status: "pending" };
      await new Promise((resolve) => window.setTimeout(resolve, 700));
    }
  }

  return (
    <div className="space-y-6">
      {confirmDialog}
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("docker.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("docker.description")}
          </p>
        </div>
        <PageBarActions>
          {!locked && (
            <select
              aria-label={t("common.selectHost")}
              value={activeHostId}
              onChange={(event) => setSelectedHostId(event.target.value)}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("common.selectHost")}</option>
              {hosts.data?.hosts.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name || item.address}
                </option>
              ))}
            </select>
          )}
          {dockerTools && <Button variant="outline" onClick={() => setCleanupOpen(true)} disabled={!effectiveHostReady || !host?.running}><DockerCleanupIcon className="h-4 w-4" />{localize("清理", "Clean up")}</Button>}
          <Button
            variant="outline"
            onClick={snapshot.reload}
            disabled={!effectiveHostReady}
          >
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </PageBarActions>
      </div>
      {!effectiveHostReady && (
        <HostAvailabilityNotice state={availabilityState} message={effectiveHostReadyMessage} />
      )}
      <section className="grid gap-4 [grid-template-columns:repeat(auto-fit,minmax(170px,1fr))]">
        <Summary
          icon={Server}
          label={t("common.host")}
          value={selectedHost?.name || "—"}
        />
        <Summary
          icon={Box}
          label={t("docker.dockerStatus")}
          value={host ? statusLabel(host.status, t) : "—"}
        />
        <Summary
          icon={Container}
          label={t("docker.containers")}
          value={snapshot.data ? String(snapshot.data.containers.length) : "—"}
        />
        <Summary
          icon={FileText}
          label={t("docker.images")}
          value={snapshot.data ? String(snapshot.data.images.length) : "—"}
        />
      </section>
      {activeHostId ? <DockerRegistryPanel hostId={activeHostId} enabled={effectiveHostReady && Boolean(host?.running)} onChanged={() => snapshot.reload()} /> : null}
		<Card>
		  <CardHeader>
			<div className="flex flex-wrap items-start justify-between gap-2">
			  <div>
				<CardTitle>{localize("新建容器", "New container")}</CardTitle>
				<CardDescription>{createMode === "custom" ? localize("像 docker run 一样用任意镜像创建容器：端口、环境变量、目录挂载和自动重启。", "Create a container from any image like docker run: ports, environment, mounts and restart policy.") : localize("沙箱模式：只用管理员批准的镜像，非特权用户、只读系统盘、受控数据目录，适合运行不完全信任的镜像。", "Sandbox: admin-approved images only, unprivileged user, read-only root filesystem and a managed data directory, for images you do not fully trust.")}</CardDescription>
			  </div>
			  <div role="group" className="flex gap-0.5 rounded-lg bg-muted p-0.5 text-xs">
				<button type="button" aria-pressed={createMode === "custom"} onClick={() => setCreateMode("custom")} className={`h-8 rounded-md px-3 ${createMode === "custom" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground"}`}>{localize("常规", "Standard")}</button>
				<button type="button" aria-pressed={createMode === "managed"} onClick={() => setCreateMode("managed")} className={`h-8 rounded-md px-3 ${createMode === "managed" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground"}`}>{localize("沙箱", "Sandbox")}</button>
			  </div>
			</div>
		  </CardHeader>
		  {createMode === "custom" ? <CardContent className="space-y-3">
			<CustomContainerForm disabled={!effectiveHostReady || !canManagePanelContainers && !canMutateAny || taskUnresolved && activeTaskHostId === activeHostId} busy={acting} localImages={localImages} onSubmit={createCustom} />
			{createError && <p role="alert" className="text-sm text-destructive">{createError}</p>}
			{taskUnresolved && activeTaskHostId === activeHostId && <Button variant="outline" disabled={acting} onClick={() => void resumeTask()}>{localize("查询原任务", "Check original task")}</Button>}
			{connectionMode === "agent" && !host?.writeReady && <span className="text-xs text-amber-700">{t("docker.agentWriteUnavailable")}</span>}
		  </CardContent> : <CardContent className="space-y-3">
			<div className="grid gap-2 md:grid-cols-4">
			  <input aria-label={localize("容器名称", "Container name")} value={acceptanceName} onChange={(event) => setAcceptanceName(event.target.value)} placeholder="my-site" className="h-10 rounded-md border bg-background px-3 text-sm" />
			  <select aria-label={localize("批准的镜像", "Approved image")} value={acceptanceImage} onChange={(event) => setAcceptanceImage(event.target.value)} className="h-10 rounded-md border bg-background px-3 text-sm">
                <option value="">{localize("选择批准的镜像", "Choose an approved image")}</option>
                {createPolicy?.images.map(image => <option key={image} value={image}>{image}</option>)}
			  </select>
			  <input aria-label={localize("CPU限制（毫核）", "CPU limit (millicores)")} type="number" min={50} max={createPolicy?.cpuMilli || 2000} value={acceptanceCPU} onChange={(event) => setAcceptanceCPU(Number(event.target.value))} className="h-10 rounded-md border bg-background px-3 text-sm" />
			  <input aria-label={localize("内存限制（MiB）", "Memory limit (MiB)")} type="number" min={32} max={createPolicy?.memoryMiB || 1024} value={acceptanceMemory} onChange={(event) => setAcceptanceMemory(Number(event.target.value))} className="h-10 rounded-md border bg-background px-3 text-sm" />
			</div>
            <label className="block space-y-1 text-sm">{localize("镜像启动命令（JSON数组；[]使用镜像默认命令）", "Command (JSON array; [] uses the image default)")}<textarea aria-label={localize("容器启动命令", "Container command")} value={containerCommand} onChange={event => setContainerCommand(event.target.value)} rows={2} className="w-full rounded-md border bg-background p-2 font-mono text-xs" /></label>
            <div className="grid gap-3 md:grid-cols-2">
              <label className="block space-y-1 text-sm">{localize("端口映射（每行IP:宿主端口:容器端口）", "Port mappings (one IP:host port:container port per line)")}<textarea aria-label={localize("容器端口映射", "Container port mappings")} value={containerPorts} onChange={event => setContainerPorts(event.target.value)} placeholder="127.0.0.1:43128:8080" rows={2} className="w-full rounded-md border bg-background p-2 font-mono text-xs" /></label>
              <label className="block space-y-1 text-sm">{localize("持久数据目录", "Persistent data directory")}<select aria-label={localize("容器数据目录", "Container data directory")} value={dataTarget} onChange={event => setDataTarget(event.target.value)} className="h-10 w-full rounded-md border bg-background px-3"><option value="">{localize("不挂载持久数据", "No persistent data")}</option>{["/data", "/srv", "/app/data", "/usr/share/nginx/html"].map(target => <option key={target} value={target}>{target}</option>)}</select></label>
            </div>
            <p className="text-xs text-muted-foreground">{localize("名称为32字符内的小写字母、数字和连字符，以字母开头。", "Names are up to 32 lowercase letters, digits and hyphens, starting with a letter. ")}{createPolicy && localize("端口范围 {min}–{max}，CPU上限 {cpu} 毫核，内存上限 {memory} MiB。", "Ports {min}–{max}, CPU up to {cpu} millicores, memory up to {memory} MiB. ", { min: createPolicy.portMin, max: createPolicy.portMax, cpu: createPolicy.cpuMilli, memory: createPolicy.memoryMiB })}{localize("数据目录由服务端按用户和容器分配，删除容器默认保留数据。镜像或应用需要其他权限时，请选择正式支持的模板。", "The server assigns the data directory per user and container; deleting a container keeps its data by default. If an image needs more privileges, use a supported template.")}</p>
            {(createError || containerPolicy.error) && <p role="alert" className="text-sm text-destructive">{createError || errorMessage(containerPolicy.error, t)} <Button variant="outline" size="sm" onClick={containerPolicy.reload}>{localize("重新读取策略", "Reload policy")}</Button></p>}
			<div className="flex flex-wrap items-center gap-2">
			  <Button disabled={!effectiveHostReady || !canManagePanelContainers || acting || taskUnresolved && activeTaskHostId === activeHostId || !createPolicy || !/^[a-z][a-z0-9-]{0,31}$/.test(acceptanceName.trim()) || !createPolicy.images.includes(acceptanceImage) || acceptanceCPU < 50 || acceptanceCPU > createPolicy.cpuMilli || acceptanceMemory < 32 || acceptanceMemory > createPolicy.memoryMiB} onClick={prepareContainer}>{acting ? localize("正在执行…", "Running…") : localize("创建容器", "Create container")}</Button>
			  {activeTaskId && activeTaskHostId === activeHostId && <span className="text-xs text-muted-foreground">{t("docker.activeTask")}: {activeTaskId}</span>}
              {taskUnresolved && activeTaskHostId === activeHostId && <Button variant="outline" disabled={acting} onClick={() => void resumeTask()}>{localize("查询原任务", "Check original task")}</Button>}
			  {connectionMode === "agent" && !host?.writeReady && <span className="text-xs text-amber-700">{t("docker.agentWriteUnavailable")}</span>}
			</div>
		  </CardContent>}
		</Card>
      <Card>
        <CardHeader>
          <div className="flex items-center justify-between">
            <div>
              <CardTitle>{t("docker.container")}</CardTitle>
              <CardDescription>
                {selectedHost?.name || selectedHost?.address || t("common.chooseHost")}
              </CardDescription>
            </div>
            {host && (
              <Badge variant={host.running ? "success" : "warning"}>
                {host.running ? t("docker.running") : t("docker.notRunning")}
              </Badge>
            )}
          </div>
        </CardHeader>
        <CardContent>
          {snapshot.loading ? (
            <div className="flex justify-center py-12">
              <Loader2 className="h-5 w-5 animate-spin" />
            </div>
          ) : snapshot.error ? (
            <ErrorNotice error={snapshot.error} onRetry={snapshot.reload} compact className="my-6" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("docker.containerName")}</TableHead>
                  <TableHead>{t("docker.image")}</TableHead>
                  <TableHead>{t("common.status")}</TableHead>
                  <TableHead>{t("docker.ports")}</TableHead>
                  <TableHead title={statsError || undefined}>{localize("CPU / 内存", "CPU / Memory")}</TableHead>
                  <TableHead className="text-right">
                    {t("common.operation")}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {snapshot.data?.containers.map((container) => (
                  <TableRow key={container.containerId} onContextMenu={(event) => {
                    const up = container.status.toLowerCase().includes("up");
                    const name = (container.name || container.containerId).replace(/^\//, "");
                    const manage = effectiveHostReady && !acting && canManageContainer(container);
                    openContextMenu(event, [
                      { label: t("common.logs"), icon: <FileText className="h-4 w-4" />, onSelect: () => setLogsContainer(container.containerId) },
                      up && activeHostId ? { label: localize("在终端中进入容器", "Shell in container"), icon: <SquareTerminal className="h-4 w-4" />, onSelect: () => openTerminalWith(activeHostId, containerShellCommand(container.containerId), name.slice(0, 20)) } : null,
                      dockerTools && up ? { label: localize("浏览容器内的文件", "Browse files"), icon: <ContainerFilesIcon className="h-4 w-4" />, onSelect: () => setFilesContainer({ id: container.containerId, name }) } : null,
                      "separator",
                      { label: t("docker.start"), disabled: !manage || up, onSelect: () => setPendingAction({ action: "start", containerId: container.containerId }) },
                      { label: t("docker.restart"), disabled: !manage || !up, onSelect: () => setPendingAction({ action: "restart", containerId: container.containerId }) },
                      { label: t("docker.stop"), disabled: !manage || !up, onSelect: () => setPendingAction({ action: "stop", containerId: container.containerId }) },
                      { label: t("docker.delete"), destructive: true, disabled: !manage || up, onSelect: () => setPendingAction({ action: "remove", containerId: container.containerId }) },
                      "separator",
                      copyItem(localize("复制名称", "Copy name"), name),
                      copyItem(localize("复制容器 ID", "Copy container ID"), container.containerId),
                      copyItem(localize("复制镜像", "Copy image"), container.image),
                    ], name);
                  }}>
                    <TableCell className="whitespace-nowrap">
                      <div className="flex items-center gap-2 font-medium">
                        <Container className="h-4 w-4 shrink-0 text-primary" />
                        {container.name || container.containerId}
                      </div>
                    </TableCell>
                    <TableCell className="max-w-[16rem] truncate text-muted-foreground" title={container.image}>
                      {container.image}
                      {updateFor(container.image)?.update ? <Badge variant="warning" className="ml-1.5">{localize("有新版本", "Update")}</Badge> : null}
                    </TableCell>
                    <TableCell>
                      <Badge
                        variant={
                          container.status.toLowerCase().includes("up")
                            ? "success"
                            : "warning"
                        }
                      >
                        {statusLabel(container.status, t)}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {container.ports || "—"}
                    </TableCell>
                    <TableCell>
                      {(() => {
                        const stat = statFor(container);
                        if (!stat) return <span className="text-xs text-muted-foreground">—</span>;
                        return (
                          <div className="min-w-32 space-y-1 text-xs">
                            <div className="flex items-center gap-2"><span className="w-9 text-muted-foreground">CPU</span><div className="h-1.5 w-16 overflow-hidden rounded-full bg-muted"><div className={`h-full rounded-full ${stat.cpuPercent > 80 ? "bg-destructive" : "bg-primary"}`} style={{ width: `${Math.min(100, stat.cpuPercent)}%` }} /></div><span className="num">{stat.cpuPercent.toFixed(1)}%</span></div>
                            <div className="flex items-center gap-2" title={stat.memUsage}><span className="w-9 text-muted-foreground">{localize("内存", "Mem")}</span><div className="h-1.5 w-16 overflow-hidden rounded-full bg-muted"><div className={`h-full rounded-full ${stat.memPercent > 85 ? "bg-destructive" : "bg-primary"}`} style={{ width: `${Math.min(100, stat.memPercent)}%` }} /></div><span className="num">{stat.memUsage.split("/")[0].trim()}</span></div>
                          </div>
                        );
                      })()}
                    </TableCell>
                    <TableCell>
                      <div className="flex justify-end gap-1">
                        {updateFor(container.image)?.update && (
                          <Button variant="ghost" size="sm" disabled={acting} title={localize("拉取新镜像并用相同配置重建；旧容器保留为 {name}-before-update，新容器起不来会自动换回", "Pull the new image and recreate with the same settings; the old container is kept as {name}-before-update and comes back if the new one fails", { name: container.name })} onClick={async () => {
                            if (!(await confirm(localize("更新 {name}：拉取新镜像，停止并用相同配置重建容器（约停机几十秒）。旧容器会保留为 {name}-before-update。", "Update {name}: pull the new image, stop it and recreate it with the same settings (tens of seconds of downtime). The old container is kept as {name}-before-update.", { name: container.name }), { title: localize("更新容器？", "Update the container?"), confirmLabel: localize("更新", "Update") }))) return;
                            if (await runDockerAction("container_update", { containerId: container.containerId }, true)) setImageUpdates(null);
                          }}>
                            <ArrowUpCircle className="h-4 w-4" />
                          </Button>
                        )}
                        {container.status.toLowerCase().includes("up") && activeHostId && (
                          <Button variant="ghost" size="sm" title={localize("在终端中进入容器（docker exec）", "Open a shell in the container (docker exec)")} onClick={() => openTerminalWith(activeHostId, containerShellCommand(container.containerId), (container.name || container.containerId).replace(/^\//, "").slice(0, 20))}>
                            <SquareTerminal className="h-4 w-4" />
                            {localize("终端", "Shell")}
                          </Button>
                        )}
                        {dockerTools && container.status.toLowerCase().includes("up") && <Button variant="ghost" size="sm" title={localize("浏览容器内的文件", "Browse files in the container")} onClick={() => setFilesContainer({ id: container.containerId, name: (container.name || container.containerId).replace(/^\//, "") })}><ContainerFilesIcon className="h-4 w-4" /></Button>}
                        {dockerTools && canManageContainer(container) && <Button variant="ghost" size="sm" title={localize("资源限制与重启策略", "Limits and restart policy")} onClick={() => setLimitsContainer({ id: container.containerId, name: (container.name || container.containerId).replace(/^\//, "") })}><ContainerLimitsIcon className="h-4 w-4" /></Button>}
                        {dockerTools && canManageContainer(container) && <Button variant="ghost" size="sm" title={localize("连接或断开网络", "Join or leave networks")} onClick={() => setNetworkContainer({ id: container.containerId, name: (container.name || container.containerId).replace(/^\//, "") })}><ContainerNetworkIcon className="h-4 w-4" /></Button>}
                        <Button
                          variant="ghost"
                          size="sm"
                          onClick={() =>
                            setLogsContainer(container.containerId)
                          }
                        >
                          <FileText className="h-4 w-4" />
                          {t("common.logs")}
                        </Button>
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={!effectiveHostReady || acting}
                          onClick={() =>
                            void runDockerAction("inspect", {
                              containerId: container.containerId,
                            })
                          }
                        >
                          <ShieldCheck className="h-4 w-4" />
                          {t("docker.inspect")}
                        </Button>
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={!effectiveHostReady || acting || !canManageContainer(container) || container.status.toLowerCase().includes("up")}
                          onClick={() =>
                            setPendingAction({
                              action: "start",
                              containerId: container.containerId,
                            })
                          }
                        >
                          {t("docker.start")}
                        </Button>
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={!effectiveHostReady || acting || !canManageContainer(container) || !container.status.toLowerCase().includes("up")}
                          onClick={() =>
                            setPendingAction({
                              action: "restart",
                              containerId: container.containerId,
                            })
                          }
                        >
                          {t("docker.restart")}
                        </Button>
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={!effectiveHostReady || acting || !canManageContainer(container) || !container.status.toLowerCase().includes("up")}
                          onClick={() => setPendingAction({ action: "stop", containerId: container.containerId })}
                        >
                          {t("docker.stop")}
                        </Button>
                        <Button
                          variant="destructive"
                          size="sm"
                          disabled={!effectiveHostReady || acting || !canManageContainer(container) || container.status.toLowerCase().includes("up")}
                          title={container.status.toLowerCase().includes("up") ? localize("请先停止容器再删除", "Stop the container before deleting it") : undefined}
                          onClick={() =>
                            setPendingAction({
                              action: "remove",
                              containerId: container.containerId,
                            })
                          }
                        >
                          {t("docker.delete")}
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div>
              <CardTitle>{t("docker.images")}</CardTitle>
              <CardDescription>{t("docker.imageDescription")}</CardDescription>
            </div>
            <Button size="sm" variant="outline" disabled={!activeHostId || !effectiveHostReady || checkingUpdates} onClick={() => void checkImageUpdates()}>
              {checkingUpdates ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{localize("检查更新", "Check for updates")}
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          <DataTable
            id="docker-images"
            columns={[
              { key: "repository", header: t("docker.repository"), required: true, value: (image: DockerImageRow) => image.repository, cell: (image: DockerImageRow) => <span className="font-medium">{image.repository}{updateFor(`${image.repository}:${image.tag}`)?.update ? <Badge variant="warning" className="ml-1.5">{localize("有新版本", "Update")}</Badge> : null}</span> },
              { key: "tag", header: t("docker.tag"), width: 140, value: (image: DockerImageRow) => image.tag, cell: (image: DockerImageRow) => image.tag },
              { key: "id", header: t("docker.id"), width: 150, value: (image: DockerImageRow) => image.imageId, cell: (image: DockerImageRow) => <span className="font-mono text-xs text-muted-foreground">{image.imageId}</span> },
              { key: "size", header: t("docker.size"), width: 110, value: (image: DockerImageRow) => sizeBytes(image.size), csv: (image: DockerImageRow) => image.size, cell: (image: DockerImageRow) => <span className="text-muted-foreground">{image.size || "—"}</span> },
            ]}
            rows={snapshot.data?.images}
            rowKey={(image) => image.imageId + image.tag}
            loading={snapshot.loading}
            searchable
            exportName="docker-images"
            emptyTitle={localize("没有镜像", "No images")}
          />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("docker.imageMaintenance")}</CardTitle>
          <CardDescription>
            {t("docker.imageMaintenanceDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          <select
            aria-label={t("docker.selectImage")}
            value={selectedImage}
            onChange={(event) => setSelectedImage(event.target.value)}
            className="h-10 min-w-64 rounded-md border bg-background px-3 text-sm"
          >
            <option value="">{t("docker.selectImage")}</option>
            {snapshot.data?.images.map((image) => (
              <option key={image.imageId} value={image.imageId}>
                {image.repository}:{image.tag}
              </option>
            ))}
          </select>
          <Button
            variant="destructive"
            disabled={!effectiveHostReady || !canMutateAny || !selectedImage || acting}
            onClick={() =>
              setPendingAction({
                action: "image_remove",
                imageId: selectedImage,
              })
            }
          >
            {t("docker.deleteImage")}
          </Button>
        </CardContent>
      </Card>
      {dockerTools && activeHostId ? <DockerVolumesCard hostId={activeHostId} ready={effectiveHostReady && Boolean(host?.running)} confirm={confirm} /> : <Card>
        <CardHeader>
          <div className="flex items-center justify-between">
            <div>
              <CardTitle>{t("docker.volumes")}</CardTitle>
              <CardDescription>
                {t("docker.volumesDescription")}
              </CardDescription>
            </div>
            <Button
              variant="outline"
              onClick={() => void runDockerAction("volumes")}
              disabled={!effectiveHostReady || acting}
            >
              <RefreshCw className="h-4 w-4" />
              {t("common.refresh")}
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          <Output value={volumes} placeholder={t("docker.noVolumes")} />
        </CardContent>
      </Card>}
      <NetworkCard
        networks={networkItems || []}
        ready={effectiveHostReady}
        allowMutations={canMutateAny}
        acting={acting}
        onRefresh={networks.reload}
        onInspect={(id) =>
          void runDockerAction("network_inspect", { networkId: id })
        }
        onCreate={(name, driver) =>
          setPendingAction({
            action: "network_create",
            networkName: name,
            networkDriver: driver,
          })
        }
        onRemove={(id) =>
          setPendingAction({ action: "network_remove", networkId: id })
        }
      />
      {dockerTools && activeHostId && <DockerEventsCard hostId={activeHostId} ready={effectiveHostReady && Boolean(host?.running)} />}
      {dockerTools && activeHostId && <>
        <ContainerFilesDialog hostId={activeHostId} container={filesContainer} onClose={() => setFilesContainer(null)} />
        <ContainerLimitsDialog hostId={activeHostId} container={limitsContainer} onClose={() => setLimitsContainer(null)} />
        <ContainerNetworkDialog hostId={activeHostId} container={networkContainer} networks={(networkItems || []).map((item) => ({ id: String(item.id || item.ID || ""), name: String(item.name || item.Name || "") })).filter((item) => item.name)} onClose={() => setNetworkContainer(null)} />
        <DockerCleanupDialog hostId={activeHostId} open={cleanupOpen} onOpenChange={setCleanupOpen} onDone={() => snapshot.reload()} />
      </>}
      <Card>
        <CardHeader>
          <CardTitle>{t("docker.composeWorkspace")}</CardTitle>
          <CardDescription>
            {t("docker.composeDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-col gap-2 md:flex-row">
            <input
              value={composeFile}
              onChange={(event) => setComposeFile(event.target.value)}
              placeholder="/opt/server-panel/compose/app/compose.yml"
              className="h-10 flex-1 rounded-md border bg-background px-3 font-mono text-sm"
            />
            <Button
              variant="outline"
              disabled={!effectiveHostReady || !composeFile || acting}
              onClick={() => void runDockerAction("compose_validate")}
            >
              {t("docker.validateCompose")}
            </Button>
            <Button
              variant="outline"
              disabled={!effectiveHostReady || !composeFile || acting}
              onClick={() => void runDockerAction("compose_ps")}
            >
              {t("docker.composeStatus")}
            </Button>
            <Button
              disabled={!effectiveHostReady || !canMutateAny || !composeFile || acting}
              onClick={() => setPendingAction({ action: "compose_up" })}
            >
              {t("docker.composeUp")}
            </Button>
            <Button
              variant="destructive"
              disabled={!effectiveHostReady || !canMutateAny || !composeFile || acting}
              onClick={() => setPendingAction({ action: "compose_down" })}
            >
              {t("docker.composeDown")}
            </Button>
          </div>
        </CardContent>
      </Card>
      <Drawer open={Boolean(inspect)} onOpenChange={(open) => !open && setInspect("")}>
        <DrawerContent>
          <div className="flex items-start justify-between">
            <p className="text-lg font-semibold">{localize("容器详情", "Container details")}</p>
            <DrawerClose asChild>
              <Button variant="ghost" size="icon" aria-label={t("common.close")}>
                <X className="h-4 w-4" />
              </Button>
            </DrawerClose>
          </div>
          <pre className="mt-6 max-h-[75vh] overflow-auto rounded-lg border bg-muted/40 p-4 text-xs leading-6 text-foreground">{inspect}</pre>
        </DrawerContent>
      </Drawer>
      <Drawer
        open={Boolean(logsContainer)}
        onOpenChange={(open) => !open && setLogsContainer(null)}
      >
        <DrawerContent>
          <div className="flex items-start justify-between">
            <div>
              <p className="text-lg font-semibold">{t("docker.logsTitle")}</p>
              <p className="mt-1 text-sm text-muted-foreground">
                {t("docker.logsDescription", {
                  container: containerLabel(logsContainer || "") || "—",
                })}
              </p>
            </div>
            <DrawerClose asChild>
              <Button
                variant="ghost"
                size="icon"
                aria-label={t("common.close")}
              >
                <X className="h-4 w-4" />
              </Button>
            </DrawerClose>
          </div>
          <pre className="mt-6 max-h-[70vh] overflow-auto rounded-lg border bg-muted/40 p-4 text-xs leading-6 text-foreground">
            {logs.loading
              ? t("common.loading")
              : logs.error
                ? errorMessage(logs.error, t)
                : logs.data?.logs?.join("\n") || t("docker.noLogs")}
          </pre>
        </DrawerContent>
      </Drawer>
      <Drawer
        open={Boolean(networkDetail)}
        onOpenChange={(open) => !open && setNetworkDetail("")}
      >
        <DrawerContent>
          <div className="flex items-start justify-between">
            <div>
              <p className="text-lg font-semibold">{t("docker.networkDetails")}</p>
              <p className="mt-1 text-sm text-muted-foreground">
                {t("docker.networkDetailsDescription")}
              </p>
            </div>
            <DrawerClose asChild>
              <Button
                variant="ghost"
                size="icon"
                aria-label={t("common.close")}
              >
                <X className="h-4 w-4" />
              </Button>
            </DrawerClose>
          </div>
          <pre className="mt-6 max-h-[70vh] overflow-auto rounded-lg bg-muted/40 p-4 text-xs">
            {networkDetail}
          </pre>
        </DrawerContent>
      </Drawer>
      <Dialog
        open={Boolean(pendingAction)}
        onOpenChange={(open) => !open && setPendingAction(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>
              {containerActionText(pendingAction?.action, containerLabel(pendingAction?.containerId || "")) || t("docker.confirmDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingAction(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              disabled={acting}
              onClick={() =>
                pendingAction &&
                void runDockerAction(
                  pendingAction.action,
                  {
                    containerId: pendingAction.containerId,
					containerName: pendingAction.containerName,
					imageRef: pendingAction.imageRef,
					commandProfile: pendingAction.commandProfile,
					cpuMilli: pendingAction.cpuMilli,
					memoryMiB: pendingAction.memoryMiB,
                    command: pendingAction.command,
                    ports: pendingAction.ports,
                    dataTarget: pendingAction.dataTarget,
                    imageId: pendingAction.imageId,
                    networkId: pendingAction.networkId,
                    networkName: pendingAction.networkName,
                    networkDriver: pendingAction.networkDriver,
                  },
                  true,
                )
              }
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function Summary({
  icon: Icon,
  label,
  value,
}: {
  icon: typeof Box;
  label: string;
  value: string;
}) {
  return (
    <Card>
      <CardContent className="flex items-center gap-4 pt-5">
        <div className="rounded-lg bg-accent p-2.5 text-primary">
          <Icon className="h-5 w-5" />
        </div>
        <div className="min-w-0">
          <p className="text-sm text-muted-foreground">{label}</p>
          <p className="mt-1 truncate text-lg font-semibold">{value}</p>
        </div>
      </CardContent>
    </Card>
  );
}

function NetworkCard({
  networks,
  ready,
  allowMutations,
  acting,
  onRefresh,
  onInspect,
  onCreate,
  onRemove,
}: {
  networks: Array<Record<string, unknown>>;
  ready: boolean;
  allowMutations: boolean;
  acting: boolean;
  onRefresh: () => void;
  onInspect: (id: string) => void;
  onCreate: (name: string, driver: string) => void;
  onRemove: (id: string) => void;
}) {
  const { t } = useI18n();
  const [name, setName] = useState("");
  const [driver, setDriver] = useState("bridge");
  return (
    <Card>
      <CardHeader>
        <div className="flex items-center justify-between">
          <div>
            <CardTitle>{t("docker.networks")}</CardTitle>
            <CardDescription>
              {t("docker.networksDescription")}
            </CardDescription>
          </div>
          <Button
            variant="outline"
            onClick={onRefresh}
            disabled={!ready || acting}
          >
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex flex-wrap gap-2">
          <input
            value={name}
            onChange={(event) => setName(event.target.value)}
            placeholder={t("docker.networkName")}
            className="h-10 rounded-md border bg-background px-3 text-sm"
          />
          <select
            value={driver}
            onChange={(event) => setDriver(event.target.value)}
            className="h-10 rounded-md border bg-background px-3 text-sm"
          >
            <option>bridge</option>
            <option>overlay</option>
            <option>host</option>
            <option>none</option>
            <option>macvlan</option>
            <option>ipvlan</option>
          </select>
          <Button
            onClick={() => {
              onCreate(name, driver);
              setName("");
            }}
            disabled={!ready || !allowMutations || acting || !name}
          >
            {t("docker.createNetwork")}
          </Button>
        </div>
        {networks.length ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("docker.networkName")}</TableHead>
                <TableHead>{t("docker.driver")}</TableHead>
                <TableHead>{localize("范围", "Scope")}</TableHead>
                <TableHead>{t("docker.containers")}</TableHead>
                <TableHead className="text-right">{t("core.actions")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {networks.map((network, index) => {
                const id = String(network.networkId || network.id || "");
                const containers = Array.isArray(network.containers)
                  ? network.containers.length
                  : 0;
                return (
                  <TableRow key={`${id}-${index}`}>
                    <TableCell className="font-medium">
                      {String(network.name || "—")}
                    </TableCell>
                    <TableCell>{String(network.driver || "—")}</TableCell>
                    <TableCell>{String(network.scope || "—")}</TableCell>
                    <TableCell>{containers}</TableCell>
                    <TableCell className="text-right">
                      <div className="flex justify-end gap-2">
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => onInspect(id)}
                          disabled={!ready || acting}
                        >
                          {t("docker.inspect")}
                        </Button>
                        <Button
                          size="sm"
                          variant="destructive"
                          onClick={() => onRemove(id)}
                          disabled={!ready || !allowMutations || acting || !id}
                        >
                          {t("docker.delete")}
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        ) : (
          <p className="text-sm text-muted-foreground">
            {t("docker.noNetworks")}
          </p>
        )}
      </CardContent>
    </Card>
  );
}

function Output({
  value,
  placeholder,
}: {
  value: string;
  placeholder: string;
}) {
  return (
    <pre className="min-h-24 max-h-72 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-4 text-xs">
      {value || placeholder}
    </pre>
  );
}

type DockerImageRow = { imageId: string; repository: string; tag: string; size?: string };

// sizeBytes turns "1.2GB" or "300MB" into bytes so the size column sorts.
function sizeBytes(value?: string) {
  const match = /^([0-9.]+)\s*([kKMGT]?)i?B$/.exec(String(value || "").trim());
  if (!match) return 0;
  const power = { "": 0, k: 1, K: 1, M: 2, G: 3, T: 4 }[match[2] as "" | "k" | "K" | "M" | "G" | "T"];
  return Number(match[1]) * 1000 ** power;
}
