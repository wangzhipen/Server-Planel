// The network overview: controllers, routes, add-ons and exposed services.
import { LoadingState } from "@/components/ui/states";
import { useState } from "react";
import { ExternalLink, Globe, Lock, Plus, RefreshCw, Route as RouteIcon, ShieldCheck } from "lucide-react";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { invalidateAsyncCache } from "@/hooks/use-v8-query";
import { localize } from "@/i18n";
import { useK8sLive } from "@/pages/k8s/k8s-data";
import { meta, sortObjects, type K8sCluster, type K8sObject } from "@/pages/k8s/k8s-format";
import { type Addon, ISSUER, type Network, networkKey, useNetwork } from "@/pages/k8s/network/shared";
import { AddonDialog, HttpsReview, PublishDialog, ServicePortsDialog, SiteDialog, UnpublishButton } from "@/pages/k8s/network/publish";
import { NetworkPolicyBuilder, PortForwardPanel } from "@/pages/k8s/network/netpol-and-forward";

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
  if (!data) return <LoadingState label={localize("正在读取网络情况…", "Reading the network…")} className="py-6" />;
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

      <NetworkPolicyBuilder cluster={cluster} readOnly={readOnly} />
      <PortForwardPanel cluster={cluster} readOnly={readOnly} />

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
