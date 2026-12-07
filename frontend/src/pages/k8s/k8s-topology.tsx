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
import "@/i18n/pages/k8s-topology";
import { translate } from "@/i18n";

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
  if (!owner) return translate("k8sTopology.standalone");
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
        <p className="flex items-center gap-1.5 font-medium"><Network className="h-4 w-4" />{translate("k8sTopology.clusterMap")}</p>
        <span className="text-xs text-muted-foreground">{translate("k8sTopology.eachTileIsA")}</span>
        <div className="ml-auto flex flex-wrap items-center gap-2 text-xs">
          <Select className="w-auto h-8 rounded-md border bg-background px-2" value={namespace} onChange={(event) => setNamespace(event.target.value)} aria-label={translate("k8sTopology.namespace")}>
            <option value="">{translate("k8sTopology.allNamespaces")}</option>
            {namespaces.map((item) => <option key={item} value={item}>{item}</option>)}
          </Select>
          <label className="flex items-center gap-1.5"><Checkbox checked={hideSystem} onChange={(event) => setHideSystem(event.target.checked)} />{translate("k8sTopology.hideSystem")}</label>
        </div>
      </div>
      <div className="flex flex-wrap gap-3 text-xs text-muted-foreground">
        {([["success", translate("k8sTopology.running")], ["warning", translate("k8sTopology.startingNotReady")], ["danger", translate("k8sTopology.failing")], ["secondary", translate("k8sTopology.completed")]] as Array<[Tone, string]>).map(([tone, label]) => (
          <span key={tone} className="inline-flex items-center gap-1.5"><span className={cn("h-3 w-3 rounded-sm", toneClass[tone])} />{label} {counts[tone]}</span>
        ))}
      </div>
      {pods.error && !pods.synced && <p className="rounded-md bg-destructive/10 px-3 py-2 text-xs text-destructive">{pods.error}</p>}
      {!pods.synced && !pods.error && <p className="text-xs text-muted-foreground">{translate("k8sTopology.readingPods")}</p>}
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
                <span className="text-muted-foreground">{roles || translate("k8sTopology.worker")} · {items.length} Pod</span>
              </div>
              <PodTiles pods={items} onSelect={setSelected} />
            </div>
          );
        })}
        {waiting.length > 0 && (
          <div className="rounded-lg border border-dashed border-warning/60 p-3">
            <p className="mb-2 text-xs font-medium text-warning">{translate("k8sTopology.waitingForANode")} · {waiting.length}</p>
            <PodTiles pods={waiting} onSelect={setSelected} />
          </div>
        )}
      </div>
      {current && <PodSheet cluster={cluster} pod={current} onClose={() => setSelected(null)} />}
    </section>
  );
}

function PodTiles({ pods, onSelect }: { pods: K8sObject[]; onSelect: (pod: K8sObject) => void }) {
  if (!pods.length) return <p className="text-xs text-muted-foreground">{translate("k8sTopology.noPods")}</p>;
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
        ? translate("k8sTopology.deletePodManagesIt", { name, owner: ownerOf(pod) })
        : translate("k8sTopology.deletePodNothingManages", { name }),
      { title: owned ? translate("k8sTopology.recreateThePod") : translate("k8sTopology.deleteThePod"), confirmLabel: owned ? translate("k8sTopology.deleteAndRecreate") : translate("k8sTopology.delete"), destructive: true },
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
        const unlock = await confirm(translate("k8sTopology.isAReadOnly", { ns: namespace }), { title: translate("k8sTopology.unlockTheSystemNamespace"), confirmLabel: translate("k8sTopology.unlockAndContinue"), destructive: true });
        if (!unlock) return;
        await unlockNamespace(cluster.id, namespace);
        await run();
      }
      toast(owned ? translate("k8sTopology.deletedANewPod") : translate("k8sTopology.deleted"));
      onClose();
    } catch (reason) {
      toast(translate("k8sTopology.deleteFailed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const rows: Array<[string, string]> = [
    [translate("k8sTopology.namespace"), namespace],
    [translate("k8sTopology.owner"), ownerOf(pod)],
    [translate("k8sTopology.node"), pod.spec?.nodeName || translate("k8sTopology.notScheduled")],
    ["IP", pod.status?.podIP || "—"],
    [translate("k8sTopology.restarts"), String(restarts(pod))],
    [translate("k8sTopology.age"), age(meta(pod).creationTimestamp)],
    [translate("k8sTopology.images"), images(pod).join(", ")],
  ];
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className={logs ? "max-w-4xl" : "max-w-lg"}>
        <DialogHeader>
          <DialogTitle className="flex flex-wrap items-center gap-2 pr-6"><span className="min-w-0 break-all">{name}</span><Badge variant={status.tone}>{status.text}</Badge></DialogTitle>
          <DialogDescription>{translate("k8sTopology.podDetails")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          <dl className="grid grid-cols-[6rem_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-sm">
            {rows.map(([label, value]) => <div key={label} className="contents"><dt className="text-muted-foreground">{label}</dt><dd className="break-all">{value}</dd></div>)}
          </dl>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" onClick={() => setLogs((value) => !value)}><FileText className="h-4 w-4" />{logs ? translate("k8sTopology.hideLogs") : translate("k8sTopology.logs")}</Button>
            <Button size="sm" variant="outline" className="text-destructive" disabled={busy} onClick={() => void remove()}>
              {owned ? <RotateCcw className="h-4 w-4" /> : <Trash2 className="h-4 w-4" />}{owned ? translate("k8sTopology.recreate") : translate("k8sTopology.delete")}
            </Button>
          </div>
          {logs && containers.length > 0 && <div className="h-[50vh] min-h-64"><K8sLogs cluster={cluster} namespace={namespace} pod={name} containers={containers} /></div>}
        </DialogBody>
        {confirmDialog}
      </DialogContent>
    </Dialog>
  );
}
