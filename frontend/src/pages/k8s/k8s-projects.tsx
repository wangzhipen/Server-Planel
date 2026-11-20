import { useState } from "react";
import { FolderKanban, Plus, Settings2, Trash2, Users } from "lucide-react";

import { userAdminApi } from "@/api/account";
import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { invalidateAsyncCache, useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { ChangeReview, type ApplyResult, type Plan } from "./k8s-change";
import { useSession } from "./k8s-data";
import { bytes, cores, formatBytes, formatCores, type K8sCluster } from "./k8s-format";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";

type Quota = { cpu: string; memory: string; pods: string; storage: string };
type Defaults = { cpuRequest: string; memoryRequest: string; cpuLimit: string; memoryLimit: string };
type Member = { username: string; role: "operator" | "viewer"; secrets?: boolean };
type Project = { name: string; phase: string; system: boolean; quota: Quota; used: Record<string, string>; hard: Record<string, string>; defaults: Defaults; members: Member[]; created: string };

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

function Usage({ label, used, hard, kind }: { label: string; used?: string; hard?: string; kind: "cpu" | "bytes" | "count" }) {
  if (!hard) return null;
  const parse = (value?: string) => kind === "cpu" ? cores(value) : kind === "bytes" ? bytes(value) : Number(value || 0);
  const format = (value: number) => kind === "cpu" ? formatCores(value) : kind === "bytes" ? formatBytes(value) : String(value);
  const u = parse(used), h = parse(hard);
  const percent = h ? Math.min(100, Math.round((u / h) * 100)) : 0;
  return (
    <div className="space-y-0.5 text-xs">
      <div className="flex justify-between"><span className="text-muted-foreground">{label}</span><span className="tabular-nums">{format(u)} / {format(h)}</span></div>
      <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className={cn("h-full rounded-full", percent >= 90 ? "bg-destructive" : percent >= 75 ? "bg-warning" : "bg-primary")} style={{ width: `${percent}%` }} /></div>
    </div>
  );
}

/** Projects: namespaces with quotas, default limits and members. */
export function K8sProjects({ cluster }: { cluster: K8sCluster }) {
  const session = useSession();
  const admin = session.data?.user?.role === "admin";
  const key = `k8s-projects:${cluster.id}`;
  const projects = useV8Query(key, async (signal) => ((await v8Api.listK8sProjects(cluster.id, { signal })).projects || []) as Project[], [cluster.id], { staleWhileRevalidate: true, timeoutMs: 30_000 });
  const [editing, setEditing] = useState<Project | "new" | null>(null);
  const [deleting, setDeleting] = useState<Project | null>(null);
  const refresh = () => { invalidateAsyncCache(key); projects.reload(); };
  if (projects.error && !projects.data) return <ErrorNotice error={projects.error} onRetry={refresh} />;
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <p className="text-sm text-muted-foreground">{localize("项目就是命名空间。可以设置资源上限、容器默认限制和成员；成员权限由集群执行（运维成员可修改项目里的负载和配置，查看成员只读）。", "A project is a namespace with quotas, default limits and members; the cluster enforces membership (operators change workloads and config, viewers read).")}</p>
        {admin && <Button size="sm" className="ml-auto" onClick={() => setEditing("new")}><Plus className="h-4 w-4" />{localize("新建项目", "New project")}</Button>}
      </div>
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
        {(projects.data || []).map((project) => (
          <Card key={project.name}><CardContent className="space-y-3 pt-5">
            <div className="flex items-center gap-2">
              <FolderKanban className="h-4 w-4 text-muted-foreground" />
              <p className="min-w-0 truncate font-medium">{project.name}</p>
              {project.system && <Badge variant="secondary">{localize("系统", "system")}</Badge>}
              {project.phase !== "Active" && <Badge variant="warning">{project.phase}</Badge>}
              {admin && !project.system && (
                <div className="ml-auto flex gap-1">
                  <Button size="sm" variant="ghost" aria-label={localize("设置", "Settings")} onClick={() => setEditing(project)}><Settings2 className="h-4 w-4" /></Button>
                  {project.name !== "default" && <Button size="sm" variant="ghost" aria-label={localize("删除", "Delete")} onClick={() => setDeleting(project)}><Trash2 className="h-4 w-4" /></Button>}
                </div>
              )}
            </div>
            {Object.keys(project.hard).length ? (
              <div className="space-y-2">
                <Usage label="CPU" used={project.used["limits.cpu"]} hard={project.hard["limits.cpu"]} kind="cpu" />
                <Usage label={localize("内存", "Memory")} used={project.used["limits.memory"]} hard={project.hard["limits.memory"]} kind="bytes" />
                <Usage label="Pod" used={project.used.pods} hard={project.hard.pods} kind="count" />
                <Usage label={localize("存储", "Storage")} used={project.used["requests.storage"]} hard={project.hard["requests.storage"]} kind="bytes" />
              </div>
            ) : <p className="text-xs text-muted-foreground">{localize("没有资源上限", "No quota")}</p>}
            <p className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground">
              <Users className="h-3.5 w-3.5" />
              {project.members.length ? project.members.map((member) => `${member.username}（${member.role === "operator" ? localize("运维", "operator") : localize("查看", "viewer")}${member.secrets ? localize("·可看密钥", " · secrets") : ""}）`).join(listSep()) : localize("没有单独授权的成员（管理员可以管理所有项目）", "No members (administrators manage every project)")}
            </p>
          </CardContent></Card>
        ))}
      </div>
      {editing && <ProjectDialog cluster={cluster} project={editing === "new" ? undefined : editing} onClose={() => setEditing(null)} onSaved={refresh} />}
      {deleting && <DeleteProject cluster={cluster} project={deleting} onClose={() => setDeleting(null)} onDeleted={refresh} />}
    </div>
  );
}

