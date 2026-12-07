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
import "@/i18n/pages/k8s-projects";
import { translate } from "@/i18n";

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
        <p className="text-sm text-muted-foreground">{translate("k8sProjects.aProjectIsA")}</p>
        {admin && <Button size="sm" className="ml-auto" onClick={() => setEditing("new")}><Plus className="h-4 w-4" />{translate("k8sProjects.newProject")}</Button>}
      </div>
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
        {(projects.data || []).map((project) => (
          <Card key={project.name}><CardContent className="space-y-3 pt-5">
            <div className="flex items-center gap-2">
              <FolderKanban className="h-4 w-4 text-muted-foreground" />
              <p className="min-w-0 truncate font-medium">{project.name}</p>
              {project.system && <Badge variant="secondary">{translate("k8sProjects.system")}</Badge>}
              {project.phase !== "Active" && <Badge variant="warning">{project.phase}</Badge>}
              {admin && !project.system && (
                <div className="ml-auto flex gap-1">
                  <Button size="sm" variant="ghost" aria-label={translate("k8sProjects.settings")} onClick={() => setEditing(project)}><Settings2 className="h-4 w-4" /></Button>
                  {project.name !== "default" && <Button size="sm" variant="ghost" aria-label={translate("k8sProjects.delete")} onClick={() => setDeleting(project)}><Trash2 className="h-4 w-4" /></Button>}
                </div>
              )}
            </div>
            {Object.keys(project.hard).length ? (
              <div className="space-y-2">
                <Usage label="CPU" used={project.used["limits.cpu"]} hard={project.hard["limits.cpu"]} kind="cpu" />
                <Usage label={translate("k8sProjects.memory")} used={project.used["limits.memory"]} hard={project.hard["limits.memory"]} kind="bytes" />
                <Usage label="Pod" used={project.used.pods} hard={project.hard.pods} kind="count" />
                <Usage label={translate("k8sProjects.storage")} used={project.used["requests.storage"]} hard={project.hard["requests.storage"]} kind="bytes" />
              </div>
            ) : <p className="text-xs text-muted-foreground">{translate("k8sProjects.noQuota")}</p>}
            <p className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground">
              <Users className="h-3.5 w-3.5" />
              {project.members.length ? project.members.map((member) => `${member.username}（${member.role === "operator" ? translate("k8sProjects.operator") : translate("k8sProjects.viewer")}${member.secrets ? translate("k8sProjects.secrets") : ""}）`).join(listSep()) : translate("k8sProjects.noMembersAdministratorsManage")}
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
    <ChangeReview title={project ? translate("k8sProjects.saveProject", { name }) : translate("k8sProjects.createProject", { name })}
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
          <DialogTitle>{project ? translate("k8sProjects.projectSettings") : translate("k8sProjects.newProject")}</DialogTitle>
          <DialogDescription>{translate("k8sProjects.emptyMeansUnlimitedDefaults")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          <label className="block space-y-1"><span className="font-medium">{translate("k8sProjects.name")}</span><Input className={`w-auto ${field}`} value={name} disabled={Boolean(project)} onChange={(event) => setName(event.target.value.toLowerCase())} placeholder="dev" /></label>
          <section className="space-y-2">
            <p className="font-medium">{translate("k8sProjects.quotaWholeProject")}</p>
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              {input(quota.cpu, (cpu) => setQuota({ ...quota, cpu }), translate("k8sProjects.cpuEG4"))}
              {input(quota.memory, (memory) => setQuota({ ...quota, memory }), translate("k8sProjects.memoryEG8gi"))}
              {input(quota.pods, (pods) => setQuota({ ...quota, pods }), translate("k8sProjects.podsEG50"))}
              {input(quota.storage, (storage) => setQuota({ ...quota, storage }), translate("k8sProjects.storageEG100gi"))}
            </div>
          </section>
          <section className="space-y-2">
            <p className="font-medium">{translate("k8sProjects.containerDefaults")}</p>
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              {input(defaults.cpuRequest, (cpuRequest) => setDefaults({ ...defaults, cpuRequest }), translate("k8sProjects.cpuRequest100m"))}
              {input(defaults.memoryRequest, (memoryRequest) => setDefaults({ ...defaults, memoryRequest }), translate("k8sProjects.memoryRequest128mi"))}
              {input(defaults.cpuLimit, (cpuLimit) => setDefaults({ ...defaults, cpuLimit }), translate("k8sProjects.cpuLimit1"))}
              {input(defaults.memoryLimit, (memoryLimit) => setDefaults({ ...defaults, memoryLimit }), translate("k8sProjects.memoryLimit512mi"))}
            </div>
          </section>
          <section className="space-y-2">
            <p className="font-medium">{translate("k8sProjects.members")}</p>
            {members.map((member, index) => (
              <div key={member.username} className="flex items-center gap-2">
                <span className="min-w-0 flex-1 truncate">{member.username}</span>
                <Select className={`w-auto ${cn(field, "w-36")}`} value={member.role} onChange={(event) => setMembers(members.map((item, i) => i === index ? { ...item, role: event.target.value as Member["role"], secrets: event.target.value === "operator" && item.secrets } : item))}>
                  <option value="operator">{translate("k8sProjects.operator2")}</option>
                  <option value="viewer">{translate("k8sProjects.viewer2")}</option>
                </Select>
                {member.role === "operator" && (
                  <label className="flex shrink-0 items-center gap-1 text-xs" title={translate("k8sProjects.mayRevealThisProject")}>
                    <Checkbox checked={Boolean(member.secrets)} onChange={(event) => setMembers(members.map((item, i) => i === index ? { ...item, secrets: event.target.checked } : item))} />
                    {translate("k8sProjects.secrets2")}
                  </label>
                )}
                <Button size="sm" variant="ghost" onClick={() => setMembers(members.filter((_, i) => i !== index))} aria-label={translate("k8sProjects.remove")}><Trash2 className="h-4 w-4" /></Button>
              </div>
            ))}
            {candidates.length > 0 && (
              <Select className={`w-auto ${field}`} value="" onChange={(event) => event.target.value && setMembers([...members, { username: event.target.value, role: "operator" }])}>
                <option value="">{translate("k8sProjects.addAPanelUser")}</option>
                {candidates.map((user) => <option key={user.id} value={user.username}>{user.username}{user.displayName ? ` · ${user.displayName}` : ""}（{user.role === "readonly" ? translate("k8sProjects.readOnly") : translate("k8sProjects.member")}）</option>)}
              </Select>
            )}
            <p className="text-xs text-muted-foreground">{translate("k8sProjects.readOnlyPanelUsers")}</p>
          </section>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("k8sProjects.cancel")}</Button>
          <Button disabled={!/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(name)} onClick={() => setReview(true)}>{translate("k8sProjects.preview")}</Button>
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
      toast(translate("k8sProjects.projectIsBeingDeleted"));
      onDeleted();
      onClose();
    } catch (reason) {
      toast(translate("k8sProjects.deleteFailed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle className="text-destructive">{translate("k8sProjects.deleteProject", { name: project.name })}</DialogTitle>
          <DialogDescription>{translate("k8sProjects.everyWorkloadConfigSecret")}</DialogDescription>
        </DialogHeader>
        <DialogBody>
          <label className="block space-y-1 text-sm"><span>{translate("k8sProjects.typeTheProjectName")}</span><Input className={`w-auto ${field}`} value={confirmName} onChange={(event) => setConfirmName(event.target.value)} /></label>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>{translate("k8sProjects.cancel")}</Button>
          <Button className="bg-destructive text-destructive-foreground" disabled={confirmName !== project.name || busy} onClick={remove}>{translate("k8sProjects.delete")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
