import { useState } from "react";
import { ArrowRightLeft, Ban, CircleCheck, Copy, GitBranch, History, KeyRound, Layers, Maximize2, Pause, Play, RotateCcw, Scale, SquarePen, Trash2, Container, HardDrive, Zap } from "lucide-react";

import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n, listSep } from "@/i18n";
import { ChangeReview, type ApplyOptions, type ApplyResult, type Plan } from "./k8s-change";
import { currentUtilization, utilizationTarget, withUtilizationTargets } from "./k8s-builder";
import { ConfigEditor } from "./k8s-config";
import { CreateWorkload } from "./k8s-create";
import { useSession } from "./k8s-data";
import { age, meta, type K8sCluster, type K8sObject, type K8sResource } from "./k8s-format";
import { ExpandDialog, MigrateDialog } from "./k8s-storage-ops";
import { ReleaseDialog } from "./k8s-release";
import { isSystemLockError, SystemNamespaceLock, unlockNamespace } from "./k8s-unlock";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/k8s-history";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type ActionPayload = { action: string; replicas?: number; container?: string; image?: string; revision?: number };

/** Runs a quick action through preview → review → apply. */
function useAction(cluster: K8sCluster, resource: K8sResource, object: K8sObject) {
  const target = { resource: resource.name, namespace: meta(object).namespace || "", name: meta(object).name || "" };
  return {
    preview: async (payload: ActionPayload): Promise<Plan> => {
      const response = await v8Api.runK8sAction(cluster.id, { ...target, ...payload, preview: true });
      if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
      return response.plan as Plan;
    },
    apply: async (payload: ActionPayload, options: ApplyOptions): Promise<ApplyResult[]> => {
      const response = await v8Api.runK8sAction(cluster.id, { ...target, ...payload, ...options });
      if (!response.success) throw new Error(response.message || "apply failed");
      return (response.results || []) as ApplyResult[];
    },
  };
}

type Open = null | "scale" | "image" | "release" | "restart" | "history" | "yaml" | "copy" | "sidecar" | "suspend" | "resume" | "cordon" | "uncordon" | "expand" | "migrate" | "config";

