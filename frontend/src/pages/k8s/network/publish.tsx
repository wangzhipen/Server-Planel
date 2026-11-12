// Publishing services: add-ons, sites, ports and HTTPS.
import { useMemo, useState } from "react";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { invalidateAsyncCache } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { editableObject } from "@/pages/k8s/k8s-actions";
import { ChangeReview, type ApplyResult, type Plan } from "@/pages/k8s/k8s-change";
import { SYSTEM_NAMESPACES } from "@/pages/k8s/k8s-unlock";
import { meta, sortObjects, type K8sCluster, type K8sObject } from "@/pages/k8s/k8s-format";
import { TaskView } from "@/pages/k8s/k8s-storage-ops";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { type Addon, field, ISSUER, type Network } from "@/pages/k8s/network/shared";

export function AddonDialog({ cluster, addon, remove, upgrade = false, onClose }: { cluster: K8sCluster; addon: Addon; remove: boolean; upgrade?: boolean; onClose: () => void }) {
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

export function UnpublishButton({ cluster, domain, onDone }: { cluster: K8sCluster; domain: string; onDone: () => void }) {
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

export function PublishDialog({ cluster, ingress, host, onClose, onDone }: { cluster: K8sCluster; ingress: K8sObject; host: string; onClose: () => void; onDone: () => void }) {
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
export function HttpsReview({ cluster, ingress, host, issuerReady, onClose }: { cluster: K8sCluster; ingress: K8sObject; host: string; issuerReady: boolean; onClose: () => void }) {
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
export function SiteDialog({ cluster, network, services, onClose, onPublished }: { cluster: K8sCluster; network: Network; services: K8sObject[]; onClose: () => void; onPublished: () => void }) {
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
export function ServicePortsDialog({ cluster, service, onClose }: { cluster: K8sCluster; service: K8sObject; onClose: () => void }) {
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
