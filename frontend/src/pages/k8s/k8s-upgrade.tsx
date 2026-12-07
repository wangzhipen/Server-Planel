import { ErrorNotice } from "@/components/error-notice";
import { useState } from "react";

import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { errorMessage, responseError } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import type { K8sCluster } from "./k8s-format";
import { TaskView } from "./k8s-storage-ops";
import { Select } from "@/components/ui/select";
import { Radio } from "@/components/ui/radio-group";
import "@/i18n/pages/k8s-upgrade";
import { translate } from "@/i18n";

const input = "h-8 w-full rounded-md border bg-background px-2 text-xs outline-none focus:ring-2 focus:ring-ring";

type UpgradeNode = { name: string; status: string; roles: string; internalIp: string; controlPlane: boolean; version: string };
type Channel = { name: string; version: string; allowed: boolean; reason?: string };
export type UpgradeInfo = { current: string; serverHostId: string; serverNode?: string; serverHosts?: string[]; datastore: string; nodes: UpgradeNode[]; channels: Channel[] };

const channelText: Record<string, [string, string]> = {
  stable: ["稳定版", "Stable"],
  latest: ["最新版", "Latest"],
};

/** What a release line is, in words: stable, latest, or a minor line. */
export function channelLabel(name: string, current: string) {
  if (channelText[name]) return localize(...channelText[name]);
  const minor = current.split(".")[1];
  return name === `v1.${minor}` ? translate("k8sUpgrade.latestPatchOfThis") : translate("k8sUpgrade.nextMinor");
}

/** The panel host a node most likely runs on: same address, then same name. */
export function guessHost(node: { name: string; internalIp: string }, hosts: Array<{ id: string; name: string; address: string }>) {
  return hosts.find((host) => host.address === node.internalIp) || hosts.find((host) => host.name.toLowerCase() === node.name.toLowerCase());
}

