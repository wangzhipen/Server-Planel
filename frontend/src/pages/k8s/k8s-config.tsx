import { useState } from "react";
import { Eye, Plus, Trash2, Undo2 } from "lucide-react";

import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { ChangeReview, type ApplyResult, type Plan } from "./k8s-change";
import { meta, sortObjects, type K8sCluster, type K8sObject } from "./k8s-format";
import { useK8sLive, useSession } from "./k8s-data";
import { SYSTEM_NAMESPACES } from "./k8s-unlock";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type Row = { key: string; value: string; original: string; known: boolean; changed: boolean; removed: boolean; isNew: boolean; multiline: boolean; shown?: boolean };

/**
 * Key-value editor for a ConfigMap or Secret (new or existing). Secret
 * values never come to the browser unless an administrator reveals one;
 * keys left untouched keep their stored value.
 */
export function ConfigEditor({ cluster, kind, object, namespace: initialNamespace, admin, onClose }: {
  cluster: K8sCluster; kind: "ConfigMap" | "Secret"; object?: K8sObject; namespace: string; admin: boolean; onClose: () => void;
}) {
  const { t } = useI18n();
  // A new one asks where it goes (the list's filter only suggests it).
  const [namespace, setNamespace] = useState(initialNamespace);
  const namespaces = useK8sLive(cluster.id, "namespaces", "", !object);
  const { toast } = useToast();
  const secret = kind === "Secret";
  const [name, setName] = useState(meta(object || {}).name || "");
  const [type, setType] = useState(object?.type || "Opaque");
  const [rows, setRows] = useState<Row[]>(() => Object.entries({ ...(object?.data || {}), ...(object?.binaryData || {}) }).map(([key, value]) => {
    const text = secret ? "" : String(value);
    return { key, value: text, original: text, known: !secret, changed: false, removed: false, isNew: false, multiline: text.includes("\n") };
  }));
  const [redeploy, setRedeploy] = useState(false);
  // Operators may reveal values when their project grants it.
  const session = useSession();
  const username = String(session.data?.user?.username || "");
  const grants = useV8Query(`k8s-projects:${cluster.id}`, async (signal) => ((await v8Api.listK8sProjects(cluster.id, { signal })).projects || []) as Array<{ name: string; members: Array<{ username: string; secrets?: boolean }> }>, [cluster.id], { enabled: secret && !admin && Boolean(object) && session.data?.user?.role === "member", staleWhileRevalidate: true });
  const canReveal = admin || Boolean(grants.data?.find((project) => project.name === namespace)?.members.some((member) => member.username === username && member.secrets));
  const [review, setReview] = useState(false);
  const users = useV8Query(`k8s-config-users:${cluster.id}:${kind}:${namespace}:${name}`, async (signal) => ((await v8Api.getK8sConfigUsers(cluster.id, { signal, query: { kind, namespace, name } })).users || []) as Array<{ kind: string; name: string; how: string }>, [cluster.id, kind, namespace, name], { enabled: Boolean(object && name) });
  const update = (index: number, patch: Partial<Row>) => setRows((current) => current.map((row, i) => i === index ? { ...row, ...patch } : row));
  const reveal = async (index: number) => {
    try {
      const response = await v8Api.revealK8sSecret(cluster.id, { namespace, name, key: rows[index].key });
      if (!response.success) throw new Error(response.message || "failed");
      update(index, { value: response.value || "", original: response.value || "", known: true, shown: true, multiline: (response.value || "").includes("\n") });
    } catch (reason) {
      toast(localize("无法显示", "Cannot reveal"), errorMessage(reason, t));
    }
  };
  const set: Record<string, string> = {};
  for (const row of rows) if (!row.removed && row.key && (row.isNew || row.changed)) set[row.key] = row.value;
  const remove = rows.filter((row) => row.removed && !row.isNew).map((row) => row.key);
  const keys = rows.filter((row) => !row.removed).map((row) => row.key);
  const invalid = !/^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/.test(name) || keys.some((key) => !/^[-._a-zA-Z0-9]+$/.test(key)) || new Set(keys).size !== keys.length;
  const nothing = Object.keys(set).length === 0 && remove.length === 0;
  const payload = { kind, namespace, name, type: secret && !object ? type : "", set, remove, redeploy };
  if (review) return (
    <ChangeReview title={object ? localize("保存 {name}", "Save {name}", { name }) : localize("创建 {name}", "Create {name}", { name })}
      description={remove.length ? localize("将删除这些键：{keys}", "These keys will be deleted: {keys}", { keys: remove.join(", ") }) : undefined}
      preview={async (): Promise<Plan> => {
        const response = await v8Api.planK8sConfig(cluster.id, payload);
        if (!response.success || !response.plan) throw new Error(response.message || "preview failed");
        return response.plan as Plan;
      }}
      apply={async (options): Promise<ApplyResult[]> => {
        const response = await v8Api.applyK8sConfig(cluster.id, { ...payload, ...options });
        if (!response.success) throw new Error(response.message || "apply failed");
        return (response.results || []) as ApplyResult[];
      }}
      onClose={() => setReview(false)} onApplied={() => window.setTimeout(onClose, 1200)} />
  );
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-3xl [&>*]:min-w-0">
        <DialogHeader>
          <DialogTitle>{object ? localize("编辑 {name}", "Edit {name}", { name }) : secret ? localize("新建密钥", "New secret") : localize("新建配置", "New ConfigMap")}</DialogTitle>
          <DialogDescription>{secret ? localize("密钥的值默认隐藏。没有改动的键保持原值；管理员和项目允许的运维成员可以逐个显示原值（会记入审计）。", "Values stay hidden; untouched keys keep their value. Administrators, and operators the project allows, can reveal one at a time (audited).") : localize("修改后可以让使用它的负载重新部署，以读取新值。", "Workloads using it can be redeployed to read the new values.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="block space-y-1"><span className="font-medium">{localize("名称", "Name")}</span><Input className={`w-auto ${field}`} value={name} disabled={Boolean(object)} onChange={(event) => setName(event.target.value.toLowerCase())} /></label>
            {!object && (
              <label className="block space-y-1"><span className="font-medium">{localize("命名空间", "Namespace")}</span>
                <Select className={`w-auto ${field}`} value={namespace} onChange={(event) => setNamespace(event.target.value)}>
                  {[...sortObjects(namespaces.items)].sort((a, b) => Number(SYSTEM_NAMESPACES.has(meta(a).name || "")) - Number(SYSTEM_NAMESPACES.has(meta(b).name || ""))).map((item) => <option key={meta(item).name} value={meta(item).name}>{meta(item).name}{SYSTEM_NAMESPACES.has(meta(item).name || "") ? localize("（系统）", " (system)") : ""}</option>)}
                  {!namespaces.items.some((item) => meta(item).name === namespace) && <option value={namespace}>{namespace}</option>}
                </Select>
              </label>
            )}
            {secret && !object && (
              <label className="block space-y-1"><span className="font-medium">{localize("类型", "Type")}</span>
                <Select className={`w-auto ${field}`} value={type} onChange={(event) => setType(event.target.value)}>
                  <option value="Opaque">{localize("普通（Opaque）", "Opaque")}</option>
                  <option value="kubernetes.io/tls">{localize("证书（TLS）", "TLS")}</option>
                  <option value="kubernetes.io/dockerconfigjson">{localize("镜像仓库凭据", "Registry credentials")}</option>
                </Select>
              </label>
            )}
          </div>
          <div className="space-y-2">
            {rows.map((row, index) => (
              <div key={index} className={cn("space-y-1.5 rounded-lg border p-2", row.removed && "opacity-50")}>
                <div className="flex gap-2">
                  <Input className={`w-auto ${cn(field, "font-mono")}`} value={row.key} disabled={!row.isNew} onChange={(event) => update(index, { key: event.target.value })} placeholder="KEY" />
                  {secret && !row.known && !row.isNew && canReveal && <Button size="sm" variant="ghost" onClick={() => reveal(index)} aria-label={localize("显示原值", "Reveal")}><Eye className="h-4 w-4" /></Button>}
                  <Button size="sm" variant="ghost" onClick={() => row.isNew ? setRows(rows.filter((_, i) => i !== index)) : update(index, { removed: !row.removed })} aria-label={row.removed ? localize("撤销删除", "Undo") : localize("删除", "Delete")}>{row.removed ? <Undo2 className="h-4 w-4" /> : <Trash2 className="h-4 w-4" />}</Button>
                </div>
                {!row.removed && (row.multiline
                  ? <Textarea rows={5} className="font-mono text-xs" value={row.value} placeholder={secret && !row.known && !row.isNew ? localize("不改动则保持原值", "leave empty to keep the stored value") : ""} onChange={(event) => update(index, { value: event.target.value, changed: event.target.value !== row.original || row.isNew })} />
                  : <div className="flex gap-2">
                      <Input className={`w-auto ${cn(field, "font-mono")}`} type={secret && !row.shown ? "password" : "text"} autoComplete="off" value={row.value} placeholder={secret && !row.known && !row.isNew ? localize("不改动则保持原值", "leave empty to keep the stored value") : ""} onChange={(event) => update(index, { value: event.target.value, changed: secret && !row.known ? event.target.value !== "" : event.target.value !== row.original })} />
                      {secret && row.known && <PlainButton type="button" className="shrink-0 text-xs text-primary" onClick={() => update(index, { shown: !row.shown })}>{row.shown ? localize("隐藏", "Hide") : localize("显示", "Show")}</PlainButton>}
                      <PlainButton type="button" className="shrink-0 text-xs text-primary" onClick={() => update(index, { multiline: true })}>{localize("多行", "Multiline")}</PlainButton>
                    </div>)}
              </div>
            ))}
            <Button size="sm" variant="outline" onClick={() => setRows([...rows, { key: "", value: "", original: "", known: true, changed: true, removed: false, isNew: true, multiline: false }])}><Plus className="h-4 w-4" />{localize("添加键", "Add key")}</Button>
          </div>
          {object && (
            <div className="space-y-1 rounded-md bg-muted px-3 py-2 text-xs">
              <p>{users.data?.length ? localize("使用它的负载：{list}", "Used by: {list}", { list: users.data.map((item) => `${item.kind}/${item.name}`).join(", ") }) : localize("没有负载在使用它", "No workload uses it")}</p>
              {users.data?.length ? <label className="flex items-center gap-2"><Checkbox checked={redeploy} onChange={(event) => setRedeploy(event.target.checked)} />{localize("保存后让这些负载滚动重启，读取新值", "Restart them after saving to read the new values")}</label> : null}
            </div>
          )}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{localize("取消", "Cancel")}</Button>
          <Button disabled={invalid || (Boolean(object) && nothing)} onClick={() => setReview(true)}>{localize("预览变更", "Preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