/** The edit actions for one object, as allowed by its kind. */
export function ObjectActions({ cluster, resource, object, managedBy, readOnly, nodes, pods, onDeleted }: {
  cluster: K8sCluster; resource: K8sResource; object: K8sObject; managedBy?: string; readOnly: boolean; nodes?: number;
  /** The pods the detail found (for a claim: the pods mounting it). */
  pods?: K8sObject[];
  onDeleted: () => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [open, setOpen] = useState<Open>(null);
  const session = useSession();
  if (readOnly) return null;
  const admin = session.data?.user?.role === "admin";
  const kind = resource.kind;
  const scalable = kind === "Deployment" || kind === "StatefulSet" || kind === "ReplicaSet";
  const templated = scalable || kind === "DaemonSet";
  const historic = kind === "Deployment" || kind === "StatefulSet" || kind === "DaemonSet";
  const workload = templated || kind === "CronJob" || kind === "Job";
  const remove = async (dataLoss = false) => {
    const name = meta(object).name || "";
    const namespace = meta(object).namespace || "";
    const holdsData = kind === "PersistentVolumeClaim" || kind === "Namespace";
    // Cluster-wide objects and namespaces are confirmed by typing the name.
    const typedName = !resource.namespaced ? name : "";
    // What deleting it takes with it, said in the first step: a claim's
    // data and the pods holding it, a namespace's claims.
    let claims: K8sObject[] = [];
    if (kind === "Namespace") {
      try { claims = ((await v8Api.listK8sResources(cluster.id, "persistentvolumeclaims", { query: { namespace: name } })).items || []) as K8sObject[]; } catch { /* listed by the server's own check instead */ }
    }
    const users = kind === "PersistentVolumeClaim" ? (pods || []).map((pod) => meta(pod).name).filter(Boolean) : [];
    if (holdsData && (kind === "PersistentVolumeClaim" || claims.length)) dataLoss = true;
    const message = kind === "PersistentVolumeClaim"
      ? localize("删除存储申请 {name}。存储类型的回收策略为 Delete 时（local-path 默认如此），存储卷和其中的数据会一起删除，无法恢复。", "Delete volume claim {name}. With a Delete reclaim policy (local-path's default), the volume and its data are deleted too and cannot be recovered.", { name })
        + (users.length ? localize("它正被 {pods} 使用：要等这些 Pod 停止后才会真正删除。", " Pods {pods} use it: the delete completes once they stop.", { pods: users.join(", ") }) : "")
      : kind === "Namespace"
        ? localize("删除命名空间 {name} 及其中的全部对象。", "Delete namespace {name} and everything in it.", { name })
          + (claims.length ? localize("其中的存储申请 {list} 若回收策略为 Delete，数据会一起删除，无法恢复。", " Its claims {list} lose their data if reclaimed with Delete; this cannot be undone.", { list: claims.map((claim) => `${meta(claim).name}（${claim.status?.capacity?.storage || claim.spec?.resources?.requests?.storage || "?"}）`).join(listSep()) }) : "")
        : holdsData && dataLoss
          ? localize("其中有回收策略为 Delete 的存储：删除后存储卷和数据会一起删除，无法恢复。", "It holds volumes reclaimed with Delete: their data is deleted too and cannot be recovered.")
          : !resource.namespaced
            ? localize("删除集群级对象 {kind} {name}，会影响整个集群。", "Delete the cluster-wide {kind} {name}; this affects the whole cluster.", { kind, name })
            : kind === "Pod"
              ? localize("删除 Pod {name}。由负载管理的 Pod 会被自动重新创建。", "Delete pod {name}. A pod managed by a workload is recreated.", { name })
              : workload
                ? localize("删除 {kind} {name}，它创建的 Pod 也会一起删除。", "Delete {kind} {name}; the pods it created are deleted too.", { kind, name })
                : localize("删除 {kind} {name}。", "Delete {kind} {name}.", { kind, name });
    const ok = await confirm(message, { title: localize("确认删除？", "Delete?"), confirmLabel: localize("删除", "Delete"), destructive: true, requireText: typedName || undefined });
    if (!ok) return;
    try {
      const response = await v8Api.deleteK8sObject(cluster.id, { resource: resource.name, namespace, name, confirmDataLoss: dataLoss, confirmName: typedName });
      if (!response.success) throw new Error((response as { message?: string }).message || "delete failed");
      toast(users.length || kind === "Namespace" ? localize("已提交删除", "Delete requested") : localize("已删除", "Deleted"), users.length ? localize("等使用它的 Pod 停止后完成", "Completes once the pods using it stop") : undefined);
      onDeleted();
    } catch (reason) {
      const message = errorMessage(reason, t);
      if (holdsData && !dataLoss && /confirm the data loss/.test(message)) return remove(true);
      if (admin && namespace && isSystemLockError(message)) {
        const retry = await confirm(
          localize("{ns} 是系统命名空间，默认只读。临时解锁 15 分钟并继续删除？", "{ns} is a read-only system namespace. Unlock it for 15 minutes and delete?", { ns: namespace }),
          { title: localize("解锁系统命名空间？", "Unlock the system namespace?"), confirmLabel: localize("解锁并删除", "Unlock and delete"), destructive: true },
        );
        if (!retry) return;
        try {
          await unlockNamespace(cluster.id, namespace);
          const again = await v8Api.deleteK8sObject(cluster.id, { resource: resource.name, namespace, name, confirmDataLoss: dataLoss, confirmName: typedName });
          if (!again.success) throw new Error((again as { message?: string }).message || "delete failed");
          toast(localize("已删除", "Deleted"));
          onDeleted();
        } catch (error) {
          toast(localize("删除失败", "Delete failed"), errorMessage(error, t));
        }
        return;
      }
      toast(localize("删除失败", "Delete failed"), message);
    }
  };
  // Draining moves every pod off a node (before maintenance or removal).
  const drain = async () => {
    const name = meta(object).name || "";
    const ok = await confirm(
      localize("先停止调度节点 {name}，再把上面的 Pod 逐个驱逐到其他节点（守护进程集和静态 Pod 保留；受中断预算保护的 Pod 会跳过并列出）。单节点集群腾空后这些 Pod 会处于等待调度状态，直到恢复调度。", "Cordon node {name}, then evict its pods to other nodes one by one (DaemonSet and static pods stay; pods protected by a disruption budget are listed instead). On a single-node cluster they wait until the node is uncordoned.", { name }),
      { title: localize("腾空节点？", "Drain the node?"), confirmLabel: localize("腾空", "Drain"), destructive: true, requireText: name },
    );
    if (!ok) return;
    try {
      const response = await v8Api.runK8sAction(cluster.id, { resource: "nodes", namespace: "", name, action: "drain" }) as { success: boolean; message?: string; drain?: { evicted: string[]; skipped: string[]; failed: string[] } };
      if (!response.success || !response.drain) throw new Error(response.message || "drain failed");
      const { evicted, skipped, failed } = response.drain;
      toast(failed.length ? localize("部分 Pod 未能驱逐", "Some pods were not evicted") : localize("节点已腾空", "Node drained"),
        localize("驱逐 {e} 个，保留 {s} 个，失败 {f} 个", "{e} evicted, {s} kept, {f} failed", { e: evicted.length, s: skipped.length, f: failed.length }) + (failed.length ? "：" + failed.slice(0, 3).join("；") : ""));
    } catch (reason) {
      toast(localize("腾空失败", "Drain failed"), errorMessage(reason, t));
    }
  };
  // Runs a CronJob once now; its schedule is not touched.
  const trigger = async () => {
    const name = meta(object).name || "";
    const ok = await confirm(
      localize("按 {name} 的任务模板马上创建并运行一个任务，执行计划不变。", "Create and run a job from {name}'s template now; the schedule is unchanged.", { name }),
      { title: localize("立即执行一次？", "Run now?"), confirmLabel: localize("立即执行", "Run now") },
    );
    if (!ok) return;
    try {
      const response = await v8Api.runK8sAction(cluster.id, { resource: "cronjobs", namespace: meta(object).namespace || "", name, action: "trigger" }) as { success: boolean; message?: string; job?: string };
      if (!response.success || !response.job) throw new Error(response.message || "trigger failed");
      toast(localize("已开始执行", "Started"), localize("任务 {job}，可在“任务”列表查看进度和日志", "Job {job}; follow it under Jobs", { job: response.job }));
    } catch (reason) {
      toast(localize("执行失败", "Run failed"), errorMessage(reason, t));
    }
  };
  if (managedBy) return null;
  const button = (key: Open, icon: React.ReactNode, label: string) => <Button size="sm" variant="outline" onClick={() => setOpen(key)}>{icon}{label}</Button>;
  return (
    <div className="space-y-2">
    <SystemNamespaceLock clusterId={cluster.id} namespace={meta(object).namespace || ""} admin={admin} />
    <div className="flex flex-wrap gap-2 max-md:grid max-md:grid-cols-2 [&>button]:max-md:w-full [&>button]:max-md:justify-start">
      {scalable && button("scale", <Scale className="h-4 w-4" />, localize("调整副本", "Scale"))}
      {(templated || kind === "CronJob") && button("image", <Layers className="h-4 w-4" />, localize("更新镜像", "Update image"))}
      {kind === "Deployment" && button("release", <GitBranch className="h-4 w-4" />, t("k8sRelease.open"))}
      {templated && button("restart", <RotateCcw className="h-4 w-4" />, localize("重启", "Restart"))}
      {historic && button("history", <History className="h-4 w-4" />, localize("历史与回滚", "History"))}
      {kind === "Node" && admin && <Button size="sm" variant="outline" onClick={() => void drain()}><ArrowRightLeft className="h-4 w-4" />{localize("腾空节点", "Drain")}</Button>}
      {kind === "Node" && (object.spec?.unschedulable ? button("uncordon", <CircleCheck className="h-4 w-4" />, localize("恢复调度", "Uncordon")) : button("cordon", <Ban className="h-4 w-4" />, localize("停止调度", "Cordon")))}
      {kind === "CronJob" && <Button size="sm" variant="outline" onClick={() => void trigger()}><Zap className="h-4 w-4" />{localize("立即执行一次", "Run now")}</Button>}
      {kind === "CronJob" && (object.spec?.suspend ? button("resume", <Play className="h-4 w-4" />, localize("恢复", "Resume")) : button("suspend", <Pause className="h-4 w-4" />, localize("暂停", "Suspend")))}
      {workload && kind !== "Job" && button("sidecar", <Container className="h-4 w-4" />, localize("加一个容器", "Add container"))}
      {workload && button("copy", <Copy className="h-4 w-4" />, localize("以它为模板复制", "Copy as new"))}
      {kind === "PersistentVolumeClaim" && button("expand", <Maximize2 className="h-4 w-4" />, localize("扩容", "Expand"))}
      {(kind === "Deployment" || kind === "StatefulSet") && button("migrate", <HardDrive className="h-4 w-4" />, localize("更换存储", "Move storage"))}
      {(kind === "ConfigMap" || kind === "Secret") && button("config", <KeyRound className="h-4 w-4" />, localize("编辑键值", "Edit keys"))}
      {button("yaml", <SquarePen className="h-4 w-4" />, localize("编辑 YAML", "Edit YAML"))}
      <Button size="sm" variant="outline" className="text-destructive" onClick={() => remove()}><Trash2 className="h-4 w-4" />{localize("删除", "Delete")}</Button>
      {confirmDialog}
      {open === "scale" && <ScaleDialog cluster={cluster} resource={resource} object={object} onClose={() => setOpen(null)} />}
      {open === "image" && <ImageDialog cluster={cluster} resource={resource} object={object} onClose={() => setOpen(null)} />}
      {open === "release" && <ReleaseDialog cluster={cluster} object={object} onClose={() => setOpen(null)} />}
      {open === "restart" && <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: "restart" }} title={localize("重启 {name}", "Restart {name}", { name: meta(object).name || "" })} onClose={() => setOpen(null)} />}
      {(open === "cordon" || open === "uncordon") && <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: open }} title={open === "cordon" ? localize("停止调度：新的 Pod 不再分配到这个节点，已有 Pod 不受影响", "Cordon: no new pods land on this node; running pods stay") : localize("恢复调度", "Uncordon")}
        description={open === "cordon" && (nodes ?? 1) <= 1 ? localize("这是集群里唯一的节点：停止调度后，新建或重建的 Pod 将无处可去，一直等待调度，直到恢复调度。", "This is the cluster's only node: new or recreated pods will have nowhere to go and wait until it is uncordoned.") : undefined} onClose={() => setOpen(null)} />}
      {(open === "suspend" || open === "resume") && <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: open }} title={open === "suspend" ? localize("暂停定时任务", "Suspend") : localize("恢复定时任务", "Resume")} onClose={() => setOpen(null)} />}
      {open === "history" && <HistoryDialog cluster={cluster} resource={resource} object={object} onClose={() => setOpen(null)} />}
      {open === "yaml" && <YamlEdit cluster={cluster} object={object} onClose={() => setOpen(null)} />}
      {open === "expand" && <ExpandDialog cluster={cluster} claim={object} onClose={() => setOpen(null)} />}
      {open === "migrate" && <MigrateDialog cluster={cluster} workload={{ ...object, kind }} onClose={() => setOpen(null)} />}
      {open === "config" && <ConfigEditor cluster={cluster} kind={kind as "ConfigMap" | "Secret"} object={object} namespace={meta(object).namespace || "default"} admin={admin} onClose={() => setOpen(null)} />}
      {(open === "copy" || open === "sidecar") && <CreateWorkload cluster={cluster} namespace={meta(object).namespace || "default"} from={object} mode={open} nodes={nodes} onClose={() => setOpen(null)} />}
    </div>
    </div>
  );
}

