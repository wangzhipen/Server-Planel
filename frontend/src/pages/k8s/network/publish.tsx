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
import "@/i18n/pages/publish";
import { translate } from "@/i18n";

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
      toast(translate("publish.cannotStart"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-2xl [&>*]:min-w-0">
        <DialogHeader>
          <DialogTitle>{upgrade ? translate("publish.upgrade", { name: addon.name, from: addon.installed || "", to: addon.version }) : remove ? translate("publish.remove", { name: addon.name }) : translate("publish.install", { name: addon.name, version: addon.version })}</DialogTitle>
          <DialogDescription>{upgrade
            ? translate("publish.overwritesTheOldVersion")
            : remove
            ? addon.id === "cert-manager" ? translate("publish.removesCertManagerAnd") : translate("publish.removesTheIngressController")
            : translate("publish.createsTheNamespaceCluster", { ns: addon.namespace })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          {taskId ? <TaskView cluster={cluster} taskId={taskId} /> : <>
            {!remove && !upgrade && addon.id === "cert-manager" && (
              <label className="block space-y-1">
                <span className="font-medium">{translate("publish.contactEmailOptional")}</span>
                <Input className={`w-auto ${field}`} type="email" value={email} onChange={(event) => setEmail(event.target.value)} placeholder="you@example.com" />
                <span className="text-xs text-muted-foreground">{translate("publish.letSEncryptSends", { issuer: ISSUER })}</span>
              </label>
            )}
            <label className="flex items-start gap-2"><Checkbox className="mt-1" checked={agreed} onChange={(event) => setAgreed(event.target.checked)} />{upgrade ? translate("publish.iConfirmTheUpgrade") : remove ? translate("publish.iConfirmTheRemoval") : translate("publish.iConfirmCreatingThese")}</label>
          </>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{taskId ? translate("publish.close") : translate("publish.cancel")}</Button>
          {!taskId && <Button variant={remove ? "destructive" : "default"} disabled={!agreed || busy} onClick={start}>{upgrade ? translate("publish.upgrade2") : remove ? translate("publish.remove2") : translate("publish.install2")}</Button>}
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
    const ok = await confirm(translate("publish.removesTheForwardingOf", { domain }), { title: translate("publish.unpublish"), confirmLabel: translate("publish.unpublish2"), destructive: true });
    if (!ok) return;
    try {
      const response = await v8Api.removeK8sRoute(cluster.id, { domain });
      if (!response.success) throw new Error((response as { message?: string }).message || "failed");
      toast(translate("publish.unpublished"));
      onDone();
    } catch (reason) {
      toast(translate("publish.failed"), errorMessage(reason, t));
    }
  };
  return <><Button size="sm" variant="ghost" className="text-destructive" onClick={run}>{translate("publish.unpublish2")}</Button>{confirmDialog}</>;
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
      if (response.message) toast(translate("publish.publishedHttp"), response.message);
      else toast(translate("publish.published"), https ? translate("publish.theCertificateIsBeing") : undefined);
      onDone();
      onClose();
    } catch (reason) {
      toast(translate("publish.publishFailed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{translate("publish.publishViaThePanel", { host })}</DialogTitle>
          <DialogDescription>{translate("publish.createsAWebsiteModule", { host })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-2 text-sm">
          <label className="flex items-center gap-2"><Checkbox checked={https} onChange={(event) => setHttps(event.target.checked)} />{translate("publish.alsoRequestAnHttps")}</label>
          {https && <label className="flex items-center gap-2 pl-6"><Checkbox checked={force} onChange={(event) => setForce(event.target.checked)} />{translate("publish.redirectHttpToHttps")}</label>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("publish.cancel")}</Button>
          <Button disabled={busy} onClick={run}>{translate("publish.publish")}</Button>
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
        <DialogHeader><DialogTitle>{translate("publish.certManagerNeeded")}</DialogTitle><DialogDescription>{translate("publish.installCertManagerAbove", { issuer: ISSUER })}</DialogDescription></DialogHeader>
        <DialogFooter><Button onClick={onClose}>{translate("publish.ok")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
  return <ObjectsReview cluster={cluster} objects={[object]} title={translate("publish.enableHttpsFor", { host })} description={translate("publish.certManagerValidatesThrough")} onClose={onClose} />;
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
      toast(translate("publish.published2", { host }), response.message || (https ? translate("publish.theCertificateIsBeing2") : undefined));
    } catch (reason) {
      toast(translate("publish.theIngressExistsBut"), errorMessage(reason, t));
    }
    onPublished();
  };
  if (review) return <ObjectsReview cluster={cluster} objects={[object]} title={translate("publish.publish2", { host })} description={network.path === "B" ? translate("publish.afterTheIngressA", { https: https ? translate("publish.andACertificateRequested") : "" }) : undefined} onClose={() => setReview(false)} onApplied={() => { void afterApply(); window.setTimeout(onClose, 1200); }} />;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{translate("publish.publishASite")}</DialogTitle>
          <DialogDescription>{translate("publish.makeAServiceReachable")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="grid gap-3 text-sm sm:grid-cols-2">
          <label className="block space-y-1 sm:col-span-2"><span className="font-medium">{translate("publish.service")}</span>
            <Select className={`w-auto ${field}`} value={target} onChange={(event) => { setTarget(event.target.value); setPort(0); }}>
              <option value="" disabled>{candidates.length ? translate("publish.chooseTheServiceTo") : translate("publish.noServiceToPublish")}</option>
              {candidates.map((item) => <option key={`${meta(item).namespace}/${meta(item).name}`} value={`${meta(item).namespace}/${meta(item).name}`}>{meta(item).namespace}/{meta(item).name}</option>)}
            </Select>
          </label>
          <label className="block space-y-1"><span className="font-medium">{translate("publish.port")}</span>
            <Select className={`w-auto ${field}`} value={chosenPort} onChange={(event) => setPort(Number(event.target.value))}>
              {ports.map((item) => <option key={item.port} value={item.port}>{item.port}{item.name ? ` (${item.name})` : ""}</option>)}
            </Select>
          </label>
          <label className="block space-y-1"><span className="font-medium">{translate("publish.ingressClass")}</span>
            <Select className={`w-auto ${field}`} value={ingressClass} onChange={(event) => setIngressClass(event.target.value)}>
              {network.classes.length === 0 && <option value="">{translate("publish.default")}</option>}
              {network.classes.map((item) => <option key={item} value={item}>{item}</option>)}
            </Select>
          </label>
          <label className="block space-y-1"><span className="font-medium">{translate("publish.domain")}</span><Input className={`w-auto ${field}`} value={host} onChange={(event) => setHost(event.target.value.trim().toLowerCase())} placeholder="app.example.com" /></label>
          <label className="block space-y-1"><span className="font-medium">{translate("publish.path")}</span><Input className={`w-auto ${field}`} value={path} onChange={(event) => setPath(event.target.value.trim())} /></label>
          <label className="flex items-center gap-2 sm:col-span-2"><Checkbox checked={https} onChange={(event) => setHttps(event.target.checked)} />
            {network.path === "B" ? translate("publish.requestAnHttpsCertificate")
              : network.issuers.some((issuer) => issuer.name === ISSUER) ? translate("publish.enableHttpsThroughCert")
              : translate("publish.enableHttpsInstallCert")}
          </label>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("publish.cancel")}</Button>
          <Button disabled={!valid} onClick={() => setReview(true)}>{translate("publish.preview")}</Button>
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
  if (review) return <ObjectsReview cluster={cluster} objects={[object]} title={translate("publish.adjustSExposure", { name: meta(service).name || "" })} onClose={() => setReview(false)} onApplied={onClose} />;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{translate("publish.exposure", { name: meta(service).name || "" })}</DialogTitle>
          <DialogDescription>{translate("publish.nodePortsAre30000")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <div className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">
            {[["ClusterIP", translate("publish.clusterOnly")], ["NodePort", translate("publish.nodeport")], ["LoadBalancer", translate("publish.loadbalancer")]].map(([value, label]) => (
              <PlainButton key={value} type="button" onClick={() => setType(value)} className={cn("h-8 rounded-md px-3 text-sm", type === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{label}</PlainButton>
            ))}
          </div>
          {type !== "ClusterIP" && original.map((port, index) => (
            <label key={index} className="flex items-center gap-2">
              <span className="num w-28 shrink-0">{port.port}{port.name ? ` (${port.name})` : ""} →</span>
              <Input className={`w-auto ${field}`} inputMode="numeric" value={nodePorts[index]} placeholder={translate("publish.auto")} onChange={(event) => setNodePorts(nodePorts.map((value, i) => i === index ? event.target.value.replace(/\D/g, "") : value))} />
            </label>
          ))}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("publish.cancel")}</Button>
          <Button disabled={invalid} onClick={() => setReview(true)}>{translate("publish.preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
