import type { K8sObject } from "./k8s-format";

export type WorkloadKind = "Deployment" | "StatefulSet" | "DaemonSet" | "Job" | "CronJob" | "Pod";
export type EnvVar = { name: string; value: string; secret?: { name: string; key: string } };
export type Probe = {
  type: "none" | "http" | "tcp" | "exec"; path: string; port: number;
  /** exec: the command whose exit code 0 means healthy. */
  command?: string;
  /** Seconds before the first liveness check, between checks, and failed checks before a restart. */
  delay?: number; period?: number; failures?: number;
};
/** Every key of a ConfigMap or Secret as environment variables. */
export type EnvFrom = { kind: "configMap" | "secret"; name: string };
export type ContainerForm = {
  name: string; image: string; command: string; args: string;
  ports: number[]; env: EnvVar[]; envFrom?: EnvFrom[];
  cpuRequest: string; cpuLimit: string; memoryRequest: string; memoryLimit: string;
  probe: Probe;
};
export type VolumeSource = "claim" | "newClaim" | "emptyDir" | "hostPath" | "configMap" | "secret";
export type VolumeForm = {
  name: string; mountPath: string; source: VolumeSource;
  claimName: string; storageClass: string; size: string; accessMode: "ReadWriteOnce" | "ReadWriteMany" | "ReadWriteOncePod";
  hostPath: string; ref: string; readOnly: boolean;
};
export type Toleration = { key: string; value: string; effect: "" | "NoSchedule" | "PreferNoSchedule" | "NoExecute" };
/** metrics keeps the autoscaler's other targets (memory, custom) when it is edited. */
export type Autoscale = { enabled: boolean; min: number; max: number; cpu: number; metrics?: K8sObject[] };
export type AccessForm = { type: "none" | "ClusterIP" | "NodePort" | "Ingress"; port: number; nodePort: number; host: string; path: string; ingressClass: string };
export type AppForm = {
  kind: WorkloadKind; name: string; namespace: string; replicas: number; schedule: string;
  /** CronJob: what happens when a run is still going at the next time. */
  concurrency?: "Allow" | "Forbid" | "Replace";
  containers: ContainerForm[]; volumes: VolumeForm[]; access: AccessForm;
  strategy: "RollingUpdate" | "Recreate" | "auto"; restartPolicy: "Always" | "OnFailure" | "Never";
  imagePullSecret: string; labels: Record<string, string>;
  /** Scheduling: node labels a pod needs, and taints it tolerates. */
  nodeSelector: Array<{ key: string; value: string }>;
  tolerations: Toleration[];
  /** A HorizontalPodAutoscaler instead of a fixed replica count. */
  autoscale: Autoscale;
  /** The object this form was read from; fields the form does not manage are kept. */
  base?: K8sObject;
};

/** The node label that pins a pod to one node. */
export const HOSTNAME_LABEL = "kubernetes.io/hostname";

export const emptyContainer = (name = "app"): ContainerForm => ({
  name, image: "", command: "", args: "", ports: [], env: [],
  cpuRequest: "", cpuLimit: "", memoryRequest: "", memoryLimit: "",
  probe: { type: "none", path: "/", port: 80 },
});

export const emptyVolume = (index: number): VolumeForm => ({
  name: `data-${index}`, mountPath: "/data", source: "newClaim", claimName: "", storageClass: "", size: "1Gi",
  accessMode: "ReadWriteOnce", hostPath: "", ref: "", readOnly: false,
});

export function emptyForm(namespace = "default"): AppForm {
  return {
    kind: "Deployment", name: "", namespace, replicas: 1, schedule: "0 3 * * *",
    containers: [emptyContainer()], volumes: [],
    access: { type: "none", port: 80, nodePort: 0, host: "", path: "/", ingressClass: "" },
    strategy: "auto", restartPolicy: "Always", imagePullSecret: "", labels: {},
    nodeSelector: [], tolerations: [], autoscale: { enabled: false, min: 1, max: 3, cpu: 80 },
  };
}

