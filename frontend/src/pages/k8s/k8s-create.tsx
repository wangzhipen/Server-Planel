import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { Plus, Trash2 } from "lucide-react";

import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { useV8Query } from "@/hooks/use-v8-query";
import { errorMessage } from "@/errors";
import { localize, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import {
  autoscalable, buildObjects, copyForm, emptyContainer, emptyForm, emptyVolume, formFromObjects, HOSTNAME_LABEL, singleNodeStorage, validate,
  type AppForm, type ContainerForm, type Toleration, type VolumeForm, type WorkloadKind,
} from "./k8s-builder";
import { ImageInput, rememberImages } from "./k8s-images";
import { QuantityInput } from "./k8s-quantity";
import { ChangeReview, type Plan } from "./k8s-change";
import { useK8sLive, useSession } from "./k8s-data";

const ReadinessStrip = lazy(() => import("./k8s-readiness").then((module) => ({ default: module.ReadinessStrip })));
import { meta, sortObjects, type K8sCluster, type K8sObject } from "./k8s-format";
import { SYSTEM_NAMESPACES } from "./k8s-unlock";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type StorageInfo = { classes: Array<{ name: string; default: boolean; provisioner: string }>; claims: Array<{ namespace: string; name: string; phase: string; requested: string; accessModes: string[]; pods: string[] }> };


/** Common environment variables, one click each. */
const ENV_PRESETS = [
  { name: "TZ", value: "Asia/Shanghai", zh: "时区设为北京时间（日志和定时与本地一致）", en: "China time zone for logs and timers" },
  { name: "LANG", value: "C.UTF-8", zh: "UTF-8 编码，避免中文乱码", en: "UTF-8 locale" },
  { name: "JAVA_OPTS", value: "-XX:MaxRAMPercentage=75", zh: "Java 按容器内存上限自动调整堆大小", en: "Java heap follows the container memory limit" },
];

/** Requests–limits sizes for typical services. */
const RESOURCE_PRESETS = [
  { id: "s", zh: "小", en: "Small", cpuRequest: "100m", cpuLimit: "500m", memoryRequest: "128Mi", memoryLimit: "256Mi" },
  { id: "m", zh: "中", en: "Medium", cpuRequest: "250m", cpuLimit: "1", memoryRequest: "256Mi", memoryLimit: "1Gi" },
  { id: "l", zh: "大", en: "Large", cpuRequest: "500m", cpuLimit: "2", memoryRequest: "1Gi", memoryLimit: "4Gi" },
];

/** Schedules people ask for most (cluster time, usually UTC). */
const CRON_PRESETS = [
  { value: "*/5 * * * *", zh: "每 5 分钟", en: "Every 5 min" },
  { value: "0 * * * *", zh: "每小时", en: "Hourly" },
  { value: "0 19 * * *", zh: "每天北京时间 3 点", en: "Daily 03:00 China" },
  { value: "0 3 * * *", zh: "每天 UTC 3 点", en: "Daily 03:00 UTC" },
  { value: "0 19 * * 0", zh: "每周一北京时间 3 点", en: "Mondays 03:00 China" },
  { value: "0 19 1 * *", zh: "每月 2 日北京时间 3 点", en: "Monthly, 2nd 03:00 China" },
];

function Label({ text, hint, children }: { text: string; hint?: string; children: React.ReactNode }) {
  return (
    <label className="block space-y-1 text-sm">
      <span className="font-medium">{text}</span>
      {children}
      {hint && <span className="block text-xs text-muted-foreground">{hint}</span>}
    </label>
  );
}

const kinds: Array<{ kind: WorkloadKind; zh: string; en: string; hint: [string, string] }> = [
  { kind: "Deployment", zh: "无状态负载", en: "Deployment", hint: ["最常用：网站、接口服务。副本可随意增减。", "Most common: web apps and APIs."] },
  { kind: "StatefulSet", zh: "有状态负载", en: "StatefulSet", hint: ["数据库等：每个副本有固定名字和自己的存储。", "Databases: stable names and storage per replica."] },
  { kind: "DaemonSet", zh: "每个节点一份", en: "DaemonSet", hint: ["日志、监控采集等每个节点都要跑的程序。", "One copy on every node."] },
  { kind: "Job", zh: "一次性任务", en: "Job", hint: ["跑完就结束，例如数据迁移。", "Runs to completion."] },
  { kind: "CronJob", zh: "定时任务", en: "CronJob", hint: ["按计划定时执行。", "Runs on a schedule."] },
  { kind: "Pod", zh: "单个 Pod", en: "Pod", hint: ["节点故障时不会自动重建，一般建议用负载。", "Not recreated if its node fails; prefer a workload."] },
];

/**
 * The create wizard. "from" starts it from an existing workload: copy it
 * as a template, or add a sidecar container to it.
 */
export function CreateWorkload({ cluster, namespace, from, mode = "create", nodes, onClose }: {
  cluster: K8sCluster; namespace: string; from?: K8sObject; mode?: "create" | "copy" | "sidecar"; nodes?: number; onClose: () => void;
}) {
  const [form, setForm] = useState<AppForm>(() => {
    if (from && mode === "copy") return copyForm(from, `${meta(from).name}-copy`) || emptyForm(namespace || "default");
    return emptyForm(namespace || "default");
  });
  // Registry credentials of the target namespace, offered for the pull secret.
  const pullSecrets = useV8Query(`k8s-registries:${cluster.id}:${form.namespace}`, async (signal) => ((await v8Api.listK8sRegistries(cluster.id, { signal, query: { namespace: form.namespace } })).registries || []) as Array<{ name: string; servers: string[] }>, [cluster.id, form.namespace], { enabled: Boolean(form.namespace), staleWhileRevalidate: true });
  const [sidecar, setSidecar] = useState<ContainerForm>(() => emptyContainer("sidecar"));
  const admin = useSession().data?.user?.role === "admin";
  const [view, setView] = useState<"form" | "yaml">("form");
  const { t } = useI18n();
  const [yaml, setYaml] = useState("");
  const [yamlError, setYamlError] = useState("");
  const [preview, setPreview] = useState("");
  const [review, setReview] = useState(false);
  const namespaces = useK8sLive(cluster.id, "namespaces", "");
  const nodeList = useK8sLive(cluster.id, "nodes", "");
  const storage = useV8Query(`k8s-storage:${cluster.id}`, async (signal) => (await v8Api.getK8sStorage(cluster.id, { signal })).storage as StorageInfo, [cluster.id], { timeoutMs: 30_000 });
  const set = (patch: Partial<AppForm>) => setForm((current) => ({ ...current, ...patch }));
  const sidecarObjects = useMemo(() => {
    if (mode !== "sidecar" || !from) return [];
    // Only the new container is applied: containers merge by name, so the
    // workload's own containers stay as they are.
    const container: Record<string, unknown> = { name: sidecar.name, image: sidecar.image.trim() };
    if (sidecar.ports.length) container.ports = sidecar.ports.map((port) => ({ containerPort: port }));
    if (sidecar.args.trim()) container.args = sidecar.args.trim().split(/\s+/);
    if (sidecar.env.length) container.env = sidecar.env.filter((item) => item.name).map((item) => ({ name: item.name, value: item.value }));
    const template = { spec: { containers: [container] } };
    const spec = from.kind === "CronJob" ? { jobTemplate: { spec: { template } } } : { template };
    return [{ apiVersion: from.apiVersion, kind: from.kind, metadata: { name: meta(from).name, namespace: meta(from).namespace }, spec }];
  }, [mode, from, sidecar]);
  const objects = useMemo(() => mode === "sidecar" ? sidecarObjects : buildObjects(form), [mode, sidecarObjects, form]);
  const problems = mode === "sidecar" ? (sidecar.name && sidecar.image.trim() ? [] : ["sidecar"]) : validate(form);
  // Live YAML beside the form (rendered by the panel, debounced; a newer
  // edit cancels the request still on its way, so they never pile up).
  useEffect(() => {
    if (view !== "form") return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      v8Api.convertK8sYAML({ objects }, { signal: controller.signal }).then((response) => setPreview(response.yaml || "")).catch(() => undefined);
    }, 300);
    return () => { window.clearTimeout(timer); controller.abort(); };
  }, [objects, view]);
  // The YAML the form produced when switching over: unchanged, switching
  // back keeps the form as it was instead of parsing it again.
  const [generated, setGenerated] = useState("");
  const toYaml = async () => {
    setYamlError("");
    let text = preview;
    try {
      const response = await v8Api.convertK8sYAML({ objects });
      if (!response.success) throw new Error(response.message || "convert failed");
      text = response.yaml || "";
    } catch (reason) {
      if (!text) { setYamlError(errorMessage(reason, t)); }
    }
    setYaml(text);
    setGenerated(text);
    setView("yaml");
  };
  const toForm = async () => {
    if (!yaml.trim() || yaml === generated) { setYamlError(""); setView("form"); return; }
    try {
      const response = await v8Api.convertK8sYAML({ yaml });
      if (!response.success) { setYamlError(response.message || ""); return; }
      const next = formFromObjects(response.objects || [], namespace);
      if (!next) { setYamlError(localize("YAML 里没有负载对象，只能在 YAML 模式下提交", "No workload in the YAML; submit it in YAML mode")); return; }
      setForm(next);
      setView("form");
    } catch (reason) {
      setYamlError(String(reason));
    }
  };
  const claimsHere = (storage.data?.claims || []).filter((claim) => claim.namespace === form.namespace);
  const multiNode = (nodes ?? 1) > 1;
  const title = mode === "copy" ? localize("以 {name} 为模板创建", "New from {name}", { name: meta(from || {}).name || "" }) : mode === "sidecar" ? localize("给 {name} 加一个容器", "Add a container to {name}", { name: meta(from || {}).name || "" }) : localize("创建应用", "Create an app");
  const submitted = useRef<Record<string, unknown>[]>(objects);
  const doPreview = async (): Promise<Plan> => {
    const response = view === "yaml" ? await v8Api.planK8sChange(cluster.id, { yaml }) : await v8Api.planK8sChange(cluster.id, { objects });
    if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
    submitted.current = (response.objects as Record<string, unknown>[]) || objects;
    return response.plan as Plan;
  };
  return (
    <>
      <Dialog open={!review} onOpenChange={(open) => !open && onClose()}>
        <DialogContent className="max-w-5xl">
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
            <DialogDescription>{localize("每一项都可选，没填的使用安全的默认值。生成的 YAML 随填写实时更新（宽屏在右侧，窄屏切到「YAML」查看）。", "Everything is optional with safe defaults. The generated YAML updates live (on the right on wide screens, under “YAML” on narrow ones).")}</DialogDescription>
          </DialogHeader>
          <DialogBody>
            {mode === "create" && <Suspense fallback={null}><div className="mb-3"><ReadinessStrip cluster={cluster} admin={admin} /></div></Suspense>}
            <div className="mb-3 flex items-center gap-2">
              <div role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">
                <PlainButton type="button" role="tab" aria-selected={view === "form"} onClick={() => view === "yaml" ? toForm() : undefined} className={cn("h-8 rounded-md px-3 text-sm", view === "form" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{localize("表单", "Form")}</PlainButton>
                <PlainButton type="button" role="tab" aria-selected={view === "yaml"} onClick={() => view === "form" ? toYaml() : undefined} className={cn("h-8 rounded-md px-3 text-sm", view === "yaml" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>YAML</PlainButton>
              </div>
              {view === "yaml" && <span className="text-xs text-muted-foreground">{localize("可以直接编辑或粘贴多个对象（用 --- 分隔）", "Edit or paste several objects separated by ---")}</span>}
            </div>
            {view === "yaml" ? (
              <div className="space-y-2">
                <Textarea rows={24} className="font-mono text-xs" value={yaml} onChange={(event) => setYaml(event.target.value)} spellCheck={false} />
                {yamlError && <p className="text-xs text-destructive">{yamlError}</p>}
              </div>
            ) : (
              <div className="grid gap-5 lg:grid-cols-[minmax(0,1fr)_minmax(0,0.85fr)]">
                <div className="space-y-5">
                  {mode === "sidecar" ? (
                    <ContainerEditor cluster={cluster} namespace={meta(from || {}).namespace || namespace} pullSecret="" value={sidecar} onChange={setSidecar} />
                  ) : (
                    <>
                      <Section title={localize("1. 运行方式", "1. How it runs")}>
                        <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
                          {kinds.map((item) => (
                            <PlainButton key={item.kind} type="button" onClick={() => set({ kind: item.kind })} className={cn("rounded-lg border p-2 text-left", form.kind === item.kind ? "border-primary bg-primary/5" : "hover:bg-muted/50")}>
                              <span className="block text-sm font-medium">{localize(item.zh, item.en)}</span>
                              <span className="block text-micro leading-4 text-muted-foreground">{localize(item.hint[0], item.hint[1])}</span>
                            </PlainButton>
                          ))}
                        </div>
                        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                          <Label text={localize("名称", "Name")} hint={localize("小写字母、数字和 -", "lowercase letters, digits and -")}><Input className={`w-auto ${field}`} value={form.name} onChange={(event) => set({ name: event.target.value.toLowerCase() })} placeholder="my-app" /></Label>
                          <Label text={localize("命名空间", "Namespace")}>
                            <Select className={`w-auto ${field}`} value={form.namespace} onChange={(event) => set({ namespace: event.target.value })}>
                              {/* System namespaces last, marked: apps rarely belong there. */}
                              {[...sortObjects(namespaces.items)].sort((a, b) => Number(SYSTEM_NAMESPACES.has(meta(a).name || "")) - Number(SYSTEM_NAMESPACES.has(meta(b).name || ""))).map((item) => <option key={meta(item).name} value={meta(item).name}>{meta(item).name}{SYSTEM_NAMESPACES.has(meta(item).name || "") ? localize("（系统）", " (system)") : ""}</option>)}
                              {!namespaces.items.some((item) => meta(item).name === form.namespace) && <option value={form.namespace}>{form.namespace}</option>}
                            </Select>
                          </Label>
                        </div>
                        {form.kind === "CronJob" && <>
                          <Label text={localize("执行计划（cron）", "Schedule (cron)")} hint={localize("分 时 日 月 周；按集群时区（通常是 UTC，比北京时间晚 8 小时）", "minute hour day month weekday, in the cluster time zone (usually UTC)")}>
                            <div className="space-y-1.5">
                              <Input className={`w-auto ${field}`} value={form.schedule} onChange={(event) => set({ schedule: event.target.value })} />
                              <div className="flex flex-wrap gap-1">
                                {CRON_PRESETS.map((preset) => <Button key={preset.value} type="button" size="sm" variant={form.schedule.trim() === preset.value ? "default" : "outline"} className="h-7 text-xs" onClick={() => set({ schedule: preset.value })}>{localize(preset.zh, preset.en)}</Button>)}
                              </div>
                            </div>
                          </Label>
                          <Label text={localize("上一次还没跑完时", "If the last run is still going")}>
                            <Select className={`w-auto ${field}`} value={form.concurrency || "Forbid"} onChange={(event) => set({ concurrency: event.target.value as "Allow" | "Forbid" | "Replace" })}>
                              <option value="Forbid">{localize("跳过这一次（推荐，避免重复执行）", "Skip this run (recommended)")}</option>
                              <option value="Replace">{localize("停掉上一次，开始新的", "Stop the last run and start anew")}</option>
                              <option value="Allow">{localize("同时运行", "Run both")}</option>
                            </Select>
                          </Label>
                        </>}
                      </Section>
                      <Section title={localize("2. 镜像与容器", "2. Image and containers")}>
                        {form.containers.map((container, index) => (
                          <div key={index} className="space-y-2 rounded-lg border p-3">
                            <ContainerEditor cluster={cluster} namespace={form.namespace} pullSecret={form.imagePullSecret} value={container} onChange={(next) => set({ containers: form.containers.map((item, i) => i === index ? next : item) })} />
                            {form.containers.length > 1 && <Button size="sm" variant="ghost" onClick={() => set({ containers: form.containers.filter((_, i) => i !== index) })}><Trash2 className="h-4 w-4" />{localize("删除这个容器", "Remove container")}</Button>}
                          </div>
                        ))}
                        <Button size="sm" variant="outline" onClick={() => set({ containers: [...form.containers, emptyContainer(`app-${form.containers.length + 1}`)] })}><Plus className="h-4 w-4" />{localize("再加一个容器", "Add a container")}</Button>
                      </Section>
                      {(form.kind === "Deployment" || form.kind === "StatefulSet") && (
                        <Section title={localize("3. 副本数", "3. Replicas")}>
                          {autoscalable(form.kind) && (
                            <label className="flex items-center gap-2 text-sm">
                              <Checkbox checked={form.autoscale.enabled} onChange={(event) => set({ autoscale: { ...form.autoscale, enabled: event.target.checked } })} />
                              {localize("按 CPU 使用率自动伸缩", "Scale automatically by CPU usage")}
                            </label>
                          )}
                          {form.autoscale.enabled && autoscalable(form.kind) ? (
                            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                              <Label text={localize("最少副本", "Minimum")}><Input type="number" min={1} className={`w-auto ${field}`} value={form.autoscale.min} onChange={(event) => set({ autoscale: { ...form.autoscale, min: Math.max(1, Number(event.target.value) || 1) } })} /></Label>
                              <Label text={localize("最多副本", "Maximum")}><Input type="number" min={1} className={`w-auto ${field}`} value={form.autoscale.max} onChange={(event) => set({ autoscale: { ...form.autoscale, max: Math.max(1, Number(event.target.value) || 1) } })} /></Label>
                              <Label text={localize("目标 CPU 使用率 %", "Target CPU %")} hint={localize("按容器的 CPU 预留计算，需要填写 CPU 预留", "of the CPU request; set a CPU request")}><Input type="number" min={1} max={100} className={`w-auto ${field}`} value={form.autoscale.cpu} onChange={(event) => set({ autoscale: { ...form.autoscale, cpu: Math.min(100, Math.max(1, Number(event.target.value) || 80)) } })} /></Label>
                            </div>
                          ) : (
                            <Input type="number" min={0} max={1000} className={`w-auto ${cn(field, "w-32")}`} value={form.replicas} onChange={(event) => set({ replicas: Math.max(0, Number(event.target.value) || 0) })} />
                          )}
                          {form.autoscale.enabled && autoscalable(form.kind) && form.containers.some((container) => !container.cpuRequest) && <p className="text-xs text-warning">{localize("有容器没有填 CPU 预留，自动伸缩算不出使用率。", "A container has no CPU request; the autoscaler cannot compute usage.")}</p>}
                        </Section>
                      )}
                      <Section title={localize("4. 存储", "4. Storage")}>
                        {form.volumes.map((volume, index) => (
                          <VolumeEditor key={index} value={volume} kind={form.kind} replicas={form.replicas} multiNode={multiNode} claims={claimsHere} classes={storage.data?.classes || []}
                            onChange={(next) => set({ volumes: form.volumes.map((item, i) => i === index ? next : item) })}
                            onRemove={() => set({ volumes: form.volumes.filter((_, i) => i !== index) })} />
                        ))}
                        <Button size="sm" variant="outline" onClick={() => set({ volumes: [...form.volumes, emptyVolume(form.volumes.length)] })}><Plus className="h-4 w-4" />{localize("挂载存储", "Mount storage")}</Button>
                        {form.kind === "Deployment" && singleNodeStorage(form) && form.strategy === "auto" && <p className="text-xs text-muted-foreground">{localize("挂了单节点存储，更新方式自动用「先停旧的再起新的」，避免新 Pod 挂不上存储。", "Single-node storage: updates stop the old pod first so the new one can mount it.")}</p>}
                      </Section>
                      {form.kind !== "Job" && form.kind !== "CronJob" && (
                        <Section title={localize("5. 访问方式", "5. Access")}>
                          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                            <Label text={localize("方式", "Type")}>
                              <Select className={`w-auto ${field}`} value={form.access.type} onChange={(event) => set({ access: { ...form.access, type: event.target.value as AppForm["access"]["type"] } })}>
                                <option value="none">{localize("不对外提供", "None")}</option>
                                <option value="ClusterIP">{localize("集群内访问", "Inside the cluster")}</option>
                                <option value="NodePort">{localize("节点端口", "Node port")}</option>
                                <option value="Ingress">{localize("域名（Ingress）", "Domain (Ingress)")}</option>
                              </Select>
                            </Label>
                            {form.access.type !== "none" && <Label text={localize("服务端口", "Service port")}><Input type="number" className={`w-auto ${field}`} value={form.access.port} onChange={(event) => set({ access: { ...form.access, port: Number(event.target.value) || 80 } })} /></Label>}
                            {form.access.type === "NodePort" && <Label text={localize("节点端口（可选）", "Node port (optional)")} hint="30000–32767"><Input type="number" className={`w-auto ${field}`} value={form.access.nodePort || ""} onChange={(event) => set({ access: { ...form.access, nodePort: Number(event.target.value) || 0 } })} /></Label>}
                            {form.access.type === "Ingress" && <>
                              <Label text={localize("域名", "Host")}><Input className={`w-auto ${field}`} value={form.access.host} onChange={(event) => set({ access: { ...form.access, host: event.target.value.trim().toLowerCase() } })} placeholder="app.example.com" /></Label>
                              <Label text={localize("路径", "Path")}><Input className={`w-auto ${field}`} value={form.access.path} onChange={(event) => set({ access: { ...form.access, path: event.target.value } })} /></Label>
                            </>}
                          </div>
                        </Section>
                      )}
                      <Section title={localize("6. 高级", "6. Advanced")}>
                        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                          {form.kind === "Deployment" && (
                            <Label text={localize("更新方式", "Update strategy")}>
                              <Select className={`w-auto ${field}`} value={form.strategy} onChange={(event) => set({ strategy: event.target.value as AppForm["strategy"] })}>
                                <option value="auto">{localize("自动选择", "Automatic")}</option>
                                <option value="RollingUpdate">{localize("滚动更新（不停机）", "Rolling update")}</option>
                                <option value="Recreate">{localize("先停旧的再起新的", "Recreate")}</option>
                              </Select>
                            </Label>
                          )}
                          {(form.kind === "Job" || form.kind === "CronJob" || form.kind === "Pod") && (
                            <Label text={localize("失败后", "On failure")}>
                              <Select className={`w-auto ${field}`} value={form.restartPolicy} onChange={(event) => set({ restartPolicy: event.target.value as AppForm["restartPolicy"] })}>
                                {form.kind === "Pod" && <option value="Always">{localize("总是重启", "Always restart")}</option>}
                                <option value="OnFailure">{localize("失败时重试", "Retry on failure")}</option>
                                <option value="Never">{localize("不重试", "Never")}</option>
                              </Select>
                            </Label>
                          )}
                          <SchedulingEditor nodes={sortObjects(nodeList.items).map((item) => meta(item).name || "")} value={form} onChange={set} />
                          <Label text={localize("镜像拉取凭据（可选）", "Image pull secret (optional)")} hint={localize("私有仓库时选择或填写凭据名（在“配置 → 镜像仓库凭据”里管理）", "pick or type credentials for a private registry (managed under Config → Registry credentials)")}>
                            <Input className={`w-auto ${field}`} list="k8s-pull-secrets" value={form.imagePullSecret} onChange={(event) => set({ imagePullSecret: event.target.value.trim() })} />
                            <datalist id="k8s-pull-secrets">{(pullSecrets.data || []).map((item) => <option key={item.name} value={item.name}>{item.servers.join(", ")}</option>)}</datalist>
                          </Label>
                        </div>
                      </Section>
                    </>
                  )}
                </div>
                <div className="hidden min-w-0 lg:block">
                  <div className="sticky top-0 space-y-1">
                    <p className="text-xs text-muted-foreground">{localize("生成的 YAML（切到 YAML 标签可直接编辑）", "Generated YAML (switch to YAML to edit)")}</p>
                    <pre className="max-h-[62vh] overflow-auto rounded-lg bg-muted/60 p-3 font-mono text-micro leading-5">{preview}</pre>
                  </div>
                </div>
              </div>
            )}
          </DialogBody>
          <DialogFooter>
            {view === "form" && problems.length > 0 && <span className="mr-auto self-center text-xs text-muted-foreground">{localize("还有 {n} 处需要填写或修正", "{n} fields need attention", { n: problems.length })}</span>}
            <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
            <Button disabled={view === "form" ? problems.length > 0 : !yaml.trim()} onClick={() => setReview(true)}>{localize("预览变更", "Preview")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      {review && (
        <ChangeReview
          title={title}
          preview={doPreview}
          apply={async ({ digest, confirmed, takeOver }) => {
            const response = await v8Api.applyK8sChange(cluster.id, { objects: submitted.current, digest, confirmed, takeOver });
            if (!response.success) throw new Error(response.message || "apply failed");
            rememberImages((mode === "sidecar" ? [sidecar] : form.containers).map((container) => container.image.trim()));
            return (response.results || []) as never;
          }}
          onClose={() => setReview(false)}
          onApplied={() => window.setTimeout(onClose, 1500)}
        />
      )}
    </>
  );
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return <section className="space-y-3"><p className="text-sm font-semibold">{title}</p>{children}</section>;
}

/** Node labels a pod needs (or one node it is pinned to) and taints it tolerates. */
function SchedulingEditor({ nodes, value, onChange }: { nodes: string[]; value: AppForm; onChange: (patch: Partial<AppForm>) => void }) {
  const pinned = value.nodeSelector.find((entry) => entry.key === HOSTNAME_LABEL)?.value || "";
  const others = value.nodeSelector.filter((entry) => entry.key !== HOSTNAME_LABEL);
  const setSelector = (pin: string, rest: AppForm["nodeSelector"]) => onChange({ nodeSelector: [...(pin ? [{ key: HOSTNAME_LABEL, value: pin }] : []), ...rest] });
  const setTolerations = (tolerations: Toleration[]) => onChange({ tolerations });
  return (
    <div className="space-y-3 sm:col-span-2">
      <Label text={localize("运行在哪个节点", "Node")} hint={localize("一般交给集群自动安排；挂了节点目录的应用可以固定到那个节点", "usually left to the cluster; pin apps that use a node directory")}>
        <Select className={`w-auto ${field}`} value={pinned} onChange={(event) => setSelector(event.target.value, others)}>
          <option value="">{localize("自动安排", "Automatic")}</option>
          {nodes.map((node) => <option key={node} value={node}>{node}</option>)}
          {pinned && !nodes.includes(pinned) && <option value={pinned}>{pinned}</option>}
        </Select>
      </Label>
      <div className="space-y-1.5">
        <p className="text-sm font-medium">{localize("节点标签要求（可选）", "Node labels (optional)")}</p>
        {others.map((entry, index) => (
          <div key={index} className="flex gap-2">
            <Input className={`w-auto ${field}`} value={entry.key} placeholder="disktype" onChange={(event) => setSelector(pinned, others.map((item, i) => i === index ? { ...item, key: event.target.value.trim() } : item))} />
            <Input className={`w-auto ${field}`} value={entry.value} placeholder="ssd" onChange={(event) => setSelector(pinned, others.map((item, i) => i === index ? { ...item, value: event.target.value.trim() } : item))} />
            <Button size="sm" variant="ghost" aria-label={localize("删除", "Remove")} onClick={() => setSelector(pinned, others.filter((_, i) => i !== index))}><Trash2 className="h-4 w-4" /></Button>
          </div>
        ))}
        <Button size="sm" variant="ghost" onClick={() => setSelector(pinned, [...others, { key: "", value: "" }])}><Plus className="h-4 w-4" />{localize("添加标签要求", "Add a label")}</Button>
      </div>
      <div className="space-y-1.5">
        <p className="text-sm font-medium">{localize("容忍的节点污点（可选）", "Tolerated taints (optional)")}</p>
        {value.tolerations.map((entry, index) => (
          <div key={index} className="flex gap-2">
            <Input className={`w-auto ${field}`} value={entry.key} placeholder="dedicated" onChange={(event) => setTolerations(value.tolerations.map((item, i) => i === index ? { ...item, key: event.target.value.trim() } : item))} />
            <Input className={`w-auto ${field}`} value={entry.value} placeholder={localize("值（空表示任意）", "value (any if empty)")} onChange={(event) => setTolerations(value.tolerations.map((item, i) => i === index ? { ...item, value: event.target.value.trim() } : item))} />
            <Select className={`w-auto ${cn(field, "w-40")}`} value={entry.effect} onChange={(event) => setTolerations(value.tolerations.map((item, i) => i === index ? { ...item, effect: event.target.value as Toleration["effect"] } : item))}>
              <option value="">{localize("任意效果", "Any effect")}</option>
              <option value="NoSchedule">NoSchedule</option>
              <option value="PreferNoSchedule">PreferNoSchedule</option>
              <option value="NoExecute">NoExecute</option>
            </Select>
            <Button size="sm" variant="ghost" aria-label={localize("删除", "Remove")} onClick={() => setTolerations(value.tolerations.filter((_, i) => i !== index))}><Trash2 className="h-4 w-4" /></Button>
          </div>
        ))}
        <Button size="sm" variant="ghost" onClick={() => setTolerations([...value.tolerations, { key: "", value: "", effect: "" }])}><Plus className="h-4 w-4" />{localize("添加容忍", "Add a toleration")}</Button>
      </div>
    </div>
  );
}

function ContainerEditor({ cluster, namespace, pullSecret, value, onChange }: { cluster: K8sCluster; namespace: string; pullSecret: string; value: ContainerForm; onChange: (value: ContainerForm) => void }) {
  const set = (patch: Partial<ContainerForm>) => onChange({ ...value, ...patch });
  const [open, setOpen] = useState(false);
  return (
    <div className="space-y-3">
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-[10rem_1fr]">
        <Label text={localize("容器名", "Container")}><Input className={`w-auto ${field}`} value={value.name} onChange={(event) => set({ name: event.target.value.toLowerCase() })} /></Label>
        <ImageInput cluster={cluster} namespace={namespace} pullSecret={pullSecret} value={value.image} onChange={(image) => set({ image })} />
      </div>
      <Label text={localize("容器端口（多个用逗号分隔）", "Ports (comma separated)")}>
        <Input className={`w-auto ${field}`} value={value.ports.join(", ")} onChange={(event) => set({ ports: event.target.value.split(/[ ,，]+/).map(Number).filter((port) => port > 0) })} placeholder="80" />
      </Label>
      <PlainButton type="button" className="text-xs text-primary" onClick={() => setOpen(!open)}>{open ? localize("收起更多设置", "Fewer settings") : localize("环境变量、命令、资源限制、健康检查…", "Env, command, limits, health check…")}</PlainButton>
      {open && (
        <div className="space-y-3">
          <div className="space-y-1.5">
            <p className="text-sm font-medium">{localize("环境变量", "Environment")}</p>
            {value.env.map((item, index) => (
              <div key={index} className="flex gap-2">
                <Input className={`w-auto ${field}`} value={item.name} placeholder="NAME" onChange={(event) => set({ env: value.env.map((e, i) => i === index ? { ...e, name: event.target.value } : e) })} />
                {item.secret
                  ? <span className="flex h-9 w-full items-center rounded-md bg-muted px-2 text-xs">{localize("来自密钥", "from secret")} {item.secret.name}/{item.secret.key}</span>
                  : <Input className={`w-auto ${field}`} value={item.value} placeholder="value" onChange={(event) => set({ env: value.env.map((e, i) => i === index ? { ...e, value: event.target.value } : e) })} />}
                <Button size="sm" variant="ghost" aria-label={localize("删除", "Remove")} onClick={() => set({ env: value.env.filter((_, i) => i !== index) })}><Trash2 className="h-4 w-4" /></Button>
              </div>
            ))}
            <div className="flex flex-wrap items-center gap-1">
              <Button size="sm" variant="ghost" onClick={() => set({ env: [...value.env, { name: "", value: "" }] })}><Plus className="h-4 w-4" />{localize("添加", "Add")}</Button>
              {ENV_PRESETS.map((preset) => (
                <Button key={preset.name} size="sm" variant="outline" className="h-7 text-xs" disabled={value.env.some((item) => item.name === preset.name)} title={localize(preset.zh, preset.en)}
                  onClick={() => set({ env: [...value.env, { name: preset.name, value: preset.value }] })}>+ {preset.name}</Button>
              ))}
            </div>
            {(value.envFrom || []).map((item, index) => (
              <div key={index} className="flex gap-2">
                <Select className={`w-auto ${cn(field, "w-36 shrink-0")}`} value={item.kind} onChange={(event) => set({ envFrom: (value.envFrom || []).map((e, i) => i === index ? { ...e, kind: event.target.value as "configMap" | "secret" } : e) })} aria-label={localize("来源", "Source")}>
                  <option value="configMap">{localize("整个配置", "Whole ConfigMap")}</option>
                  <option value="secret">{localize("整个密钥", "Whole Secret")}</option>
                </Select>
                <Input className={`w-auto ${field}`} value={item.name} placeholder={localize("名称", "name")} onChange={(event) => set({ envFrom: (value.envFrom || []).map((e, i) => i === index ? { ...e, name: event.target.value } : e) })} />
                <Button size="sm" variant="ghost" aria-label={localize("删除", "Remove")} onClick={() => set({ envFrom: (value.envFrom || []).filter((_, i) => i !== index) })}><Trash2 className="h-4 w-4" /></Button>
              </div>
            ))}
            <Button size="sm" variant="ghost" onClick={() => set({ envFrom: [...(value.envFrom || []), { kind: "configMap", name: "" }] })}><Plus className="h-4 w-4" />{localize("导入整个配置或密钥", "Import a whole ConfigMap or Secret")}</Button>
            <p className="text-xs text-muted-foreground">{localize("密码一类的值请放进「配置 → 密钥」，再在 YAML 里用 secretKeyRef 引用，不要明文写在这里。", "Put passwords in a Secret and reference it with secretKeyRef instead of plain values.")}</p>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Label text={localize("启动命令（可选）", "Command (optional)")}><Input className={`w-auto ${field}`} value={value.command} onChange={(event) => set({ command: event.target.value })} /></Label>
            <Label text={localize("参数（可选）", "Args (optional)")}><Input className={`w-auto ${field}`} value={value.args} onChange={(event) => set({ args: event.target.value })} /></Label>
          </div>
          <div className="flex flex-wrap items-center gap-1 text-xs">
            <span className="text-muted-foreground">{localize("资源规格：", "Size: ")}</span>
            {RESOURCE_PRESETS.map((preset) => (
              <Button key={preset.id} size="sm" variant={value.cpuRequest === preset.cpuRequest && value.memoryLimit === preset.memoryLimit ? "default" : "outline"} className="h-7 text-xs" title={`CPU ${preset.cpuRequest}–${preset.cpuLimit} · ${localize("内存", "memory")} ${preset.memoryRequest}–${preset.memoryLimit}`}
                onClick={() => set({ cpuRequest: preset.cpuRequest, cpuLimit: preset.cpuLimit, memoryRequest: preset.memoryRequest, memoryLimit: preset.memoryLimit })}>{localize(preset.zh, preset.en)}</Button>
            ))}
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Label text={localize("CPU 预留", "CPU request")}><QuantityInput kind="cpu" value={value.cpuRequest} onChange={(cpuRequest) => set({ cpuRequest })} /></Label>
            <Label text={localize("CPU 上限", "CPU limit")}><QuantityInput kind="cpu" value={value.cpuLimit} onChange={(cpuLimit) => set({ cpuLimit })} /></Label>
            <Label text={localize("内存预留", "Memory request")}><QuantityInput kind="memory" value={value.memoryRequest} onChange={(memoryRequest) => set({ memoryRequest })} /></Label>
            <Label text={localize("内存上限", "Memory limit")}><QuantityInput kind="memory" value={value.memoryLimit} onChange={(memoryLimit) => set({ memoryLimit })} /></Label>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <Label text={localize("健康检查", "Health check")}>
              <Select className={`w-auto ${field}`} value={value.probe.type} onChange={(event) => set({ probe: { ...value.probe, type: event.target.value as ContainerForm["probe"]["type"], port: value.ports[0] || value.probe.port } })}>
                <option value="none">{localize("不检查", "None")}</option>
                <option value="http">HTTP</option>
                <option value="tcp">TCP</option>
                <option value="exec">{localize("执行命令", "Command")}</option>
              </Select>
            </Label>
            {value.probe.type === "exec" && <div className="sm:col-span-2"><Label text={localize("检查命令（退出码 0 表示健康）", "Command (exit code 0 = healthy)")}><Input className={`w-auto ${field}`} value={value.probe.command || ""} placeholder="pg_isready -U postgres" onChange={(event) => set({ probe: { ...value.probe, command: event.target.value } })} /></Label></div>}
            {value.probe.type !== "none" && value.probe.type !== "exec" && <Label text={localize("端口", "Port")}><Input type="number" className={`w-auto ${field}`} value={value.probe.port} onChange={(event) => set({ probe: { ...value.probe, port: Number(event.target.value) || 80 } })} /></Label>}
            {value.probe.type === "http" && <Label text={localize("路径", "Path")}><Input className={`w-auto ${field}`} value={value.probe.path} onChange={(event) => set({ probe: { ...value.probe, path: event.target.value } })} /></Label>}
          </div>
          {value.probe.type !== "none" && (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <Label text={localize("启动后多久开始检查（秒）", "First check after (s)")} hint={localize("启动慢的应用（如 Java）调大，避免还没启动完就被重启", "Raise it for slow starters (e.g. Java) so they are not restarted while starting")}><Input type="number" min={1} className={`w-auto ${field}`} value={value.probe.delay || 15} onChange={(event) => set({ probe: { ...value.probe, delay: Number(event.target.value) || 15 } })} /></Label>
              <Label text={localize("检查间隔（秒）", "Every (s)")}><Input type="number" min={1} className={`w-auto ${field}`} value={value.probe.period || 10} onChange={(event) => set({ probe: { ...value.probe, period: Number(event.target.value) || 10 } })} /></Label>
              <Label text={localize("连续失败几次重启", "Restart after failures")}><Input type="number" min={1} className={`w-auto ${field}`} value={value.probe.failures || 3} onChange={(event) => set({ probe: { ...value.probe, failures: Number(event.target.value) || 3 } })} /></Label>
            </div>
          )}
        </div>
      )}
    </div>
  );
}

function VolumeEditor({ value, kind, replicas, multiNode, claims, classes, onChange, onRemove }: {
  value: VolumeForm; kind: WorkloadKind; replicas: number; multiNode: boolean;
  claims: StorageInfo["claims"]; classes: StorageInfo["classes"];
  onChange: (value: VolumeForm) => void; onRemove: () => void;
}) {
  const set = (patch: Partial<VolumeForm>) => onChange({ ...value, ...patch });
  // Only claims this workload can actually use: single-node claims cannot
  // serve several replicas on a multi-node cluster.
  const usable = (claim: StorageInfo["claims"][number]) => {
    const shared = claim.accessModes.includes("ReadWriteMany") || claim.accessModes.includes("ReadOnlyMany");
    if (shared) return "";
    if (replicas > 1 && multiNode) return localize("只能单节点挂载，多副本不可用", "single-node only");
    if (claim.pods.length && kind !== "DaemonSet") return localize("已被 {pods} 使用", "used by {pods}", { pods: claim.pods.join(", ") });
    return "";
  };
  return (
    <div className="space-y-3 rounded-lg border p-3">
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
        <Label text={localize("来源", "Source")}>
          <Select className={`w-auto ${field}`} value={value.source} onChange={(event) => set({ source: event.target.value as VolumeForm["source"] })}>
            <option value="newClaim">{kind === "StatefulSet" ? localize("每个副本一块新存储", "New storage per replica") : localize("新建存储", "New storage")}</option>
            {kind !== "StatefulSet" && <option value="claim">{localize("已有的存储申请", "Existing claim")}</option>}
            <option value="emptyDir">{localize("临时目录（Pod 删除即清空）", "Temporary (emptyDir)")}</option>
            <option value="configMap">{localize("配置文件（ConfigMap）", "Config (ConfigMap)")}</option>
            <option value="secret">{localize("密钥文件（Secret）", "Secret")}</option>
            <option value="hostPath">{localize("节点目录（仅管理员）", "Node directory (admin)")}</option>
          </Select>
        </Label>
        <Label text={localize("挂载到", "Mount path")}><Input className={`w-auto ${field}`} value={value.mountPath} onChange={(event) => set({ mountPath: event.target.value })} /></Label>
        <Label text={localize("卷名", "Volume name")}><Input className={`w-auto ${field}`} value={value.name} onChange={(event) => set({ name: event.target.value.toLowerCase() })} /></Label>
      </div>
      {value.source === "claim" && (
        <Label text={localize("存储申请", "Claim")}>
          <Select className={`w-auto ${field}`} value={value.claimName} onChange={(event) => { const claim = claims.find((item) => item.name === event.target.value); set({ claimName: event.target.value, accessMode: (claim?.accessModes[0] as VolumeForm["accessMode"]) || "ReadWriteOnce" }); }}>
            <option value="">{localize("选择…", "Choose…")}</option>
            {claims.map((claim) => {
              const reason = usable(claim);
              return <option key={claim.name} value={claim.name} disabled={Boolean(reason) && reason.includes(localize("多副本", "single"))}>{claim.name} · {claim.requested} · {claim.accessModes.join("/")}{reason ? ` · ${reason}` : ""}</option>;
            })}
          </Select>
        </Label>
      )}
      {value.source === "newClaim" && (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <Label text={localize("存储类型", "Storage class")}>
            <Select className={`w-auto ${field}`} value={value.storageClass} onChange={(event) => set({ storageClass: event.target.value })}>
              <option value="">{localize("默认", "Default")}{classes.find((item) => item.default) ? `（${classes.find((item) => item.default)!.name}）` : ""}</option>
              {classes.map((item) => <option key={item.name} value={item.name}>{item.name}</option>)}
            </Select>
          </Label>
          <Label text={localize("大小", "Size")}><QuantityInput kind="memory" value={value.size} onChange={(size) => set({ size })} /></Label>
          <Label text={localize("访问模式", "Access mode")}>
            <Select className={`w-auto ${field}`} value={value.accessMode} onChange={(event) => set({ accessMode: event.target.value as VolumeForm["accessMode"] })}>
              <option value="ReadWriteOnce">{localize("单节点读写", "Single node")}</option>
              <option value="ReadWriteMany">{localize("多节点读写（需要存储支持）", "Many nodes (if supported)")}</option>
            </Select>
          </Label>
        </div>
      )}
      {(value.source === "configMap" || value.source === "secret") && <Label text={localize("名称", "Name")}><Input className={`w-auto ${field}`} value={value.ref} onChange={(event) => set({ ref: event.target.value.trim() })} /></Label>}
      {value.source === "hostPath" && <Label text={localize("节点上的目录", "Directory on the node")} hint={localize("挂载节点目录需要管理员逐项确认", "requires administrator confirmation")}><Input className={`w-auto ${field}`} value={value.hostPath} onChange={(event) => set({ hostPath: event.target.value.trim() })} placeholder="/data/app" /></Label>}
      {value.source === "newClaim" && kind === "Deployment" && replicas > 1 && value.accessMode !== "ReadWriteMany" && (
        <p className="text-xs text-warning">{multiNode ? localize("多节点集群里，多个副本不能共用单节点存储：请改用有状态负载或多节点存储。", "On several nodes, replicas cannot share single-node storage: use a StatefulSet or shared storage.") : localize("单节点集群：所有副本会在同一节点上共用这块存储。", "Single node: all replicas share this storage on one node.")}</p>
      )}
      <Button size="sm" variant="ghost" onClick={onRemove}><Trash2 className="h-4 w-4" />{localize("移除", "Remove")}</Button>
    </div>
  );
}
