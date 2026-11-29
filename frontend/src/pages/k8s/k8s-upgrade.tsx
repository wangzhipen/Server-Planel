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
  return name === `v1.${minor}` ? localize("当前小版本的最新补丁", "Latest patch of this minor") : localize("下一个小版本", "Next minor");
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
      localize("把 K3s 从 {from} 升级到 {to}：先下载并校验新版本，备份集群数据（{store}），再替换控制节点并重启，期间集群接口中断约 1 分钟，运行中的容器不受影响；控制节点没有按时就绪会自动恢复旧版本。然后逐台升级 {n} 个工作节点。", "Upgrade K3s from {from} to {to}: download and verify, back up the datastore ({store}), swap and restart the server (the API is away for about a minute; running containers keep running; a server that does not come back is rolled back), then upgrade {n} worker nodes one at a time.", { from: data!.current, to: target, store: data!.datastore, n: chosen.length })
        + (skipped ? localize("另有 {n} 个工作节点没有对应主机，不会升级。", " {n} worker nodes have no host and stay on the old version.", { n: skipped }) : ""),
      { title: localize("升级 K3s？", "Upgrade K3s?"), confirmLabel: localize("开始升级", "Upgrade"), destructive: true, requireText: cluster.name },
    );
    if (!ok) return;
    setBusy(true);
    try {
      const response = await v8Api.call<{ success: boolean; task?: { id: string }; message?: string }>("POST", base, { version: target, agents: chosen });
      if (!response.success || !response.task) throw responseError(response, t);
      setTaskId(response.task.id);
      toast(localize("已开始升级", "Upgrade started"));
    } catch (reason) {
      toast(localize("无法开始升级", "Could not start the upgrade"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="space-y-3">
      <p className="font-medium">{localize("版本升级", "Version upgrade")}</p>
      {!checking ? (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted-foreground">{localize("当前 {version}", "Now {version}", { version: cluster.version || "?" })}</span>
          <Button size="sm" variant="outline" onClick={() => setChecking(true)}>{localize("检查可用版本", "Check for updates")}</Button>
        </div>
      ) : info.error ? (
        <ErrorNotice error={info.error} onRetry={info.reload} compact />
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{localize("正在服务器上读取版本并查询国内镜像…", "Reading versions on the server and asking the mirror…")}</p>
      ) : (
        <>
          <ul className="space-y-1 text-xs">
            {data.nodes.map((node) => (
              <li key={node.name} className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{node.name}</span>
                <span className="text-muted-foreground">{node.controlPlane ? localize("主节点", "Server") : localize("工作节点", "Agent")}</span>
                <span className="font-mono">{node.version}</span>
              </li>
            ))}
          </ul>
          {data.channels.length === 0 ? (
            <p className="text-xs text-muted-foreground">{localize("服务器访问不到 rancher-mirror.rancher.cn 和 update.k3s.io，读不到可用版本。", "The server reaches neither rancher-mirror.rancher.cn nor update.k3s.io, so no versions are known.")}</p>
          ) : (
            <div className="space-y-1.5" role="radiogroup" aria-label={localize("目标版本", "Target version")}>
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
              <p className="text-xs font-medium">{ha ? localize("其他控制节点和工作节点对应的面板主机（控制节点必须选择）", "Panel host of the other servers and the workers (required for servers)") : localize("工作节点对应的面板主机", "Panel host of each worker node")}</p>
              {agents.map((node) => (
                <div key={node.name} className="grid grid-cols-[minmax(0,8rem)_1fr] items-center gap-2 text-xs">
                  <span className="truncate">{node.name}</span>
                  <Select className={`w-auto ${input}`} value={hostFor(node)} onChange={(event) => setMapping((current) => ({ ...current, [node.name]: event.target.value }))}>
                    <option value="">{localize("不升级这个节点", "Leave it as is")}</option>
                    {candidates.map((host) => <option key={host.id} value={host.id}>{host.name} · {host.address}</option>)}
                  </Select>
                </div>
              ))}
            </div>
          )}
          <p className="text-xs text-muted-foreground">{localize("一次只能升一个小版本。升级前会自动备份集群数据（SQLite 复制数据目录，etcd 打快照）；新程序经 sha256 校验后替换，原有启动参数保持不变。", "One minor version at a time. The datastore is backed up first (a copy for SQLite, a snapshot for etcd); the new binary is checked against its sha256 and swapped in, keeping the service's flags.")}</p>
          <Button size="sm" disabled={!target || busy || Boolean(taskId)} onClick={() => void start()}>{busy ? localize("正在提交…", "Submitting…") : localize("升级到 {version}", "Upgrade to {version}", { version: target || "?" })}</Button>
          {taskId && <div className="rounded-md border p-3"><TaskView cluster={cluster} taskId={taskId} /></div>}
        </>
      )}
      {confirmDialog}
    </section>
  );
}
