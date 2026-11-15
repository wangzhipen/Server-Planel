import { hostDisplayName } from "@/lib/host-name";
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
import { guessHost } from "./k8s-upgrade";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Radio } from "@/components/ui/radio-group";

const input = "h-8 w-full rounded-md border bg-background px-2 text-xs outline-none focus:ring-2 focus:ring-ring";

type Node = { name: string; status: string; roles: string; internalIp: string; controlPlane: boolean };
type HAServer = { hostId: string; node: string; online: boolean; k3s: string; leader: boolean; message?: string };
type Snapshot = { name: string; location: string; size: number; created: string };
export type HAInfo = { ha: boolean; vip: string; vipUp: boolean; datastore: string; servers: HAServer[]; nodes: Node[]; snapshots: Snapshot[]; cron: string; retention: number };
type Profile = { name: string; kubelet: string[]; sysctl: string[] };
type TuningInfo = { profiles: Profile[]; nodes: Array<Node & { maxPods: string }> };
type Host = { id: string; name: string; address: string; enabled: boolean; os: string };

/** Starts a cluster task and remembers it, for the sections below. */
function useTaskStarter(cluster: K8sCluster) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const [taskId, setTaskId] = useState("");
  const start = async (path: string, payload: object | undefined, done: string) => {
    setBusy(true);
    try {
      const response = await v8Api.call<{ success: boolean; task?: { id: string }; message?: string }>("POST", `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/${path}`, payload);
      if (!response.success || !response.task) throw responseError(response, t);
      setTaskId(response.task.id);
      toast(done);
      return true;
    } catch (reason) {
      toast(localize("操作失败", "Failed"), errorMessage(reason, t));
      return false;
    } finally {
      setBusy(false);
    }
  };
  return { busy, taskId, start };
}

function useHosts(enabled = true) {
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list", enabled });
  return ((hosts.data?.hosts || []) as Host[]).filter((host) => host.enabled && !/windows/i.test(host.os));
}

const profileText: Record<string, { title: { zh: string; en: string }; note: { zh: string; en: string } }> = {
  general: { title: { zh: "通用", en: "General" }, note: { zh: "每节点 110 个 Pod，给系统和 K3s 留出 CPU 与内存，内存低于 256 MiB 开始驱逐。", en: "110 pods per node, CPU and memory kept for the system and K3s, eviction below 256 MiB free." } },
  dense: { title: { zh: "高密度", en: "High density" }, note: { zh: "每节点 250 个 Pod，预留更多资源，放宽连接与文件监视上限，适合 8 GB 以上内存的节点。", en: "250 pods per node, more kept for the system, higher connection and file-watch limits; for nodes with 8 GB or more." } },
  small: { title: { zh: "小内存", en: "Small memory" }, note: { zh: "每节点 60 个 Pod，少预留，早清理镜像，适合 2–4 GB 内存的节点和实验室虚拟机。", en: "60 pods per node, little kept back, images cleaned early; for 2–4 GB nodes and lab machines." } },
  default: { title: { zh: "恢复默认", en: "K3s defaults" }, note: { zh: "去掉面板写入的调优配置，回到 K3s 默认值。", en: "Takes the panel's settings out; K3s defaults apply." } },
};
const words = (text?: { zh: string; en: string }, fallback = "") => (text ? localize(text.zh, text.en) : fallback);

