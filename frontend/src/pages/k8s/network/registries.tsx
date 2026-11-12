// Image registries the cluster pulls from.
import { useState } from "react";
import { Plus } from "lucide-react";
import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { invalidateAsyncCache, useV8Query } from "@/hooks/use-v8-query";
import { localize } from "@/i18n";
import { cn } from "@/lib/utils";
import { ChangeReview, type ApplyResult, type Plan } from "@/pages/k8s/k8s-change";
import { useK8sLive } from "@/pages/k8s/k8s-data";
import { meta, sortObjects, type K8sCluster } from "@/pages/k8s/k8s-format";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { field } from "@/pages/k8s/network/shared";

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
