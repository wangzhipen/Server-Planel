import { PageBarActions } from "@/components/page-bar-actions";
import { useConfirm } from "@/components/confirm-dialog";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, CheckCircle2, Download, HardDrive, Loader2, Play, Plus, RefreshCw, RotateCw, Server, Square, TerminalSquare, Trash2, X } from "lucide-react";
import { v8Api, v8VMLabConsoleURL } from "@/api/v8";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { loadTerminalPrefs, terminalFonts } from "@/lib/terminal-prefs";
import type { V8CredentialPublic, V8VMLabCreateRequest, V8VMLabImage, V8VMLabInstance, V8VMLabNetwork } from "@/api/generated/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { useToast } from "@/components/ui/toast";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { VMPowerRequests } from "@/lib/vm-power-request";
import { createRequestId } from "@/lib/request-id";
import { v8WebSocketURL } from "@/lib/network";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { isDesktop } from "@/lib/desktop";
import { DesktopVMLab } from "@/pages/vmlab-desktop";
import { RemoteComputers } from "@/pages/vmlab-remote";

type TaskRecord = { id: string; status: string; progress: number; sourceId?: string; name?: string; message?: string; errorMessage?: string };

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function taskRecord(value: unknown): TaskRecord | undefined {
  const item = record(value);
  if (typeof item.id !== "string" || typeof item.status !== "string") return undefined;
  const progress = Number(item.progress);
  return {
    id: item.id,
    status: item.status,
    progress: Number.isFinite(progress) ? Math.max(0, Math.min(100, progress)) : 0,
    sourceId: typeof item.sourceId === "string" ? item.sourceId : undefined,
    name: typeof item.name === "string" ? item.name : undefined,
    message: typeof item.message === "string" ? item.message : undefined,
    errorMessage: typeof item.errorMessage === "string" ? item.errorMessage : undefined,
  };
}

function requireSuccess<T extends { success?: boolean }>(response: T, message: string) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function formatBytes(bytes: number) {
  if (!Number.isFinite(bytes) || bytes <= 0) return "—";
  const gib = bytes / (1024 ** 3);
  return `${gib.toFixed(gib < 10 ? 1 : 0)} GiB`;
}