const NAME = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;
const QUANTITY = /^[0-9]+(\.[0-9]+)?(m|Ki|Mi|Gi|Ti|k|M|G|T)?$/;

const LABEL_KEY = /^([a-z0-9]([-a-z0-9.]*[a-z0-9])?\/)?[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$/;
const LABEL_VALUE = /^([A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?)?$/;

/** Kinds an autoscaler can drive. */
export const autoscalable = (kind: WorkloadKind) => kind === "Deployment" || kind === "StatefulSet";

/** Problems that stop the form from being submitted. */
export function validate(form: AppForm): string[] {
  const problems: string[] = [];
  if (!NAME.test(form.name) || form.name.length > 52) problems.push("name");
  if (!NAME.test(form.namespace)) problems.push("namespace");
  if (!form.containers.length) problems.push("containers");
  const names = new Set<string>();
  form.containers.forEach((container, index) => {
    if (!NAME.test(container.name) || names.has(container.name)) problems.push(`containers.${index}.name`);
    names.add(container.name);
    if (!container.image.trim() || /\s/.test(container.image.trim())) problems.push(`containers.${index}.image`);
    for (const value of [container.cpuRequest, container.cpuLimit, container.memoryRequest, container.memoryLimit]) {
      if (value && !QUANTITY.test(value)) problems.push(`containers.${index}.resources`);
    }
    if (container.ports.some((port) => !(port > 0 && port < 65536))) problems.push(`containers.${index}.ports`);
    container.env.forEach((variable, envIndex) => { if (!/^[A-Za-z_][A-Za-z0-9_.-]*$/.test(variable.name)) problems.push(`containers.${index}.env.${envIndex}`); });
  });
  form.volumes.forEach((volume, index) => {
    if (!NAME.test(volume.name) || !volume.mountPath.startsWith("/")) problems.push(`volumes.${index}`);
    if (volume.source === "claim" && !volume.claimName) problems.push(`volumes.${index}.claim`);
    if (volume.source === "newClaim" && !QUANTITY.test(volume.size)) problems.push(`volumes.${index}.size`);
    if (volume.source === "hostPath" && !volume.hostPath.startsWith("/")) problems.push(`volumes.${index}.hostPath`);
    if ((volume.source === "configMap" || volume.source === "secret") && !NAME.test(volume.ref)) problems.push(`volumes.${index}.ref`);
  });
  if ((form.kind === "Deployment" || form.kind === "StatefulSet") && !(form.replicas >= 0 && form.replicas <= 1000)) problems.push("replicas");
  if (form.kind === "CronJob" && form.schedule.trim().split(/\s+/).length !== 5) problems.push("schedule");
  if (form.access.type === "Ingress" && form.access.host && !/^[a-z0-9.*-]+$/.test(form.access.host)) problems.push("access.host");
  form.nodeSelector.forEach((entry, index) => { if (!LABEL_KEY.test(entry.key) || !LABEL_VALUE.test(entry.value)) problems.push(`nodeSelector.${index}`); });
  form.tolerations.forEach((entry, index) => { if (entry.key && !LABEL_KEY.test(entry.key)) problems.push(`tolerations.${index}`); });
  if (form.autoscale.enabled && autoscalable(form.kind)) {
    const { min, max, cpu } = form.autoscale;
    if (!(min >= 1 && max >= min && max <= 1000 && cpu >= 1 && cpu <= 100)) problems.push("autoscale");
  }
  return problems;
}

function clean(object: K8sObject): K8sObject {
  const copy = structuredClone(object);
  delete copy.status;
  if (copy.metadata) {
    for (const key of ["uid", "resourceVersion", "generation", "creationTimestamp", "managedFields", "ownerReferences", "selfLink"]) delete copy.metadata[key];
    if (copy.metadata.annotations) {
      delete copy.metadata.annotations["deployment.kubernetes.io/revision"];
      delete copy.metadata.annotations["kubectl.kubernetes.io/last-applied-configuration"];
    }
  }
  return copy;
}

function resources(container: ContainerForm) {
  const requests: Record<string, string> = {};
  const limits: Record<string, string> = {};
  if (container.cpuRequest) requests.cpu = container.cpuRequest;
  if (container.memoryRequest) requests.memory = container.memoryRequest;
  if (container.cpuLimit) limits.cpu = container.cpuLimit;
  if (container.memoryLimit) limits.memory = container.memoryLimit;
  const out: K8sObject = {};
  if (Object.keys(requests).length) out.requests = requests;
  if (Object.keys(limits).length) out.limits = limits;
  return Object.keys(out).length ? out : undefined;
}

function probe(value: Probe) {
  const timing = { initialDelaySeconds: 5, periodSeconds: value.period || 10, failureThreshold: value.failures || 3 };
  if (value.type === "http") return { httpGet: { path: value.path || "/", port: value.port }, ...timing };
  if (value.type === "tcp") return { tcpSocket: { port: value.port }, ...timing };
  if (value.type === "exec" && words(value.command || "")) return { exec: { command: words(value.command || "") }, ...timing };
  return undefined;
}

/** Reads a container's checks back into the form. */
export function probeForm(container: K8sObject): Probe {
  const check = container.readinessProbe || container.livenessProbe;
  const timing = { delay: container.livenessProbe?.initialDelaySeconds, period: check?.periodSeconds, failures: check?.failureThreshold };
  if (check?.httpGet) return { type: "http", path: check.httpGet.path || "/", port: Number(check.httpGet.port) || 80, ...timing };
  if (check?.tcpSocket) return { type: "tcp", path: "/", port: Number(check.tcpSocket.port) || 80, ...timing };
  if (check?.exec?.command?.length) return { type: "exec", path: "/", port: 80, command: (check.exec.command as string[]).map((word) => (/\s/.test(word) ? JSON.stringify(word) : word)).join(" "), ...timing };
  return { type: "none", path: "/", port: 80 };
}

const words = (text: string) => text.trim() ? (text.trim().match(/"[^"]*"|'[^']*'|\S+/g) || []).map((word) => word.replace(/^["']|["']$/g, "")) : undefined;

