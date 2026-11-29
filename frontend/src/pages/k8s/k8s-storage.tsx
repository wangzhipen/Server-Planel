import { EmptyState } from "@/components/ui/states";
import { useState } from "react";
import { ArrowRight, HardDrive, RefreshCw } from "lucide-react";

import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { invalidateAsyncCache, useV8Query } from "@/hooks/use-v8-query";
import { localize } from "@/i18n";
import { cn } from "@/lib/utils";
import { formatBytes, type K8sCluster } from "./k8s-format";
import { PlainButton } from "@/components/ui/plain-button";

type Claim = { namespace: string; name: string; phase: string; requested: string; capacity?: string; class?: string; accessModes: string[]; volume?: string; pods: string[]; owner?: string; leftover?: boolean; usedBytes?: number; usageSource?: string; usagePercent?: number; expandable: boolean };
type Volume = { name: string; phase: string; capacity: string; class?: string; reclaimPolicy: string; claim?: string; driver: string; node?: string; path?: string };
type Storage = { classes: Array<{ name: string; provisioner: string; default: boolean; expandable: boolean; reclaimPolicy: string; bindingMode: string }>; volumes: Volume[]; claims: Claim[]; disks?: Array<{ path: string; total: number; available: number }>; notes?: string[]; errors?: string[]; unmeasured?: number; canMeasure?: boolean };

const accessLabel = (mode: string) => mode === "ReadWriteOnce" ? localize("单节点读写", "RWO") : mode === "ReadWriteMany" ? localize("多节点读写", "RWX") : mode === "ReadOnlyMany" ? localize("多节点只读", "ROX") : mode === "ReadWriteOncePod" ? localize("单 Pod 读写", "RWOP") : mode;

/** Storage at a glance: usage, leftovers and what mounts what. */
export function StorageMap({ cluster, onOpenClaim }: { cluster: K8sCluster; onOpenClaim?: (namespace: string, name: string) => void }) {
  const key = `k8s-storage:${cluster.id}`;
  const storage = useV8Query(key, async (signal) => (await v8Api.getK8sStorage(cluster.id, { signal })).storage as Storage, [cluster.id], { timeoutMs: 90_000, staleWhileRevalidate: true });
  const [measuring, setMeasuring] = useState(false);
  const [confirm, confirmDialog] = useConfirm();
  const refresh = async () => {
    await v8Api.getK8sStorage(cluster.id, { query: { refresh: "1" } }).catch(() => undefined);
    invalidateAsyncCache(key);
    storage.reload();
  };
  const measure = async () => {
    const ok = await confirm(
      localize("会在存放这些本地存储的每个节点上启动一个只读的临时 Pod（busybox，统计完立即删除）来统计用量，结果保留 30 分钟。", "A short-lived read-only pod (busybox, removed right after) runs on each node holding these local volumes to measure them; the result is kept for 30 minutes."),
      { title: localize("在节点上统计用量？", "Measure usage on the nodes?"), confirmLabel: localize("开始统计", "Measure") },
    );
    if (!ok) return;
    setMeasuring(true);
    try {
      await v8Api.getK8sStorage(cluster.id, { query: { measure: "1" } }).catch(() => undefined);
      invalidateAsyncCache(key);
      storage.reload();
    } finally {
      setMeasuring(false);
    }
  };
  const data = storage.data;
  if (storage.error && !data) return <ErrorNotice error={storage.error} onRetry={storage.reload} />;
  if (!data) return <EmptyState title={localize("正在扫描存储（会在节点上统计实际用量）…", "Scanning storage (measuring usage on the node)…")} className="py-6" />;
  const leftovers = data.claims.filter((claim) => claim.leftover);
  const full = data.claims.filter((claim) => (claim.usagePercent || 0) >= 85);
  const pending = data.claims.filter((claim) => claim.phase === "Pending");
  const byVolume = new Map(data.volumes.map((volume) => [volume.name, volume]));
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        {full.length > 0 && <Badge variant="danger">{localize("{n} 个存储使用超过 85%", "{n} claims over 85%", { n: full.length })}</Badge>}
        {pending.length > 0 && <Badge variant="warning">{localize("{n} 个存储申请等待绑定", "{n} claims pending", { n: pending.length })}</Badge>}
        {leftovers.length > 0 && <Badge variant="warning">{localize("{n} 个缩容后遗留的存储申请", "{n} leftover claims", { n: leftovers.length })}</Badge>}
        <Button size="sm" variant="ghost" className="ml-auto" onClick={refresh}><RefreshCw className={cn("h-4 w-4", storage.loading && "animate-spin")} />{localize("重新统计用量", "Measure again")}</Button>
      </div>
      {data.unmeasured ? (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-dashed p-3 text-xs text-muted-foreground">
          <span>{localize("{n} 个本地存储在面板 Agent 所在主机以外的节点上，还没有用量数据。", "{n} local volumes are on nodes other than the Agent's host and have no usage yet.", { n: data.unmeasured })}</span>
          {data.canMeasure && <Button size="sm" variant="outline" className="ml-auto" disabled={measuring} onClick={measure}>{measuring ? localize("正在节点上统计…", "Measuring on the nodes…") : localize("在节点上统计", "Measure on the nodes")}</Button>}
        </div>
      ) : null}
      {data.disks?.length ? (
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
          {data.disks.map((disk) => {
            const used = disk.total - disk.available;
            const percent = disk.total ? Math.round((used / disk.total) * 100) : 0;
            return (
              <div key={disk.path} className="rounded-lg border p-3 text-xs">
                <p className="flex items-center gap-1.5 font-medium"><HardDrive className="h-3.5 w-3.5" />{localize("节点磁盘", "Node disk")} {disk.path}</p>
                <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-muted"><div className={cn("h-full rounded-full", percent > 85 ? "bg-destructive" : "bg-primary")} style={{ width: `${percent}%` }} /></div>
                <p className="mt-1 text-muted-foreground">{localize("剩余 {free}，共 {total}", "{free} free of {total}", { free: formatBytes(disk.available), total: formatBytes(disk.total) })}</p>
              </div>
            );
          })}
        </div>
      ) : null}
      {data.classes.map((klass) => {
        const claims = data.claims.filter((claim) => (claim.class || "") === klass.name);
        return (
          <Card key={klass.name}><CardContent className="space-y-3 pt-5">
            <div className="flex flex-wrap items-center gap-2">
              <p className="font-medium">{klass.name}</p>
              {klass.default && <Badge>{localize("默认", "default")}</Badge>}
              <span className="text-xs text-muted-foreground">{klass.provisioner} · {klass.expandable ? localize("可在线扩容", "expandable") : localize("不能扩容（需要迁移到更大的存储）", "not expandable")} · {klass.reclaimPolicy === "Delete" ? localize("删除申请会删掉数据", "deleting a claim deletes its data") : localize("删除申请后数据保留", "data kept after deletion")}</span>
            </div>
            {claims.length === 0 ? <p className="text-xs text-muted-foreground">{localize("还没有使用这个存储类型的申请", "No claims use this class")}</p> : (
              <ul className="space-y-2">{claims.map((claim) => <ClaimRow key={`${claim.namespace}/${claim.name}`} claim={claim} volume={claim.volume ? byVolume.get(claim.volume) : undefined} onOpen={onOpenClaim} />)}</ul>
            )}
          </CardContent></Card>
        );
      })}
      {data.claims.some((claim) => !claim.class || !data.classes.some((klass) => klass.name === claim.class)) && (
        <Card><CardContent className="space-y-2 pt-5">
          <p className="font-medium">{localize("没有存储类型的申请", "Claims without a class")}</p>
          <ul className="space-y-2">{data.claims.filter((claim) => !claim.class || !data.classes.some((klass) => klass.name === claim.class)).map((claim) => <ClaimRow key={`${claim.namespace}/${claim.name}`} claim={claim} volume={claim.volume ? byVolume.get(claim.volume) : undefined} onOpen={onOpenClaim} />)}</ul>
        </CardContent></Card>
      )}
      {data.volumes.some((volume) => !volume.claim) && (
        <p className="text-xs text-muted-foreground">{localize("未绑定的存储卷：", "Unbound volumes: ")}{data.volumes.filter((volume) => !volume.claim).map((volume) => `${volume.name} (${volume.capacity}, ${volume.phase})`).join("，")}</p>
      )}
      {data.errors?.length ? <p className="text-xs text-muted-foreground">{data.errors.join("；")}</p> : null}
      {confirmDialog}
    </div>
  );
}

