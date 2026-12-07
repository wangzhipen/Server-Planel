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
import type { K8sCluster } from "./k8s-format";
import { useK8sClusters } from "./k8s-data";
import { TaskView } from "./k8s-storage-ops";
import { Checkbox } from "@/components/ui/checkbox";
import { Select } from "@/components/ui/select";
import { Radio } from "@/components/ui/radio-group";
import "@/i18n/pages/k8s-nodes";
import { translate } from "@/i18n";

const input = "h-9 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring";

type ClusterNode = { name: string; status: string; roles: string; internalIp: string; controlPlane: boolean };
type JoinInfo = { serverHostId: string; addresses: string[]; version: string; nodes: ClusterNode[]; ha?: boolean; vip?: string; serverHosts?: string[] };

/** Cluster mode for a K3s cluster on a panel host: lists its nodes, adds
 * another panel host as an agent node and removes worker nodes. */
export function ClusterNodes({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const base = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/nodes`;
  const info = useV8Query(`k8s-nodes:${cluster.id}`, async () => {
    const response = await v8Api.call<{ success: boolean; info?: JoinInfo; message?: string }>("GET", `${base}/join`);
    if (!response.success || !response.info) throw responseError(response, t);
    return response.info;
  }, [cluster.id], { retry: 0 });
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const [hostId, setHostId] = useState("");
  const [address, setAddress] = useState("");
  const [replace, setReplace] = useState(false);
  const [role, setRole] = useState<"" | "server">("");
  const [busy, setBusy] = useState(false);
  const [taskId, setTaskId] = useState("");

  // Only a host the panel knows runs its own K3s is offered the
  // "uninstall it first" choice.
  const clusters = useK8sClusters();
  const existing = (clusters.data?.clusters || []).find((item) => item.id !== cluster.id && item.hostId === hostId && hostId !== "");
  const data = info.data;
  const candidates = (hosts.data?.hosts || []).filter((host) => host.enabled && !/windows/i.test(host.os) && host.id !== data?.serverHostId && !(data?.serverHosts || []).includes(host.id));
  const chosenAddress = (data?.ha ? data.vip : "") || address || data?.addresses[0] || "";
  const serverHosts = data?.serverHosts || [];
  // The host of a node: same address, then same name.
  const hostOf = (node: ClusterNode) => (hosts.data?.hosts || []).find((item) => item.address === node.internalIp || item.name.toLowerCase() === node.name.toLowerCase());
  // Servers added to an HA cluster can leave with their host; the first stays.
  const removable = (node: ClusterNode) => {
    if (!node.controlPlane) return true;
    const host = hostOf(node);
    return Boolean(data?.ha && host && host.id !== data.serverHostId && serverHosts.includes(host.id));
  };

  const start = async (path: string, payload: object, done: string) => {
    setBusy(true);
    try {
      const response = await v8Api.call<{ success: boolean; task?: { id: string }; message?: string }>("POST", `${base}/${path}`, payload);
      if (!response.success || !response.task) throw responseError(response, t);
      setTaskId(response.task.id);
      toast(done);
    } catch (reason) {
      toast(translate("k8sNodes.failed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const join = async () => {
    if (replace) {
      const ok = await confirm(
        translate("k8sNodes.theK3sAlreadyOn"),
        { title: translate("k8sNodes.uninstallTheExistingK3s"), confirmLabel: translate("k8sNodes.uninstallAndJoin"), destructive: true },
      );
      if (!ok) return;
    }
    await start("join", { hostId, address: chosenAddress, replace: replace && Boolean(existing), role }, translate("k8sNodes.joiningStarted"));
  };
  const remove = async (node: ClusterNode) => {
    const host = node.controlPlane ? hostOf(node) : candidates.find((item) => item.address === node.internalIp || item.name === node.name);
    const ok = await confirm(
      host
        ? translate("k8sNodes.nodeIsDrainedIts", { node: node.name, host: host.name })
        : translate("k8sNodes.nodeIsDrainedIts2", { node: node.name }),
      { title: translate("k8sNodes.removeNode", { node: node.name }), confirmLabel: translate("k8sNodes.remove"), destructive: true },
    );
    if (ok) await start("remove", { node: node.name, ...(host ? { hostId: host.id } : {}) }, translate("k8sNodes.removalStarted"));
  };

  return (
    <section className="space-y-3">
      <p className="font-medium">{translate("k8sNodes.nodesClusterMode")}</p>
      {info.error ? (
        <ErrorNotice error={info.error} onRetry={info.reload} compact />
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{translate("k8sNodes.loading")}</p>
      ) : (
        <>
          <ul className="space-y-1.5">
            {data.nodes.map((node) => (
              <li key={node.name} className="flex flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-xs">
                <span className="min-w-0 truncate font-medium">{node.name}</span>
                <Badge variant={node.status.startsWith("Ready") ? "success" : "danger"}>{node.status.split(",")[0]}</Badge>
                {node.status.includes("SchedulingDisabled") && <Badge variant="warning">{translate("k8sNodes.cordoned")}</Badge>}
                <span className="text-muted-foreground">{node.controlPlane ? translate("k8sNodes.server") : translate("k8sNodes.agent")} · {node.internalIp}</span>
                {removable(node) && <Button size="sm" variant="ghost" className="ml-auto h-7 text-destructive" disabled={busy} onClick={() => void remove(node)}>{translate("k8sNodes.remove")}</Button>}
              </li>
            ))}
          </ul>
          <div className="space-y-2 rounded-md bg-muted/40 p-3">
            <p className="text-xs font-medium">{translate("k8sNodes.addANode")}</p>
            <Select className={`w-auto ${input}`} value={hostId} onChange={(event) => setHostId(event.target.value)}>
              <option value="">{translate("k8sNodes.chooseAHostTo")}</option>
              {candidates.map((host) => <option key={host.id} value={host.id}>{host.name} · {host.address}</option>)}
            </Select>
            {data.ha && (
              <div className="flex gap-3 text-xs" role="radiogroup" aria-label={translate("k8sNodes.nodeRole")}>
                <label className="flex items-center gap-1"><Radio name="k8s-join-role" checked={role === ""} onChange={() => setRole("")} />{translate("k8sNodes.worker")}</label>
                <label className="flex items-center gap-1"><Radio name="k8s-join-role" checked={role === "server"} onChange={() => setRole("server")} />{translate("k8sNodes.serverEtcd")}</label>
                <span className="text-muted-foreground">{translate("k8sNodes.joinsThroughTheVirtual", { vip: data.vip || "?" })}</span>
              </div>
            )}
            {!data.ha && data.addresses.length > 1 && (
              <Select className={`w-auto ${input}`} value={chosenAddress} onChange={(event) => setAddress(event.target.value)} aria-label={translate("k8sNodes.serverAddress")}>
                {data.addresses.map((item) => <option key={item} value={item}>{translate("k8sNodes.reachTheServerAt", { address: item })}</option>)}
              </Select>
            )}
            {existing && (
              <label className="flex items-start gap-2 text-xs">
                <Checkbox className="mt-0.5" checked={replace} onChange={(event) => setReplace(event.target.checked)} />
                <span>{translate("k8sNodes.thisHostAlreadyRuns", { name: existing.name })}</span>
              </label>
            )}
            <p className="text-xs text-muted-foreground">
              {translate("k8sNodes.theNewNodeInstalls", { version: data.version || "?" })}
            </p>
            <Button size="sm" disabled={!hostId || !chosenAddress || busy} onClick={() => void join()}>{busy ? translate("k8sNodes.submitting") : translate("k8sNodes.joinCluster")}</Button>
          </div>
          {taskId && <div className="rounded-md border p-3"><TaskView cluster={cluster} taskId={taskId} /></div>}
        </>
      )}
      {confirmDialog}
    </section>
  );
}