function QuickReview({ cluster, resource, object, payload, title, description, onClose }: { cluster: K8sCluster; resource: K8sResource; object: K8sObject; payload: ActionPayload; title: string; description?: string; onClose: () => void }) {
  const action = useAction(cluster, resource, object);
  return <ChangeReview title={title} description={description} preview={() => action.preview(payload)} apply={(options) => action.apply(payload, options)} onClose={onClose} />;
}

function ScaleDialog({ cluster, resource, object, onClose }: { cluster: K8sCluster; resource: K8sResource; object: K8sObject; onClose: () => void }) {
  const [replicas, setReplicas] = useState<number>(object.spec?.replicas ?? 1);
  const [review, setReview] = useState(false);
  // The count before the change, kept from when the dialog opened: the object
  // refreshes after the change and read "2 → 2" (found in acceptance, r390).
  const [from] = useState<number>(object.spec?.replicas ?? 1);
  // An autoscaler would undo a manual count: change its range instead.
  const namespace = meta(object).namespace || "";
  const autoscalers = useV8Query(`k8s-hpa:${cluster.id}:${namespace}`, async (signal) => ((await v8Api.listK8sResources(cluster.id, "horizontalpodautoscalers", { signal, query: { namespace } })).items || []) as K8sObject[], [cluster.id, namespace]);
  const autoscaler = (autoscalers.data || []).find((item) => item.spec?.scaleTargetRef?.kind === resource.kind && item.spec?.scaleTargetRef?.name === meta(object).name);
  if (autoscaler) return <AutoscalerDialog cluster={cluster} autoscaler={autoscaler} onClose={onClose} />;
  if (review) return <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: "scale", replicas }} title={localize("副本数 {from} → {to}", "Replicas {from} → {to}", { from, to: replicas })} description={localize("只修改副本数，不会重新部署已有的 Pod。", "Only the replica count changes; existing pods are not redeployed.")} onClose={onClose} />;
  return (
    <SmallDialog title={localize("调整副本数", "Scale")} onClose={onClose} onNext={() => setReview(true)} disabled={replicas === (object.spec?.replicas ?? 1)}>
      <label className="block space-y-1 text-sm">
        <span className="font-medium">{localize("副本数", "Replicas")}</span>
        <Input type="number" min={0} max={1000} className={`w-auto ${field}`} value={replicas} onChange={(event) => setReplicas(Math.max(0, Number(event.target.value) || 0))} />
      </label>
      {resource.kind === "StatefulSet" && <p className="text-xs text-muted-foreground">{localize("有状态负载缩容后，多出来的副本的存储申请会保留，可以在存储页清理。", "Claims of removed StatefulSet replicas are kept; clean them up on the storage page.")}</p>}
    </SmallDialog>
  );
}

