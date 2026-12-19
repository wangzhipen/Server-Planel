// Creating containers, checking image updates, networks and running Docker
// actions as tasks.
import { useEffect, useState } from "react";
import { v8Api, type V8DockerAction } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { dockerFailure } from "@/pages/docker-failures";
import type { CustomContainerSpec } from "@/pages/docker-custom-create";
import { localize } from "@/i18n";
import { imageNames, unanswered, useImageWatch } from "@/pages/docker/image-watch";
import { errorMessage } from "@/errors";
import { inspectText, requireSuccess } from "@/pages/docker/shared";
import type { useDockerState } from "@/pages/docker/use-docker-state";
import "@/i18n/pages/use-docker-actions";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-docker";

export function useDockerActions(ctx: ReturnType<typeof useDockerState>) {
  const { acceptanceCPU, acceptanceImage, acceptanceMemory, acceptanceName, actionLock, activeHostId, activeHostIdRef, activeTaskHostId, activeTaskId, composeFile, confirm, containerCommand, containerPorts, dataTarget, effectiveHostReady, localImages, setAcceptanceImage, setActing, setActiveTaskHostId, setActiveTaskId, setCreateError, setInspect, setNetworkDetail, setPendingAction, setTaskUnresolved, setVolumes, snapshot, t, taskUnresolved, toast } = ctx;
  async function createCustom(spec: CustomContainerSpec) {
    setCreateError("");
    const wanted = spec.imageRef.includes(":") || spec.imageRef.includes("@") ? spec.imageRef : `${spec.imageRef}:latest`;
    const present = localImages.some((image) => image === wanted || image.endsWith("/" + wanted) || image.replace(/^docker\.io\/(library\/)?/, "") === wanted);
    if (!present && !(await runDockerAction("image_pull", { imageRef: wanted }, true))) return false;
    return runDockerAction("create", { ...spec, imageRef: wanted, commandProfile: "custom" }, true);
  }
  // The policy lives in the restricted Docker broker: a host that cannot
  // take changes (no broker yet) has none to read, and the page already
  // says why containers cannot be created there.
  const containerPolicy = useV8Query(async signal => {
    const response = requireSuccess(await v8Api.dockerAction(activeHostId, {
      action: "project_policy_get", containerId: "", containerName: "", imageRef: "", commandProfile: "", cpuMilli: 0, memoryMiB: 0, imageId: "", volumeName: "", networkId: "", networkName: "", networkDriver: "", composeFile: "", tail: 0, confirm: false,
    }, { signal }), t("core.operationFailed"));
    const envelope = response.response as { docker?: { output?: string; success?: boolean } };
    if (!envelope?.docker?.success || !envelope.docker.output) throw new Error(translate("useDockerActions.theImageAndResource"));
    const policy = JSON.parse(envelope.docker.output) as { images: string[]; cpuMilli: number; memoryMiB: number; portMin: number; portMax: number };
    if (!Array.isArray(policy.images) || policy.images.some(image => typeof image !== "string") || !Number.isFinite(policy.cpuMilli) || !Number.isFinite(policy.memoryMiB)) throw new Error(translate("useDockerActions.theImageAndResource2"));
    return { hostId: activeHostId, policy };
  }, [activeHostId, effectiveHostReady, ctx.canMutateAny], { enabled: Boolean(activeHostId && effectiveHostReady && ctx.canMutateAny), passSignal: true });
  const createPolicy = containerPolicy.data?.hostId === activeHostId ? containerPolicy.data.policy : undefined;
  // Image updates: the registry's digest for each tag against the local one.
  const [imageUpdates, setImageUpdates] = useState<{ hostId: string; items: Record<string, { update: boolean; error?: string }> } | null>(null);
  const imageWatch = useImageWatch(activeHostId, effectiveHostReady);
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
      const missing = Object.values(items).filter((item) => unanswered(item.error)).length;
      if (missing && !count) toast(t("imageWatch.unchecked", { count: missing }), t("imageWatch.uncheckedHint"));
      else toast(count ? translate("useDockerActions.imagesHaveANewer", { n: count }) : translate("useDockerActions.allImagesAreUp"));
    } catch (error) {
      toast(translate("useDockerActions.checkFailed"), errorMessage(error, t));
    } finally {
      setCheckingUpdates(false);
    }
  }
  const updateFor = (image: string) => {
    const name = image.trim();
    const tagged = name.lastIndexOf(":") > name.lastIndexOf("/") ? name : `${name}:latest`;
    if (imageUpdates?.hostId === activeHostId) return imageUpdates.items[name] || imageUpdates.items[tagged];
    // From the daily check, as long as the tag is still the image it checked.
    const known = imageWatch.value?.enabled ? imageWatch.value.updates.find((item) => item.image === tagged) : undefined;
    const short = (id: string) => id.replace(/^sha256:/, "").slice(0, 12);
    return known && snapshot.data?.images.some((row) => imageNames(row).includes(tagged) && short(row.imageId) === short(known.id)) ? { update: true } : undefined;
  };
  useEffect(() => { setPendingAction(null); setCreateError(""); }, [activeHostId]);
  useEffect(() => {
    if (createPolicy && !createPolicy.images.includes(acceptanceImage)) setAcceptanceImage(createPolicy.images[0] || "");
  }, [createPolicy, acceptanceImage]);
  function prepareContainer() {
    try {
      const command = JSON.parse(containerCommand);
      if (!Array.isArray(command) || command.some(value => typeof value !== "string") || command.length > 32) throw new Error(translate("useDockerActions.theCommandMustBe"));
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
      if (result.status === "pending") { setCreateError(translate("useDockerActions.theOriginalTaskIs")); return; }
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
  return { createCustom, containerPolicy, createPolicy, imageUpdates, imageWatch, setImageUpdates, checkingUpdates, setCheckingUpdates, checkImageUpdates, updateFor, prepareContainer, networks, networkItems, runDockerAction, resumeTask, waitForDockerTask };
}
