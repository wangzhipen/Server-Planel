import { LoadingState } from "@/components/ui/states";
import { PageBarActions } from "@/components/page-bar-actions";
import { useEffect, useRef, useState } from "react";
import { CheckCircle2, FileCode2, Play, RefreshCw, Server, Square, Trash2 } from "lucide-react";
import { v8Api, type V8DockerAction } from "@/api/v8";
import { observeDurableTask } from "@/lib/observe-durable-task";
import { useWorkspaceRoute, type LeaveDetail } from "@/lib/workspace-leave";
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } from "@/components/ui/dialog";
import { hasCapability } from "@/api/capabilities";
import { useV8Query } from "@/hooks/use-v8-query";
import { usePolling } from "@/hooks/use-polling";
import "@/i18n/pages/log-follow";
import { useAppStore } from "@/stores/app-store";
import { ExistingComposeProjects } from "./compose-existing";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n, localize } from "@/i18n";
import { errorMessage, responseError } from "@/errors";
import { ErrorNotice } from "@/components/error-notice";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { useToast } from "@/components/ui/toast";
import { ComposeResult } from "./compose-result";
import { useConfirm } from "@/components/confirm-dialog";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { useDefaultHost } from "@/lib/use-default-host";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { AIFillButton } from "@/components/ai-entry/lazy";
import { DockerStoppedCard } from "@/pages/docker/start-docker";