/** True when the workload mounts storage a single node can use at a time. */
export function singleNodeStorage(form: AppForm) {
  return form.volumes.some((volume) => (volume.source === "newClaim" || volume.source === "claim") && volume.accessMode !== "ReadWriteMany");
}

/** Builds the objects for a form: the workload plus claims, services and ingress. */
export function buildObjects(form: AppForm): K8sObject[] {
  const labels = { app: form.name, ...form.labels };
  const selector = { app: form.name };
  const base = form.base ? clean(form.base) : {};
  const baseTemplate = form.base ? (form.base.kind === "CronJob" ? base.spec?.jobTemplate?.spec?.template : form.base.kind === "Pod" ? { metadata: base.metadata, spec: base.spec } : base.spec?.template) || {} : {};
  const baseContainers: K8sObject[] = baseTemplate.spec?.containers || [];
  const containers = form.containers.map((container) => {
    const previous = baseContainers.find((item) => item.name === container.name) || {};
    const out: K8sObject = { ...previous, name: container.name, image: container.image.trim() };
    const command = words(container.command);
    const args = words(container.args);
    if (command) out.command = command; else delete out.command;
    if (args) out.args = args; else delete out.args;
    if (container.ports.length) out.ports = container.ports.map((port) => ({ containerPort: port })); else delete out.ports;
    const env = container.env.filter((item) => item.name).map((item) => item.secret ? { name: item.name, valueFrom: { secretKeyRef: { name: item.secret.name, key: item.secret.key } } } : { name: item.name, value: item.value });
    if (env.length) out.env = env; else delete out.env;
    const envFrom = (container.envFrom || []).filter((item) => item.name.trim()).map((item) => item.kind === "secret" ? { secretRef: { name: item.name.trim() } } : { configMapRef: { name: item.name.trim() } });
    if (envFrom.length) out.envFrom = envFrom; else delete out.envFrom;
    const limits = resources(container);
    if (limits) out.resources = limits; else delete out.resources;
    const check = probe(container.probe);
    if (check) { out.readinessProbe = check; out.livenessProbe = { ...check, initialDelaySeconds: container.probe.delay || 15 }; } else { delete out.readinessProbe; delete out.livenessProbe; }
    const mounts = form.volumes.map((volume) => ({ name: volume.name, mountPath: volume.mountPath, ...(volume.readOnly ? { readOnly: true } : {}) }));
    if (mounts.length) out.volumeMounts = mounts; else delete out.volumeMounts;
    return out;
  });
  const claims: K8sObject[] = [];
  const claimTemplates: K8sObject[] = [];
  const volumes: K8sObject[] = [];
  for (const volume of form.volumes) {
    const claimSpec = { accessModes: [volume.accessMode], resources: { requests: { storage: volume.size } }, ...(volume.storageClass ? { storageClassName: volume.storageClass } : {}) };
    switch (volume.source) {
      case "newClaim":
        if (form.kind === "StatefulSet") {
          claimTemplates.push({ metadata: { name: volume.name }, spec: claimSpec });
        } else {
          const claimName = volume.claimName || `${form.name}-${volume.name}`;
          claims.push({ apiVersion: "v1", kind: "PersistentVolumeClaim", metadata: { name: claimName, namespace: form.namespace, labels }, spec: claimSpec });
          volumes.push({ name: volume.name, persistentVolumeClaim: { claimName } });
        }
        break;
      case "claim": volumes.push({ name: volume.name, persistentVolumeClaim: { claimName: volume.claimName } }); break;
      case "emptyDir": volumes.push({ name: volume.name, emptyDir: {} }); break;
      case "hostPath": volumes.push({ name: volume.name, hostPath: { path: volume.hostPath, type: "DirectoryOrCreate" } }); break;
      case "configMap": volumes.push({ name: volume.name, configMap: { name: volume.ref } }); break;
      case "secret": volumes.push({ name: volume.name, secret: { secretName: volume.ref } }); break;
    }
  }
  const podSpec: K8sObject = { ...(baseTemplate.spec || {}), containers };
  if (volumes.length) podSpec.volumes = volumes; else delete podSpec.volumes;
  if (form.imagePullSecret) podSpec.imagePullSecrets = [{ name: form.imagePullSecret }];
  const nodeSelector = Object.fromEntries(form.nodeSelector.filter((entry) => entry.key).map((entry) => [entry.key, entry.value]));
  if (Object.keys(nodeSelector).length) podSpec.nodeSelector = nodeSelector; else delete podSpec.nodeSelector;
  const tolerations = form.tolerations.filter((entry) => entry.key).map((entry) => ({
    key: entry.key, operator: entry.value ? "Equal" : "Exists", ...(entry.value ? { value: entry.value } : {}), ...(entry.effect ? { effect: entry.effect } : {}),
  }));
  if (tolerations.length) podSpec.tolerations = tolerations; else delete podSpec.tolerations;
  if (form.kind === "Job" || form.kind === "CronJob") podSpec.restartPolicy = form.restartPolicy === "Always" ? "OnFailure" : form.restartPolicy;
  else if (form.kind === "Pod") podSpec.restartPolicy = form.restartPolicy;
  else delete podSpec.restartPolicy;
  const template = { metadata: { ...(baseTemplate.metadata || {}), labels: { ...(baseTemplate.metadata?.labels || {}), ...labels } }, spec: podSpec };
  delete template.metadata.name;
  delete template.metadata.namespace;
  const metadata = { ...(base.metadata || {}), name: form.name, namespace: form.namespace, labels: { ...(base.metadata?.labels || {}), ...labels } };
  const apiVersion = form.kind === "Job" || form.kind === "CronJob" ? "batch/v1" : form.kind === "Pod" ? "v1" : "apps/v1";
  let spec: K8sObject;
  switch (form.kind) {
    case "Pod": spec = podSpec; break;
    case "Job": spec = { ...(base.spec || {}), template }; delete spec.selector; break;
    case "CronJob": spec = { ...(base.spec || {}), schedule: form.schedule.trim(), concurrencyPolicy: form.concurrency || base.spec?.concurrencyPolicy || "Forbid", jobTemplate: { spec: { ...(base.spec?.jobTemplate?.spec || {}), template } } }; break;
    default: {
      spec = { ...(base.spec || {}), selector: { matchLabels: base.spec?.selector?.matchLabels || selector }, template };
      // The copied selector must still match the template.
      template.metadata.labels = { ...template.metadata.labels, ...spec.selector.matchLabels };
      // With an autoscaler a new workload starts at its minimum; an existing
      // one keeps its current count (dropping the field would reset it to 1).
      if (form.kind !== "DaemonSet") spec.replicas = form.autoscale.enabled && autoscalable(form.kind) ? (form.base ? form.base.spec?.replicas ?? form.autoscale.min : form.autoscale.min) : form.replicas;
      if (form.kind === "Deployment") {
        const strategy = form.strategy === "auto" ? (singleNodeStorage(form) ? "Recreate" : "RollingUpdate") : form.strategy;
        spec.strategy = { type: strategy };
      }
      if (form.kind === "StatefulSet") {
        spec.serviceName = base.spec?.serviceName || `${form.name}-headless`;
        if (claimTemplates.length) spec.volumeClaimTemplates = claimTemplates; else delete spec.volumeClaimTemplates;
      }
    }
  }
  const workload: K8sObject = { apiVersion, kind: form.kind, metadata, spec };
  const objects: K8sObject[] = [...claims, workload];
  if (form.autoscale.enabled && autoscalable(form.kind)) {
    objects.push({
      apiVersion: "autoscaling/v2", kind: "HorizontalPodAutoscaler", metadata: { name: form.name, namespace: form.namespace, labels },
      spec: {
        scaleTargetRef: { apiVersion: "apps/v1", kind: form.kind, name: form.name },
        minReplicas: form.autoscale.min, maxReplicas: form.autoscale.max,
        metrics: withUtilizationTargets(form.autoscale.metrics, form.autoscale.cpu, utilizationTarget({ spec: { metrics: form.autoscale.metrics } }, "memory") ?? 0),
      },
    });
  }
  const ports = form.containers.flatMap((container) => container.ports);
  if (form.kind === "StatefulSet" && !base.spec?.serviceName) {
    objects.push({ apiVersion: "v1", kind: "Service", metadata: { name: `${form.name}-headless`, namespace: form.namespace, labels }, spec: { clusterIP: "None", selector, ports: (ports.length ? ports : [80]).map((port) => ({ name: `p${port}`, port })) } });
  }
  if (form.access.type !== "none" && form.kind !== "Job" && form.kind !== "CronJob") {
    const target = ports[0] || form.access.port;
    const port: K8sObject = { name: "http", port: form.access.port, targetPort: target };
    if (form.access.type === "NodePort" && form.access.nodePort) port.nodePort = form.access.nodePort;
    objects.push({ apiVersion: "v1", kind: "Service", metadata: { name: form.name, namespace: form.namespace, labels }, spec: { type: form.access.type === "NodePort" ? "NodePort" : "ClusterIP", selector, ports: [port] } });
    if (form.access.type === "Ingress") {
      objects.push({
        apiVersion: "networking.k8s.io/v1", kind: "Ingress", metadata: { name: form.name, namespace: form.namespace, labels },
        spec: {
          ...(form.access.ingressClass ? { ingressClassName: form.access.ingressClass } : {}),
          rules: [{ ...(form.access.host ? { host: form.access.host } : {}), http: { paths: [{ path: form.access.path || "/", pathType: "Prefix", backend: { service: { name: form.name, port: { number: form.access.port } } } }] } }],
        },
      });
    }
  }
  return objects;
}