/** K3s version upgrade for a cluster on a panel host. */
export function ClusterUpgrade({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [checking, setChecking] = useState(false);
  const base = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/upgrade`;
  // Reading the versions runs a script on the server host and asks the
  // mirror: only when asked.
  const info = useV8Query(`k8s-upgrade:${cluster.id}`, async () => {
    const response = await v8Api.call<{ success: boolean; info?: UpgradeInfo; message?: string }>("GET", base);
    if (!response.success || !response.info) throw responseError(response, t);
    return response.info;
  }, [cluster.id], { enabled: checking, retry: 0, timeoutMs: 150_000 });
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list", enabled: checking });
  const [version, setVersion] = useState("");
  const [mapping, setMapping] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [taskId, setTaskId] = useState("");
  const data = info.data;
  const candidates = (hosts.data?.hosts || []).filter((host) => host.enabled && !/windows/i.test(host.os) && host.id !== data?.serverHostId);
  // The other servers of an HA cluster follow the first, before the workers.
  const ha = (data?.serverHosts || []).length > 1;
  const agents = (data?.nodes || []).filter((node) => !node.controlPlane || (ha && node.name !== data?.serverNode)).sort((a, b) => Number(b.controlPlane) - Number(a.controlPlane));
  const hostFor = (node: UpgradeNode) => mapping[node.name] ?? guessHost(node, candidates)?.id ?? "";
  const target = version || data?.channels.find((channel) => channel.allowed && channel.name === "stable")?.version || data?.channels.find((channel) => channel.allowed)?.version || "";

  const start = async () => {
    const chosen = agents.map((node) => ({ node: node.name, hostId: hostFor(node) })).filter((item) => item.hostId);
    const skipped = agents.length - chosen.length;
    const ok = await confirm(
      translate("k8sUpgrade.upgradeK3sFromTo", { from: data!.current, to: target, store: data!.datastore, n: chosen.length })
        + (skipped ? translate("k8sUpgrade.workerNodesHaveNo", { n: skipped }) : ""),
      { title: translate("k8sUpgrade.upgradeK3s"), confirmLabel: translate("k8sUpgrade.upgrade"), destructive: true, requireText: cluster.name },
    );
    if (!ok) return;
    setBusy(true);
    try {
      const response = await v8Api.call<{ success: boolean; task?: { id: string }; message?: string }>("POST", base, { version: target, agents: chosen });
      if (!response.success || !response.task) throw responseError(response, t);
      setTaskId(response.task.id);
      toast(translate("k8sUpgrade.upgradeStarted"));
    } catch (reason) {
      toast(translate("k8sUpgrade.couldNotStartThe"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="space-y-3">
      <p className="font-medium">{translate("k8sUpgrade.versionUpgrade")}</p>
      {!checking ? (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted-foreground">{translate("k8sUpgrade.now", { version: cluster.version || "?" })}</span>
          <Button size="sm" variant="outline" onClick={() => setChecking(true)}>{translate("k8sUpgrade.checkForUpdates")}</Button>
        </div>
      ) : info.error ? (
        <ErrorNotice error={info.error} onRetry={info.reload} compact />
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{translate("k8sUpgrade.readingVersionsOnThe")}</p>
      ) : (
        <>
          <ul className="space-y-1 text-xs">
            {data.nodes.map((node) => (
              <li key={node.name} className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{node.name}</span>
                <span className="text-muted-foreground">{node.controlPlane ? translate("k8sUpgrade.server") : translate("k8sUpgrade.agent")}</span>
                <span className="font-mono">{node.version}</span>
              </li>
            ))}
          </ul>
          {data.channels.length === 0 ? (
            <p className="text-xs text-muted-foreground">{translate("k8sUpgrade.theServerReachesNeither")}</p>
          ) : (
            <div className="space-y-1.5" role="radiogroup" aria-label={translate("k8sUpgrade.targetVersion")}>
              {data.channels.map((channel) => (
                <label key={channel.name} className={cn("flex items-center gap-2 rounded-md border px-3 py-2 text-xs", channel.allowed ? "cursor-pointer" : "opacity-60", target === channel.version && channel.allowed && "border-primary bg-primary/5")}>
                  <Radio name="k3s-version" disabled={!channel.allowed} checked={target === channel.version && channel.allowed} onChange={() => setVersion(channel.version)} />
                  <span className="font-mono">{channel.version}</span>
                  <Badge variant="outline">{channelLabel(channel.name, data.current)}</Badge>
                  {!channel.allowed && <span className="ml-auto text-muted-foreground">{channel.reason}</span>}
                </label>
              ))}
            </div>
          )}
          {agents.length > 0 && (
            <div className="space-y-1.5 rounded-md bg-muted/40 p-3">
              <p className="text-xs font-medium">{ha ? translate("k8sUpgrade.panelHostOfThe") : translate("k8sUpgrade.panelHostOfEach")}</p>
              {agents.map((node) => (
                <div key={node.name} className="grid grid-cols-[minmax(0,8rem)_1fr] items-center gap-2 text-xs">
                  <span className="truncate">{node.name}</span>
                  <Select className={`w-auto ${input}`} value={hostFor(node)} onChange={(event) => setMapping((current) => ({ ...current, [node.name]: event.target.value }))}>
                    <option value="">{translate("k8sUpgrade.leaveItAsIs")}</option>
                    {candidates.map((host) => <option key={host.id} value={host.id}>{host.name} · {host.address}</option>)}
                  </Select>
                </div>
              ))}
            </div>
          )}
          <p className="text-xs text-muted-foreground">{translate("k8sUpgrade.oneMinorVersionAt")}</p>
          <Button size="sm" disabled={!target || busy || Boolean(taskId)} onClick={() => void start()}>{busy ? translate("k8sUpgrade.submitting") : translate("k8sUpgrade.upgradeTo", { version: target || "?" })}</Button>
          {taskId && <div className="rounded-md border p-3"><TaskView cluster={cluster} taskId={taskId} /></div>}
        </>
      )}
      {confirmDialog}
    </section>
  );
}
