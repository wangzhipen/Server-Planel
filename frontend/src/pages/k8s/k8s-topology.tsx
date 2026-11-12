import { useMemo, useState } from "react";
import { FileText, Network, RotateCcw, Server, Trash2 } from "lucide-react";

import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { localize, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { useK8sLive, useSession } from "./k8s-data";
import { age, images, meta, nodeReady, podStatus, restarts, type K8sCluster, type K8sObject, type Tone } from "./k8s-format";
import { K8sLogs } from "./k8s-logs";
import { isSystemLockError, SYSTEM_NAMESPACES, unlockNamespace } from "./k8s-unlock";
import { Checkbox } from "@/components/ui/checkbox";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

const toneClass: Record<Tone, string> = {
  success: "bg-success/80 hover:bg-success",
  warning: "bg-warning/80 hover:bg-warning",
  danger: "bg-destructive/80 hover:bg-destructive",
  secondary: "bg-muted-foreground/40 hover:bg-muted-foreground/60",
};

/** The workload a pod belongs to: a ReplicaSet's hash suffix is dropped so
 * a Deployment's pods group under the Deployment's name. */
export function ownerOf(pod: K8sObject) {
  const owner = meta(pod).ownerReferences?.[0];
  if (!owner) return localize("独立 Pod", "Standalone");
  if (owner.kind === "ReplicaSet") return owner.name.replace(/-[a-z0-9]{6,10}$/, "");
  return owner.name;
}

/** A map of the cluster: one lane per node with its pods as coloured tiles,
 * plus pods still waiting for a node. Clicking a tile opens the pod. */
export function ClusterMap({ cluster }: { cluster: K8sCluster }) {
  const pods = useK8sLive(cluster.id, "pods", "");
  const nodes = useK8sLive(cluster.id, "nodes", "");
  const [namespace, setNamespace] = useState("");
  const [hideSystem, setHideSystem] = useState(false);
  const [selected, setSelected] = useState<K8sObject | null>(null);
  const namespaces = useMemo(() => [...new Set(pods.items.map((pod) => meta(pod).namespace || ""))].filter(Boolean).sort(), [pods.items]);
  const shown = pods.items.filter((pod) => {
    const ns = meta(pod).namespace || "";
    return (!namespace || ns === namespace) && !(hideSystem && SYSTEM_NAMESPACES.has(ns));
  });
  const lanes = useMemo(() => {
    const byNode = new Map<string, K8sObject[]>();
    for (const pod of shown) {
      const node = pod.spec?.nodeName || "";
      byNode.set(node, [...(byNode.get(node) || []), pod]);
    }
    return byNode;
  }, [shown]);
  const sortedNodes = [...nodes.items].sort((a, b) => (meta(a).name || "").localeCompare(meta(b).name || ""));
  const waiting = lanes.get("") || [];
  const counts = shown.reduce((sum, pod) => { sum[podStatus(pod).tone] += 1; return sum; }, { success: 0, warning: 0, danger: 0, secondary: 0 } as Record<Tone, number>);
  const current = selected ? pods.items.find((pod) => meta(pod).uid === meta(selected).uid) || selected : null;

  return (
    <section className="space-y-3 rounded-xl border bg-card p-4">
      <div className="flex flex-wrap items-center gap-2">
        <p className="flex items-center gap-1.5 font-medium"><Network className="h-4 w-4" />{localize("集群地图", "Cluster map")}</p>
        <span className="text-xs text-muted-foreground">{localize("每个色块是一个 Pod，点击查看日志、重建或删除", "Each tile is a pod; click it for logs, recreate or delete")}</span>
        <div className="ml-auto flex flex-wrap items-center gap-2 text-xs">
          <Select className="w-auto h-8 rounded-md border bg-background px-2" value={namespace} onChange={(event) => setNamespace(event.target.value)} aria-label={localize("命名空间", "Namespace")}>
            <option value="">{localize("全部命名空间", "All namespaces")}</option>
            {namespaces.map((item) => <option key={item} value={item}>{item}</option>)}
          </Select>
          <label className="flex items-center gap-1.5"><Checkbox checked={hideSystem} onChange={(event) => setHideSystem(event.target.checked)} />{localize("隐藏系统组件", "Hide system")}</label>
        </div>
      </div>
      <div className="flex flex-wrap gap-3 text-xs text-muted-foreground">
        {([["success", localize("运行正常", "Running")], ["warning", localize("启动中 / 未就绪", "Starting / not ready")], ["danger", localize("异常", "Failing")], ["secondary", localize("已完成", "Completed")]] as Array<[Tone, string]>).map(([tone, label]) => (
          <span key={tone} className="inline-flex items-center gap-1.5"><span className={cn("h-3 w-3 rounded-sm", toneClass[tone])} />{label} {counts[tone]}</span>
        ))}
      </div>
      {pods.error && !pods.synced && <p className="rounded-md bg-destructive/10 px-3 py-2 text-xs text-destructive">{pods.error}</p>}
      {!pods.synced && !pods.error && <p className="text-xs text-muted-foreground">{localize("正在读取 Pod…", "Reading pods…")}</p>}
      <div className="grid gap-3 lg:grid-cols-2">
        {sortedNodes.map((node) => {
          const name = meta(node).name || "";
          const ready = nodeReady(node);
          const items = lanes.get(name) || [];
          const roles = Object.keys(meta(node).labels || {}).filter((label) => label.startsWith("node-role.kubernetes.io/")).map((label) => label.split("/")[1]).join(", ");
          return (
            <div key={name} className="rounded-lg border bg-background/60 p-3">
              <div className="mb-2 flex flex-wrap items-center gap-2 text-xs">
                <Server className="h-4 w-4 text-muted-foreground" />
                <span className="font-medium">{name}</span>
                <Badge variant={ready.tone}>{ready.text}</Badge>
                <span className="text-muted-foreground">{roles || localize("工作节点", "worker")} · {items.length} Pod</span>
              </div>
              <PodTiles pods={items} onSelect={setSelected} />
            </div>
          );
        })}
        {waiting.length > 0 && (
          <div className="rounded-lg border border-dashed border-warning/60 p-3">
            <p className="mb-2 text-xs font-medium text-warning">{localize("等待调度（还没有分配到节点）", "Waiting for a node")} · {waiting.length}</p>
            <PodTiles pods={waiting} onSelect={setSelected} />
          </div>
        )}
      </div>
      {current && <PodSheet cluster={cluster} pod={current} onClose={() => setSelected(null)} />}
    </section>
  );
}

function PodTiles({ pods, onSelect }: { pods: K8sObject[]; onSelect: (pod: K8sObject) => void }) {
  if (!pods.length) return <p className="text-xs text-muted-foreground">{localize("没有 Pod", "No pods")}</p>;
  const groups = new Map<string, K8sObject[]>();
  for (const pod of pods) groups.set(ownerOf(pod), [...(groups.get(ownerOf(pod)) || []), pod]);
  return (
    <div className="flex flex-wrap gap-x-4 gap-y-2">
      {[...groups.entries()].sort(([a], [b]) => a.localeCompare(b)).map(([owner, items]) => (
        <div key={owner} className="min-w-0">
          <p className="mb-1 max-w-[12rem] truncate text-micro text-muted-foreground" title={owner}>{owner}</p>
          <div className="flex flex-wrap gap-1">
            {items.map((pod) => {
              const status = podStatus(pod);
              return (
                <PlainButton key={meta(pod).uid || meta(pod).name} type="button" onClick={() => onSelect(pod)}
                  title={`${meta(pod).namespace}/${meta(pod).name} · ${status.text}`}
                  aria-label={`${meta(pod).name} ${status.text}`}
                  className={cn("h-6 w-6 rounded-md transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring", toneClass[status.tone], restarts(pod) > 2 && "ring-2 ring-destructive/60 ring-offset-1 ring-offset-background")} />
              );
            })}
          </div>
        </div>
      ))}
    </div>
  );
}

export function PodSheet({ cluster, pod, onClose }: { cluster: K8sCluster; pod: K8sObject; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const session = useSession();
  const admin = session.data?.user?.role === "admin";
  const [logs, setLogs] = useState(false);
  const [busy, setBusy] = useState(false);
  const name = meta(pod).name || "";
  const namespace = meta(pod).namespace || "";
  const status = podStatus(pod);
  const owned = Boolean(meta(pod).ownerReferences?.length);
  const containers: string[] = (pod.spec?.containers || []).map((item: { name: string }) => item.name);
  const remove = async () => {
    const ok = await confirm(
      owned
        ? localize("删除 Pod {name}。它由 {owner} 管理，删除后会自动创建一个新的（相当于重启）。", "Delete pod {name}. {owner} manages it and creates a new one (a restart).", { name, owner: ownerOf(pod) })
        : localize("删除 Pod {name}。它没有控制器管理，删除后不会重建。", "Delete pod {name}. Nothing manages it, so it is not recreated.", { name }),
      { title: owned ? localize("重建 Pod？", "Recreate the pod?") : localize("删除 Pod？", "Delete the pod?"), confirmLabel: owned ? localize("删除并重建", "Delete and recreate") : localize("删除", "Delete"), destructive: true },
    );
    if (!ok) return;
    setBusy(true);
    const run = async () => {
      const response = await v8Api.deleteK8sObject(cluster.id, { resource: "pods", namespace, name, confirmDataLoss: false, confirmName: "" });
      if (!response.success) throw new Error((response as { message?: string }).message || "delete failed");
    };
    try {
      try {
        await run();
      } catch (reason) {
        const message = errorMessage(reason, t);
        if (!admin || !isSystemLockError(message)) throw reason;
        const unlock = await confirm(localize("{ns} 是系统命名空间，默认只读。临时解锁 15 分钟并继续？", "{ns} is a read-only system namespace. Unlock it for 15 minutes and continue?", { ns: namespace }), { title: localize("解锁系统命名空间？", "Unlock the system namespace?"), confirmLabel: localize("解锁并继续", "Unlock and continue"), destructive: true });
        if (!unlock) return;
        await unlockNamespace(cluster.id, namespace);
        await run();
      }
      toast(owned ? localize("已删除，正在重建", "Deleted; a new pod is starting") : localize("已删除", "Deleted"));
      onClose();
    } catch (reason) {
      toast(localize("删除失败", "Delete failed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const rows: Array<[string, string]> = [
    [localize("命名空间", "Namespace"), namespace],
    [localize("所属", "Owner"), ownerOf(pod)],
    [localize("节点", "Node"), pod.spec?.nodeName || localize("未调度", "Not scheduled")],
    ["IP", pod.status?.podIP || "—"],
    [localize("重启", "Restarts"), String(restarts(pod))],
    [localize("已运行", "Age"), age(meta(pod).creationTimestamp)],
    [localize("镜像", "Images"), images(pod).join(", ")],
  ];
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className={logs ? "max-w-4xl" : "max-w-lg"}>
        <DialogHeader>
          <DialogTitle className="flex flex-wrap items-center gap-2 pr-6"><span className="min-w-0 break-all">{name}</span><Badge variant={status.tone}>{status.text}</Badge></DialogTitle>
          <DialogDescription>{localize("Pod 详情", "Pod details")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          <dl className="grid grid-cols-[6rem_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-sm">
            {rows.map(([label, value]) => <div key={label} className="contents"><dt className="text-muted-foreground">{label}</dt><dd className="break-all">{value}</dd></div>)}
          </dl>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" onClick={() => setLogs((value) => !value)}><FileText className="h-4 w-4" />{logs ? localize("收起日志", "Hide logs") : localize("查看日志", "Logs")}</Button>
            <Button size="sm" variant="outline" className="text-destructive" disabled={busy} onClick={() => void remove()}>
              {owned ? <RotateCcw className="h-4 w-4" /> : <Trash2 className="h-4 w-4" />}{owned ? localize("删除并重建", "Recreate") : localize("删除", "Delete")}
            </Button>
          </div>
          {logs && containers.length > 0 && <div className="h-[50vh] min-h-64"><K8sLogs cluster={cluster} namespace={namespace} pod={name} containers={containers} /></div>}
        </DialogBody>
        {confirmDialog}
      </DialogContent>
    </Dialog>
  );
}