function ProjectDialog({ cluster, project, onClose, onSaved }: { cluster: K8sCluster; project?: Project; onClose: () => void; onSaved: () => void }) {
  const [name, setName] = useState(project?.name || "");
  const [quota, setQuota] = useState<Quota>(project?.quota || { cpu: "", memory: "", pods: "", storage: "" });
  const [defaults, setDefaults] = useState<Defaults>(project?.defaults || { cpuRequest: "", memoryRequest: "", cpuLimit: "", memoryLimit: "" });
  const [members, setMembers] = useState<Member[]>(project?.members || []);
  const [review, setReview] = useState(false);
  const users = useV8Query("users-list", async (signal) => (await userAdminApi.list({ signal })).users || [], []);
  const candidates = (users.data || []).filter((user) => user.role !== "admin" && !members.some((member) => member.username === user.username));
  const payload = { name, quota, defaults, members };
  if (review) return (
    <ChangeReview title={project ? localize("保存项目 {name}", "Save project {name}", { name }) : localize("创建项目 {name}", "Create project {name}", { name })}
      preview={async (): Promise<Plan> => {
        const response = await v8Api.planK8sProject(cluster.id, payload);
        if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
        return response.plan as Plan;
      }}
      apply={async (options): Promise<ApplyResult[]> => {
        const response = await v8Api.applyK8sProject(cluster.id, { ...payload, ...options });
        if (!response.success) throw new Error(response.message || "apply failed");
        return (response.results || []) as ApplyResult[];
      }}
      onClose={() => setReview(false)} onApplied={() => { onSaved(); window.setTimeout(onClose, 1200); }} />
  );
  const input = (value: string, onChange: (value: string) => void, placeholder: string) => <Input className={`w-auto ${field}`} value={value} placeholder={placeholder} onChange={(event) => onChange(event.target.value.trim())} />;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-2xl [&>*]:min-w-0">
        <DialogHeader>
          <DialogTitle>{project ? localize("项目设置", "Project settings") : localize("新建项目", "New project")}</DialogTitle>
          <DialogDescription>{localize("留空表示不限制。容器没写资源限制时使用默认值，这样配额才能统计；只填上限时，预留默认取上限的 1/10。", "Empty means unlimited. Defaults apply to containers without their own limits, so the quota can count them; with only a limit, the request defaults to a tenth of it.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          <label className="block space-y-1"><span className="font-medium">{localize("名称", "Name")}</span><Input className={`w-auto ${field}`} value={name} disabled={Boolean(project)} onChange={(event) => setName(event.target.value.toLowerCase())} placeholder="dev" /></label>
          <section className="space-y-2">
            <p className="font-medium">{localize("资源上限（整个项目）", "Quota (whole project)")}</p>
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              {input(quota.cpu, (cpu) => setQuota({ ...quota, cpu }), localize("CPU 如 4", "CPU e.g. 4"))}
              {input(quota.memory, (memory) => setQuota({ ...quota, memory }), localize("内存 如 8Gi", "Memory e.g. 8Gi"))}
              {input(quota.pods, (pods) => setQuota({ ...quota, pods }), localize("Pod 数 如 50", "Pods e.g. 50"))}
              {input(quota.storage, (storage) => setQuota({ ...quota, storage }), localize("存储 如 100Gi", "Storage e.g. 100Gi"))}
            </div>
          </section>
          <section className="space-y-2">
            <p className="font-medium">{localize("容器默认（没写时使用）", "Container defaults")}</p>
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              {input(defaults.cpuRequest, (cpuRequest) => setDefaults({ ...defaults, cpuRequest }), localize("CPU 预留 100m", "CPU request 100m"))}
              {input(defaults.memoryRequest, (memoryRequest) => setDefaults({ ...defaults, memoryRequest }), localize("内存预留 128Mi", "Memory request 128Mi"))}
              {input(defaults.cpuLimit, (cpuLimit) => setDefaults({ ...defaults, cpuLimit }), localize("CPU 上限 1", "CPU limit 1"))}
              {input(defaults.memoryLimit, (memoryLimit) => setDefaults({ ...defaults, memoryLimit }), localize("内存上限 512Mi", "Memory limit 512Mi"))}
            </div>
          </section>
          <section className="space-y-2">
            <p className="font-medium">{localize("成员", "Members")}</p>
            {members.map((member, index) => (
              <div key={member.username} className="flex items-center gap-2">
                <span className="min-w-0 flex-1 truncate">{member.username}</span>
                <Select className={`w-auto ${cn(field, "w-36")}`} value={member.role} onChange={(event) => setMembers(members.map((item, i) => i === index ? { ...item, role: event.target.value as Member["role"], secrets: event.target.value === "operator" && item.secrets } : item))}>
                  <option value="operator">{localize("运维（可修改）", "Operator")}</option>
                  <option value="viewer">{localize("查看（只读）", "Viewer")}</option>
                </Select>
                {member.role === "operator" && (
                  <label className="flex shrink-0 items-center gap-1 text-xs" title={localize("可以逐个显示本项目密钥的原值（记入审计）", "May reveal this project's secret values one at a time (audited)")}>
                    <Checkbox checked={Boolean(member.secrets)} onChange={(event) => setMembers(members.map((item, i) => i === index ? { ...item, secrets: event.target.checked } : item))} />
                    {localize("可看密钥", "Secrets")}
                  </label>
                )}
                <Button size="sm" variant="ghost" onClick={() => setMembers(members.filter((_, i) => i !== index))} aria-label={localize("移除", "Remove")}><Trash2 className="h-4 w-4" /></Button>
              </div>
            ))}
            {candidates.length > 0 && (
              <Select className={`w-auto ${field}`} value="" onChange={(event) => event.target.value && setMembers([...members, { username: event.target.value, role: "operator" }])}>
                <option value="">{localize("添加面板用户…", "Add a panel user…")}</option>
                {candidates.map((user) => <option key={user.id} value={user.username}>{user.username}{user.displayName ? ` · ${user.displayName}` : ""}（{user.role === "readonly" ? localize("只读用户", "read-only") : localize("运维成员", "member")}）</option>)}
              </Select>
            )}
            <p className="text-xs text-muted-foreground">{localize("面板的只读用户即使设为运维，集群里也只能查看（面板策略层先拦下修改）。", "Read-only panel users stay read-only here even as operators (the panel policy blocks changes first).")}</p>
          </section>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={!/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(name)} onClick={() => setReview(true)}>{localize("预览变更", "Preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function DeleteProject({ cluster, project, onClose, onDeleted }: { cluster: K8sCluster; project: Project; onClose: () => void; onDeleted: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirmName, setConfirmName] = useState("");
  const [busy, setBusy] = useState(false);
  const remove = async () => {
    setBusy(true);
    try {
      const response = await v8Api.deleteK8sProject(cluster.id, { name: project.name, confirmName });
      if (!response.success) throw new Error((response as { message?: string }).message || "failed");
      toast(localize("项目正在删除", "Project is being deleted"));
      onDeleted();
      onClose();
    } catch (reason) {
      toast(localize("删除失败", "Delete failed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle className="text-destructive">{localize("删除项目 {name}", "Delete project {name}", { name: project.name })}</DialogTitle>
          <DialogDescription>{localize("项目里的所有负载、配置、密钥和存储申请都会被删除；回收策略为 Delete 的存储数据也会一起删除，无法恢复。", "Every workload, config, secret and claim in it is deleted; volumes reclaimed with Delete lose their data. This cannot be undone.")}</DialogDescription>
        </DialogHeader>
        <DialogBody>
          <label className="block space-y-1 text-sm"><span>{localize("输入项目名确认", "Type the project name to confirm")}</span><Input className={`w-auto ${field}`} value={confirmName} onChange={(event) => setConfirmName(event.target.value)} /></label>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>{localize("取消", "Cancel")}</Button>
          <Button className="bg-destructive text-destructive-foreground" disabled={confirmName !== project.name || busy} onClick={remove}>{localize("删除", "Delete")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
