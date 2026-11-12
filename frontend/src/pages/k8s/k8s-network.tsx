import { useMemo, useState } from "react";
import { ExternalLink, Globe, Lock, Plus, RefreshCw, Route as RouteIcon, ShieldCheck } from "lucide-react";

import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { invalidateAsyncCache, useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { editableObject } from "./k8s-actions";
import { ChangeReview, type ApplyResult, type Plan } from "./k8s-change";
import { useK8sLive } from "./k8s-data";
import { SYSTEM_NAMESPACES } from "./k8s-unlock";
import { meta, sortObjects, type K8sCluster, type K8sObject } from "./k8s-format";
import { TaskView } from "./k8s-storage-ops";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type Controller = { name: string; namespace: string; class: string; type: string; httpNodePort?: number; httpsNodePort?: number; external?: string[] };
type Route = { domain: string; namespace: string; ingress: string; target: string; https: boolean; cert?: string };
type Addon = { id: string; name: string; version: string; namespace: string; zh: string; en: string; state: "missing" | "installing" | "ready" | "degraded" | "foreign"; ready?: string; task?: string; installed?: string; upgradable?: boolean };
type Exposed = { namespace: string; name: string; type: string; ports: Array<{ name?: string; port: number; nodePort?: number; protocol: string }>; external?: string[] };
export type Network = {
  path: "A" | "B" | "C"; controllers: Controller[]; classes: string[]; defaultClass?: string; addons: Addon[];
  issuers: Array<{ name: string; ready: boolean; message?: string }>;
  panel?: { hostId: string; installed: boolean; owns80: boolean; routes: Route[] };
  exposed: Exposed[]; nodes: string[];
};

const ISSUER = "sp-letsencrypt";

const networkKey = (clusterId: string) => `k8s-network:${clusterId}`;

export function useNetwork(cluster: K8sCluster) {
  return useV8Query(networkKey(cluster.id), async (signal) => (await v8Api.getK8sNetwork(cluster.id, { signal })).network as Network, [cluster.id], { timeoutMs: 60_000, staleWhileRevalidate: true });
}

const pathText = {
  A: [localize("A：集群自己的 Ingress 控制器接管 80/443", "A: the cluster's ingress controller serves 80/443"), localize("域名解析到节点，请求经 Ingress 转给服务；HTTPS 证书由集群里的 cert-manager 自动申请。", "Domains point at the nodes; the Ingress routes requests to services; cert-manager issues HTTPS certificates in the cluster.")],
  B: [localize("B：面板的 Nginx 占用 80/443，转发给 Ingress 控制器", "B: the panel's Nginx owns 80/443 and forwards to the ingress controller"), localize("域名先到面板 Nginx（网站模块），再转到 Ingress 控制器的节点端口；HTTPS 证书由网站模块申请和续期。", "Requests reach the panel's Nginx (website module), which forwards them to the ingress controller's node port; the website module issues and renews certificates.")],
  C: [localize("C：还没有 Ingress 控制器", "C: no ingress controller yet"), localize("先安装一个 Ingress 控制器（下方一键安装），然后按 A 或 B 的方式发布。", "Install an ingress controller below first, then publish as in A or B.")],
} as const;

/** Path A is "the controller serves 80/443" only when it is exposed that
 * way (a load balancer address); a node-port controller is reached on its
 * node ports, and a domain pointed at a node does not answer on 80. */
function pathTitle(data: Network) {
  if (data.path !== "A") return pathText[data.path][0];
  const nodePort = data.controllers.find((controller) => !(controller.external || []).length && controller.httpNodePort);
  if (!nodePort) return pathText.A[0];
  return localize("A：集群的 Ingress 控制器通过节点端口 {http}/{https} 接收请求（80/443 需要面板 Nginx 或负载均衡转发）", "A: the cluster's ingress controller listens on node ports {http}/{https} (80/443 need the panel's Nginx or a load balancer in front)", { http: nodePort.httpNodePort ?? "", https: nodePort.httpsNodePort ?? "—" });
}

/** Network overview: the traffic path, add-ons, published sites, external ports and certificates. */
export function NetworkOverview({ cluster, admin, readOnly }: { cluster: K8sCluster; admin: boolean; readOnly: boolean }) {
  const network = useNetwork(cluster);
  const ingresses = useK8sLive(cluster.id, "ingresses", "");
  const services = useK8sLive(cluster.id, "services", "");
  const [addon, setAddon] = useState<{ addon: Addon; remove: boolean; upgrade?: boolean } | null>(null);
  const [creating, setCreating] = useState(false);
  const [publishing, setPublishing] = useState<{ ingress: K8sObject; host: string } | null>(null);
  const [securing, setSecuring] = useState<{ ingress: K8sObject; host: string } | null>(null);
  const [editingService, setEditingService] = useState<K8sObject | null>(null);
  const data = network.data;
  const reload = () => { invalidateAsyncCache(networkKey(cluster.id)); network.reload(); };
  if (network.error && !data) return <ErrorNotice error={network.error} onRetry={network.reload} />;
  if (!data) return <p className="py-6 text-center text-sm text-muted-foreground">{localize("正在读取网络情况…", "Reading the network…")}</p>;
  const routes = new Map((data.panel?.routes || []).map((route) => [route.domain, route]));
  const sites = sortObjects(ingresses.items).flatMap((ingress) => (ingress.spec?.rules || []).filter((rule: K8sObject) => rule.host).map((rule: K8sObject) => ({ ingress, host: rule.host as string })));
  const node = data.nodes[0];
  return (
    <div className="space-y-4">
      <Card>
        <CardContent className="space-y-2 p-4">
          <div className="flex flex-wrap items-center gap-2">
            <RouteIcon className="h-4 w-4 text-primary" />
            <span className="font-medium">{pathTitle(data)}</span>
            <Button size="sm" variant="ghost" className="ml-auto" onClick={reload} aria-label={localize("刷新", "Refresh")}><RefreshCw className="h-4 w-4" /></Button>
          </div>
          <p className="text-sm text-muted-foreground">{pathText[data.path][1]}</p>
          {data.controllers.length > 0 && (
            <ul className="space-y-1 text-xs">
              {data.controllers.map((controller) => (
                <li key={`${controller.namespace}/${controller.name}`} className="flex flex-wrap gap-x-3">
                  <span className="font-medium">{controller.class === "traefik" ? "Traefik" : "ingress-nginx"}</span>
                  <span className="text-muted-foreground">{controller.namespace}/{controller.name} · {controller.type}</span>
                  {controller.httpNodePort ? <span className="num">HTTP → :{controller.httpNodePort}</span> : null}
                  {controller.httpsNodePort ? <span className="num">HTTPS → :{controller.httpsNodePort}</span> : null}
                  {controller.external?.length ? <span>{localize("外部地址 {a}", "External {a}", { a: controller.external.join(", ") })}</span> : null}
                </li>
              ))}
            </ul>
          )}
          {data.path === "B" && !data.panel?.installed && <p className="text-xs text-warning">{localize("节点上没有找到面板管理的 Nginx。", "No panel-managed Nginx was found on the node.")}</p>}
        </CardContent>
      </Card>

      <section className="space-y-2">
        <h4 className="text-sm font-medium">{localize("集群组件", "Cluster add-ons")}</h4>
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
          {data.addons.map((item) => (
            <div key={item.id} className="space-y-1.5 rounded-lg border p-3 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{item.name}</span>
                <span className="text-xs text-muted-foreground">{item.installed && item.installed !== item.version ? item.installed : item.version}</span>
                {item.upgradable && <Badge variant="warning">{localize("可升级到 {v}", "{v} available", { v: item.version })}</Badge>}
                <AddonBadge addon={item} />
              </div>
              <p className="text-xs text-muted-foreground">{localize(item.zh, item.en)}</p>
              {admin && (
                <div className="flex gap-2">
                  {item.state === "missing" && <Button size="sm" onClick={() => setAddon({ addon: item, remove: false })}>{localize("安装", "Install")}</Button>}
                  {item.state === "installing" && item.task && <Button size="sm" variant="outline" onClick={() => setAddon({ addon: item, remove: false })}>{localize("查看进度", "Progress")}</Button>}
                  {item.upgradable && <Button size="sm" onClick={() => setAddon({ addon: item, remove: false, upgrade: true })}>{localize("升级", "Upgrade")}</Button>}
                  {(item.state === "ready" || item.state === "degraded") && <Button size="sm" variant="outline" className="text-destructive" onClick={() => setAddon({ addon: item, remove: true })}>{localize("卸载", "Remove")}</Button>}
                </div>
              )}
            </div>
          ))}
        </div>
      </section>

      <section className="space-y-2">
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="text-sm font-medium">{localize("网站（按域名访问）", "Sites (by domain)")}</h4>
          {!readOnly && <Button size="sm" className="ml-auto" onClick={() => setCreating(true)} disabled={data.path === "C"}><Plus className="h-4 w-4" />{localize("发布网站", "Publish a site")}</Button>}
        </div>
        {sites.length === 0 ? <p className="rounded-lg border px-3 py-4 text-center text-sm text-muted-foreground">{localize("还没有按域名访问的服务", "No services are reachable by domain yet")}</p> : (
          <ul className="divide-y rounded-lg border">
            {sites.map(({ ingress, host }) => {
              const route = routes.get(host);
              const tls = (ingress.spec?.tls || []).some((item: K8sObject) => (item.hosts || []).includes(host));
              const managedCert = meta(ingress).annotations?.["cert-manager.io/cluster-issuer"];
              const backend = ingress.spec?.rules?.find((rule: K8sObject) => rule.host === host)?.http?.paths?.[0]?.backend?.service;
              const https = data.path === "B" ? route?.https : tls;
              return (
                <li key={`${meta(ingress).namespace}/${meta(ingress).name}/${host}`} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 text-sm">
                  <div className="min-w-0 flex-1 basis-64">
                    <div className="flex flex-wrap items-center gap-2">
                      <a className="inline-flex items-center gap-1 font-medium hover:underline" href={`${https ? "https" : "http"}://${host}`} target="_blank" rel="noreferrer">{host}<ExternalLink className="h-3 w-3" /></a>
                      {https ? <Badge variant="success"><Lock className="mr-1 h-3 w-3" />HTTPS</Badge> : <Badge variant="secondary">HTTP</Badge>}
                      {data.path === "B" && (route ? <Badge variant="outline">{localize("已接入面板 Nginx", "On the panel's Nginx")}</Badge> : <Badge variant="warning">{localize("未接入面板 Nginx", "Not on the panel's Nginx")}</Badge>)}
                      {route?.cert && route.cert !== "active" && <Badge variant={route.cert === "failed" ? "danger" : "warning"}>{route.cert === "issuing" ? localize("证书申请中", "Issuing") : route.cert === "failed" ? localize("证书申请失败", "Certificate failed") : route.cert}</Badge>}
                      {managedCert && <Badge variant="outline">cert-manager</Badge>}
                    </div>
                    <p className="text-xs text-muted-foreground">{meta(ingress).namespace}/{meta(ingress).name}{backend ? ` → ${backend.name}:${backend.port?.number || backend.port?.name || ""}` : ""}</p>
                  </div>
                  {admin && data.path === "B" && (route
                    ? <UnpublishButton cluster={cluster} domain={host} onDone={reload} />
                    : <Button size="sm" variant="outline" onClick={() => setPublishing({ ingress, host })}><Globe className="h-4 w-4" />{localize("接入面板 Nginx", "Publish via panel Nginx")}</Button>)}
                  {!readOnly && data.path === "A" && !tls && <Button size="sm" variant="outline" onClick={() => setSecuring({ ingress, host })}><ShieldCheck className="h-4 w-4" />{localize("启用 HTTPS", "Enable HTTPS")}</Button>}
                </li>
              );
            })}
          </ul>
        )}
      </section>

      <section className="space-y-2">
        <h4 className="text-sm font-medium">{localize("对外端口（节点端口与负载均衡）", "External ports (node ports and load balancers)")}</h4>
        {data.exposed.length === 0 ? <p className="rounded-lg border px-3 py-4 text-center text-sm text-muted-foreground">{localize("没有对外暴露端口的服务", "No service exposes a port")}</p> : (
          <ul className="divide-y rounded-lg border">
            {data.exposed.map((item) => {
              const object = services.items.find((service) => meta(service).namespace === item.namespace && meta(service).name === item.name);
              return (
                <li key={`${item.namespace}/${item.name}`} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 text-sm">
                  <div className="min-w-0 flex-1 basis-64">
                    <div className="flex flex-wrap items-center gap-2"><span className="font-medium">{item.name}</span><Badge variant="secondary">{item.type === "NodePort" ? localize("节点端口", "NodePort") : localize("负载均衡", "LoadBalancer")}</Badge><span className="text-xs text-muted-foreground">{item.namespace}</span></div>
                    <p className="flex flex-wrap gap-x-3 text-xs text-muted-foreground">
                      {item.ports.map((port) => (
                        <span key={`${port.port}/${port.protocol}`} className="num">
                          {port.port}{port.nodePort ? <> → {node && port.protocol === "TCP" ? <a className="text-primary hover:underline" href={`http://${node}:${port.nodePort}`} target="_blank" rel="noreferrer">{node}:{port.nodePort}</a> : `:${port.nodePort}`}</> : null}/{port.protocol}
                        </span>
                      ))}
                      {item.external?.length ? <span>{localize("外部地址 {a}", "External {a}", { a: item.external.join(", ") })}</span> : null}
                    </p>
                  </div>
                  {!readOnly && object && <Button size="sm" variant="ghost" onClick={() => setEditingService(object)}>{localize("调整", "Adjust")}</Button>}
                </li>
              );
            })}
          </ul>
        )}
      </section>

      {data.issuers.length > 0 && (
        <section className="space-y-2">
          <h4 className="text-sm font-medium">{localize("证书签发方（cert-manager）", "Certificate issuers (cert-manager)")}</h4>
          <ul className="space-y-1 text-sm">
            {data.issuers.map((issuer) => (
              <li key={issuer.name} className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{issuer.name}</span>
                <Badge variant={issuer.ready ? "success" : "warning"}>{issuer.ready ? localize("可用", "Ready") : localize("未就绪", "Not ready")}</Badge>
                {issuer.message && !issuer.ready && <span className="text-xs text-muted-foreground">{issuer.message}</span>}
              </li>
            ))}
          </ul>
        </section>
      )}

      {addon && <AddonDialog cluster={cluster} addon={addon.addon} remove={addon.remove} upgrade={addon.upgrade} onClose={() => { setAddon(null); reload(); }} />}
      {creating && <SiteDialog cluster={cluster} network={data} services={services.items} onClose={() => setCreating(false)} onPublished={reload} />}
      {publishing && <PublishDialog cluster={cluster} ingress={publishing.ingress} host={publishing.host} onClose={() => setPublishing(null)} onDone={reload} />}
      {securing && <HttpsReview cluster={cluster} ingress={securing.ingress} host={securing.host} issuerReady={data.issuers.some((issuer) => issuer.name === ISSUER && issuer.ready)} onClose={() => setSecuring(null)} />}
      {editingService && <ServicePortsDialog cluster={cluster} service={editingService} onClose={() => { setEditingService(null); reload(); }} />}
    </div>
  );
}

function AddonBadge({ addon }: { addon: Addon }) {
  switch (addon.state) {
    case "ready": return <Badge variant="success">{localize("运行中 {r}", "Running {r}", { r: addon.ready || "" })}</Badge>;
    case "installing": return <Badge variant="warning">{localize("变更中", "Changing")}</Badge>;
    case "degraded": return <Badge variant="warning">{localize("未就绪 {r}", "Not ready {r}", { r: addon.ready || "" })}</Badge>;
    case "foreign": return <Badge variant="outline">{localize("已安装（非面板安装）", "Installed elsewhere")}</Badge>;
    default: return <Badge variant="secondary">{localize("未安装", "Not installed")}</Badge>;
  }
}

function AddonDialog({ cluster, addon, remove, upgrade = false, onClose }: { cluster: K8sCluster; addon: Addon; remove: boolean; upgrade?: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [email, setEmail] = useState("");
  const [agreed, setAgreed] = useState(false);
  const [taskId, setTaskId] = useState(addon.state === "installing" ? addon.task || "" : "");
  const [busy, setBusy] = useState(false);
  const start = async () => {
    setBusy(true);
    try {
      const response = await v8Api.runK8sAddon(cluster.id, { addon: addon.id, remove, upgrade, email: email.trim() });
      if (!response.success || !response.task) throw new Error(response.message || "failed");
      setTaskId((response.task as { id: string }).id);
      invalidateAsyncCache(`k8s-tasks:${cluster.id}`);
    } catch (reason) {
      toast(localize("无法开始", "Cannot start"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-2xl [&>*]:min-w-0">
        <DialogHeader>
          <DialogTitle>{upgrade ? localize("升级 {name}：{from} → {to}", "Upgrade {name}: {from} → {to}", { name: addon.name, from: addon.installed || "", to: addon.version }) : remove ? localize("卸载 {name}", "Remove {name}", { name: addon.name }) : localize("安装 {name} {version}", "Install {name} {version}", { name: addon.name, version: addon.version })}</DialogTitle>
          <DialogDescription>{upgrade
            ? localize("用新版本的对象覆盖旧版本并等待就绪，期间组件会滚动重启。旧版本无法自动退回：失败时任务停下，处理后可以继续。", "Overwrites the old version's objects with the new ones and waits until ready; the add-on restarts in a rolling way. The old version cannot be restored automatically: on a failure the task stops and can be resumed.")
            : remove
            ? addon.id === "cert-manager" ? localize("会删除证书组件和它的自定义资源：集群里由它签发的证书对象会一起删除（已签出的证书密钥保留）。", "Removes cert-manager and its custom resources: certificate objects go too (issued certificate secrets stay).") : localize("会删除 Ingress 控制器：依赖它的域名访问会中断。", "Removes the ingress controller: sites routed through it stop working.")
            : localize("会在集群里创建命名空间 {ns}、集群级权限和准入钩子。镜像默认从国内镜像源拉取，拉不到时自动换源；失败会自动回退。", "Creates the {ns} namespace, cluster-wide roles and admission webhooks. Images come from a mirror first and switch automatically; a failure rolls back.", { ns: addon.namespace })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          {taskId ? <TaskView cluster={cluster} taskId={taskId} /> : <>
            {!remove && !upgrade && addon.id === "cert-manager" && (
              <label className="block space-y-1">
                <span className="font-medium">{localize("证书联系邮箱（可选）", "Contact email (optional)")}</span>
                <Input className={`w-auto ${field}`} type="email" value={email} onChange={(event) => setEmail(event.target.value)} placeholder="you@example.com" />
                <span className="text-xs text-muted-foreground">{localize("Let's Encrypt 用它发送到期提醒；会同时创建签发方 {issuer}。", "Let's Encrypt sends expiry notices to it; the {issuer} issuer is created too.", { issuer: ISSUER })}</span>
              </label>
            )}
            <label className="flex items-start gap-2"><Checkbox className="mt-1" checked={agreed} onChange={(event) => setAgreed(event.target.checked)} />{upgrade ? localize("我确认升级", "I confirm the upgrade") : remove ? localize("我确认卸载", "I confirm the removal") : localize("我确认在集群里创建这些集群级对象", "I confirm creating these cluster-wide objects")}</label>
          </>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{taskId ? localize("关闭", "Close") : localize("取消", "Cancel")}</Button>
          {!taskId && <Button variant={remove ? "destructive" : "default"} disabled={!agreed || busy} onClick={start}>{upgrade ? localize("开始升级", "Upgrade") : remove ? localize("卸载", "Remove") : localize("开始安装", "Install")}</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function UnpublishButton({ cluster, domain, onDone }: { cluster: K8sCluster; domain: string; onDone: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const run = async () => {
    const ok = await confirm(localize("从面板 Nginx 删除 {domain} 的转发和它的证书。集群里的 Ingress 保留。", "Removes the forwarding of {domain} and its certificate from the panel's Nginx. The Ingress stays.", { domain }), { title: localize("取消发布？", "Unpublish?"), confirmLabel: localize("取消发布", "Unpublish"), destructive: true });
    if (!ok) return;
    try {
      const response = await v8Api.removeK8sRoute(cluster.id, { domain });
      if (!response.success) throw new Error((response as { message?: string }).message || "failed");
      toast(localize("已取消发布", "Unpublished"));
      onDone();
    } catch (reason) {
      toast(localize("操作失败", "Failed"), errorMessage(reason, t));
    }
  };
  return <><Button size="sm" variant="ghost" className="text-destructive" onClick={run}>{localize("取消发布", "Unpublish")}</Button>{confirmDialog}</>;
}

function PublishDialog({ cluster, ingress, host, onClose, onDone }: { cluster: K8sCluster; ingress: K8sObject; host: string; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [https, setHttps] = useState(true);
  const [force, setForce] = useState(true);
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    try {
      const response = await v8Api.publishK8sRoute(cluster.id, { domain: host, namespace: meta(ingress).namespace || "", ingress: meta(ingress).name || "", https, forceHttps: https && force });
      if (!response.success) throw new Error(response.message || "failed");
      if (response.message) toast(localize("已发布（HTTP）", "Published (HTTP)"), response.message);
      else toast(localize("已发布", "Published"), https ? localize("证书正在申请，几分钟内生效", "The certificate is being issued") : undefined);
      onDone();
      onClose();
    } catch (reason) {
      toast(localize("发布失败", "Publish failed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{localize("接入面板 Nginx：{host}", "Publish {host} via the panel's Nginx", { host })}</DialogTitle>
          <DialogDescription>{localize("在网站模块里创建一个站点（标注“来自 K8s”），把 {host} 转发到 Ingress 控制器。请先把域名解析到这台服务器。", "Creates a website-module site (marked \"From K8s\") forwarding {host} to the ingress controller. Point the domain at this server first.", { host })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-2 text-sm">
          <label className="flex items-center gap-2"><Checkbox checked={https} onChange={(event) => setHttps(event.target.checked)} />{localize("同时申请 HTTPS 证书（Let's Encrypt，自动续期）", "Also request an HTTPS certificate (Let's Encrypt, auto-renewed)")}</label>
          {https && <label className="flex items-center gap-2 pl-6"><Checkbox checked={force} onChange={(event) => setForce(event.target.checked)} />{localize("HTTP 自动跳转到 HTTPS", "Redirect HTTP to HTTPS")}</label>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={busy} onClick={run}>{localize("发布", "Publish")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Path A: the Ingress gets a TLS section and the panel's cert-manager issuer. */
function HttpsReview({ cluster, ingress, host, issuerReady, onClose }: { cluster: K8sCluster; ingress: K8sObject; host: string; issuerReady: boolean; onClose: () => void }) {
  const object = useMemo(() => {
    const copy = editableObject(ingress);
    copy.metadata.annotations = { ...(copy.metadata.annotations || {}), "cert-manager.io/cluster-issuer": ISSUER };
    const secretName = `${meta(ingress).name}-tls`.slice(0, 63);
    copy.spec.tls = [...(copy.spec.tls || []), { hosts: [host], secretName }];
    return copy;
  }, [ingress, host]);
  if (!issuerReady) return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader><DialogTitle>{localize("需要证书组件", "cert-manager needed")}</DialogTitle><DialogDescription>{localize("先在上方安装 cert-manager，等签发方 {issuer} 可用后再启用 HTTPS。也可以在“配置 → 密钥”里上传已有证书（TLS 类型），再在 Ingress 里引用。", "Install cert-manager above and wait for the {issuer} issuer, or upload an existing certificate as a TLS secret and reference it from the Ingress.", { issuer: ISSUER })}</DialogDescription></DialogHeader>
        <DialogFooter><Button onClick={onClose}>{localize("知道了", "OK")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
  return <ObjectsReview cluster={cluster} objects={[object]} title={localize("为 {host} 启用 HTTPS", "Enable HTTPS for {host}", { host })} description={localize("cert-manager 会通过 Ingress 完成验证并把证书写入密钥，自动续期。", "cert-manager validates through the Ingress, stores the certificate in a secret and renews it.")} onClose={onClose} />;
}

export function ObjectsReview({ cluster, objects, title, description, onClose, onApplied }: { cluster: K8sCluster; objects: K8sObject[]; title: string; description?: string; onClose: () => void; onApplied?: () => void }) {
  return (
    <ChangeReview title={title} description={description}
      preview={async (): Promise<Plan> => {
        const response = await v8Api.planK8sChange(cluster.id, { objects });
        if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
        return response.plan as Plan;
      }}
      apply={async (options): Promise<ApplyResult[]> => {
        const response = await v8Api.applyK8sChange(cluster.id, { objects, ...options });
        if (!response.success) throw new Error(response.message || "apply failed");
        return (response.results || []) as ApplyResult[];
      }}
      onClose={onClose} onApplied={() => { onApplied?.(); window.setTimeout(onClose, 1200); }} />
  );
}

/** Publish a service by domain: an Ingress, then (path B) the panel's Nginx site and certificate. */
function SiteDialog({ cluster, network, services, onClose, onPublished }: { cluster: K8sCluster; network: Network; services: K8sObject[]; onClose: () => void; onPublished: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  // The cluster's API server (default/kubernetes), system services and the
  // ingress controllers themselves are never what a site publishes; nothing
  // is preselected, so publishing is always a deliberate choice.
  const controllers = new Set(network.controllers.map((controller) => `${controller.namespace}/${controller.name}`));
  const candidates = sortObjects(services).filter((service) => {
    const key = `${meta(service).namespace}/${meta(service).name}`;
    return !SYSTEM_NAMESPACES.has(meta(service).namespace || "") && key !== "default/kubernetes" && !controllers.has(key) && service.spec?.type !== "ExternalName" && (service.spec?.ports || []).length > 0;
  });
  const [target, setTarget] = useState("");
  const service = candidates.find((item) => `${meta(item).namespace}/${meta(item).name}` === target);
  const ports: Array<{ name?: string; port: number }> = service?.spec?.ports || [];
  const [port, setPort] = useState(0);
  const [host, setHost] = useState("");
  const [path, setPath] = useState("/");
  const [ingressClass, setIngressClass] = useState(network.defaultClass || network.controllers[0]?.class || network.classes[0] || "");
  // HTTPS is on by default only where it can work right away.
  const httpsReady = network.path === "B" || network.issuers.some((issuer) => issuer.name === ISSUER && issuer.ready);
  const [https, setHttps] = useState(httpsReady);
  const [review, setReview] = useState(false);
  const chosenPort = port || ports[0]?.port || 0;
  const valid = Boolean(service) && /^([a-z0-9]([-a-z0-9]*[a-z0-9])?\.)+[a-z]{2,}$/.test(host) && path.startsWith("/") && chosenPort > 0;
  const name = `${meta(service || {}).name || "site"}-${host.split(".")[0] || "web"}`.toLowerCase().replace(/[^a-z0-9-]/g, "-").slice(0, 60).replace(/-+$/, "");
  const object = useMemo(() => {
    const namespace = meta(service || {}).namespace || "default";
    const ingress: K8sObject = {
      apiVersion: "networking.k8s.io/v1", kind: "Ingress",
      metadata: { name, namespace } as K8sObject,
      spec: {
        ...(ingressClass ? { ingressClassName: ingressClass } : {}),
        rules: [{ host, http: { paths: [{ path, pathType: "Prefix", backend: { service: { name: meta(service || {}).name, port: { number: chosenPort } } } }] } }],
      },
    };
    // Path A: HTTPS inside the cluster through cert-manager.
    if (https && network.path === "A" && network.issuers.some((issuer) => issuer.name === ISSUER)) {
      ingress.metadata.annotations = { "cert-manager.io/cluster-issuer": ISSUER };
      ingress.spec.tls = [{ hosts: [host], secretName: `${name}-tls`.slice(0, 63) }];
    }
    return ingress;
  }, [service, name, ingressClass, host, path, chosenPort, https, network]);
  const afterApply = async () => {
    if (network.path !== "B") { onPublished(); return; }
    try {
      const response = await v8Api.publishK8sRoute(cluster.id, { domain: host, namespace: meta(object).namespace || "", ingress: name, https, forceHttps: https });
      if (!response.success) throw new Error(response.message || "failed");
      toast(localize("已发布 {host}", "Published {host}", { host }), response.message || (https ? localize("证书正在申请", "The certificate is being issued") : undefined));
    } catch (reason) {
      toast(localize("Ingress 已创建，但接入面板 Nginx 失败", "The Ingress exists, but publishing via the panel's Nginx failed"), errorMessage(reason, t));
    }
    onPublished();
  };
  if (review) return <ObjectsReview cluster={cluster} objects={[object]} title={localize("发布 {host}", "Publish {host}", { host })} description={network.path === "B" ? localize("创建 Ingress 后，会在面板 Nginx 上创建站点{https}。", "After the Ingress, a panel Nginx site is created{https}.", { https: https ? localize("并申请证书", " and a certificate requested") : "" }) : undefined} onClose={() => setReview(false)} onApplied={() => { void afterApply(); window.setTimeout(onClose, 1200); }} />;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{localize("发布网站", "Publish a site")}</DialogTitle>
          <DialogDescription>{localize("让一个服务可以通过域名访问。请先把域名解析到集群节点（或这台服务器）。", "Make a service reachable by domain. Point the domain at a cluster node (or this server) first.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <label className="block space-y-1 sm:col-span-2"><span className="font-medium">{localize("服务", "Service")}</span>
            <Select className={`w-auto ${field}`} value={target} onChange={(event) => { setTarget(event.target.value); setPort(0); }}>
              <option value="" disabled>{candidates.length ? localize("选择要发布的服务", "Choose the service to publish") : localize("没有可发布的服务（先创建应用）", "No service to publish (create an app first)")}</option>
              {candidates.map((item) => <option key={`${meta(item).namespace}/${meta(item).name}`} value={`${meta(item).namespace}/${meta(item).name}`}>{meta(item).namespace}/{meta(item).name}</option>)}
            </Select>
          </label>
          <label className="block space-y-1"><span className="font-medium">{localize("端口", "Port")}</span>
            <Select className={`w-auto ${field}`} value={chosenPort} onChange={(event) => setPort(Number(event.target.value))}>
              {ports.map((item) => <option key={item.port} value={item.port}>{item.port}{item.name ? ` (${item.name})` : ""}</option>)}
            </Select>
          </label>
          <label className="block space-y-1"><span className="font-medium">{localize("Ingress 类型", "Ingress class")}</span>
            <Select className={`w-auto ${field}`} value={ingressClass} onChange={(event) => setIngressClass(event.target.value)}>
              {network.classes.length === 0 && <option value="">{localize("（默认）", "(default)")}</option>}
              {network.classes.map((item) => <option key={item} value={item}>{item}</option>)}
            </Select>
          </label>
          <label className="block space-y-1"><span className="font-medium">{localize("域名", "Domain")}</span><Input className={`w-auto ${field}`} value={host} onChange={(event) => setHost(event.target.value.trim().toLowerCase())} placeholder="app.example.com" /></label>
          <label className="block space-y-1"><span className="font-medium">{localize("路径", "Path")}</span><Input className={`w-auto ${field}`} value={path} onChange={(event) => setPath(event.target.value.trim())} /></label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={https} onChange={(event) => setHttps(event.target.checked)} />
            {network.path === "B" ? localize("申请 HTTPS 证书（网站模块，自动续期）", "Request an HTTPS certificate (website module, auto-renewed)")
              : network.issuers.some((issuer) => issuer.name === ISSUER) ? localize("通过 cert-manager 启用 HTTPS", "Enable HTTPS through cert-manager")
              : localize("启用 HTTPS（需要先安装 cert-manager）", "Enable HTTPS (install cert-manager first)")}
          </label>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={!valid} onClick={() => setReview(true)}>{localize("预览变更", "Preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Change how a service is exposed: its type and node ports. */
function ServicePortsDialog({ cluster, service, onClose }: { cluster: K8sCluster; service: K8sObject; onClose: () => void }) {
  const [type, setType] = useState<string>(service.spec?.type || "ClusterIP");
  const original: Array<{ name?: string; port: number; nodePort?: number }> = service.spec?.ports || [];
  const [nodePorts, setNodePorts] = useState<string[]>(original.map((port) => String(port.nodePort || "")));
  const [review, setReview] = useState(false);
  const invalid = type !== "ClusterIP" && nodePorts.some((value) => value !== "" && !(Number(value) >= 30000 && Number(value) <= 32767));
  const object = useMemo(() => {
    const copy = editableObject(service);
    copy.spec.type = type;
    copy.spec.ports = (copy.spec.ports || []).map((port: K8sObject, index: number) => {
      const next = { ...port };
      if (type === "ClusterIP") delete next.nodePort;
      else if (nodePorts[index]) next.nodePort = Number(nodePorts[index]);
      else delete next.nodePort;
      return next;
    });
    if (type === "ClusterIP") { delete copy.spec.externalTrafficPolicy; delete copy.spec.allocateLoadBalancerNodePorts; }
    return copy;
  }, [service, type, nodePorts]);
  if (review) return <ObjectsReview cluster={cluster} objects={[object]} title={localize("调整 {name} 的对外端口", "Adjust {name}'s exposure", { name: meta(service).name || "" })} onClose={() => setReview(false)} onApplied={onClose} />;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{localize("对外端口：{name}", "Exposure: {name}", { name: meta(service).name || "" })}</DialogTitle>
          <DialogDescription>{localize("节点端口范围 30000–32767；留空由集群分配。改为“仅集群内”会关闭这些端口。", "Node ports are 30000–32767; leave empty to let the cluster choose. \"Cluster only\" closes them.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <div className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">
            {[["ClusterIP", localize("仅集群内", "Cluster only")], ["NodePort", localize("节点端口", "NodePort")], ["LoadBalancer", localize("负载均衡", "LoadBalancer")]].map(([value, label]) => (
              <PlainButton key={value} type="button" onClick={() => setType(value)} className={cn("h-8 rounded-md px-3 text-sm", type === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{label}</PlainButton>
            ))}
          </div>
          {type !== "ClusterIP" && original.map((port, index) => (
            <label key={index} className="flex items-center gap-2">
              <span className="num w-28 shrink-0">{port.port}{port.name ? ` (${port.name})` : ""} →</span>
              <Input className={`w-auto ${field}`} inputMode="numeric" value={nodePorts[index]} placeholder={localize("自动分配", "auto")} onChange={(event) => setNodePorts(nodePorts.map((value, i) => i === index ? event.target.value.replace(/\D/g, "") : value))} />
            </label>
          ))}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={invalid} onClick={() => setReview(true)}>{localize("预览变更", "Preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type Registry = { namespace: string; name: string; servers: string[]; username?: string; managed: boolean };

/** Image registry credentials: one list for the cluster, offered by the create wizard. */
export function RegistryList({ cluster, readOnly }: { cluster: K8sCluster; readOnly: boolean }) {
  const key = `k8s-registries:${cluster.id}:`;
  const registries = useV8Query(key, async (signal) => ((await v8Api.listK8sRegistries(cluster.id, { signal })).registries || []) as Registry[], [cluster.id], { staleWhileRevalidate: true });
  const [editing, setEditing] = useState<Registry | "new" | null>(null);
  const reload = () => { invalidateAsyncCache(key); registries.reload(); };
  if (registries.error && !registries.data) return <ErrorNotice error={registries.error} onRetry={registries.reload} />;
  const grouped = new Map<string, Registry[]>();
  for (const item of registries.data || []) grouped.set(item.name, [...(grouped.get(item.name) || []), item]);
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <p className="text-sm text-muted-foreground">{localize("私有镜像仓库的登录凭据。创建应用时可以直接选择；密码只写入集群，不会再显示。", "Logins for private registries, selectable in the create wizard. Passwords are only written to the cluster and never shown again.")}</p>
        {!readOnly && <Button size="sm" className="ml-auto" onClick={() => setEditing("new")}><Plus className="h-4 w-4" />{localize("添加凭据", "Add credentials")}</Button>}
      </div>
      {!registries.data ? <p className="py-6 text-center text-sm text-muted-foreground">{localize("加载中…", "Loading…")}</p> : grouped.size === 0 ? <p className="rounded-lg border px-3 py-6 text-center text-sm text-muted-foreground">{localize("还没有镜像仓库凭据", "No registry credentials yet")}</p> : (
        <ul className="divide-y rounded-lg border">
          {[...grouped.entries()].map(([name, items]) => (
            <li key={name} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 text-sm">
              <div className="min-w-0 flex-1 basis-64">
                <div className="flex flex-wrap items-center gap-2"><span className="font-medium">{name}</span>{items[0].servers.map((server) => <Badge key={server} variant="secondary">{server}</Badge>)}{!items[0].managed && <Badge variant="outline">{localize("非面板创建", "Created elsewhere")}</Badge>}</div>
                <p className="text-xs text-muted-foreground">{items[0].username ? localize("用户 {u} · ", "User {u} · ", { u: items[0].username }) : ""}{localize("命名空间：{list}", "Namespaces: {list}", { list: items.map((item) => item.namespace).join(", ") })}</p>
              </div>
              {!readOnly && items[0].managed && <Button size="sm" variant="ghost" onClick={() => setEditing(items[0])}>{localize("更新或扩展", "Update or extend")}</Button>}
            </li>
          ))}
        </ul>
      )}
      {editing && <RegistryDialog cluster={cluster} existing={editing === "new" ? undefined : { ...editing, namespaces: (grouped.get(editing.name) || []).map((item) => item.namespace) }} onClose={() => { setEditing(null); reload(); }} />}
    </div>
  );
}

function RegistryDialog({ cluster, existing, onClose }: { cluster: K8sCluster; existing?: Registry & { namespaces: string[] }; onClose: () => void }) {
  const namespaces = useK8sLive(cluster.id, "namespaces", "");
  const [name, setName] = useState(existing?.name || "registry");
  const [server, setServer] = useState(existing?.servers[0] || "");
  const [username, setUsername] = useState(existing?.username || "");
  const [password, setPassword] = useState("");
  const [selected, setSelected] = useState<string[]>(existing?.namespaces || ["default"]);
  const [review, setReview] = useState(false);
  const valid = /^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/.test(name) && server.trim() !== "" && username.trim() !== "" && password !== "" && selected.length > 0;
  const payload = { name, namespaces: selected, server: server.trim(), username: username.trim(), password };
  if (review) return (
    <ChangeReview title={localize("保存镜像仓库凭据 {name}", "Save registry credentials {name}", { name })} description={localize("密码只写进集群的密钥里。", "The password only goes into the cluster secret.")}
      preview={async (): Promise<Plan> => {
        const response = await v8Api.planK8sRegistry(cluster.id, payload);
        if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
        return response.plan as Plan;
      }}
      apply={async (options): Promise<ApplyResult[]> => {
        const response = await v8Api.applyK8sRegistry(cluster.id, { ...payload, ...options });
        if (!response.success) throw new Error(response.message || "apply failed");
        return (response.results || []) as ApplyResult[];
      }}
      onClose={() => setReview(false)} onApplied={() => window.setTimeout(onClose, 1200)} />
  );
  const names = sortObjects(namespaces.items).map((item) => meta(item).name || "").filter((item) => !["kube-system", "kube-public", "kube-node-lease", "server-panel-system"].includes(item));
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{existing ? localize("更新凭据 {name}", "Update {name}", { name }) : localize("添加镜像仓库凭据", "Add registry credentials")}</DialogTitle>
          <DialogDescription>{localize("会在选中的每个命名空间里创建同名的拉取密钥。", "Creates a pull secret with this name in each selected namespace.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <label className="block space-y-1"><span className="font-medium">{localize("名称", "Name")}</span><Input className={`w-auto ${field}`} value={name} disabled={Boolean(existing)} onChange={(event) => setName(event.target.value.toLowerCase())} /></label>
          <label className="block space-y-1"><span className="font-medium">{localize("仓库地址", "Registry")}</span><Input className={`w-auto ${field}`} value={server} onChange={(event) => setServer(event.target.value)} placeholder="registry.example.com" /></label>
          <label className="block space-y-1"><span className="font-medium">{localize("用户名", "Username")}</span><Input className={`w-auto ${field}`} value={username} autoComplete="off" onChange={(event) => setUsername(event.target.value)} /></label>
          <label className="block space-y-1"><span className="font-medium">{localize("密码或访问令牌", "Password or token")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={password} onChange={(event) => setPassword(event.target.value)} placeholder={existing ? localize("需要重新输入", "enter it again") : ""} /></label>
          <div className="space-y-1 sm:col-span-2">
            <span className="font-medium">{localize("命名空间", "Namespaces")}</span>
            <div className="flex flex-wrap gap-1.5">
              {names.map((item) => (
                <PlainButton key={item} type="button" onClick={() => setSelected(selected.includes(item) ? selected.filter((value) => value !== item) : [...selected, item])}
                  className={cn("h-8 rounded-full border px-3 text-xs", selected.includes(item) ? "border-primary bg-primary/10 font-medium" : "text-muted-foreground")}>{item}</PlainButton>
              ))}
            </div>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={!valid} onClick={() => setReview(true)}>{localize("预览变更", "Preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Registry credentials of one namespace, for pickers. */
export function useRegistryNames(clusterId: string, namespace: string) {
  return useV8Query(`k8s-registries:${clusterId}:${namespace}`, async (signal) => ((await v8Api.listK8sRegistries(clusterId, { signal, query: { namespace } })).registries || []) as Registry[], [clusterId, namespace], { enabled: Boolean(namespace), staleWhileRevalidate: true });
}
