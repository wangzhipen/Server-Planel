import { ErrorNotice } from "@/components/error-notice";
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
import "@/i18n/pages/k8s-ha";
import { translate } from "@/i18n";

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
      toast(translate("k8sHa.failed"), errorMessage(reason, t));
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
      translate("k8sHa.theServerSwitchesTo", { vip: vip.trim() })
        + (extra.length ? translate("k8sHa.thenMoreServersJoin", { n: extra.length }) : "")
        + (workers.filter(Boolean).length ? translate("k8sHa.andWorkers", { n: workers.filter(Boolean).length }) : "")
        + translate("k8sHa.thisCannotBeUndone"),
      { title: translate("k8sHa.enableHighAvailability"), confirmLabel: translate("k8sHa.enable"), destructive: true, requireText: cluster.name },
    );
    if (!ok) return;
    if (await start("ha", { vip: vip.trim(), interface: iface.trim(), servers: extra, workers: workers.filter(Boolean) }, translate("k8sHa.enablingStarted"))) info.reload();
  };
  const repair = async (server: HAServer) => {
    const name = server.node || hostName(server.hostId);
    const ok = await confirm(
      translate("k8sHa.forWhenK3sOn", { name }),
      { title: translate("k8sHa.repairTheServer"), confirmLabel: translate("k8sHa.repair") },
    );
    if (ok && await start("ha/repair", { host: server.hostId }, translate("k8sHa.repairStarted"))) info.reload();
  };
  const restore = async (snapshot: Snapshot) => {
    const ok = await confirm(
      translate("k8sHa.k3sStopsOnEvery", { name: snapshot.name }),
      { title: translate("k8sHa.restoreFromTheSnapshot"), confirmLabel: translate("k8sHa.restore"), destructive: true, requireText: cluster.name },
    );
    if (ok) await start("ha/restore", { snapshot: snapshot.name }, translate("k8sHa.restoreStarted"));
  };
  const schedule = async () => {
    const value = cron.trim() || data?.cron || "0 */6 * * *";
    const keep = Number(retention || data?.retention || 12);
    const ok = await confirm(translate("k8sHa.writesTheScheduleKeeping", { cron: value, keep }), { title: translate("k8sHa.changeTheSnapshotSchedule"), confirmLabel: translate("k8sHa.change") });
    if (ok) await start("ha/schedule", { cron: value, retention: keep }, translate("k8sHa.scheduleChangeStarted"));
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
      <p className="font-medium">{translate("k8sHa.highAvailability")}</p>
      {!open ? (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted-foreground">{translate("k8sHa.severalServersBehindA")}</span>
          <Button size="sm" variant="outline" onClick={() => setOpen(true)}>{translate("k8sHa.show")}</Button>
        </div>
      ) : info.error ? (
        <ErrorNotice error={info.error} onRetry={info.reload} compact />
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{translate("k8sHa.readingEachServerS")}</p>
      ) : !data.ha ? (
        <div className="space-y-2 rounded-md bg-muted/40 p-3 text-xs">
          <p>{translate("k8sHa.oneServerNowDatastore", { store: data.datastore || "?" })}</p>
          <label className="block space-y-1">
            <span>{translate("k8sHa.virtualIpAnUnused")}</span>
            <Input className={`w-auto ${cn(input, "font-mono")}`} value={vip} onChange={(event) => setVip(event.target.value)} placeholder="10.88.0.100" />
          </label>
          <label className="block space-y-1">
            <span>{translate("k8sHa.interfaceEmptyChosenBy")}</span>
            <Input className={`w-auto ${cn(input, "font-mono")}`} value={iface} onChange={(event) => setIface(event.target.value)} placeholder="eth1" />
          </label>
          <p className="font-medium">{translate("k8sHa.moreServers2Can")}</p>
          {servers.map((value, index) => <div key={`s${index}`}>{select(value, (next) => setServers((current) => current.map((item, at) => (at === index ? next : item))), translate("k8sHa.server", { n: index + 2 }))}</div>)}
          <p className="font-medium">{translate("k8sHa.workersOptional")}</p>
          {workers.map((value, index) => (
            <div key={`w${index}`} className="flex gap-1">
              {select(value, (next) => setWorkers((current) => current.map((item, at) => (at === index ? next : item))), translate("k8sHa.chooseAHost"))}
              <Button size="sm" variant="ghost" className="h-8" onClick={() => setWorkers((current) => current.filter((_, at) => at !== index))}>{translate("k8sHa.drop")}</Button>
            </div>
          ))}
          <Button size="sm" variant="ghost" onClick={() => setWorkers((current) => [...current, ""])}>{translate("k8sHa.addAWorker")}</Button>
          {duplicate && <p className="text-destructive">{translate("k8sHa.chooseEachHostOnce")}</p>}
          {extra.length === 1 && <p className="text-amber-600">{translate("k8sHa.with2ServersEtcd")}</p>}
          <p className="text-muted-foreground">{translate("k8sHa.allow644323792380")}</p>
          <Button size="sm" disabled={busy || Boolean(taskId) || !validVip || duplicate || extra.length === 1} onClick={() => void enable()}>{busy ? translate("k8sHa.submitting") : translate("k8sHa.enableHighAvailability2")}</Button>
        </div>
      ) : (
        <div className="space-y-3 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant={data.vipUp ? "success" : "danger"}>{data.vipUp ? translate("k8sHa.virtualIpUp") : translate("k8sHa.virtualIpDown")}</Badge>
            <span className="font-mono">{data.vip}:6443</span>
            <span className="text-muted-foreground">{translate("k8sHa.datastore", { store: data.datastore || "?" })}</span>
            <Button size="sm" variant="ghost" className="ml-auto h-7" onClick={info.reload}>{translate("k8sHa.refresh")}</Button>
          </div>
          <ul className="space-y-1">
            {data.servers.map((server) => (
              <li key={server.hostId} className="flex flex-wrap items-center gap-2 rounded-md border px-3 py-1.5">
                <span className="status-dot" data-status={server.online && server.k3s === "active" ? "online" : "offline"} />
                <span className="font-medium">{server.node || hostName(server.hostId)}</span>
                <span className="text-muted-foreground">{hostName(server.hostId)}</span>
                {server.leader && <Badge variant="outline">{translate("k8sHa.etcdLeader")}</Badge>}
                <span className="ml-auto text-muted-foreground">{server.online ? `K3s ${server.k3s || "?"}` : translate("k8sHa.agentOffline")}</span>
                {server.online && server.k3s !== "active" && data.servers.length > 1 && <Button size="sm" variant="outline" className="h-7" disabled={busy} onClick={() => void repair(server)}>{translate("k8sHa.repair")}</Button>}
              </li>
            ))}
          </ul>
          {data.servers.length < 3 && <p className="text-amber-600">{translate("k8sHa.onlyServersAddMore", { n: data.servers.length })}</p>}
          <div className="space-y-1.5 rounded-md bg-muted/40 p-3">
            <div className="flex items-center gap-2">
              <p className="font-medium">{translate("k8sHa.etcdSnapshots")}</p>
              <span className="text-muted-foreground">{translate("k8sHa.scheduleKeeping", { cron: data.cron || "0 */12 * * *", n: data.retention || 5 })}</span>
              <Button size="sm" variant="outline" className="ml-auto h-7" disabled={busy} onClick={() => void start("ha/snapshots", undefined, translate("k8sHa.snapshotStarted"))}>{translate("k8sHa.snapshotNow")}</Button>
            </div>
            {data.snapshots.length === 0 ? <p className="text-muted-foreground">{translate("k8sHa.noSnapshotsYet")}</p> : (
              <ul className="max-h-48 space-y-1 overflow-auto">
                {data.snapshots.slice().sort((a, b) => b.created.localeCompare(a.created)).map((snapshot) => (
                  <li key={snapshot.name} className="flex items-center gap-2">
                    <span className="min-w-0 truncate font-mono">{snapshot.name}</span>
                    <span className="shrink-0 text-muted-foreground">{(snapshot.size / 1048576).toFixed(1)} MB · {new Date(snapshot.created).toLocaleString()}</span>
                    <Button size="sm" variant="ghost" className="ml-auto h-6 text-destructive" disabled={busy || !snapshot.location.startsWith("file://")} onClick={() => void restore(snapshot)}>{translate("k8sHa.restore")}</Button>
                  </li>
                ))}
              </ul>
            )}
            <div className="grid grid-cols-[1fr_5rem_auto] items-center gap-2 pt-1">
              <Input className={`w-auto ${cn(input, "font-mono")}`} value={cron} onChange={(event) => setCron(event.target.value)} placeholder={data.cron || "0 */6 * * *"} aria-label={translate("k8sHa.scheduleCron")} />
              <Input className={`w-auto ${input}`} type="number" min={1} max={100} value={retention} onChange={(event) => setRetention(event.target.value)} placeholder={String(data.retention || 12)} aria-label={translate("k8sHa.keep")} />
              <Button size="sm" variant="outline" className="h-8" disabled={busy || (!cron.trim() && !retention)} onClick={() => void schedule()}>{translate("k8sHa.change2")}</Button>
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
      translate("k8sHa.tunesNodesAsOne", { profile: words(profileText[profile]?.title, profile), n: targets.length }),
      { title: translate("k8sHa.tuneTheNodes"), confirmLabel: translate("k8sHa.start") },
    );
    if (ok) await start("tuning", { profile, targets }, translate("k8sHa.tuningStarted"));
  };
  return (
    <section className="space-y-3">
      <p className="font-medium">{translate("k8sHa.nodeTuning")}</p>
      {!open ? (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted-foreground">{translate("k8sHa.podsPerNodeResources")}</span>
          <Button size="sm" variant="outline" onClick={() => setOpen(true)}>{translate("k8sHa.setUp")}</Button>
        </div>
      ) : info.error ? (
        <ErrorNotice error={info.error} onRetry={info.reload} compact />
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{translate("k8sHa.loading")}</p>
      ) : (
        <div className="space-y-2 text-xs">
          <div className="space-y-1.5" role="radiogroup" aria-label={translate("k8sHa.profile")}>
            {data.profiles.map((item) => (
              <label key={item.name} className={cn("flex cursor-pointer items-start gap-2 rounded-md border px-3 py-2", profile === item.name && "border-primary bg-primary/5")}>
                <Radio name="k8s-tuning" className="mt-0.5" checked={profile === item.name} onChange={() => setProfile(item.name)} />
                <span><span className="font-medium">{words(profileText[item.name]?.title, item.name)}</span><span className="block text-muted-foreground">{words(profileText[item.name]?.note)}</span></span>
              </label>
            ))}
          </div>
          <div className="space-y-1.5 rounded-md bg-muted/40 p-3">
            <p className="font-medium">{translate("k8sHa.panelHostOfEach")}</p>
            {data.nodes.map((node) => (
              <div key={node.name} className="grid grid-cols-[minmax(0,9rem)_1fr] items-center gap-2">
                <span className="truncate">{node.name} <span className="text-muted-foreground">· {node.maxPods || "?"}</span></span>
                <Select className={`w-auto ${input}`} value={hostFor(node)} onChange={(event) => setMapping((current) => ({ ...current, [node.name]: event.target.value }))}>
                  <option value="">{translate("k8sHa.leaveItAsIs")}</option>
                  {hosts.map((host) => <option key={host.id} value={host.id}>{host.name} · {host.address}</option>)}
                </Select>
              </div>
            ))}
          </div>
          <Button size="sm" disabled={busy || Boolean(taskId) || targets.length === 0} onClick={() => void apply()}>{translate("k8sHa.tuneNodes", { n: targets.length })}</Button>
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
      translate("k8sHa.k3sIsUninstalledFrom", { n: agents.length + servers.size }),
      { title: translate("k8sHa.tearDownCluster", { name: cluster.name }), confirmLabel: translate("k8sHa.tearDown"), destructive: true, requireText: cluster.name },
    );
    if (ok) await start("teardown", { confirm: cluster.name, agents }, translate("k8sHa.teardownStarted"));
  };
  return (
    <section className="space-y-2 rounded-md border border-destructive/30 p-3">
      <p className="font-medium text-destructive">{translate("k8sHa.tearDownTheCluster")}</p>
      <p className="text-xs text-muted-foreground">{translate("k8sHa.uninstallsK3sFromEvery")}</p>
      {!open ? (
        <Button size="sm" variant="outline" className="border-destructive/40 text-destructive" onClick={() => setOpen(true)}>{translate("k8sHa.prepare")}</Button>
      ) : info.error ? (
        <ErrorNotice error={info.error} onRetry={info.reload} compact />
      ) : !data ? (
        <p className="text-xs text-muted-foreground">{translate("k8sHa.loading")}</p>
      ) : (
        <div className="space-y-2 text-xs">
          <p>{translate("k8sHa.servers", { n: servers.size })}</p>
          {workers.map((node) => (
            <div key={node.name} className="grid grid-cols-[minmax(0,8rem)_1fr] items-center gap-2">
              <span className="truncate">{node.name}</span>
              <Select className={`w-auto ${input}`} value={hostFor(node)} onChange={(event) => setMapping((current) => ({ ...current, [node.name]: event.target.value }))}>
                <option value="">{translate("k8sHa.leaveItHandleIt")}</option>
                {candidates.map((host) => <option key={host.id} value={host.id}>{host.name} · {host.address}</option>)}
              </Select>
            </div>
          ))}
          <Button size="sm" variant="outline" className="border-destructive/40 text-destructive" disabled={busy || Boolean(taskId)} onClick={() => void teardown()}>{translate("k8sHa.tearDown2")}</Button>
        </div>
      )}
      {taskId && <div className="rounded-md border p-3 text-sm"><TaskView cluster={cluster} taskId={taskId} /></div>}
      {confirmDialog}
    </section>
  );
}