function AutoscalerDialog({ cluster, autoscaler, onClose }: { cluster: K8sCluster; autoscaler: K8sObject; onClose: () => void }) {
  const [min, setMin] = useState<number>(autoscaler.spec?.minReplicas ?? 1);
  const [max, setMax] = useState<number>(autoscaler.spec?.maxReplicas ?? 1);
  const cpuBefore = utilizationTarget(autoscaler, "cpu") ?? 0;
  const memoryBefore = utilizationTarget(autoscaler, "memory") ?? 0;
  const [cpu, setCpu] = useState<number>(cpuBefore);
  const [memory, setMemory] = useState<number>(memoryBefore);
  const [review, setReview] = useState(false);
  const targetsChanged = cpu !== cpuBefore || memory !== memoryBefore;
  const metrics = withUtilizationTargets(autoscaler.spec?.metrics, cpu, memory);
  // Targets are only sent when they change, so an autoscaler driven by
  // custom metrics alone keeps them untouched.
  const objects = [{ apiVersion: "autoscaling/v2", kind: "HorizontalPodAutoscaler", metadata: { name: meta(autoscaler).name, namespace: meta(autoscaler).namespace }, spec: { scaleTargetRef: autoscaler.spec?.scaleTargetRef, minReplicas: min, maxReplicas: max, ...(targetsChanged ? { metrics } : {}) } }];
  const percent = (value: number) => value > 0 ? value + "%" : "—";
  if (review) {
    return (
      <ChangeReview
        title={localize("自动伸缩 {from} → {to}", "Autoscaling {from} → {to}", { from: String(autoscaler.spec?.minReplicas ?? 1) + "–" + String(autoscaler.spec?.maxReplicas) + (targetsChanged ? " CPU " + percent(cpuBefore) + " / " + localize("内存", "memory") + " " + percent(memoryBefore) : ""), to: String(min) + "–" + String(max) + (targetsChanged ? " CPU " + percent(cpu) + " / " + localize("内存", "memory") + " " + percent(memory) : "") })}
        preview={async () => {
          const response = await v8Api.planK8sChange(cluster.id, { objects });
          if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
          return response.plan as Plan;
        }}
        apply={async ({ digest, confirmed, takeOver }) => {
          const response = await v8Api.applyK8sChange(cluster.id, { objects, digest, confirmed, takeOver });
          if (!response.success) throw new Error(response.message || "apply failed");
          return (response.results || []) as ApplyResult[];
        }}
        onClose={onClose}
      />
    );
  }
  const current = autoscaler.status?.currentReplicas;
  const valid = min >= 1 && max >= min && max <= 1000 && cpu >= 0 && cpu <= 100 && memory >= 0 && memory <= 100 && metrics.length > 0;
  const unchanged = min === (autoscaler.spec?.minReplicas ?? 1) && max === autoscaler.spec?.maxReplicas && !targetsChanged;
  const usage = (name: "cpu" | "memory") => {
    const value = currentUtilization(autoscaler, name);
    return value !== undefined ? localize("当前 {n}%", "now {n}%", { n: value }) : "";
  };
  const target = (label: string, value: number, set: (value: number) => void, name: "cpu" | "memory") => (
    <label className="block space-y-1 text-sm">
      <span className="font-medium">{label}</span>
      <Input type="number" min={0} max={100} className={`w-auto ${field}`} value={value} onChange={(event) => set(Math.min(100, Math.max(0, Math.round(Number(event.target.value) || 0))))} />
      <span className="block text-xs text-muted-foreground">{[value > 0 ? localize("平均超过 {n}% 时扩容", "Scale out above {n}% on average", { n: value }) : localize("不按它伸缩", "Not used"), usage(name)].filter(Boolean).join(" · ")}</span>
    </label>
  );
  return (
    <SmallDialog title={localize("调整自动伸缩", "Autoscaling")} onClose={onClose} onNext={() => setReview(true)} disabled={!valid || unchanged}>
      <p className="text-xs text-muted-foreground">{localize("副本数由自动伸缩 {name} 控制{current}，手动修改会被改回，这里改它的上下限。", "Replicas are controlled by autoscaler {name}{current}; change its range here.", { name: meta(autoscaler).name || "", current: current !== undefined ? localize("（当前 {n} 个）", " (now {n})", { n: current }) : "" })}</p>
      <div className="grid grid-cols-2 gap-3">
        <label className="block space-y-1 text-sm"><span className="font-medium">{localize("最少副本", "Minimum")}</span><Input type="number" min={1} className={`w-auto ${field}`} value={min} onChange={(event) => setMin(Math.max(1, Number(event.target.value) || 1))} /></label>
        <label className="block space-y-1 text-sm"><span className="font-medium">{localize("最多副本", "Maximum")}</span><Input type="number" min={1} className={`w-auto ${field}`} value={max} onChange={(event) => setMax(Math.max(1, Number(event.target.value) || 1))} /></label>
        {target(localize("CPU 目标使用率 %", "CPU target %"), cpu, setCpu, "cpu")}
        {target(localize("内存目标使用率 %", "Memory target %"), memory, setMemory, "memory")}
      </div>
      <p className="text-xs text-muted-foreground">{localize("使用率按容器的资源预留计算，容器没有设置预留时这项不起作用；填 0 表示不按它伸缩，至少保留一项。", "Utilization is measured against the containers' requests and has no effect without them; 0 turns a target off, and at least one must stay.")}</p>
      {max < min && <p className="text-xs text-destructive">{localize("最多副本不能小于最少副本", "Maximum must not be below minimum")}</p>}
    </SmallDialog>
  );
}