function ServerVMLab({ onNavigate }: { onNavigate: (path: string) => void }) {
  const [confirm, confirmDialog] = useConfirm();
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const { setSelectedHostId } = useAppStore();
  const [powerRequests] = useState(() => {
    try { return new VMPowerRequests(window.sessionStorage); }
    catch { return new VMPowerRequests(); }
  });
  const [, refreshPowerRequests] = useState(0);
  const [activeTask, setActiveTask] = useState<TaskRecord>();
  const [taskStages, setTaskStages] = useState<{ taskId: string; items: Array<{ sequence: number; name: string; status: string; message: string }> }>({ taskId: "", items: [] });
  const [busyImage, setBusyImage] = useState<string>();
  const [taskAction, setTaskAction] = useState<"cancel" | "retry">();
  const [taskError, setTaskError] = useState<string>();
  const [creating, setCreating] = useState(false);
  const [savingCredential, setSavingCredential] = useState(false);
  const [credentialForm, setCredentialForm] = useState({ username: "ubuntu", privateKey: "" });
  const [createForm, setCreateForm] = useState({ name: "vm-lab-1", imageId: "", vCpu: "2", memoryGiB: "2", systemDiskGiB: "20", networkId: "", ipv4: "", credentialId: "", username: "ubuntu" });
  const [dataDisks, setDataDisks] = useState<Array<{ sizeGiB: string; filesystem: "ext4" | "xfs"; mountPoint: string }>>([]);
  const [networkForm, setNetworkForm] = useState({ id: "lab-private", cidr: "10.254.0.0/24", gateway: "10.254.0.1", poolStart: "10.254.0.100", poolEnd: "10.254.0.220" });
  const [creatingNetwork, setCreatingNetwork] = useState(false);
  const [poweringInstance, setPoweringInstance] = useState<string>();
  const [reconcilingInstance, setReconcilingInstance] = useState<string>();
  const [deletingInstance, setDeletingInstance] = useState<string>();
  const [consoleInstance, setConsoleInstance] = useState<V8VMLabInstance>();
  const [consoleStatus, setConsoleStatus] = useState<"connecting" | "connected" | "closed" | "failed">("closed");
  const [consoleError, setConsoleError] = useState("");
  const consoleContainerRef = useRef<HTMLDivElement | null>(null);
  const consoleSocketRef = useRef<WebSocket | null>(null);
  const consoleTerminalRef = useRef<XTerm | null>(null);
  const session = useV8Query(
    "current-session",
    (signal) => v8Api.getCurrentSession({ signal }).then((response) => requireSuccess(response, t("vmlab.operationFailed"))),
    [],
    { cacheTtlMs: 15_000 },
  );
  const capacity = useV8Query(
    "vmlab-capacity",
    (signal) => v8Api.getVMLabCapacity({ signal }).then((response) => requireSuccess(response, t("vmlab.capacityUnavailable"))),
    [],
    { cacheTtlMs: 5_000, retry: 0 },
  );
  // A panel without KVM answers "off" once; the other lists are not asked for.
  const labOff = Boolean(capacity.error && /is off on this server/i.test(String(capacity.error.message)));
  const labReady = Boolean(capacity.data || (capacity.error && !labOff));
  const networks = useV8Query(
    "vmlab-networks",
    (signal) => v8Api.listVMLabNetworks({ signal }).then((response) => requireSuccess(response, t("vmlab.operationFailed"))),
    [],
    { cacheTtlMs: 5_000, enabled: labReady },
  );
  const credentials = useV8Query(
    "vmlab-credentials",
    (signal) => v8Api.listCredentials({ signal }).then((response) => requireSuccess(response, t("vmlab.operationFailed"))),
    [],
    { cacheTtlMs: 10_000, enabled: labReady },
  );
  const images = useV8Query(
    "vmlab-images",
    (signal) => v8Api.listVMLabImages({ signal }).then((response) => requireSuccess(response, t("vmlab.operationFailed"))),
    [],
    { cacheTtlMs: 5_000, enabled: labReady },
  );
  const instances = useV8Query(
    "vmlab-instances",
    (signal) => v8Api.listVMLabInstances({ signal }).then((response) => requireSuccess(response, t("vmlab.operationFailed"))),
    [],
    { cacheTtlMs: 3_000, retry: 0, enabled: labReady },
  );

  const actorId = String(record(session.data?.user).id || "");
  useEffect(() => {
    if (activeTask && actorId) {
      powerRequests.settled(actorId, activeTask);
      refreshPowerRequests((value) => value + 1);
    }
  }, [activeTask, actorId, powerRequests]);

  useEffect(() => {
    const taskID = activeTask?.id;
    if (!taskID || ["success", "failed", "cancelled", "interrupted"].includes(activeTask.status)) return;
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const controller = new AbortController();
    const poll = async () => {
      try {
        const response = requireSuccess(await v8Api.getTask(taskID, { signal: controller.signal }), t("vmlab.operationFailed"));
        const next = taskRecord(response.task);
        if (live && next) {
          setActiveTask(next);
          setTaskStages({ taskId: next.id, items: Array.isArray(response.stages) ? response.stages.map((value: unknown) => {
            const stage = record(value);
            return { sequence: Number(stage.sequence), name: String(stage.name || ""), status: String(stage.status || ""), message: String(stage.message || "") };
          }).filter((stage) => Number.isFinite(stage.sequence) && stage.name).sort((a, b) => a.sequence - b.sequence) : [] });
          if (["success", "failed", "cancelled", "interrupted"].includes(next.status)) {
            images.reload();
            instances.reload();
            capacity.reload();
            networks.reload();
            return;
          }
        }
      } catch (error) {
        if (live && !controller.signal.aborted) setTaskError(errorMessage(error, t));
      }
      if (live) timer = setTimeout(poll, 1_500);
    };
    timer = setTimeout(poll, 700);
    return () => {
      live = false;
      controller.abort();
      if (timer) clearTimeout(timer);
    };
  }, [activeTask?.id, activeTask?.status, images.reload, instances.reload, capacity.reload, networks.reload, t]);

  useEffect(() => {
    const container = consoleContainerRef.current;
    const instance = consoleInstance;
    if (!container || !instance) return;
    let disposed = false;
    const terminal = new XTerm({
      cursorBlink: true,
      convertEol: true,
      scrollback: 3000,
      fontFamily: terminalFonts[loadTerminalPrefs().font]?.family || terminalFonts.default.family,
      fontSize: 13,
      theme: { background: "#020617", foreground: "#e2e8f0", cursor: "#93c5fd" },
    });
    terminal.open(container);
    consoleTerminalRef.current = terminal;
    terminal.writeln(`\x1b[90m${t("vmlab.serialConsoleNote")}\x1b[0m`);
    const socket = new WebSocket(v8WebSocketURL(v8VMLabConsoleURL(instance.id)));
    socket.binaryType = "arraybuffer";
    consoleSocketRef.current = socket;
    setConsoleStatus("connecting");
    setConsoleError("");
    socket.onopen = () => {
      if (disposed || consoleSocketRef.current !== socket) return;
      setConsoleStatus("connected");
    };
    socket.onmessage = (event) => {
      if (disposed || consoleSocketRef.current !== socket) return;
      if (event.data instanceof ArrayBuffer) terminal.write(new Uint8Array(event.data));
      else if (event.data instanceof Blob) void event.data.arrayBuffer().then((data) => {
        if (!disposed && consoleSocketRef.current === socket) terminal.write(new Uint8Array(data));
      });
      else terminal.write(String(event.data));
    };
    socket.onerror = () => {
      if (disposed || consoleSocketRef.current !== socket) return;
      setConsoleStatus("failed");
      setConsoleError(t("vmlab.consoleFailed"));
    };
    socket.onclose = () => {
      if (disposed || consoleSocketRef.current !== socket) return;
      setConsoleStatus((current) => current === "failed" ? current : "closed");
      consoleSocketRef.current = null;
    };
    const input = terminal.onData((data) => {
      if (socket.readyState === WebSocket.OPEN) socket.send(data);
    });
    void import("@xterm/addon-fit").then(({ FitAddon }) => {
      if (disposed) return;
      const fit = new FitAddon();
      terminal.loadAddon(fit);
      fit.fit();
    });
    return () => {
      disposed = true;
      input.dispose();
      socket.close();
      if (consoleSocketRef.current === socket) consoleSocketRef.current = null;
      terminal.dispose();
      if (consoleTerminalRef.current === terminal) consoleTerminalRef.current = null;
    };
  }, [consoleInstance, t]);

  const download = async (image: V8VMLabImage) => {
    if (busyImage) return;
    setBusyImage(image.id);
    setTaskError(undefined);
    try {
      const response = requireSuccess(await v8Api.downloadVMLabImage(image.id), t("vmlab.operationFailed"));
      const task = taskRecord(response.task);
      if (!task) throw new Error(t("vmlab.operationFailed"));
      setActiveTask(task);
      toast(t("vmlab.downloading"), `${t("vmlab.task")}: ${task.id}`);
    } catch (error) {
      setTaskError(errorMessage(error, t));
    } finally {
      setBusyImage(undefined);
    }
  };

  const cancelTask = async () => {
    if (!activeTask || taskAction) return;
    setTaskAction("cancel");
    setTaskError(undefined);
    try {
      const response = requireSuccess(await v8Api.cancelTask(activeTask.id), t("vmlab.operationFailed"));
      const next = taskRecord(response.task);
      if (next) setActiveTask(next);
    } catch (error) {
      setTaskError(errorMessage(error, t));
    } finally {
      setTaskAction(undefined);
    }
  };

  const retryTask = async () => {
    if (!activeTask || taskAction) return;
    setTaskAction("retry");
    setTaskError(undefined);
    try {
      const response = requireSuccess(await v8Api.retryTask(activeTask.id), t("vmlab.operationFailed"));
      const next = taskRecord(response.task);
      if (!next) throw new Error(t("vmlab.operationFailed"));
      setActiveTask(next);
    } catch (error) {
      setTaskError(errorMessage(error, t));
    } finally {
      setTaskAction(undefined);
    }
  };

  const createInstance = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (creating) return;
    const selectedImage = imageItems.find((image) => image.id === createForm.imageId);
    if (!selectedImage?.imported || !capacity.data?.executorReady || !canCreateVM) {
      setTaskError(t("vmlab.createUnavailable"));
      return;
    }
    setCreating(true);
    setTaskError(undefined);
    try {
      const payload: V8VMLabCreateRequest = {
        idempotencyKey: createRequestId(),
        name: createForm.name.trim(),
        imageId: selectedImage.id,
        vCpu: Number(createForm.vCpu),
        memoryBytes: Number(createForm.memoryGiB) * 1024 ** 3,
        systemDiskBytes: Number(createForm.systemDiskGiB) * 1024 ** 3,
        dataDisks: dataDisks.map((disk) => ({ sizeBytes: Number(disk.sizeGiB) * 1024 ** 3, filesystem: disk.filesystem, mountPoint: disk.mountPoint.trim() })),
        networkId: createForm.networkId,
        ipv4: createForm.ipv4.trim(),
        credentialId: createForm.credentialId,
        username: createForm.username.trim(),
        installAgent: false,
        agentAutostart: false,
        desktop: false,
      };
      const response = requireSuccess(await v8Api.createVMLabInstance(payload), t("vmlab.operationFailed"));
      const nextTask = taskRecord(response.task);
      if (!nextTask) throw new Error(t("vmlab.operationFailed"));
      setActiveTask(nextTask);
      instances.reload();
      capacity.reload();
      toast(t("vmlab.createSubmitted"), `${t("vmlab.task")}: ${nextTask.id}`);
    } catch (error) {
      setTaskError(errorMessage(error, t));
    } finally {
      setCreating(false);
    }
  };

  const createOwnedCredential = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (savingCredential || !canCreateVM) return;
    setSavingCredential(true);
    setTaskError(undefined);
    try {
      const result = requireSuccess(await v8Api.createCredential({ username: credentialForm.username.trim(), privateKey: credentialForm.privateKey }), t("vmlab.operationFailed"));
      const credential = result.credential;
      if (!credential?.id || !credential.hasPrivateKey) throw new Error(t("vmlab.credentialSaveFailed"));
      setCredentialForm((current) => ({ ...current, privateKey: "" }));
      setCreateForm((current) => ({ ...current, credentialId: credential.id, username: credentialForm.username.trim() }));
      await credentials.reload();
      toast(t("vmlab.credentialSaved"), credential.displayName);
    } catch (error) {
      setTaskError(errorMessage(error, t));
    } finally {
      setSavingCredential(false);
    }
  };

  const createNetwork = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (creatingNetwork || !isAdmin) return;
    setCreatingNetwork(true);
    setTaskError(undefined);
    try {
      const response = requireSuccess(await v8Api.createVMLabNetwork({ ...networkForm }), t("vmlab.operationFailed"));
      if (!response.network?.id) throw new Error(t("vmlab.operationFailed"));
      await networks.reload();
      setCreateForm((current) => ({ ...current, networkId: response.network.id }));
      toast(t("vmlab.networkCreated"), response.network.cidr);
    } catch (error) {
      setTaskError(errorMessage(error, t));
    } finally {
      setCreatingNetwork(false);
    }
  };

  const powerInstance = async (item: V8VMLabInstance, operation: "start" | "stop" | "restart") => {
    if (poweringInstance) return;
    setPoweringInstance(item.id);
    setTaskError(undefined);
    try {
      if (!actorId) throw new Error(t("vmlab.operationFailed"));
      const payload = { idempotencyKey: powerRequests.begin(actorId, item.id, operation, createRequestId) };
      const response = requireSuccess(
        operation === "start"
          ? await v8Api.startVMLabInstance(item.id, payload)
          : operation === "restart" ? await v8Api.restartVMLabInstance(item.id, payload) : await v8Api.stopVMLabInstance(item.id, payload),
        t("vmlab.operationFailed"),
      );
      const next = taskRecord(response.task);
      if (!next) throw new Error(t("vmlab.operationFailed"));
      powerRequests.accepted(actorId, item.id, next.id);
      setActiveTask(next);
      instances.reload();
      capacity.reload();
      toast(operation === "start" ? t("vmlab.startSubmitted") : operation === "restart" ? t("vmlab.restartSubmitted") : t("vmlab.stopSubmitted"), `${t("vmlab.task")}: ${next.id}`);
    } catch (error) {
      setTaskError(error instanceof Error && error.message === "POWER_RESULT_PENDING" ? t("vmlab.powerResultPending") : errorMessage(error, t));
    } finally {
      setPoweringInstance(undefined);
    }
  };

  const reconcileInstance = async (item: V8VMLabInstance) => {
    if (reconcilingInstance) return;
    setReconcilingInstance(item.id);
    setTaskError(undefined);
    try {
      const response = requireSuccess(await v8Api.reconcileVMLabInstance(item.id), t("vmlab.operationFailed"));
      if (!response.instance?.id) throw new Error(t("vmlab.operationFailed"));
      await Promise.all([instances.reload(), capacity.reload()]);
      toast(t("vmlab.reconciled"), `${response.instance.name}: ${response.instance.state}`);
    } catch (error) {
      setTaskError(errorMessage(error, t));
    } finally {
      setReconcilingInstance(undefined);
    }
  };

  const deleteInstance = async (item: V8VMLabInstance, mode: "keep-disks" | "purge") => {
    if (deletingInstance) return;
    const confirmation = mode === "purge" ? t("vmlab.confirmPurge", { name: item.name }) : t("vmlab.confirmKeepDisks", { name: item.name });
    if (!(await confirm(confirmation, { destructive: true }))) return;
    setDeletingInstance(item.id);
    setTaskError(undefined);
    try {
      const response = requireSuccess(await v8Api.deleteVMLabInstance(item.id, {
        mode,
        confirm: true,
        idempotencyKey: createRequestId(),
      }), t("vmlab.operationFailed"));
      const next = taskRecord(response.task);
      if (!next) throw new Error(t("vmlab.operationFailed"));
      setActiveTask(next);
      await Promise.all([instances.reload(), capacity.reload()]);
      toast(mode === "purge" ? t("vmlab.purgeSubmitted") : t("vmlab.keepDisksSubmitted"), `${t("vmlab.task")}: ${next.id}`);
    } catch (error) {
      setTaskError(errorMessage(error, t));
    } finally {
      setDeletingInstance(undefined);
    }
  };

  const manageWorkspaceHost = async (item: V8VMLabInstance, action: "remove" | "restore") => {
    if (deletingInstance) return;
    const confirmation = action === "remove" ? t("vmlab.confirmRemoveHost", { name: item.name }) : t("vmlab.confirmRestoreHost", { name: item.name });
    if (!(await confirm(confirmation))) return;
    setDeletingInstance(item.id);
    setTaskError(undefined);
    try {
      const response = requireSuccess(await v8Api.manageVMLabWorkspaceHost(item.id, { action, confirm: true }), t("vmlab.operationFailed"));
      if (!response.instance?.id) throw new Error(t("vmlab.operationFailed"));
      await Promise.all([instances.reload(), capacity.reload()]);
      toast(action === "remove" ? t("vmlab.hostRemoved") : t("vmlab.hostRestored"), response.instance.name);
    } catch (error) {
      setTaskError(errorMessage(error, t));
    } finally {
      setDeletingInstance(undefined);
    }
  };

  const imageItems: V8VMLabImage[] = images.data?.images || [];
  const vmItems: V8VMLabInstance[] = instances.data?.instances || [];
  const networkItems: V8VMLabNetwork[] = networks.data?.networks || [];
  const credentialItems: V8CredentialPublic[] = credentials.data?.credentials || [];
  const isAdmin = String(record(session.data?.user).role || "") === "admin";
  const canCreateVM = isAdmin || String(record(session.data?.user).role || "") === "member";
  const usableImages = imageItems.filter((image) => image.imported);
  const usableNetworks = networkItems.filter((network) => network.state !== "disabled");
  const usableCredentials = credentialItems.filter((credential) => credential.configured && credential.hasPrivateKey);
  const isCreateTask = Boolean(activeTask?.sourceId?.startsWith("create:"));
  const isPowerTask = Boolean(activeTask?.sourceId?.startsWith("power:"));
  const isDeleteTask = Boolean(activeTask?.sourceId?.startsWith("delete:"));
  const isImageDownloadTask = Boolean(activeTask?.sourceId?.startsWith("image-download:"));
  // A server without KVM or the VM executor cannot run the lab at all; say so
  // once instead of repeating the same failure in every section.
  const labUnavailable = labOff || Boolean(capacity.error && instances.error && /unavailable/i.test(String(capacity.error.message)));

  if (labUnavailable) {
    return (
      <div className="space-y-5">
        <header className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <p className="text-2xl font-semibold tracking-tight">{t("vmlab.title")}</p>
            <p className="mt-1 text-sm text-muted-foreground">{t("vmlab.description")}</p>
          </div>
          <PageBarActions>
            <Button variant="outline" size="sm" onClick={() => { images.reload(); instances.reload(); capacity.reload(); networks.reload(); }}>
              <RefreshCw className="h-4 w-4" />{t("vmlab.refresh")}
            </Button>
          </PageBarActions>
        </header>
        <Card>
          <CardContent className="flex items-start gap-3 p-5">
            <AlertTriangle className="mt-0.5 h-5 w-5 shrink-0 text-amber-500" />
            <div className="space-y-1 text-sm">
              <p className="font-medium">{tx("此服务器未启用虚拟机实验室", "The VM lab is not available on this server")}</p>
              <p className="text-muted-foreground">{tx("虚拟机实验室需要面板所在服务器支持 KVM 硬件虚拟化（/dev/kvm），并运行 VM 执行器服务。多数云服务器不开放嵌套虚拟化，可在物理机或支持嵌套虚拟化的实例上部署面板后使用。", "The VM lab needs KVM hardware virtualization (/dev/kvm) and the VM executor service on the panel server. Most cloud servers do not expose nested virtualization; use a physical host or an instance that supports it.")}</p>
            </div>
          </CardContent>
        </Card>
      </div>
    );
  }

  return (
    <div className="space-y-5">
      {confirmDialog}
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <p className="text-2xl font-semibold tracking-tight">{t("vmlab.title")}</p>
          <p className="mt-1 text-sm text-muted-foreground">{t("vmlab.description")}</p>
        </div>
        <PageBarActions>
          <Button variant="outline" size="sm" onClick={() => { images.reload(); instances.reload(); capacity.reload(); networks.reload(); credentials.reload(); }}>
            <RefreshCw className="h-4 w-4" />{t("vmlab.refresh")}
          </Button>
        </PageBarActions>
      </header>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Plus className="h-4 w-4" />{t("vmlab.createTitle")}</CardTitle>
          <CardDescription>{t("vmlab.createDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {!canCreateVM && <p className="rounded-md border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900">{t("vmlab.createPermissionRequired")}</p>}
          {networks.error && <p role="alert" className="text-sm text-destructive">{errorMessage(networks.error, t)}</p>}
          {credentials.error && <p role="alert" className="text-sm text-destructive">{errorMessage(credentials.error, t)}</p>}
          <form onSubmit={(event) => void createInstance(event)} className="grid gap-3 md:grid-cols-2 xl:grid-cols-4">
            <label className="space-y-1 text-sm"><span>{t("vmlab.vmName")}</span><input required pattern="[a-z][a-z0-9-]{1,39}" maxLength={40} value={createForm.name} onChange={(event) => setCreateForm((current) => ({ ...current, name: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3" /></label>
            <label className="space-y-1 text-sm"><span>{t("vmlab.image")}</span><select required value={createForm.imageId} onChange={(event) => setCreateForm((current) => ({ ...current, imageId: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3"><option value="">{t("vmlab.selectImportedImage")}</option>{usableImages.map((image) => <option key={image.id} value={image.id}>{image.distribution} · {image.version}</option>)}</select></label>
            <label className="space-y-1 text-sm"><span>{t("vmlab.network")}</span><select required value={createForm.networkId} onChange={(event) => setCreateForm((current) => ({ ...current, networkId: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3"><option value="">{t("vmlab.selectNetwork")}</option>{usableNetworks.map((network) => <option key={network.id} value={network.id}>{network.id} · {network.cidr} · {network.state}</option>)}</select></label>
            <label className="space-y-1 text-sm"><span>{t("vmlab.addressOptional")}</span><input value={createForm.ipv4} onChange={(event) => setCreateForm((current) => ({ ...current, ipv4: event.target.value }))} placeholder={t("vmlab.addressAutoPlaceholder")} className="h-9 w-full rounded-md border bg-background px-3" /></label>
            <label className="space-y-1 text-sm"><span>{t("vmlab.vcpu")}</span><input required type="number" min={1} max={64} value={createForm.vCpu} onChange={(event) => setCreateForm((current) => ({ ...current, vCpu: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3" /></label>
            <label className="space-y-1 text-sm"><span>{t("vmlab.memoryGiB")}</span><input required type="number" min={1} step={1} value={createForm.memoryGiB} onChange={(event) => setCreateForm((current) => ({ ...current, memoryGiB: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3" /></label>
            <label className="space-y-1 text-sm"><span>{t("vmlab.systemDiskGiB")}</span><input required type="number" min={4} step={1} value={createForm.systemDiskGiB} onChange={(event) => setCreateForm((current) => ({ ...current, systemDiskGiB: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3" /></label>
            <label className="space-y-1 text-sm"><span>{t("vmlab.loginUsername")}</span><input required pattern="[A-Za-z_][A-Za-z0-9_-]{0,31}" maxLength={32} value={createForm.username} onChange={(event) => setCreateForm((current) => ({ ...current, username: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3" /></label>
            <label className="space-y-1 text-sm md:col-span-2"><span>{t("vmlab.sshKeyCredential")}</span><select required value={createForm.credentialId} onChange={(event) => setCreateForm((current) => ({ ...current, credentialId: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3"><option value="">{t("vmlab.selectCredential")}</option>{usableCredentials.map((credential) => <option key={credential.id} value={credential.id}>{credential.displayName}</option>)}</select></label>
            <div className="space-y-2 md:col-span-2 xl:col-span-4">
              <div className="flex flex-wrap items-center justify-between gap-2"><span className="text-sm font-medium">{t("vmlab.dataDisks")}</span><Button type="button" size="sm" variant="outline" onClick={() => setDataDisks((current) => current.length >= 8 ? current : [...current, { sizeGiB: "10", filesystem: "ext4", mountPoint: `/srv/data${current.length ? current.length + 1 : ""}` }])} disabled={dataDisks.length >= 8}><Plus className="h-4 w-4" />{t("vmlab.addDataDisk")}</Button></div>
              {dataDisks.map((disk, index) => <div key={index} className="grid gap-2 rounded-md border p-3 sm:grid-cols-[1fr_1fr_1fr_auto]">
                <label className="space-y-1 text-xs"><span>{t("vmlab.diskSizeGiB")}</span><input required type="number" min={1} max={16384} value={disk.sizeGiB} onChange={(event) => setDataDisks((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, sizeGiB: event.target.value } : item))} className="h-9 w-full rounded-md border bg-background px-3 text-sm" /></label>
                <label className="space-y-1 text-xs"><span>{t("vmlab.filesystem")}</span><select value={disk.filesystem} onChange={(event) => setDataDisks((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, filesystem: event.target.value as "ext4" | "xfs" } : item))} className="h-9 w-full rounded-md border bg-background px-3 text-sm"><option value="ext4">ext4</option><option value="xfs">XFS</option></select></label>
                <label className="space-y-1 text-xs"><span>{t("vmlab.mountPoint")}</span><input required pattern="/(srv|mnt)/[A-Za-z0-9._/-]+" value={disk.mountPoint} onChange={(event) => setDataDisks((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, mountPoint: event.target.value } : item))} className="h-9 w-full rounded-md border bg-background px-3 text-sm" /></label>
                <div className="flex items-end"><Button type="button" size="sm" variant="ghost" onClick={() => setDataDisks((current) => current.filter((_, itemIndex) => itemIndex !== index))}><X className="h-4 w-4" />{t("vmlab.removeDataDisk")}</Button></div>
              </div>)}
              <p className="text-xs text-muted-foreground">{t("vmlab.dataDiskNote")}</p>
            </div>
            <div className="flex items-end md:col-span-2 xl:col-span-2"><Button type="submit" disabled={!canCreateVM || creating || !capacity.data?.executorReady || usableImages.length === 0 || usableNetworks.length === 0 || usableCredentials.length === 0}>{creating ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{creating ? t("vmlab.submitting") : t("vmlab.create")}</Button></div>
          </form>
          {!usableCredentials.length && <p className="text-xs text-muted-foreground">{t("vmlab.sshKeyRequired")}</p>}
          {canCreateVM && <details className="rounded-md border px-3 py-2">
            <summary className="cursor-pointer text-sm font-medium">{t("vmlab.addOwnCredential")}</summary>
            <form onSubmit={(event) => void createOwnedCredential(event)} className="mt-3 grid gap-3 md:grid-cols-2">
              <label className="space-y-1 text-sm"><span>{t("vmlab.loginUsername")}</span><input required pattern="[A-Za-z_][A-Za-z0-9_-]{0,31}" maxLength={32} value={credentialForm.username} onChange={(event) => setCredentialForm((current) => ({ ...current, username: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3" /></label>
              <label className="space-y-1 text-sm md:col-span-2"><span>{t("vmlab.privateKey")}</span><textarea required rows={5} autoComplete="off" spellCheck={false} value={credentialForm.privateKey} onChange={(event) => setCredentialForm((current) => ({ ...current, privateKey: event.target.value }))} className="w-full rounded-md border bg-background px-3 py-2 font-mono text-xs" /></label>
              <p className="text-xs text-muted-foreground md:col-span-2">{t("vmlab.credentialOwnershipNote")}</p>
              <div><Button type="submit" disabled={savingCredential || !credentialForm.privateKey.trim()}>{savingCredential ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{savingCredential ? t("vmlab.submitting") : t("vmlab.saveCredential")}</Button></div>
            </form>
          </details>}
          {isAdmin && <details className="rounded-md border px-3 py-2">
            <summary className="cursor-pointer text-sm font-medium">{t("vmlab.networkSettings")}</summary>
            <form onSubmit={(event) => void createNetwork(event)} className="mt-3 grid gap-3 md:grid-cols-2 xl:grid-cols-5">
              {(["id", "cidr", "gateway", "poolStart", "poolEnd"] as const).map((field) => <label key={field} className="space-y-1 text-sm"><span>{t(`vmlab.networkField.${field}`)}</span><input required value={networkForm[field]} onChange={(event) => setNetworkForm((current) => ({ ...current, [field]: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3" /></label>)}
              <div className="flex items-end"><Button type="submit" variant="outline" disabled={creatingNetwork}>{creatingNetwork ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("vmlab.addNetwork")}</Button></div>
            </form>
            <p className="mt-2 text-xs text-muted-foreground">{t("vmlab.networkSafetyNote")}</p>
          </details>}
          {taskError && <p role="alert" className="text-sm text-destructive">{taskError}</p>}
        </CardContent>
      </Card>

      <div className="grid gap-4 xl:grid-cols-[minmax(0,1.35fr)_minmax(280px,0.65fr)]">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2"><Download className="h-4 w-4" />{t("vmlab.imageCatalog")}</CardTitle>
            <CardDescription>{t("vmlab.imageCatalogDescription")}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            {images.error && <p role="alert" className="text-sm text-destructive">{errorMessage(images.error, t)}</p>}
            {images.loading && imageItems.length === 0 && <p className="text-sm text-muted-foreground">{t("core.loading")}</p>}
            {imageItems.map((image) => (
              <article key={image.id} className="rounded-lg border p-4">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <h2 className="font-medium">{image.distribution} · {image.version}</h2>
                      <Badge variant={image.imported ? "success" : image.verified ? "secondary" : "secondary"}>{image.imported ? t("vmlab.imported") : image.verified ? t("vmlab.verifiedAwaitingImport") : t("vmlab.notCached")}</Badge>
                    </div>
                    <p className="mt-1 text-xs text-muted-foreground">{image.architecture} · {image.format} · {t("vmlab.minimumDisk")}: {image.minimumDiskGb} GiB</p>
                  </div>
                  <Button size="sm" onClick={() => void download(image)} disabled={Boolean(busyImage) || image.imported}>
                    {busyImage === image.id ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}
                    {image.imported ? t("vmlab.imported") : image.verified ? t("vmlab.import") : t("vmlab.download")}
                  </Button>
                </div>
                <dl className="mt-4 grid gap-2 text-xs sm:grid-cols-2">
                  <div className="min-w-0"><dt className="text-muted-foreground">{t("vmlab.source")}</dt><dd className="truncate"><a className="text-primary underline" href={image.sourceUrl} target="_blank" rel="noreferrer">{image.sourceUrl}</a></dd></div>
                  <div className="min-w-0"><dt className="text-muted-foreground">{t("vmlab.checksum")}</dt><dd className="break-all font-mono">{image.sha256}</dd></div>
                </dl>
              </article>
            ))}
            {!images.loading && !images.error && imageItems.length === 0 && <p className="text-sm text-muted-foreground">{t("vmlab.imageCatalogDescription")}</p>}
          </CardContent>
        </Card>

        <div className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2"><HardDrive className="h-4 w-4" />{t("vmlab.capacityTitle")}</CardTitle>
            </CardHeader>
            <CardContent>
              {capacity.data ? <div className="grid grid-cols-2 gap-3 text-sm">
                <div><p className="text-muted-foreground">CPU</p><p className="font-medium">{capacity.data.capacity.cpuCommitted} / {capacity.data.capacity.cpuTotal - capacity.data.capacity.cpuHostReserve}</p></div>
                <div><p className="text-muted-foreground">RAM</p><p className="font-medium">{formatBytes(capacity.data.capacity.memoryCommittedBytes)} / {formatBytes(capacity.data.capacity.memoryTotalBytes - capacity.data.capacity.memoryHostReserveBytes)}</p></div>
                <div className="col-span-2"><p className="text-muted-foreground">Disk commitments</p><p className="font-medium">{formatBytes(capacity.data.capacity.diskCommittedBytes)} / {formatBytes(capacity.data.capacity.diskTotalBytes - capacity.data.capacity.diskHostReserveBytes)}</p></div>
              </div> : <p className="flex gap-2 text-sm text-amber-700"><AlertTriangle className="h-4 w-4 shrink-0" />{t("vmlab.capacityUnavailable")}</p>}
              {capacity.data && !capacity.data.executorReady && <p className="mt-3 flex gap-2 text-xs text-muted-foreground"><AlertTriangle className="h-4 w-4 shrink-0" />{capacity.data.executorReason || t("vmlab.executorUnavailable")}</p>}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2"><Server className="h-4 w-4" />{t("vmlab.instances")}</CardTitle>
              <CardDescription>{t("vmlab.instancesDescription")}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-2">
              {instances.error && <p role="alert" className="text-sm text-destructive">{errorMessage(instances.error, t)}</p>}
              {vmItems.map((item) => <div key={item.id} className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm"><div className="min-w-0"><span className="block truncate">{item.name}</span><span className="text-xs text-muted-foreground">{item.ipv4 || "—"}{item.reason ? ` · ${item.reason}` : ""}</span></div><div className="flex flex-wrap items-center gap-2">{actorId && powerRequests.recovery(actorId, item.id) && <Button size="sm" variant="outline" onClick={() => void powerInstance(item, powerRequests.recovery(actorId, item.id)!.operation)} disabled={Boolean(poweringInstance)}><RefreshCw className="h-4 w-4" />{t("vmlab.resumePower")}</Button>}<Badge variant={item.state === "ready" ? "success" : item.state === "orphaned" ? "danger" : "secondary"}>{item.state === "retained" ? t("vmlab.retainedState") : item.state}</Badge>{(item.state === "ready" || item.state === "running" || item.state === "orphaned") && <Button size="sm" variant="outline" onClick={() => { setConsoleError(""); setConsoleInstance(item); }}><TerminalSquare className="h-4 w-4" />{t("vmlab.openConsole")}</Button>}{item.state === "orphaned" && item.reconcileAvailable && <Button size="sm" variant="outline" onClick={() => void reconcileInstance(item)} disabled={Boolean(reconcilingInstance)}><RefreshCw className="h-4 w-4" />{reconcilingInstance === item.id ? t("vmlab.reconciling") : t("vmlab.reconcile")}</Button>}{item.state === "stopped" && <Button size="sm" variant="outline" onClick={() => void powerInstance(item, "start")} disabled={Boolean(poweringInstance)}><Play className="h-4 w-4" />{poweringInstance === item.id ? t("vmlab.powerSubmitting") : t("vmlab.start")}</Button>}{(item.state === "ready" || item.state === "running") && <Button size="sm" variant="outline" onClick={() => void powerInstance(item, "stop")} disabled={Boolean(poweringInstance)}><Square className="h-4 w-4" />{poweringInstance === item.id ? t("vmlab.powerSubmitting") : t("vmlab.stop")}</Button>}{(item.state === "ready" || item.state === "running") && <Button size="sm" variant="outline" onClick={() => void powerInstance(item, "restart")} disabled={Boolean(poweringInstance)}><RotateCw className="h-4 w-4" />{t("vmlab.restart")}</Button>}{item.state === "ready" && item.hostId && <Button size="sm" variant="outline" onClick={() => { setSelectedHostId(item.hostId); onNavigate(`/hosts/${encodeURIComponent(item.hostId)}/overview`); }}>{t("vmlab.openWorkspace")}</Button>}{item.hostId && item.state !== "deleting" && item.state !== "retained" && <Button size="sm" variant="outline" onClick={() => void manageWorkspaceHost(item, "remove")} disabled={Boolean(deletingInstance)}>{deletingInstance === item.id ? t("vmlab.deleteSubmitting") : t("vmlab.removeHostRecord")}</Button>}{!item.hostId && (item.state === "ready" || item.state === "running") && <Button size="sm" variant="outline" onClick={() => void manageWorkspaceHost(item, "restore")} disabled={Boolean(deletingInstance)}>{deletingInstance === item.id ? t("vmlab.deleteSubmitting") : t("vmlab.restoreHostRecord")}</Button>}{item.state !== "retained" && item.state !== "deleted" && item.state !== "deleting" && <Button size="sm" variant="outline" onClick={() => void deleteInstance(item, "keep-disks")} disabled={Boolean(deletingInstance)}><HardDrive className="h-4 w-4" />{deletingInstance === item.id ? t("vmlab.deleteSubmitting") : t("vmlab.removeKeepDisks")}</Button>}{item.state !== "deleted" && item.state !== "deleting" && <Button size="sm" variant="destructive" onClick={() => void deleteInstance(item, "purge")} disabled={Boolean(deletingInstance)}><Trash2 className="h-4 w-4" />{deletingInstance === item.id ? t("vmlab.deleteSubmitting") : item.state === "retained" ? t("vmlab.purgeDisks") : t("vmlab.purgeVM")}</Button>}</div></div>)}
              {!instances.error && vmItems.length === 0 && <p className="text-sm text-muted-foreground">{t("vmlab.noInstances")}</p>}
            </CardContent>
          </Card>
        </div>
      </div>

      {consoleInstance && <Card>
        <CardHeader className="pb-2"><div className="flex flex-wrap items-center justify-between gap-3"><div><CardTitle className="flex items-center gap-2 text-base"><TerminalSquare className="h-4 w-4" />{consoleInstance.name} · {t("vmlab.serialConsole")}</CardTitle><CardDescription>{consoleStatus === "connecting" ? t("vmlab.consoleConnecting") : consoleStatus === "connected" ? t("vmlab.consoleConnected") : consoleStatus === "failed" ? consoleError : t("vmlab.consoleDisconnected")}</CardDescription></div><Button size="sm" variant="outline" onClick={() => { consoleSocketRef.current?.close(); setConsoleInstance(undefined); setConsoleStatus("closed"); }}><X className="h-4 w-4" />{t("vmlab.closeConsole")}</Button></div></CardHeader>
        <CardContent>{consoleError && <p role="alert" className="mb-2 text-sm text-destructive">{consoleError}</p>}<div ref={consoleContainerRef} className="h-80 overflow-hidden rounded-md border bg-slate-950 p-2" /></CardContent>
      </Card>}

      {activeTask && <Card>
        <CardHeader className="pb-2"><div className="flex flex-wrap items-start justify-between gap-3"><div><CardTitle className="flex items-center gap-2 text-base"><Download className="h-4 w-4" />{isCreateTask || isPowerTask || isDeleteTask ? t("vmlab.taskRunning") : t("vmlab.downloading")}</CardTitle><CardDescription>{activeTask.name || `${t("vmlab.task")}: ${activeTask.id}`}</CardDescription></div><div className="flex gap-2">{["queued", "running", "cancelling"].includes(activeTask.status) && (!isCreateTask && !isPowerTask && !isDeleteTask || activeTask.status === "queued") && <Button size="sm" variant="outline" onClick={() => void cancelTask()} disabled={Boolean(taskAction) || activeTask.status === "cancelling"}><X className="h-4 w-4" />{taskAction === "cancel" ? t("vmlab.cancelling") : t("vmlab.cancel")}</Button>}{["failed", "interrupted", "cancelled"].includes(activeTask.status) && isImageDownloadTask && <Button size="sm" variant="outline" onClick={() => void retryTask()} disabled={Boolean(taskAction)}><RotateCw className="h-4 w-4" />{taskAction === "retry" ? t("vmlab.retrying") : t("vmlab.retry")}</Button>}</div></div></CardHeader>
        <CardContent>
          <div className="flex items-center justify-between gap-3 text-sm"><span>{activeTask.message || activeTask.status}</span><Badge variant={activeTask.status === "success" ? "success" : activeTask.status === "failed" ? "danger" : "secondary"}>{activeTask.status}</Badge></div>
          {taskStages.taskId === activeTask.id && taskStages.items.length > 0 && <ol className="mt-3 space-y-2" aria-live="polite">{taskStages.items.map((stage) => <li key={stage.sequence} className="rounded-md border p-2 text-sm"><div className="flex items-center justify-between gap-2"><span>{stage.name}</span><Badge variant={stage.status === "success" ? "success" : stage.status === "failed" ? "danger" : "secondary"}>{stage.status}</Badge></div>{stage.message && <p className="mt-1 text-xs text-muted-foreground">{stage.message}</p>}</li>)}</ol>}
          {activeTask.progress > 0 && <><div className="mt-3 h-2 overflow-hidden rounded-full bg-muted"><div className="h-full bg-primary transition-[width]" style={{ width: `${activeTask.progress}%` }} /></div><p className="mt-1 text-right text-xs text-muted-foreground">{activeTask.progress}%</p></>}
          {activeTask.progress === 0 && <p className="mt-2 text-xs text-muted-foreground">{t("vmlab.taskProgressUnknown")}</p>}
          {activeTask.status === "success" && <p className="mt-2 flex items-center gap-2 text-sm text-emerald-700"><CheckCircle2 className="h-4 w-4" />{t("vmlab.verified")}</p>}
          {(taskError || activeTask.errorMessage) && <p role="alert" className="mt-2 text-sm text-destructive">{taskError || activeTask.errorMessage}</p>}
        </CardContent>
      </Card>}
    </div>
  );
}

// Two labs: machines on this computer (the client runs them with QEMU) and
// machines on a panel server (KVM). The web page can only offer the second.
export function VMLabPage({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { tx } = useI18n();
  const desktop = isDesktop();
  const [tab, setTab] = useState(() => {
    try { return window.localStorage.getItem("server-panel-vmlab-tab") || "local"; } catch { return "local"; }
  });
  const choose = (next: string) => {
    setTab(next);
    try { window.localStorage.setItem("server-panel-vmlab-tab", next); } catch { /* not kept */ }
  };
  return (
    <Tabs value={tab} onValueChange={choose}>
      <TabsList>
        <TabsTrigger value="local">{tx("这台电脑", "This computer")}</TabsTrigger>
        <TabsTrigger value="server">{tx("服务器", "Server")}</TabsTrigger>
      </TabsList>
      <TabsContent value="local">
        {desktop ? <DesktopVMLab onNavigate={onNavigate} /> : (
          <div className="space-y-4"><RemoteComputers onNavigate={onNavigate} />
          <Card><CardContent className="space-y-2 p-5 text-sm">
            <p className="font-medium">{tx("在 Windows 客户端里使用", "Use it in the Windows client")}</p>
            <p className="text-muted-foreground">{tx("本机虚拟机运行在你自己的电脑上，需要用面板的 Windows 客户端打开这个页面。", "Machines on your own computer run through the panel's Windows client; open this page there.")}</p>
            <a href="/desktop/ServerPanel.exe" className="inline-flex h-8 items-center gap-1.5 rounded-lg border px-3 text-sm font-medium hover:bg-accent"><Download className="h-4 w-4" />{tx("下载 Windows 客户端", "Download Windows client")}</a>
          </CardContent></Card></div>
        )}
      </TabsContent>
      <TabsContent value="server"><ServerVMLab onNavigate={onNavigate} /></TabsContent>
    </Tabs>
  );
}