function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function ComposePage({
  hostId: preferredHostId,
  hostReady: requestedReady,
  hostReadyMessage: requestedMessage,
}: { hostId?: string; hostReady?: boolean; hostReadyMessage?: string } = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirmAction, confirmDialog] = useConfirm();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const activeHostId = preferredHostId || selectedHostId;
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
  const selectedHost = hosts.data?.hosts.find(
    (host) => host.id === activeHostId,
  );
  const capabilities = useV8Query(
    (signal) =>
      activeHostId
        ? v8Api
            .getHostCapabilities(activeHostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [activeHostId],
    {
      enabled: Boolean(activeHostId && hosts.data && selectedHost),
      passSignal: true,
      dedupKey: activeHostId
        ? `host-capabilities:${activeHostId}`
        : undefined,
      cacheTtlMs: 5000,
    },
  );
  const connectionMode = String(
    selectedHost?.connectionMode || "agent",
  ).toLowerCase();
  const agent = capabilities.data?.agent;
  const capabilityReady = Boolean(
    activeHostId &&
    capabilities.data &&
    !capabilities.error &&
    (connectionMode === "direct" || agent?.status === "online") &&
    (connectionMode === "direct" ||
      hasCapability(agent?.capabilities, "docker")),
  );
  const hostReady = requestedReady ?? capabilityReady;
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId: activeHostId,
    selectedHostExists: Boolean(selectedHost),
    connectionMode,
    hostStatus: readHostStatus(selectedHost),
    agentStatus: agent?.status,
    capabilityReady,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const hostReadyMessage =
    requestedMessage ||
    (capabilities.loading
      ? t("core.loading")
      : capabilities.error
        ? hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "docker", connectionMode, os: String((capabilities.data as { system?: { os?: string } } | undefined)?.system?.os ?? "") }) || errorMessage(capabilities.error, t)
        : hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "docker", connectionMode, os: String((capabilities.data as { system?: { os?: string } } | undefined)?.system?.os ?? "") }));
  const snapshot = useV8Query(
    (signal) =>
      activeHostId && hostReady
        ? v8Api
            .getDockerSnapshot(activeHostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [activeHostId, hostReady],
    {
      enabled: Boolean(activeHostId && hostReady),
      passSignal: true,
      dedupKey: activeHostId ? `compose-snapshot:${activeHostId}` : undefined,
    },
  );
  const [composeFile, setComposeFile] = useState("");
  const [managedProject, setManagedProject] = useState(true);
  const [projectName, setProjectName] = useState("my-site");
  const [composeContent, setComposeContent] = useState(`services:
  web:
    image: busybox:1.36
    command: [httpd, -f, -p, "8080", -h, /app]
    cpus: 0.1
    mem_limit: 64m
    ports: ["0.0.0.0:43128:8080"]
    volumes: ["./files:/app:ro"]
`);
  const [projectFiles, setProjectFiles] = useState('{"index.html":"My Panel project"}');
  const routeScope = useWorkspaceRoute();
  const [savedSource, setSavedSource] = useState<string>();
  const [leaveAction, setLeaveAction] = useState<(() => void) | null>(null);
  const source = JSON.stringify({hostId: activeHostId, projectName, composeContent, projectFiles});
  const dirty = managedProject && savedSource !== undefined && source !== savedSource;
  useEffect(() => { if (savedSource === undefined) setSavedSource(source); }, [source, savedSource]);
  useEffect(() => {
    const beforeLeave = (event: Event) => {
      const request = event as CustomEvent<LeaveDetail>;
      if (request.detail.path !== routeScope || !dirty) return;
      event.preventDefault(); setLeaveAction(() => request.detail.proceed);
    };
    const unload = (event: BeforeUnloadEvent) => { if (dirty) { event.preventDefault(); event.returnValue = ""; } };
    window.addEventListener("server-panel:before-leave", beforeLeave);
    window.addEventListener("beforeunload", unload);
    return () => { window.removeEventListener("server-panel:before-leave", beforeLeave); window.removeEventListener("beforeunload", unload); };
  }, [dirty, routeScope]);
  const askDiscard = (action: () => void) => { if (dirty) setLeaveAction(() => action); else action(); };
  const [policy, setPolicy] = useState('{"images":["alpine:3.20","busybox:1.36"],"portMin":10240,"portMax":60000,"cpuMilli":500,"memoryMiB":256}');
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user.role === "admin";
  const operationEpoch = useRef(0);
  const acceptedTask = useRef<{id: string; hostId: string; action: string; project: string}>();
  const observation = useRef<AbortController>();
  const submitLock = useRef(false);
  useEffect(() => { operationEpoch.current++; observation.current?.abort(); acceptedTask.current = undefined; setActing(false); setOutput(undefined); setError(undefined); setComposeFile(""); return () => { operationEpoch.current++; observation.current?.abort(); }; }, [activeHostId]);

  const [output, setOutput] = useState<unknown>();
  const [error, setError] = useState<unknown>();
  const [acting, setActing] = useState(false);
  const [following, setFollowing] = useState(false);
  const lastActionRef = useRef<{ action: string; confirm: boolean }>();
  const updatedAt = (snapshot.data?.host as { updatedAt?: unknown } | undefined)
    ?.updatedAt;
  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && fallbackHost)
      setSelectedHostId(fallbackHost.id, { syncUrl: false });
  }, [fallbackHost, hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);

  const projectLabel = (managedProject ? projectName : composeFile).trim();
  /** quiet: a follow tick of the logs, which leaves the buttons alone. */
  async function run(action: string, confirm = false, quiet = false) {
    if (!activeHostId || !hostReady || !(managedProject ? projectName : composeFile).trim() || submitLock.current) return;
    if (acceptedTask.current && (acceptedTask.current.hostId !== activeHostId || acceptedTask.current.action !== action)) {setError(new Error(t("compose.taskPending"))); return;}
    const epoch = operationEpoch.current;
    const hostId = activeHostId;
    const submittedSource = source;
    submitLock.current = true;
    if (!quiet) setActing(true);
    setError(undefined);
    lastActionRef.current = { action, confirm };
    try {
      const makePayload = (): V8DockerAction => { const payload: V8DockerAction = {
        action,
        composeFile: managedProject ? "" : composeFile.trim(),
        projectName: managedProject ? projectName.trim() : undefined,
        composeContent: action === "project_save" ? composeContent : undefined,
        projectFiles: action === "project_save" ? JSON.parse(projectFiles) : undefined,
        brokerPolicy: action === "project_policy_set" ? policy : undefined,
        confirm,
        containerId: "",
		containerName: "",
		imageRef: "",
		commandProfile: "",
		cpuMilli: 0,
		memoryMiB: 0,
        imageId: "",
        volumeName: "",
        networkId: "",
        networkName: "",
        networkDriver: "",
        tail: 100,
      };
      if (managedProject && action.startsWith("compose_")) payload.action = action.replace("compose_", "project_");
      return payload; };
      if (acceptedTask.current && (acceptedTask.current.hostId !== hostId || acceptedTask.current.action !== action)) throw new Error(t("compose.taskPending"));
      const result = acceptedTask.current
        ? { success: true, task: {id: acceptedTask.current.id} }
        : await v8Api.dockerAction(hostId, makePayload());
      if (result.success !== true) throw responseError(result, t);
      if ("response" in result) {
        const response = result.response as {docker?: {success?: boolean; error?: string}} | undefined;
        if (response?.docker && response.docker.success !== true) throw new Error(response.docker.error || t("core.operationFailed"));
      }
      if (operationEpoch.current !== epoch) return;
      setOutput(("response" in result ? result.response : undefined) || result.task || result);
      const taskId = String(result.task?.id || "");
      if (taskId) {
        acceptedTask.current = { id: taskId, hostId, action, project: acceptedTask.current?.project || (managedProject ? projectName : composeFile) };
        observation.current?.abort();
        observation.current = new AbortController();
        const completed = await observeDurableTask({
          taskId, hostId, signal: observation.current.signal, read: async (signal) => {
            const result = await v8Api.getTask(taskId, {signal});
            const task = result.task;
            return {success: result.success, task: {...task, id: String(task.id || ""), hostId: String(task.hostId || ""), status: String(task.status || ""), message: typeof task.message === "string" ? task.message : undefined, errorMessage: typeof task.errorMessage === "string" ? task.errorMessage : undefined}};
          },
          current: () => operationEpoch.current === epoch,
          update: setOutput, settled: () => { acceptedTask.current = undefined; },
          pendingMessage: t("compose.taskPending"), invalidMessage: t("compose.taskUnknown"), failureMessage: t("core.operationFailed"),
        });
        if (!completed) return;
      }
      if (operationEpoch.current !== epoch) return;
      if (action === "project_read" || action === "project_policy_get") {
        const response = ("response" in result ? result.response : undefined) as { docker?: { output?: string } };
        const stored = JSON.parse(response.docker?.output || "{}");
        if (action === "project_read") {
          const content = String(stored.composeContent || ""); const files = JSON.stringify(stored.projectFiles || {});
          setComposeContent(content); setProjectFiles(files);
          setSavedSource(JSON.stringify({hostId, projectName, composeContent: content, projectFiles: files}));
        }
        else setPolicy(JSON.stringify(stored));
      }
      if (action === "project_save") setSavedSource(submittedSource);
      // Reads show their result below; only changes are announced.
      if (!READ_ONLY_ACTIONS.has(action)) toast(t("core.operationSuccess"));
      if (!quiet) snapshot.reload();
    } catch (error) {
      if (operationEpoch.current !== epoch) return;
      setError(error);
      setFollowing(false);
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      submitLock.current = false;
      if (!quiet && operationEpoch.current === epoch) setActing(false);
    }
  }

  // Following re-reads the last 100 lines every 3 seconds, and stops when the
  // host or project changes (r391 optimisation 10).
  usePolling(() => run("project_logs", false, true), following && hostReady && !acting && !acceptedTask.current);
  useEffect(() => setFollowing(false), [activeHostId, projectName, composeFile]);

  return (
    <div className="space-y-6">
      {confirmDialog}
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("compose.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("compose.description")}
          </p>
        </div>
        <PageBarActions>
          {!preferredHostId && (
            <Select
              aria-label={t("common.selectHost")}
              value={activeHostId}
              onChange={(event) => { const id = event.target.value; askDiscard(() => { setSavedSource(undefined); setSelectedHostId(id); }); }}
              className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("common.selectHost")}</option>
              {hosts.data?.hosts.map((host) => (
                <option key={host.id} value={host.id}>
                  {host.name || host.address}
                </option>
              ))}
            </Select>
          )}
          <Button
            variant="outline"
            onClick={() => {
              hosts.reload();
              snapshot.reload();
            }}
            disabled={!hostReady || acting || Boolean(acceptedTask.current)}
          >
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </PageBarActions>
      </div>
      {!hostReady && (
        <HostAvailabilityNotice state={availabilityState} message={hostReadyMessage} />
      )}
      <section className="grid gap-4 [grid-template-columns:repeat(auto-fit,minmax(170px,1fr))]">
        <Summary
          icon={Server}
          label={t("common.host")}
          value={selectedHost?.name || selectedHost?.address || "—"}
        />
        <Summary
          icon={FileCode2}
          label={t("compose.file")}
          value={(managedProject ? projectName : composeFile) || t("compose.notSelected")}
        />
        <Summary
          icon={CheckCircle2}
          label={t("compose.composeVersion")}
          value={snapshot.data?.host.composeVersion || "—"}
        />
        <Summary
          icon={RefreshCw}
          label={t("compose.lastUpdated")}
          value={typeof updatedAt === "string" ? formatTimestamp(updatedAt) : "—"}
        />
      </section>
      {activeHostId && (
        snapshot.data && !snapshot.data.host.running ? (
          snapshot.data.host.installed ? <DockerStoppedCard hostId={activeHostId} onStarted={snapshot.reload} /> : (
            <Card>
              <CardHeader>
                <CardTitle className="text-base">{t("compose.runtimeUnavailable")}</CardTitle>
                <CardDescription>{t("docker.notRunning")}</CardDescription>
              </CardHeader>
            </Card>
          )
        ) : (
          <ExistingComposeProjects hostId={activeHostId} ready={hostReady && Boolean(snapshot.data?.host.running)} />
        )
      )}
      <Card>
        <CardHeader>
          <CardTitle>{t("compose.workspace")}</CardTitle>
          <CardDescription>{t("compose.pathHint")}</CardDescription>
          <p className="mt-2 text-xs text-muted-foreground">
            {t("compose.contractBoundary")}
          </p>
        </CardHeader>
        <CardContent className="space-y-4">
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={managedProject} onChange={(event) => { const next = event.target.checked; askDiscard(() => {setManagedProject(next); setSavedSource(undefined);}); }} disabled={acting || Boolean(acceptedTask.current)} />{t("compose.managedProject")}</label>
          {managedProject && <div className="space-y-3">
            <Input aria-label={t("compose.projectName")} disabled={acting || Boolean(acceptedTask.current)} value={projectName} onChange={(event) => setProjectName(event.target.value)} className="h-10 w-full rounded-md border bg-background px-3" />
            <div className="flex justify-end"><AIFillButton kind="compose" field={t("compose.projectSource")} hostId={activeHostId || undefined} value={composeContent} onFill={setComposeContent} /></div>
            <Textarea aria-label={t("compose.projectSource")} disabled={acting || Boolean(acceptedTask.current)} value={composeContent} onChange={(event) => setComposeContent(event.target.value)} rows={10} className="w-full rounded-md border bg-background p-3 font-mono text-xs" />
            <Textarea aria-label={t("compose.projectFiles")} disabled={acting || Boolean(acceptedTask.current)} value={projectFiles} onChange={(event) => setProjectFiles(event.target.value)} rows={3} className="w-full rounded-md border bg-background p-3 font-mono text-xs" />
            <p className="text-xs text-muted-foreground">{t("compose.projectBoundary")}</p>
            <Button disabled={!hostReady || acting || Boolean(acceptedTask.current)} onClick={() => void run("project_save", true)}>{t("compose.saveProject")}</Button>
            <Button variant="outline" disabled={!hostReady || acting || Boolean(acceptedTask.current)} onClick={() => askDiscard(() => void run("project_read"))}>{t("compose.readProject")}</Button>
            <p className="text-xs text-muted-foreground" role="status">{dirty ? localize("配置有未保存修改；保存完成后才更新基线", "Unsaved changes; the baseline updates after saving") : localize("配置与当前保存基线一致", "Matches the saved baseline")}{localize("。下线保留项目文件及受控数据，不等于删除数据。", ". Taking a project down keeps its files and managed data; it does not delete data.")}</p>
            <Button variant="outline" disabled={!hostReady || acting || Boolean(acceptedTask.current)} onClick={() => void run("project_logs")}>{t("compose.projectLogs")}</Button>
            <Button variant={following ? "default" : "outline"} disabled={!hostReady || (acting && !following)} onClick={() => { if (!following) void run("project_logs"); setFollowing((value) => !value); }}>{following ? t("logFollow.stop") : t("logFollow.follow")}</Button>
            {isAdmin && <details><summary>{t("compose.imagePolicy")}</summary><Textarea aria-label={t("compose.imagePolicy")} rows={4} disabled={acting || Boolean(acceptedTask.current)} value={policy} onChange={(event) => setPolicy(event.target.value)} className="my-2 w-full rounded-md border bg-background p-3 font-mono text-xs" /><Button disabled={!hostReady || acting || Boolean(acceptedTask.current)} onClick={() => void run("project_policy_set", true)}>{t("compose.savePolicy")}</Button><Button variant="outline" disabled={!hostReady || acting || Boolean(acceptedTask.current)} onClick={() => void run("project_policy_get")}>{t("compose.readPolicy")}</Button></details>}
          </div>}
          <div className="flex min-w-0 flex-col gap-2 md:flex-row md:flex-wrap">
            {!managedProject && <Input
              aria-label={t("compose.file")}
              disabled={acting || Boolean(acceptedTask.current)}
              value={composeFile}
              onChange={(event) => setComposeFile(event.target.value)}
              placeholder="/opt/server-panel/compose/app/compose.yml"
              className="h-10 min-w-0 flex-1 rounded-md border bg-background px-3 font-mono text-sm"
            />}
            <Button
              variant="outline"
              disabled={!hostReady || !(managedProject ? projectName : composeFile).trim() || acting || Boolean(acceptedTask.current)}
              onClick={() => void run("compose_validate")}
            >
              <CheckCircle2 className="h-4 w-4" />
              {t("compose.validate")}
            </Button>
            <Button
              variant="outline"
              disabled={!hostReady || !(managedProject ? projectName : composeFile).trim() || acting || Boolean(acceptedTask.current)}
              onClick={() => void run("compose_ps")}
            >
              <RefreshCw className="h-4 w-4" />
              {t("compose.status")}
            </Button>
            {!managedProject && <>
            <Button
              variant="outline"
              disabled={!hostReady || !(managedProject ? projectName : composeFile).trim() || acting || Boolean(acceptedTask.current)}
              onClick={() => void run("compose_services")}
            >
              {t("compose.services")}
            </Button>
            </>}
            {!managedProject && <>
            <Button
              variant="outline"
              disabled={!hostReady || !(managedProject ? projectName : composeFile).trim() || acting || Boolean(acceptedTask.current)}
              onClick={() => void run("compose_pull", true)}
            >
              {t("compose.pull")}
            </Button>
            </>}
            <Button
              disabled={!hostReady || !(managedProject ? projectName : composeFile).trim() || acting || Boolean(acceptedTask.current)}
              onClick={() => void run("compose_up", true)}
            >
              <Play className="h-4 w-4" />
              {t("compose.up")}
            </Button>
            {!managedProject && <>
            <Button
              variant="outline"
              disabled={!hostReady || !(managedProject ? projectName : composeFile).trim() || acting || Boolean(acceptedTask.current)}
              onClick={() => void run("compose_start", true)}
            >
              {t("compose.start")}
            </Button>
            </>}
            <Button
              variant="outline"
              disabled={!hostReady || !(managedProject ? projectName : composeFile).trim() || acting || Boolean(acceptedTask.current)}
              onClick={() => void run("compose_stop", true)}
            >
              {t("compose.stop")}
            </Button>
            <Button
              variant="outline"
              disabled={!hostReady || !(managedProject ? projectName : composeFile).trim() || acting || Boolean(acceptedTask.current)}
              onClick={() => void run("compose_restart", true)}
            >
              {t("compose.restart")}
            </Button>
            <Button
              variant="destructive"
              disabled={!hostReady || !(managedProject ? projectName : composeFile).trim() || acting || Boolean(acceptedTask.current)}
              onClick={() => void confirmAction(t("composeResult.downConfirm", { name: projectLabel }), { title: t("composeResult.downTitle"), confirmLabel: t("compose.down"), destructive: true }).then((ok) => { if (ok) void run("compose_down", true); })}
            >
              <Square className="h-4 w-4" />
              {t("compose.down")}
            </Button>
            {managedProject && <Button
              variant="outline"
              disabled={!hostReady || !projectName.trim() || acting || Boolean(acceptedTask.current)}
              onClick={() => void confirmAction(t("composeResult.deleteConfirm", { name: projectLabel }), { title: t("composeResult.deleteTitle"), confirmLabel: t("composeResult.deleteAction"), destructive: true }).then((ok) => { if (ok) void run("project_delete", true); })}
            >
              <Trash2 className="h-4 w-4" />
              {t("composeResult.deleteAction")}
            </Button>}
          </div>
          {snapshot.loading ? (
            <LoadingState className="py-4" />
          ) : snapshot.error ? (
            <p className="text-sm text-destructive">
              {errorMessage(snapshot.error, t)}
            </p>
          ) : !snapshot.data ? (
            <p className="text-sm text-muted-foreground">{t("core.noData")}</p>
          ) : (
            <div className="rounded-lg border bg-muted/20 p-4 text-sm">
              <div className="flex items-center gap-2">
                <Badge
                  variant={snapshot.data?.host.running ? "success" : "warning"}
                >
                  {snapshot.data?.host.running
                    ? t("compose.runtimeReady")
                    : t("compose.runtimeUnavailable")}
                </Badge>
                <span className="text-muted-foreground">
                  {snapshot.data?.host.composeVersion ? `Compose ${snapshot.data.host.composeVersion}` :
                    t("compose.composeUnavailable")}
                </span>
              </div>
            </div>
          )}
          {output !== undefined && <ComposeResult action={lastActionRef.current?.action || ""} value={output} host={selectedHost?.name || selectedHost?.address || activeHostId} />}
          {error !== undefined && (
            <ErrorNotice
              error={error}
              onRetry={
                lastActionRef.current
                  ? () =>
                      void run(
                        acceptedTask.current?.action || lastActionRef.current!.action,
                        lastActionRef.current!.confirm,
                      )
                  : undefined
              }
            />
          )}
        </CardContent>
      </Card>
      <Dialog open={Boolean(leaveAction)} onOpenChange={open => {if (!open) setLeaveAction(null);}}>
        <DialogContent><DialogHeader><DialogTitle>{localize("有未保存的项目配置", "Unsaved project configuration")}</DialogTitle><DialogDescription>{localize("离开或重新读取会丢弃当前修改。已接受的任务会继续执行，请从任务中心查询。", "Leaving or reloading discards your changes. Accepted tasks keep running; check them in the task center.")}</DialogDescription></DialogHeader>
          <DialogFooter><Button variant="outline" onClick={() => setLeaveAction(null)}>{localize("继续编辑", "Keep editing")}</Button><Button variant="destructive" onClick={() => {const action = leaveAction; setLeaveAction(null); action?.();}}>{localize("明确放弃修改", "Discard changes")}</Button></DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

const READ_ONLY_ACTIONS = new Set(["compose_validate", "compose_ps", "compose_services", "project_logs", "project_read", "project_policy_get"]);

function Summary({
  icon: Icon,
  label,
  value,
}: {
  icon: typeof Server;
  label: string;
  value: string;
}) {
  return (
    <Card>
      <CardContent className="flex items-center gap-3 pt-5">
        <Icon className="h-5 w-5 text-primary" />
        <div className="min-w-0">
          <p className="text-xs text-muted-foreground">{label}</p>
          <p className="mt-1 truncate text-sm font-semibold">{value}</p>
        </div>
      </CardContent>
    </Card>
  );
}