/** High availability: etcd, a virtual IP and more servers; etcd snapshots. */
export function ClusterHA({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const [open, setOpen] = useState(false);
  const base = `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/ha`;
  const info = useV8Query(`k8s-ha:${cluster.id}`, async () => {
    const response = await v8Api.call<{ success: boolean; info?: HAInfo; message?: string }>("GET", base);
    if (!response.success || !response.info) throw responseError(response, t);
    return response.info;
  }, [cluster.id], { enabled: open, retry: 0, timeoutMs: 90_000 });
  const hosts = useHosts(open);
  const { busy, taskId, start } = useTaskStarter(cluster);
  const [vip, setVip] = useState("");
  const [iface, setIface] = useState("");
  const [servers, setServers] = useState<string[]>(["", ""]);
  const [workers, setWorkers] = useState<string[]>([]);
  const [cron, setCron] = useState("");
  const [retention, setRetention] = useState("");
  const data = info.data;
  const others = hosts.filter((host) => host.id !== cluster.hostId);
  const chosen = [...servers, ...workers].filter(Boolean);
  const extra = servers.filter(Boolean);
  const duplicate = new Set(chosen).size !== chosen.length;
  const validVip = /^(10|172|192)\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(vip.trim());

  const enable = async () => {
    const ok = await confirm(
      localize("集群服务器会改用内置 etcd（数据自动迁移）并重启 K3s，接口中断一两分钟，运行中的容器不受影响；随后在控制节点上运行 kube-vip 提供虚拟 IP {vip}。", "The server switches to embedded etcd (the data moves over by itself) and K3s restarts; the API is away for a minute or two while running containers keep running. kube-vip then serves the virtual IP {vip} on the servers.", { vip: vip.trim() })
        + (extra.length ? localize("然后经虚拟 IP 加入 {n} 台控制节点", " Then {n} more servers join through the virtual IP", { n: extra.length }) : "")
        + (workers.filter(Boolean).length ? localize("和 {n} 个工作节点", " and {n} workers", { n: workers.filter(Boolean).length }) : "")
        + localize("。这一步不能撤销。", ". This cannot be undone."),
      { title: localize("启用高可用？", "Enable high availability?"), confirmLabel: localize("启用", "Enable"), destructive: true, requireText: cluster.name },
    );
    if (!ok) return;
    if (await start("ha", { vip: vip.trim(), interface: iface.trim(), servers: extra, workers: workers.filter(Boolean) }, localize("已开始启用高可用", "Enabling started"))) info.reload();
  };
  const repair = async (server: HAServer) => {
    const name = server.node || hostName(server.hostId);
    const ok = await confirm(
      localize("用于 {name} 的 K3s 一直起不来（例如断电后 etcd 数据损坏）的情况：从集群里移除它的旧记录，清空它本机的 etcd 数据，再经由一台正常的服务器重新加入。集群数据在其他服务器上，不会丢失。", "For when K3s on {name} keeps failing to start (say its etcd data was damaged by a power cut): its old record is removed from the cluster, its local etcd data is dropped, and it joins again through a healthy server. The cluster's data lives on the other servers and is kept.", { name }),
      { title: localize("修复控制节点？", "Repair the server?"), confirmLabel: localize("修复", "Repair") },
    );
    if (ok && await start("ha/repair", { host: server.hostId }, localize("已开始修复", "Repair started"))) info.reload();
  };
  const restore = async (snapshot: Snapshot) => {
    const ok = await confirm(
      localize("所有服务器上的 K3s 会停止，集群回到快照 {name} 时的状态（之后创建和修改的对象都会丢失），其他服务器清空 etcd 数据后重新加入。期间集群不可用，运行中的容器一般不受影响。", "K3s stops on every server, the cluster goes back to snapshot {name} (objects created or changed since are lost), and the other servers drop their etcd data and join again. The cluster is unavailable meanwhile; running containers usually keep running.", { name: snapshot.name }),
      { title: localize("从快照恢复？", "Restore from the snapshot?"), confirmLabel: localize("恢复", "Restore"), destructive: true, requireText: cluster.name },
    );
    if (ok) await start("ha/restore", { snapshot: snapshot.name }, localize("已开始恢复", "Restore started"));
  };
  const schedule = async () => {
    const value = cron.trim() || data?.cron || "0 */6 * * *";
    const keep = Number(retention || data?.retention || 12);
    const ok = await confirm(localize("在每台服务器上写入快照计划「{cron}」、保留 {keep} 份，并逐台重启 K3s（虚拟 IP 保证接口不中断）。", "Writes the schedule “{cron}”, keeping {keep}, on every server and restarts K3s on one server at a time (the virtual IP keeps the API up).", { cron: value, keep }), { title: localize("修改快照计划？", "Change the snapshot schedule?"), confirmLabel: localize("修改", "Change") });
    if (ok) await start("ha/schedule", { cron: value, retention: keep }, localize("已开始修改快照计划", "Schedule change started"));
  };

  const hostName = (id: string) => hostDisplayName(id, hosts.length ? hosts : undefined, t);
  const select = (value: string, onChange: (value: string) => void, label: string) => (
    <Select className={`w-auto ${input}`} value={value} onChange={(event) => onChange(event.target.value)} aria-label={label}>
      <option value="">{label}</option>
      {others.map((host) => <option key={host.id} value={host.id}>{host.name} · {host.address}</option>)}
    </Select>
  );

  return (
    <section className="space-y-3">
      <p className="font-medium">{localize("高可用", "High availability")}</p>
      {!open ? (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted-foreground">{localize("多台控制节点 + 虚拟 IP：关掉任意一台，集群照常工作。", "Several servers behind a virtual IP: the cluster keeps working with any one of them off.")}</span>
          <Button size="sm" variant="outline" onClick={() => setOpen(true)}>{localize("查看", "Show")}</Button>
        </div>
      ) : info.error ? (
        <p className="rounded-md bg-destructive/10 px-3 py-2 text-xs text-destructive">{errorMessage(info.error, t)}</p>
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{localize("正在读取每台服务器的状态…", "Reading each server's state…")}</p>
      ) : !data.ha ? (
        <div className="space-y-2 rounded-md bg-muted/40 p-3 text-xs">
          <p>{localize("当前是单台服务器（数据存储：{store}）。启用后改用内置 etcd，至少再加入 2 台控制节点（共 3 台）才能在关掉一台时不中断。", "One server now (datastore: {store}). Enabling moves it to embedded etcd; add at least 2 more servers (3 in all) to survive one being off.", { store: data.datastore || "?" })}</p>
          <label className="block space-y-1">
            <span>{localize("虚拟 IP（与节点同网段、没有被使用的地址）", "Virtual IP (an unused address on the nodes' network)")}</span>
            <Input className={`w-auto ${cn(input, "font-mono")}`} value={vip} onChange={(event) => setVip(event.target.value)} placeholder="10.88.0.100" />
          </label>
          <label className="block space-y-1">
            <span>{localize("网卡（留空则按虚拟 IP 的路由自动选择）", "Interface (empty: chosen by the route to the virtual IP)")}</span>
            <Input className={`w-auto ${cn(input, "font-mono")}`} value={iface} onChange={(event) => setIface(event.target.value)} placeholder="eth1" />
          </label>
          <p className="font-medium">{localize("再加入的控制节点（2 台，可稍后在「节点」里加）", "More servers (2; can also be added later under Nodes)")}</p>
          {servers.map((value, index) => <div key={`s${index}`}>{select(value, (next) => setServers((current) => current.map((item, at) => (at === index ? next : item))), localize("第 {n} 台控制节点", "Server {n}", { n: index + 2 }))}</div>)}
          <p className="font-medium">{localize("工作节点（可选）", "Workers (optional)")}</p>
          {workers.map((value, index) => (
            <div key={`w${index}`} className="flex gap-1">
              {select(value, (next) => setWorkers((current) => current.map((item, at) => (at === index ? next : item))), localize("选择主机", "Choose a host"))}
              <Button size="sm" variant="ghost" className="h-8" onClick={() => setWorkers((current) => current.filter((_, at) => at !== index))}>{localize("去掉", "Drop")}</Button>
            </div>
          ))}
          <Button size="sm" variant="ghost" onClick={() => setWorkers((current) => [...current, ""])}>{localize("添加工作节点", "Add a worker")}</Button>
          {duplicate && <p className="text-destructive">{localize("同一台主机只能选一次", "Choose each host once")}</p>}
          {extra.length === 1 && <p className="text-amber-600">{localize("2 台控制节点时坏一台 etcd 就失去多数，请选 2 台或都不选", "With 2 servers, etcd loses its majority when one is off: choose both or none")}</p>}
          <p className="text-muted-foreground">{localize("节点之间要放行 6443、2379–2380、10250/tcp 和 8472/udp。实验室虚拟机请勾选「实验室内网」，虚拟 IP 用 10.88.0.x 里没分配的地址（如 10.88.0.100）。", "Allow 6443, 2379–2380, 10250/tcp and 8472/udp between nodes. For lab machines use the lab network and an unassigned 10.88.0.x address (such as 10.88.0.100).")}</p>
          <Button size="sm" disabled={busy || Boolean(taskId) || !validVip || duplicate || extra.length === 1} onClick={() => void enable()}>{busy ? localize("正在提交…", "Submitting…") : localize("启用高可用", "Enable high availability")}</Button>
        </div>
      ) : (
        <div className="space-y-3 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant={data.vipUp ? "success" : "danger"}>{data.vipUp ? localize("虚拟 IP 可用", "Virtual IP up") : localize("虚拟 IP 无应答", "Virtual IP down")}</Badge>
            <span className="font-mono">{data.vip}:6443</span>
            <span className="text-muted-foreground">{localize("数据存储 {store}", "Datastore {store}", { store: data.datastore || "?" })}</span>
            <Button size="sm" variant="ghost" className="ml-auto h-7" onClick={info.reload}>{localize("刷新", "Refresh")}</Button>
          </div>
          <ul className="space-y-1">
            {data.servers.map((server) => (
              <li key={server.hostId} className="flex flex-wrap items-center gap-2 rounded-md border px-3 py-1.5">
                <span className="status-dot" data-status={server.online && server.k3s === "active" ? "online" : "offline"} />
                <span className="font-medium">{server.node || hostName(server.hostId)}</span>
                <span className="text-muted-foreground">{hostName(server.hostId)}</span>
                {server.leader && <Badge variant="outline">{localize("etcd 主", "etcd leader")}</Badge>}
                <span className="ml-auto text-muted-foreground">{server.online ? `K3s ${server.k3s || "?"}` : localize("Agent 离线", "Agent offline")}</span>
                {server.online && server.k3s !== "active" && data.servers.length > 1 && <Button size="sm" variant="outline" className="h-7" disabled={busy} onClick={() => void repair(server)}>{localize("修复", "Repair")}</Button>}
              </li>
            ))}
          </ul>
          {data.servers.length < 3 && <p className="text-amber-600">{localize("只有 {n} 台控制节点：在「节点」里以控制节点身份再加入，共 3 台才能容忍一台故障。", "Only {n} servers: add more as servers under Nodes; 3 in all survive one failure.", { n: data.servers.length })}</p>}
          <div className="space-y-1.5 rounded-md bg-muted/40 p-3">
            <div className="flex items-center gap-2">
              <p className="font-medium">{localize("etcd 快照", "etcd snapshots")}</p>
              <span className="text-muted-foreground">{localize("计划 {cron}，保留 {n} 份", "Schedule {cron}, keeping {n}", { cron: data.cron || "0 */12 * * *", n: data.retention || 5 })}</span>
              <Button size="sm" variant="outline" className="ml-auto h-7" disabled={busy} onClick={() => void start("ha/snapshots", undefined, localize("已开始快照", "Snapshot started"))}>{localize("立即快照", "Snapshot now")}</Button>
            </div>
            {data.snapshots.length === 0 ? <p className="text-muted-foreground">{localize("还没有快照", "No snapshots yet")}</p> : (
              <ul className="max-h-48 space-y-1 overflow-auto">
                {data.snapshots.slice().sort((a, b) => b.created.localeCompare(a.created)).map((snapshot) => (
                  <li key={snapshot.name} className="flex items-center gap-2">
                    <span className="min-w-0 truncate font-mono">{snapshot.name}</span>
                    <span className="shrink-0 text-muted-foreground">{(snapshot.size / 1048576).toFixed(1)} MB · {new Date(snapshot.created).toLocaleString()}</span>
                    <Button size="sm" variant="ghost" className="ml-auto h-6 text-destructive" disabled={busy || !snapshot.location.startsWith("file://")} onClick={() => void restore(snapshot)}>{localize("恢复", "Restore")}</Button>
                  </li>
                ))}
              </ul>
            )}
            <div className="grid grid-cols-[1fr_5rem_auto] items-center gap-2 pt-1">
              <Input className={`w-auto ${cn(input, "font-mono")}`} value={cron} onChange={(event) => setCron(event.target.value)} placeholder={data.cron || "0 */6 * * *"} aria-label={localize("快照计划（cron）", "Schedule (cron)")} />
              <Input className={`w-auto ${input}`} type="number" min={1} max={100} value={retention} onChange={(event) => setRetention(event.target.value)} placeholder={String(data.retention || 12)} aria-label={localize("保留份数", "Keep")} />
              <Button size="sm" variant="outline" className="h-8" disabled={busy || (!cron.trim() && !retention)} onClick={() => void schedule()}>{localize("修改计划", "Change")}</Button>
            </div>
          </div>
        </div>
      )}
      {taskId && <div className="rounded-md border p-3 text-sm"><TaskView cluster={cluster} taskId={taskId} /></div>}
      {confirmDialog}
    </section>
  );
}

/** Node tuning: a profile written on each node, one node at a time. */
export function ClusterTuning({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const [open, setOpen] = useState(false);
  const info = useV8Query(`k8s-tuning:${cluster.id}`, async () => {
    const response = await v8Api.call<{ success: boolean; info?: TuningInfo; message?: string }>("GET", `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/tuning`);
    if (!response.success || !response.info) throw responseError(response, t);
    return response.info;
  }, [cluster.id], { enabled: open, retry: 0 });
  const hosts = useHosts(open);
  const { busy, taskId, start } = useTaskStarter(cluster);
  const [profile, setProfile] = useState("general");
  const [mapping, setMapping] = useState<Record<string, string>>({});
  const data = info.data;
  const hostFor = (node: Node) => mapping[node.name] ?? guessHost(node, hosts)?.id ?? "";
  const targets = (data?.nodes || []).map((node) => ({ node: node.name, hostId: hostFor(node) })).filter((item) => item.hostId);
  const apply = async () => {
    const ok = await confirm(
      localize("按「{profile}」逐台调优 {n} 个节点：有其他节点时先把 Pod 迁走，写入配置后重启该节点的 K3s，就绪后恢复调度；某台没能就绪会自动去掉配置。", "Tunes {n} nodes as “{profile}”, one at a time: pods move to other nodes first when there are any, the settings are written and K3s restarts there, and the node is opened again when ready; a node that does not come back gets its settings taken out.", { profile: words(profileText[profile]?.title, profile), n: targets.length }),
      { title: localize("调优节点？", "Tune the nodes?"), confirmLabel: localize("开始", "Start") },
    );
    if (ok) await start("tuning", { profile, targets }, localize("已开始调优", "Tuning started"));
  };
  return (
    <section className="space-y-3">
      <p className="font-medium">{localize("节点调优", "Node tuning")}</p>
      {!open ? (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted-foreground">{localize("每节点 Pod 数、系统预留、驱逐阈值、镜像清理和内核参数。", "Pods per node, resources kept back, eviction, image cleanup and kernel settings.")}</span>
          <Button size="sm" variant="outline" onClick={() => setOpen(true)}>{localize("设置", "Set up")}</Button>
        </div>
      ) : info.error ? (
        <p className="rounded-md bg-destructive/10 px-3 py-2 text-xs text-destructive">{errorMessage(info.error, t)}</p>
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{localize("加载中…", "Loading…")}</p>
      ) : (
        <div className="space-y-2 text-xs">
          <div className="space-y-1.5" role="radiogroup" aria-label={localize("调优方案", "Profile")}>
            {data.profiles.map((item) => (
              <label key={item.name} className={cn("flex cursor-pointer items-start gap-2 rounded-md border px-3 py-2", profile === item.name && "border-primary bg-primary/5")}>
                <Radio name="k8s-tuning" className="mt-0.5" checked={profile === item.name} onChange={() => setProfile(item.name)} />
                <span><span className="font-medium">{words(profileText[item.name]?.title, item.name)}</span><span className="block text-muted-foreground">{words(profileText[item.name]?.note)}</span></span>
              </label>
            ))}
          </div>
          <div className="space-y-1.5 rounded-md bg-muted/40 p-3">
            <p className="font-medium">{localize("节点对应的面板主机（当前每节点 Pod 上限）", "Panel host of each node (current pod limit)")}</p>
            {data.nodes.map((node) => (
              <div key={node.name} className="grid grid-cols-[minmax(0,9rem)_1fr] items-center gap-2">
                <span className="truncate">{node.name} <span className="text-muted-foreground">· {node.maxPods || "?"}</span></span>
                <Select className={`w-auto ${input}`} value={hostFor(node)} onChange={(event) => setMapping((current) => ({ ...current, [node.name]: event.target.value }))}>
                  <option value="">{localize("不调整这个节点", "Leave it as is")}</option>
                  {hosts.map((host) => <option key={host.id} value={host.id}>{host.name} · {host.address}</option>)}
                </Select>
              </div>
            ))}
          </div>
          <Button size="sm" disabled={busy || Boolean(taskId) || targets.length === 0} onClick={() => void apply()}>{localize("调优 {n} 个节点", "Tune {n} nodes", { n: targets.length })}</Button>
        </div>
      )}
      {taskId && <div className="rounded-md border p-3 text-sm"><TaskView cluster={cluster} taskId={taskId} /></div>}
      {confirmDialog}
    </section>
  );
}

/** Teardown: K3s uninstalled from every node the panel knows. */
export function ClusterTeardown({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const [open, setOpen] = useState(false);
  const info = useV8Query(`k8s-ha:${cluster.id}`, async () => {
    const response = await v8Api.call<{ success: boolean; info?: HAInfo; message?: string }>("GET", `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/ha`);
    if (!response.success || !response.info) throw responseError(response, t);
    return response.info;
  }, [cluster.id], { enabled: open, retry: 0, timeoutMs: 90_000 });
  const hosts = useHosts(open);
  const { busy, taskId, start } = useTaskStarter(cluster);
  const [mapping, setMapping] = useState<Record<string, string>>({});
  const data = info.data;
  const workers = (data?.nodes || []).filter((node) => !node.controlPlane);
  const servers = new Set((data?.servers || []).map((server) => server.hostId));
  const candidates = hosts.filter((host) => !servers.has(host.id));
  const hostFor = (node: Node) => mapping[node.name] ?? guessHost(node, candidates)?.id ?? "";
  const agents = workers.map((node) => ({ node: node.name, hostId: hostFor(node) })).filter((item) => item.hostId);
  const teardown = async () => {
    const ok = await confirm(
      localize("会在 {n} 台主机上卸载 K3s（工作节点先、第一台服务器最后），集群里的所有工作负载、数据卷和 etcd 数据都会被删除，然后从面板移除这个集群。此操作不可撤销。", "K3s is uninstalled from {n} hosts (workers first, the first server last); every workload, volume and the etcd data in the cluster are deleted, then the panel forgets the cluster. This cannot be undone.", { n: agents.length + servers.size }),
      { title: localize("拆除集群 {name}？", "Tear down cluster {name}?", { name: cluster.name }), confirmLabel: localize("拆除", "Tear down"), destructive: true, requireText: cluster.name },
    );
    if (ok) await start("teardown", { confirm: cluster.name, agents }, localize("已开始拆除", "Teardown started"));
  };
  return (
    <section className="space-y-2 rounded-md border border-destructive/30 p-3">
      <p className="font-medium text-destructive">{localize("拆除集群", "Tear down the cluster")}</p>
      <p className="text-xs text-muted-foreground">{localize("在所有节点上卸载 K3s 并删除集群数据，主机本身保留。", "Uninstalls K3s from every node and deletes the cluster's data; the hosts stay.")}</p>
      {!open ? (
        <Button size="sm" variant="outline" className="border-destructive/40 text-destructive" onClick={() => setOpen(true)}>{localize("准备拆除", "Prepare")}</Button>
      ) : info.error ? (
        <p className="rounded-md bg-destructive/10 px-3 py-2 text-xs text-destructive">{errorMessage(info.error, t)}</p>
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{localize("加载中…", "Loading…")}</p>
      ) : (
        <div className="space-y-2 text-xs">
          <p>{localize("控制节点：{n} 台", "Servers: {n}", { n: servers.size })}</p>
          {workers.map((node) => (
            <div key={node.name} className="grid grid-cols-[minmax(0,8rem)_1fr] items-center gap-2">
              <span className="truncate">{node.name}</span>
              <Select className={`w-auto ${input}`} value={hostFor(node)} onChange={(event) => setMapping((current) => ({ ...current, [node.name]: event.target.value }))}>
                <option value="">{localize("不卸载（自行处理）", "Leave it (handle it yourself)")}</option>
                {candidates.map((host) => <option key={host.id} value={host.id}>{host.name} · {host.address}</option>)}
              </Select>
            </div>
          ))}
          <Button size="sm" variant="outline" className="border-destructive/40 text-destructive" disabled={busy || Boolean(taskId)} onClick={() => void teardown()}>{localize("拆除集群", "Tear down")}</Button>
        </div>
      )}
      {taskId && <div className="rounded-md border p-3 text-sm"><TaskView cluster={cluster} taskId={taskId} /></div>}
      {confirmDialog}
    </section>
  );
}
