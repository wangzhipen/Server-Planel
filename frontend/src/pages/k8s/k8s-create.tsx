import { useEffect, useMemo, useRef, useState } from "react";
import { Plus, Trash2 } from "lucide-react";

import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize } from "@/i18n";
import { cn } from "@/lib/utils";
import {
  buildObjects, copyForm, emptyContainer, emptyForm, emptyVolume, formFromObjects, singleNodeStorage, validate,
  type AppForm, type ContainerForm, type VolumeForm, type WorkloadKind,
} from "./k8s-builder";
import { ChangeReview, type Plan } from "./k8s-change";
import { useK8sLive } from "./k8s-data";
import { meta, sortObjects, type K8sCluster, type K8sObject } from "./k8s-format";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type StorageInfo = { classes: Array<{ name: string; default: boolean; provisioner: string }>; claims: Array<{ namespace: string; name: string; phase: string; requested: string; accessModes: string[]; pods: string[] }> };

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
  const [view, setView] = useState<"form" | "yaml">("form");
  const [yaml, setYaml] = useState("");
  const [yamlError, setYamlError] = useState("");
  const [preview, setPreview] = useState("");
  const [review, setReview] = useState(false);
  const namespaces = useK8sLive(cluster.id, "namespaces", "");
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
  // Live YAML beside the form (rendered by the panel, debounced).
  useEffect(() => {
    if (view !== "form") return;
    const timer = window.setTimeout(() => {
      v8Api.convertK8sYAML({ objects }).then((response) => setPreview(response.yaml || "")).catch(() => undefined);
    }, 300);
    return () => window.clearTimeout(timer);
  }, [objects, view]);
  const toYaml = () => { setYaml(preview); setYamlError(""); setView("yaml"); };
  const toForm = async () => {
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
            <DialogDescription>{localize("每一项都可选，没填的使用安全的默认值。右侧是实时生成的 YAML。", "Everything is optional with safe defaults. The YAML on the right updates live.")}</DialogDescription>
          </DialogHeader>
          <DialogBody>
            <div className="mb-3 flex items-center gap-2">
              <div role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">
                <button type="button" role="tab" aria-selected={view === "form"} onClick={() => view === "yaml" ? toForm() : undefined} className={cn("h-8 rounded-md px-3 text-sm", view === "form" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{localize("表单", "Form")}</button>
                <button type="button" role="tab" aria-selected={view === "yaml"} onClick={() => view === "form" ? toYaml() : undefined} className={cn("h-8 rounded-md px-3 text-sm", view === "yaml" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>YAML</button>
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
                    <ContainerEditor value={sidecar} onChange={setSidecar} />
                  ) : (
                    <>
                      <Section title={localize("1. 运行方式", "1. How it runs")}>
                        <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
                          {kinds.map((item) => (
                            <button key={item.kind} type="button" onClick={() => set({ kind: item.kind })} className={cn("rounded-lg border p-2 text-left", form.kind === item.kind ? "border-primary bg-primary/5" : "hover:bg-muted/50")}>
                              <span className="block text-sm font-medium">{localize(item.zh, item.en)}</span>
                              <span className="block text-[11px] leading-4 text-muted-foreground">{localize(item.hint[0], item.hint[1])}</span>
                            </button>
                          ))}
                        </div>
                        <div className="grid gap-3 sm:grid-cols-2">
                          <Label text={localize("名称", "Name")} hint={localize("小写字母、数字和 -", "lowercase letters, digits and -")}><input className={field} value={form.name} onChange={(event) => set({ name: event.target.value.toLowerCase() })} placeholder="my-app" /></Label>
                          <Label text={localize("命名空间", "Namespace")}>
                            <select className={field} value={form.namespace} onChange={(event) => set({ namespace: event.target.value })}>
                              {sortObjects(namespaces.items).map((item) => <option key={meta(item).name} value={meta(item).name}>{meta(item).name}</option>)}
                              {!namespaces.items.some((item) => meta(item).name === form.namespace) && <option value={form.namespace}>{form.namespace}</option>}
                            </select>
                          </Label>
                        </div>
                        {form.kind === "CronJob" && <Label text={localize("执行计划（cron）", "Schedule (cron)")} hint={localize("例如 0 3 * * * 表示每天凌晨 3 点", "e.g. 0 3 * * * runs daily at 03:00")}><input className={field} value={form.schedule} onChange={(event) => set({ schedule: event.target.value })} /></Label>}
                      </Section>
                      <Section title={localize("2. 镜像与容器", "2. Image and containers")}>
                        {form.containers.map((container, index) => (
                          <div key={index} className="space-y-2 rounded-lg border p-3">
                            <ContainerEditor value={container} onChange={(next) => set({ containers: form.containers.map((item, i) => i === index ? next : item) })} />
                            {form.containers.length > 1 && <Button size="sm" variant="ghost" onClick={() => set({ containers: form.containers.filter((_, i) => i !== index) })}><Trash2 className="h-4 w-4" />{localize("删除这个容器", "Remove container")}</Button>}
                          </div>
                        ))}
                        <Button size="sm" variant="outline" onClick={() => set({ containers: [...form.containers, emptyContainer(`app-${form.containers.length + 1}`)] })}><Plus className="h-4 w-4" />{localize("再加一个容器", "Add a container")}</Button>
                      </Section>
                      {(form.kind === "Deployment" || form.kind === "StatefulSet") && (
                        <Section title={localize("3. 副本数", "3. Replicas")}>
                          <input type="number" min={0} max={1000} className={cn(field, "w-32")} value={form.replicas} onChange={(event) => set({ replicas: Math.max(0, Number(event.target.value) || 0) })} />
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
                          <div className="grid gap-3 sm:grid-cols-2">
                            <Label text={localize("方式", "Type")}>
                              <select className={field} value={form.access.type} onChange={(event) => set({ access: { ...form.access, type: event.target.value as AppForm["access"]["type"] } })}>
                                <option value="none">{localize("不对外提供", "None")}</option>
                                <option value="ClusterIP">{localize("集群内访问", "Inside the cluster")}</option>
                                <option value="NodePort">{localize("节点端口", "Node port")}</option>
                                <option value="Ingress">{localize("域名（Ingress）", "Domain (Ingress)")}</option>
                              </select>
                            </Label>
                            {form.access.type !== "none" && <Label text={localize("服务端口", "Service port")}><input type="number" className={field} value={form.access.port} onChange={(event) => set({ access: { ...form.access, port: Number(event.target.value) || 80 } })} /></Label>}
                            {form.access.type === "NodePort" && <Label text={localize("节点端口（可选）", "Node port (optional)")} hint="30000–32767"><input type="number" className={field} value={form.access.nodePort || ""} onChange={(event) => set({ access: { ...form.access, nodePort: Number(event.target.value) || 0 } })} /></Label>}
                            {form.access.type === "Ingress" && <>
                              <Label text={localize("域名", "Host")}><input className={field} value={form.access.host} onChange={(event) => set({ access: { ...form.access, host: event.target.value.trim().toLowerCase() } })} placeholder="app.example.com" /></Label>
                              <Label text={localize("路径", "Path")}><input className={field} value={form.access.path} onChange={(event) => set({ access: { ...form.access, path: event.target.value } })} /></Label>
                            </>}
                          </div>
                        </Section>
                      )}
                      <Section title={localize("6. 高级", "6. Advanced")}>
                        <div className="grid gap-3 sm:grid-cols-2">
                          {form.kind === "Deployment" && (
                            <Label text={localize("更新方式", "Update strategy")}>
                              <select className={field} value={form.strategy} onChange={(event) => set({ strategy: event.target.value as AppForm["strategy"] })}>
                                <option value="auto">{localize("自动选择", "Automatic")}</option>
                                <option value="RollingUpdate">{localize("滚动更新（不停机）", "Rolling update")}</option>
                                <option value="Recreate">{localize("先停旧的再起新的", "Recreate")}</option>
                              </select>
                            </Label>
                          )}
                          {(form.kind === "Job" || form.kind === "CronJob" || form.kind === "Pod") && (
                            <Label text={localize("失败后", "On failure")}>
                              <select className={field} value={form.restartPolicy} onChange={(event) => set({ restartPolicy: event.target.value as AppForm["restartPolicy"] })}>
                                {form.kind === "Pod" && <option value="Always">{localize("总是重启", "Always restart")}</option>}
                                <option value="OnFailure">{localize("失败时重试", "Retry on failure")}</option>
                                <option value="Never">{localize("不重试", "Never")}</option>
                              </select>
                            </Label>
                          )}
                          <Label text={localize("镜像拉取凭据（可选）", "Image pull secret (optional)")} hint={localize("私有仓库时选择或填写凭据名（在“配置 → 镜像仓库凭据”里管理）", "pick or type credentials for a private registry (managed under Config → Registry credentials)")}>
                            <input className={field} list="k8s-pull-secrets" value={form.imagePullSecret} onChange={(event) => set({ imagePullSecret: event.target.value.trim() })} />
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
                    <pre className="max-h-[62vh] overflow-auto rounded-lg bg-muted/60 p-3 font-mono text-[11px] leading-5">{preview}</pre>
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

function ContainerEditor({ value, onChange }: { value: ContainerForm; onChange: (value: ContainerForm) => void }) {
  const set = (patch: Partial<ContainerForm>) => onChange({ ...value, ...patch });
  const [open, setOpen] = useState(false);
  return (
    <div className="space-y-3">
      <div className="grid gap-3 sm:grid-cols-[10rem_1fr]">
        <Label text={localize("容器名", "Container")}><input className={field} value={value.name} onChange={(event) => set({ name: event.target.value.toLowerCase() })} /></Label>
        <Label text={localize("镜像", "Image")} hint={localize("例如 nginx:1.27；没写仓库地址的从 Docker Hub 拉取（K3s 已配置国内加速）", "e.g. nginx:1.27; images without a registry come from Docker Hub")}>
          <input className={field} value={value.image} onChange={(event) => set({ image: event.target.value })} placeholder="nginx:1.27" />
        </Label>
      </div>
      <Label text={localize("容器端口（多个用逗号分隔）", "Ports (comma separated)")}>
        <input className={field} value={value.ports.join(", ")} onChange={(event) => set({ ports: event.target.value.split(/[ ,，]+/).map(Number).filter((port) => port > 0) })} placeholder="80" />
      </Label>
      <button type="button" className="text-xs text-primary" onClick={() => setOpen(!open)}>{open ? localize("收起更多设置", "Fewer settings") : localize("环境变量、命令、资源限制、健康检查…", "Env, command, limits, health check…")}</button>
      {open && (
        <div className="space-y-3">
          <div className="space-y-1.5">
            <p className="text-sm font-medium">{localize("环境变量", "Environment")}</p>
            {value.env.map((item, index) => (
              <div key={index} className="flex gap-2">
                <input className={field} value={item.name} placeholder="NAME" onChange={(event) => set({ env: value.env.map((e, i) => i === index ? { ...e, name: event.target.value } : e) })} />
                {item.secret
                  ? <span className="flex h-9 w-full items-center rounded-md bg-muted px-2 text-xs">{localize("来自密钥", "from secret")} {item.secret.name}/{item.secret.key}</span>
                  : <input className={field} value={item.value} placeholder="value" onChange={(event) => set({ env: value.env.map((e, i) => i === index ? { ...e, value: event.target.value } : e) })} />}
                <Button size="sm" variant="ghost" aria-label={localize("删除", "Remove")} onClick={() => set({ env: value.env.filter((_, i) => i !== index) })}><Trash2 className="h-4 w-4" /></Button>
              </div>
            ))}
            <Button size="sm" variant="ghost" onClick={() => set({ env: [...value.env, { name: "", value: "" }] })}><Plus className="h-4 w-4" />{localize("添加", "Add")}</Button>
            <p className="text-xs text-muted-foreground">{localize("密码一类的值请放进「配置 → 密钥」，再在 YAML 里用 secretKeyRef 引用，不要明文写在这里。", "Put passwords in a Secret and reference it with secretKeyRef instead of plain values.")}</p>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <Label text={localize("启动命令（可选）", "Command (optional)")}><input className={field} value={value.command} onChange={(event) => set({ command: event.target.value })} /></Label>
            <Label text={localize("参数（可选）", "Args (optional)")}><input className={field} value={value.args} onChange={(event) => set({ args: event.target.value })} /></Label>
          </div>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <Label text={localize("CPU 预留", "CPU request")} hint="0.5 / 500m"><input className={field} value={value.cpuRequest} onChange={(event) => set({ cpuRequest: event.target.value.trim() })} /></Label>
            <Label text={localize("CPU 上限", "CPU limit")}><input className={field} value={value.cpuLimit} onChange={(event) => set({ cpuLimit: event.target.value.trim() })} /></Label>
            <Label text={localize("内存预留", "Memory request")} hint="256Mi / 1Gi"><input className={field} value={value.memoryRequest} onChange={(event) => set({ memoryRequest: event.target.value.trim() })} /></Label>
            <Label text={localize("内存上限", "Memory limit")}><input className={field} value={value.memoryLimit} onChange={(event) => set({ memoryLimit: event.target.value.trim() })} /></Label>
          </div>
          <div className="grid gap-3 sm:grid-cols-3">
            <Label text={localize("健康检查", "Health check")}>
              <select className={field} value={value.probe.type} onChange={(event) => set({ probe: { ...value.probe, type: event.target.value as ContainerForm["probe"]["type"], port: value.ports[0] || value.probe.port } })}>
                <option value="none">{localize("不检查", "None")}</option>
                <option value="http">HTTP</option>
                <option value="tcp">TCP</option>
              </select>
            </Label>
            {value.probe.type !== "none" && <Label text={localize("端口", "Port")}><input type="number" className={field} value={value.probe.port} onChange={(event) => set({ probe: { ...value.probe, port: Number(event.target.value) || 80 } })} /></Label>}
            {value.probe.type === "http" && <Label text={localize("路径", "Path")}><input className={field} value={value.probe.path} onChange={(event) => set({ probe: { ...value.probe, path: event.target.value } })} /></Label>}
          </div>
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
      <div className="grid gap-3 sm:grid-cols-3">
        <Label text={localize("来源", "Source")}>
          <select className={field} value={value.source} onChange={(event) => set({ source: event.target.value as VolumeForm["source"] })}>
            <option value="newClaim">{kind === "StatefulSet" ? localize("每个副本一块新存储", "New storage per replica") : localize("新建存储", "New storage")}</option>
            {kind !== "StatefulSet" && <option value="claim">{localize("已有的存储申请", "Existing claim")}</option>}
            <option value="emptyDir">{localize("临时目录（Pod 删除即清空）", "Temporary (emptyDir)")}</option>
            <option value="configMap">{localize("配置文件（ConfigMap）", "Config (ConfigMap)")}</option>
            <option value="secret">{localize("密钥文件（Secret）", "Secret")}</option>
            <option value="hostPath">{localize("节点目录（仅管理员）", "Node directory (admin)")}</option>
          </select>
        </Label>
        <Label text={localize("挂载到", "Mount path")}><input className={field} value={value.mountPath} onChange={(event) => set({ mountPath: event.target.value })} /></Label>
        <Label text={localize("卷名", "Volume name")}><input className={field} value={value.name} onChange={(event) => set({ name: event.target.value.toLowerCase() })} /></Label>
      </div>
      {value.source === "claim" && (
        <Label text={localize("存储申请", "Claim")}>
          <select className={field} value={value.claimName} onChange={(event) => { const claim = claims.find((item) => item.name === event.target.value); set({ claimName: event.target.value, accessMode: (claim?.accessModes[0] as VolumeForm["accessMode"]) || "ReadWriteOnce" }); }}>
            <option value="">{localize("选择…", "Choose…")}</option>
            {claims.map((claim) => {
              const reason = usable(claim);
              return <option key={claim.name} value={claim.name} disabled={Boolean(reason) && reason.includes(localize("多副本", "single"))}>{claim.name} · {claim.requested} · {claim.accessModes.join("/")}{reason ? ` · ${reason}` : ""}</option>;
            })}
          </select>
        </Label>
      )}
      {value.source === "newClaim" && (
        <div className="grid gap-3 sm:grid-cols-3">
          <Label text={localize("存储类型", "Storage class")}>
            <select className={field} value={value.storageClass} onChange={(event) => set({ storageClass: event.target.value })}>
              <option value="">{localize("默认", "Default")}{classes.find((item) => item.default) ? `（${classes.find((item) => item.default)!.name}）` : ""}</option>
              {classes.map((item) => <option key={item.name} value={item.name}>{item.name}</option>)}
            </select>
          </Label>
          <Label text={localize("大小", "Size")} hint="1Gi / 500Mi"><input className={field} value={value.size} onChange={(event) => set({ size: event.target.value.trim() })} /></Label>
          <Label text={localize("访问模式", "Access mode")}>
            <select className={field} value={value.accessMode} onChange={(event) => set({ accessMode: event.target.value as VolumeForm["accessMode"] })}>
              <option value="ReadWriteOnce">{localize("单节点读写", "Single node")}</option>
              <option value="ReadWriteMany">{localize("多节点读写（需要存储支持）", "Many nodes (if supported)")}</option>
            </select>
          </Label>
        </div>
      )}
      {(value.source === "configMap" || value.source === "secret") && <Label text={localize("名称", "Name")}><input className={field} value={value.ref} onChange={(event) => set({ ref: event.target.value.trim() })} /></Label>}
      {value.source === "hostPath" && <Label text={localize("节点上的目录", "Directory on the node")} hint={localize("挂载节点目录需要管理员逐项确认", "requires administrator confirmation")}><input className={field} value={value.hostPath} onChange={(event) => set({ hostPath: event.target.value.trim() })} placeholder="/data/app" /></Label>}
      {value.source === "newClaim" && kind === "Deployment" && replicas > 1 && value.accessMode !== "ReadWriteMany" && (
        <p className="text-xs text-warning">{multiNode ? localize("多节点集群里，多个副本不能共用单节点存储：请改用有状态负载或多节点存储。", "On several nodes, replicas cannot share single-node storage: use a StatefulSet or shared storage.") : localize("单节点集群：所有副本会在同一节点上共用这块存储。", "Single node: all replicas share this storage on one node.")}</p>
      )}
      <Button size="sm" variant="ghost" onClick={onRemove}><Trash2 className="h-4 w-4" />{localize("移除", "Remove")}</Button>
    </div>
  );
}
