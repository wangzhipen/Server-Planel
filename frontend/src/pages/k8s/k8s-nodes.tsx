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
      toast(localize("操作失败", "Failed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const join = async () => {
    if (replace) {
      const ok = await confirm(
        localize("所选主机上已有的 K3s（包括其中的工作负载和数据）会被卸载，然后作为节点加入本集群。此操作不可撤销。", "The K3s already on the chosen host (with its workloads and data) is uninstalled, then the host joins this cluster as a node. This cannot be undone."),
        { title: localize("卸载原有 K3s 并加入？", "Uninstall the existing K3s and join?"), confirmLabel: localize("卸载并加入", "Uninstall and join"), destructive: true },
      );
      if (!ok) return;
    }
    await start("join", { hostId, address: chosenAddress, replace: replace && Boolean(existing), role }, localize("已开始加入节点", "Joining started"));
  };
  const remove = async (node: ClusterNode) => {
    const host = node.controlPlane ? hostOf(node) : candidates.find((item) => item.address === node.internalIp || item.name === node.name);
    const ok = await confirm(
      host
        ? localize("会先腾空节点 {node}（其上的 Pod 迁到其他节点），再从集群删除，并在主机 {host} 上卸载 K3s Agent。", "Node {node} is drained (its pods move elsewhere), deleted from the cluster, and the K3s agent is uninstalled from host {host}.", { node: node.name, host: host.name })
        : localize("会先腾空节点 {node}（其上的 Pod 迁到其他节点），再从集群删除。节点主机上的 K3s Agent 需要自行卸载。", "Node {node} is drained (its pods move elsewhere) and deleted from the cluster. Uninstall the K3s agent on that machine yourself.", { node: node.name }),
      { title: localize("移出节点 {node}？", "Remove node {node}?", { node: node.name }), confirmLabel: localize("移出", "Remove"), destructive: true },
    );
    if (ok) await start("remove", { node: node.name, ...(host ? { hostId: host.id } : {}) }, localize("已开始移出节点", "Removal started"));
  };

  return (
    <section className="space-y-3">
      <p className="font-medium">{localize("节点 / 集群模式", "Nodes / cluster mode")}</p>
      {info.error ? (
        <ErrorNotice error={info.error} onRetry={info.reload} compact />
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{localize("加载中…", "Loading…")}</p>
      ) : (
        <>
          <ul className="space-y-1.5">
            {data.nodes.map((node) => (
              <li key={node.name} className="flex flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-xs">
                <span className="min-w-0 truncate font-medium">{node.name}</span>
                <Badge variant={node.status.startsWith("Ready") ? "success" : "danger"}>{node.status.split(",")[0]}</Badge>
                {node.status.includes("SchedulingDisabled") && <Badge variant="warning">{localize("已停止调度", "Cordoned")}</Badge>}
                <span className="text-muted-foreground">{node.controlPlane ? localize("主节点", "Server") : localize("工作节点", "Agent")} · {node.internalIp}</span>
                {removable(node) && <Button size="sm" variant="ghost" className="ml-auto h-7 text-destructive" disabled={busy} onClick={() => void remove(node)}>{localize("移出", "Remove")}</Button>}
              </li>
            ))}
          </ul>
          <div className="space-y-2 rounded-md bg-muted/40 p-3">
            <p className="text-xs font-medium">{localize("添加节点", "Add a node")}</p>
            <Select className={`w-auto ${input}`} value={hostId} onChange={(event) => setHostId(event.target.value)}>
              <option value="">{localize("选择要加入的主机", "Choose a host to join")}</option>
              {candidates.map((host) => <option key={host.id} value={host.id}>{host.name} · {host.address}</option>)}
            </Select>
            {data.ha && (
              <div className="flex gap-3 text-xs" role="radiogroup" aria-label={localize("节点角色", "Node role")}>
                <label className="flex items-center gap-1"><Radio name="k8s-join-role" checked={role === ""} onChange={() => setRole("")} />{localize("工作节点", "Worker")}</label>
                <label className="flex items-center gap-1"><Radio name="k8s-join-role" checked={role === "server"} onChange={() => setRole("server")} />{localize("控制节点（etcd）", "Server (etcd)")}</label>
                <span className="text-muted-foreground">{localize("经虚拟 IP {vip} 加入", "Joins through the virtual IP {vip}", { vip: data.vip || "?" })}</span>
              </div>
            )}
            {!data.ha && data.addresses.length > 1 && (
              <Select className={`w-auto ${input}`} value={chosenAddress} onChange={(event) => setAddress(event.target.value)} aria-label={localize("主节点地址", "Server address")}>
                {data.addresses.map((item) => <option key={item} value={item}>{localize("经 {address}:6443 连接主节点", "Reach the server at {address}:6443", { address: item })}</option>)}
              </Select>
            )}
            {existing && (
              <label className="flex items-start gap-2 text-xs">
                <Checkbox className="mt-0.5" checked={replace} onChange={(event) => setReplace(event.target.checked)} />
                <span>{localize("这台主机上已有 K3s 集群「{name}」：先卸载它再加入（其中的工作负载和数据会丢失）", "This host already runs the K3s cluster “{name}”: uninstall it before joining (its workloads and data are lost)", { name: existing.name })}</span>
              </label>
            )}
            <p className="text-xs text-muted-foreground">
              {localize("新节点安装与主节点相同版本（{version}）的 K3s Agent。两台主机之间需放行 6443/tcp（接口）、8472/udp（Pod 网络）和 10250/tcp（kubelet），云主机还要在安全组里放行。", "The new node installs the K3s agent at the server's version ({version}). Allow 6443/tcp (API), 8472/udp (pod network) and 10250/tcp (kubelet) between the hosts, including cloud security groups.", { version: data.version || "?" })}
            </p>
            <Button size="sm" disabled={!hostId || !chosenAddress || busy} onClick={() => void join()}>{busy ? localize("正在提交…", "Submitting…") : localize("加入集群", "Join cluster")}</Button>
          </div>
          {taskId && <div className="rounded-md border p-3"><TaskView cluster={cluster} taskId={taskId} /></div>}
        </>
      )}
      {confirmDialog}
    </section>
  );
}