function ImageDialog({ cluster, resource, object, onClose }: { cluster: K8sCluster; resource: K8sResource; object: K8sObject; onClose: () => void }) {
  const spec = resource.kind === "CronJob" ? object.spec?.jobTemplate?.spec?.template?.spec : object.spec?.template?.spec;
  const containers: K8sObject[] = spec?.containers || [];
  const [container, setContainer] = useState(containers[0]?.name || "");
  const current = containers.find((item) => item.name === container)?.image || "";
  const [image, setImage] = useState(current);
  const [review, setReview] = useState(false);
  if (review) return <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: "image", container, image: image.trim() }} title={localize("更新镜像", "Update image")} description={localize("会按负载的更新方式逐步替换 Pod，失败时可以在「历史与回滚」里一键回到上一个版本。", "Pods are replaced per the update strategy; roll back from History if it fails.")} onClose={onClose} />;
  return (
    <SmallDialog title={localize("更新镜像", "Update image")} onClose={onClose} onNext={() => setReview(true)} disabled={!image.trim() || image.trim() === current}>
      {containers.length > 1 && (
        <label className="block space-y-1 text-sm">
          <span className="font-medium">{localize("容器", "Container")}</span>
          <Select className={`w-auto ${field}`} value={container} onChange={(event) => { setContainer(event.target.value); setImage(containers.find((item) => item.name === event.target.value)?.image || ""); }}>
            {containers.map((item) => <option key={item.name} value={item.name}>{item.name}</option>)}
          </Select>
        </label>
      )}
      <label className="block space-y-1 text-sm">
        <span className="font-medium">{localize("新镜像", "New image")}</span>
        <Input className={`w-auto ${field}`} value={image} onChange={(event) => setImage(event.target.value)} />
        <span className="block text-xs text-muted-foreground">{localize("当前：", "Current: ")}{current}</span>
      </label>
    </SmallDialog>
  );
}