/** Reads a workload (and its service/ingress) back into a form; fields the form does not manage stay in base. */
export function formFromObjects(objects: K8sObject[], fallbackNamespace = "default"): AppForm | null {
  const workload = objects.find((object) => ["Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob", "Pod"].includes(object.kind));
  if (!workload) return null;
  const form = emptyForm(workload.metadata?.namespace || fallbackNamespace);
  form.kind = workload.kind;
  form.name = workload.metadata?.name || "";
  form.base = workload;
  const spec = workload.kind === "Pod" ? workload.spec : workload.kind === "CronJob" ? workload.spec?.jobTemplate?.spec?.template?.spec : workload.spec?.template?.spec;
  form.replicas = workload.spec?.replicas ?? 1;
  if (workload.kind === "CronJob") { form.schedule = workload.spec?.schedule || form.schedule; form.concurrency = workload.spec?.concurrencyPolicy || "Allow"; }
  const strategy = workload.spec?.strategy?.type;
  form.strategy = strategy === "Recreate" || strategy === "RollingUpdate" ? strategy : "auto";
  if (spec?.restartPolicy) form.restartPolicy = spec.restartPolicy;
  form.imagePullSecret = spec?.imagePullSecrets?.[0]?.name || "";
  form.nodeSelector = Object.entries((spec?.nodeSelector || {}) as Record<string, string>).map(([key, value]) => ({ key, value: String(value) }));
  form.tolerations = (spec?.tolerations || []).filter((item: K8sObject) => item.key).map((item: K8sObject) => ({ key: item.key, value: item.value || "", effect: item.effect || "" }));
  const autoscaler = objects.find((object) => object.kind === "HorizontalPodAutoscaler" && object.spec?.scaleTargetRef?.name === form.name);
  if (autoscaler) {
    const cpu = (autoscaler.spec?.metrics || []).find((metric: K8sObject) => metric.resource?.name === "cpu")?.resource?.target?.averageUtilization;
    form.autoscale = { enabled: true, min: autoscaler.spec?.minReplicas ?? 1, max: autoscaler.spec?.maxReplicas ?? 3, cpu: cpu ?? 80, metrics: autoscaler.spec?.metrics };
  }
  form.containers = (spec?.containers || []).map((container: K8sObject) => {
    return {
      ...emptyContainer(container.name),
      image: container.image || "",
      command: (container.command || []).join(" "),
      args: (container.args || []).join(" "),
      ports: (container.ports || []).map((port: K8sObject) => port.containerPort).filter(Boolean),
      env: (container.env || []).map((item: K8sObject) => item.valueFrom?.secretKeyRef ? { name: item.name, value: "", secret: { name: item.valueFrom.secretKeyRef.name, key: item.valueFrom.secretKeyRef.key } } : { name: item.name, value: item.value ?? "" }),
      cpuRequest: container.resources?.requests?.cpu || "", cpuLimit: container.resources?.limits?.cpu || "",
      memoryRequest: container.resources?.requests?.memory || "", memoryLimit: container.resources?.limits?.memory || "",
      envFrom: (container.envFrom || []).map((item: K8sObject) => item.secretRef ? { kind: "secret", name: item.secretRef.name } : { kind: "configMap", name: item.configMapRef?.name || "" }).filter((item: EnvFrom) => item.name),
      probe: probeForm(container),
    } as ContainerForm;
  });
  const firstMounts: K8sObject[] = spec?.containers?.[0]?.volumeMounts || [];
  const templates: K8sObject[] = workload.spec?.volumeClaimTemplates || [];
  form.volumes = [
    ...(spec?.volumes || []).map((volume: K8sObject, index: number) => {
      const mount = firstMounts.find((item) => item.name === volume.name);
      const out: VolumeForm = { ...emptyVolume(index), name: volume.name, mountPath: mount?.mountPath || "/data", readOnly: Boolean(mount?.readOnly) };
      if (volume.persistentVolumeClaim) { out.source = "claim"; out.claimName = volume.persistentVolumeClaim.claimName; }
      else if (volume.emptyDir) out.source = "emptyDir";
      else if (volume.hostPath) { out.source = "hostPath"; out.hostPath = volume.hostPath.path; }
      else if (volume.configMap) { out.source = "configMap"; out.ref = volume.configMap.name; }
      else if (volume.secret) { out.source = "secret"; out.ref = volume.secret.secretName; }
      return out;
    }),
    ...templates.map((template, index) => ({
      ...emptyVolume(index), name: template.metadata?.name, source: "newClaim" as const,
      mountPath: firstMounts.find((item) => item.name === template.metadata?.name)?.mountPath || "/data",
      size: template.spec?.resources?.requests?.storage || "1Gi", storageClass: template.spec?.storageClassName || "",
      accessMode: template.spec?.accessModes?.[0] || "ReadWriteOnce",
    })),
  ];
  const service = objects.find((object) => object.kind === "Service" && object.spec?.clusterIP !== "None");
  const ingress = objects.find((object) => object.kind === "Ingress");
  if (service) {
    const port = service.spec?.ports?.[0] || {};
    form.access = { ...form.access, type: ingress ? "Ingress" : service.spec?.type === "NodePort" ? "NodePort" : "ClusterIP", port: port.port || 80, nodePort: port.nodePort || 0 };
  }
  if (ingress) {
    const rule = ingress.spec?.rules?.[0] || {};
    form.access = { ...form.access, type: "Ingress", host: rule.host || "", path: rule.http?.paths?.[0]?.path || "/", ingressClass: ingress.spec?.ingressClassName || "" };
  }
  return form;
}

