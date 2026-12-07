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
import "@/i18n/pages/k8s-storage";
import { translate } from "@/i18n";

type Claim = { namespace: string; name: string; phase: string; requested: string; capacity?: string; class?: string; accessModes: string[]; volume?: string; pods: string[]; owner?: string; leftover?: boolean; usedBytes?: number; usageSource?: string; usagePercent?: number; expandable: boolean };
type Volume = { name: string; phase: string; capacity: string; class?: string; reclaimPolicy: string; claim?: string; driver: string; node?: string; path?: string };
type Storage = { classes: Array<{ name: string; provisioner: string; default: boolean; expandable: boolean; reclaimPolicy: string; bindingMode: string }>; volumes: Volume[]; claims: Claim[]; disks?: Array<{ path: string; total: number; available: number }>; notes?: string[]; errors?: string[]; unmeasured?: number; canMeasure?: boolean };

const accessLabel = (mode: string) => mode === "ReadWriteOnce" ? translate("k8sStorage.rwo") : mode === "ReadWriteMany" ? translate("k8sStorage.rwx") : mode === "ReadOnlyMany" ? translate("k8sStorage.rox") : mode === "ReadWriteOncePod" ? translate("k8sStorage.rwop") : mode;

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
      translate("k8sStorage.aShortLivedRead"),
      { title: translate("k8sStorage.measureUsageOnThe"), confirmLabel: translate("k8sStorage.measure") },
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
  if (!data) return <EmptyState title={translate("k8sStorage.scanningStorageMeasuringUsage")} className="py-6" />;
  const leftovers = data.claims.filter((claim) => claim.leftover);
  const full = data.claims.filter((claim) => (claim.usagePercent || 0) >= 85);
  const pending = data.claims.filter((claim) => claim.phase === "Pending");
  const byVolume = new Map(data.volumes.map((volume) => [volume.name, volume]));
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        {full.length > 0 && <Badge variant="danger">{translate("k8sStorage.claimsOver85", { n: full.length })}</Badge>}
        {pending.length > 0 && <Badge variant="warning">{translate("k8sStorage.claimsPending", { n: pending.length })}</Badge>}
        {leftovers.length > 0 && <Badge variant="warning">{translate("k8sStorage.leftoverClaims", { n: leftovers.length })}</Badge>}
        <Button size="sm" variant="ghost" className="ml-auto" onClick={refresh}><RefreshCw className={cn("h-4 w-4", storage.loading && "animate-spin")} />{translate("k8sStorage.measureAgain")}</Button>
      </div>
      {data.unmeasured ? (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-dashed p-3 text-xs text-muted-foreground">
          <span>{translate("k8sStorage.localVolumesAreOn", { n: data.unmeasured })}</span>
          {data.canMeasure && <Button size="sm" variant="outline" className="ml-auto" disabled={measuring} onClick={measure}>{measuring ? translate("k8sStorage.measuringOnTheNodes") : translate("k8sStorage.measureOnTheNodes")}</Button>}
        </div>
      ) : null}
      {data.disks?.length ? (
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
          {data.disks.map((disk) => {
            const used = disk.total - disk.available;
            const percent = disk.total ? Math.round((used / disk.total) * 100) : 0;
            return (
              <div key={disk.path} className="rounded-lg border p-3 text-xs">
                <p className="flex items-center gap-1.5 font-medium"><HardDrive className="h-3.5 w-3.5" />{translate("k8sStorage.nodeDisk")} {disk.path}</p>
                <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-muted"><div className={cn("h-full rounded-full", percent > 85 ? "bg-destructive" : "bg-primary")} style={{ width: `${percent}%` }} /></div>
                <p className="mt-1 text-muted-foreground">{translate("k8sStorage.freeOf", { free: formatBytes(disk.available), total: formatBytes(disk.total) })}</p>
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
              {klass.default && <Badge>{translate("k8sStorage.default")}</Badge>}
              <span className="text-xs text-muted-foreground">{klass.provisioner} · {klass.expandable ? translate("k8sStorage.expandable") : translate("k8sStorage.notExpandable")} · {klass.reclaimPolicy === "Delete" ? translate("k8sStorage.deletingAClaimDeletes") : translate("k8sStorage.dataKeptAfterDeletion")}</span>
            </div>
            {claims.length === 0 ? <p className="text-xs text-muted-foreground">{translate("k8sStorage.noClaimsUseThis")}</p> : (
              <ul className="space-y-2">{claims.map((claim) => <ClaimRow key={`${claim.namespace}/${claim.name}`} claim={claim} volume={claim.volume ? byVolume.get(claim.volume) : undefined} onOpen={onOpenClaim} />)}</ul>
            )}
          </CardContent></Card>
        );
      })}
      {data.claims.some((claim) => !claim.class || !data.classes.some((klass) => klass.name === claim.class)) && (
        <Card><CardContent className="space-y-2 pt-5">
          <p className="font-medium">{translate("k8sStorage.claimsWithoutAClass")}</p>
          <ul className="space-y-2">{data.claims.filter((claim) => !claim.class || !data.classes.some((klass) => klass.name === claim.class)).map((claim) => <ClaimRow key={`${claim.namespace}/${claim.name}`} claim={claim} volume={claim.volume ? byVolume.get(claim.volume) : undefined} onOpen={onOpenClaim} />)}</ul>
        </CardContent></Card>
      )}
      {data.volumes.some((volume) => !volume.claim) && (
        <p className="text-xs text-muted-foreground">{translate("k8sStorage.unboundVolumes")}{data.volumes.filter((volume) => !volume.claim).map((volume) => `${volume.name} (${volume.capacity}, ${volume.phase})`).join("，")}</p>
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
        {claim.leftover && <Badge variant="warning">{translate("k8sStorage.leftover")}</Badge>}
        <span className="text-xs text-muted-foreground">{claim.capacity || claim.requested} · {claim.accessModes.map(accessLabel).join("/")}</span>
      </div>
      <div className="mt-2 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
        <span>{volume ? `${volume.name}` : translate("k8sStorage.unbound")}</span>
        {volume?.path && <span className="font-mono">{volume.path}</span>}
        {volume?.node && <span>· {translate("k8sStorage.node")} {volume.node}</span>}
        <ArrowRight className="h-3 w-3" />
        <span>{claim.pods.length ? claim.pods.join(", ") : translate("k8sStorage.notMounted")}</span>
        {claim.owner && <span>· {claim.owner}</span>}
      </div>
      {claim.usageSource && claim.usageSource !== "none" ? (
        <div className="mt-2 space-y-1">
          <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className={cn("h-full rounded-full", percent >= 85 ? "bg-destructive" : percent >= 70 ? "bg-warning" : "bg-primary")} style={{ width: `${Math.max(percent, 1)}%` }} /></div>
          <p className="text-xs text-muted-foreground">{translate("k8sStorage.used", { used: formatBytes(claim.usedBytes || 0), p: percent })}{claim.usageSource === "prometheus" ? translate("k8sStorage.fromMonitoring") : claim.usageSource === "node" ? translate("k8sStorage.measuredOnTheNode") : ""}{volume?.driver === "hostPath" || volume?.driver === "local" ? translate("k8sStorage.localStorageIsNot") : ""}</p>
        </div>
      ) : <p className="mt-1 text-xs text-muted-foreground">{translate("k8sStorage.usageUnavailableRequestedSize")}</p>}
    </li>
  );
}