function ClaimRow({ claim, volume, onOpen }: { claim: Claim; volume?: Volume; onOpen?: (namespace: string, name: string) => void }) {
  const percent = Math.min(100, Math.round(claim.usagePercent || 0));
  return (
    <li className="rounded-lg border p-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <PlainButton type="button" className="font-medium hover:underline" onClick={() => onOpen?.(claim.namespace, claim.name)}>{claim.namespace}/{claim.name}</PlainButton>
        <Badge variant={claim.phase === "Bound" ? "success" : claim.phase === "Lost" ? "danger" : "warning"}>{claim.phase}</Badge>
        {claim.leftover && <Badge variant="warning">{localize("缩容遗留", "leftover")}</Badge>}
        <span className="text-xs text-muted-foreground">{claim.capacity || claim.requested} · {claim.accessModes.map(accessLabel).join("/")}</span>
      </div>
      <div className="mt-2 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
        <span>{volume ? `${volume.name}` : localize("未绑定", "unbound")}</span>
        {volume?.path && <span className="font-mono">{volume.path}</span>}
        {volume?.node && <span>· {localize("节点", "node")} {volume.node}</span>}
        <ArrowRight className="h-3 w-3" />
        <span>{claim.pods.length ? claim.pods.join(", ") : localize("没有 Pod 在用", "not mounted")}</span>
        {claim.owner && <span>· {claim.owner}</span>}
      </div>
      {claim.usageSource && claim.usageSource !== "none" ? (
        <div className="mt-2 space-y-1">
          <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className={cn("h-full rounded-full", percent >= 85 ? "bg-destructive" : percent >= 70 ? "bg-warning" : "bg-primary")} style={{ width: `${Math.max(percent, 1)}%` }} /></div>
          <p className="text-xs text-muted-foreground">{localize("已用 {used}（{p}%）", "{used} used ({p}%)", { used: formatBytes(claim.usedBytes || 0), p: percent })}{claim.usageSource === "prometheus" ? localize(" · 来自监控", " · from monitoring") : claim.usageSource === "node" ? localize(" · 节点统计", " · measured on the node") : ""}{volume?.driver === "hostPath" || volume?.driver === "local" ? localize("；本地存储不强制限制大小，可能超过申请值", "; local storage is not size-limited") : ""}</p>
        </div>
      ) : <p className="mt-1 text-xs text-muted-foreground">{localize("无法获取实际用量，只显示申请的大小", "Usage unavailable; requested size shown")}</p>}
    </li>
  );
}