/** A copy of an existing workload as the start of a new one. */
export function copyForm(object: K8sObject, name: string): AppForm | null {
  const form = formFromObjects([object]);
  if (!form) return null;
  form.name = name;
  if (form.base) {
    form.base = clean(form.base);
    delete form.base.spec?.selector;
    if (form.base.spec) delete form.base.spec.serviceName;
    if (form.base.metadata) form.base.metadata.labels = {};
  }
  // A copy gets its own claims instead of sharing the original's.
  form.volumes = form.volumes.map((volume) => volume.source === "claim" ? { ...volume, source: "newClaim", claimName: "" } : volume);
  return form;
}

/** The utilization target (percent) an autoscaler keeps for cpu or memory. */
export function utilizationTarget(autoscaler: K8sObject, name: "cpu" | "memory"): number | undefined {
  const metric = (autoscaler.spec?.metrics || []).find((item: K8sObject) => item.type === "Resource" && item.resource?.name === name);
  return metric?.resource?.target?.type === "Utilization" ? metric.resource.target.averageUtilization : undefined;
}

/** The average utilization the autoscaler last measured for cpu or memory. */
export function currentUtilization(autoscaler: K8sObject, name: "cpu" | "memory"): number | undefined {
  const metric = (autoscaler.status?.currentMetrics || []).find((item: K8sObject) => item.type === "Resource" && item.resource?.name === name);
  return metric?.resource?.current?.averageUtilization;
}

/**
 * The autoscaler's metrics with cpu and memory utilization targets set
 * (0 removes one); other metrics are kept as they are.
 */
export function withUtilizationTargets(metrics: K8sObject[] | undefined, cpu: number, memory: number): K8sObject[] {
  const kept = (metrics || []).filter((item) => !(item.type === "Resource" && (item.resource?.name === "cpu" || item.resource?.name === "memory")));
  const target = (name: string, value: number) => ({ type: "Resource", resource: { name, target: { type: "Utilization", averageUtilization: value } } });
  return [...(cpu > 0 ? [target("cpu", cpu)] : []), ...(memory > 0 ? [target("memory", memory)] : []), ...kept];
}