function HistoryDialog({ cluster, resource, object, onClose }: { cluster: K8sCluster; resource: K8sResource; object: K8sObject; onClose: () => void }) {
  const history = useV8Query(`k8s-history:${cluster.id}:${resource.name}:${meta(object).namespace}:${meta(object).name}`, async (signal) => {
    const response = await v8Api.getK8sHistory(cluster.id, { signal, query: { resource: resource.name, namespace: meta(object).namespace || "", name: meta(object).name || "" } });
    return {
      revisions: (response.revisions || []) as Array<{ revision: number; created: string; images: string[]; current: boolean; cause?: string; replicas: number }>,
      changes: (response.changes || []) as Array<{ id: string; user: string; action: string; verb: string; summary: string; diff?: string; at: string }>,
    };
  }, [cluster.id, resource.name, meta(object).name]);
  const [target, setTarget] = useState<number | null>(null);
  const [opened, setOpened] = useState("");
  const { t } = useI18n();
  if (target !== null) return <QuickReview cluster={cluster} resource={resource} object={object} payload={{ action: "rollback", revision: target }} title={localize("回滚到版本 {n}", "Roll back to revision {n}", { n: target })} onClose={onClose} />;
  return (
    <Dialog open onOpenChange={(value) => !value && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{localize("版本历史", "Revision history")}</DialogTitle>
          <DialogDescription>{localize("来自集群自己保存的版本记录（默认保留最近 10 个）。回滚同样会先预览变化。", "From the cluster's own records (the last 10 by default). Rollbacks are previewed too.")}</DialogDescription>
        </DialogHeader>
        <DialogBody>
          {history.loading && !history.data && <p className="text-sm text-muted-foreground">{localize("加载中…", "Loading…")}</p>}
          {history.error && <p className="text-sm text-destructive">{String(history.error)}</p>}
          <ul className="divide-y rounded-lg border">
            {(history.data?.revisions || []).map((item) => (
              <li key={item.revision} className="flex items-center justify-between gap-3 px-3 py-2 text-sm">
                <div className="min-w-0">
                  <p className="flex items-center gap-2 font-medium">#{item.revision} {item.current && <Badge variant="success">{localize("当前", "current")}</Badge>}</p>
                  <p className="truncate font-mono text-xs text-muted-foreground">{item.images.join(", ")}</p>
                  <p className="text-xs text-muted-foreground">{age(item.created)}{item.cause ? ` · ${item.cause}` : ""}</p>
                </div>
                {!item.current && <Button size="sm" variant="outline" onClick={() => setTarget(item.revision)}>{localize("回滚到此版本", "Roll back")}</Button>}
              </li>
            ))}
          </ul>
          {Boolean(history.data?.changes.length) && (
            <section className="mt-4 space-y-2">
              <p className="text-sm font-medium">{t("k8sHistory.changesTitle")}</p>
              {history.data!.changes.some((change) => change.action === "outside") && <p className="text-xs text-muted-foreground">{t("k8sHistory.outsideHint")}</p>}
              <ul className="divide-y rounded-lg border">
                {history.data!.changes.map((change) => (
                  <li key={change.id} className="px-3 py-2 text-sm">
                    <PlainButton type="button" className="flex w-full items-center justify-between gap-3 text-left" onClick={() => setOpened(opened === change.id ? "" : change.id)} disabled={!change.diff}>
                      <span className="min-w-0">
                        <span className="font-medium">{change.user}</span>
                        <span className="text-muted-foreground"> · {t(change.verb === "create" ? "k8sHistory.verb_create" : change.verb === "delete" || change.verb === "deletecollection" ? "k8sHistory.verb_delete" : "k8sHistory.verb_update")} · {change.action === "outside" ? <Badge variant="warning">{t("k8sHistory.outside")}</Badge> : change.action.replace(/^k8s\./, "")}</span>
                        {change.summary && <span className="block truncate font-mono text-xs text-muted-foreground">{change.summary}</span>}
                      </span>
                      <span className="shrink-0 text-xs text-muted-foreground">{age(change.at)}</span>
                    </PlainButton>
                    {opened === change.id && change.diff && <pre className="mt-2 max-h-64 overflow-auto rounded bg-muted p-2 font-mono text-xs">{change.diff}</pre>}
                  </li>
                ))}
              </ul>
            </section>
          )}
        </DialogBody>
        <DialogFooter><Button variant="outline" onClick={onClose}>{localize("关闭", "Close")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Editable YAML of one object (status and server fields removed). */
export function editableObject(object: K8sObject) {
  const copy = structuredClone(object);
  delete copy.status;
  for (const key of ["uid", "resourceVersion", "generation", "creationTimestamp", "managedFields", "selfLink"]) delete copy.metadata?.[key];
  if (copy.metadata?.annotations) {
    delete copy.metadata.annotations["kubectl.kubernetes.io/last-applied-configuration"];
    delete copy.metadata.annotations["deployment.kubernetes.io/revision"];
    delete copy.metadata.annotations["server-panel.io/task"];
    if (!Object.keys(copy.metadata.annotations).length) delete copy.metadata.annotations;
  }
  return copy;
}

export function YamlEdit({ cluster, object, initial, title, onClose }: { cluster: K8sCluster; object?: K8sObject; initial?: string; title?: string; onClose: () => void }) {
  const loaded = useV8Query(`k8s-edit-yaml:${cluster.id}:${meta(object || {}).uid || "new"}`, async () => {
    if (!object) return initial || "";
    const response = await v8Api.convertK8sYAML({ objects: [editableObject(object)] });
    return response.yaml || "";
  }, [cluster.id, meta(object || {}).uid]);
  const [text, setText] = useState<string | null>(null);
  const [review, setReview] = useState(false);
  const value = text ?? loaded.data ?? "";
  const hidden = value.includes("[REDACTED]");
  if (review) return (
    <ChangeReview
      title={title || localize("提交 YAML", "Apply YAML")}
      preview={async () => {
        const response = await v8Api.planK8sChange(cluster.id, { yaml: value });
        if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
        return response.plan as Plan;
      }}
      apply={async (options) => {
        const response = await v8Api.applyK8sChange(cluster.id, { yaml: value, ...options });
        if (!response.success) throw new Error(response.message || "apply failed");
        return (response.results || []) as ApplyResult[];
      }}
      onClose={() => setReview(false)}
      onApplied={() => window.setTimeout(onClose, 1500)}
    />
  );
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-3xl [&>*]:min-w-0">
        <DialogHeader>
          <DialogTitle>{title || (object ? localize("编辑 {name}", "Edit {name}", { name: meta(object).name || "" }) : localize("导入 YAML", "Apply YAML"))}</DialogTitle>
          <DialogDescription>{localize("提交前会先试运行并显示差异。面板只修改你写出的字段，别处（如 kubectl）管理的字段需要确认接管。", "Dry-run and diff come first. Only the fields you write are changed; fields managed elsewhere need your consent to take over.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-2">
          <Textarea rows={22} className="font-mono text-xs" value={value} onChange={(event) => setText(event.target.value)} spellCheck={false} placeholder={"apiVersion: v1\nkind: ConfigMap\n…"} />
          {hidden && <p className="text-xs text-warning">{localize("YAML 里有被隐藏的值 [REDACTED]：请填入真实值，或删掉那一行（删掉的字段保持集群里的原值不变）。", "The YAML has hidden values ([REDACTED]): enter real values or delete those lines.")}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={!value.trim() || hidden} onClick={() => setReview(true)}>{localize("预览变更", "Preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function SmallDialog({ title, onClose, onNext, disabled, children }: { title: string; onClose: () => void; onNext: () => void; disabled?: boolean; children: React.ReactNode }) {
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader><DialogTitle>{title}</DialogTitle></DialogHeader>
        <DialogBody className="space-y-3">{children}</DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={disabled} onClick={onNext}>{localize("预览变更", "Preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

