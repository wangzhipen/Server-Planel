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
import "@/i18n/pages/k8s-config";
import { translate } from "@/i18n";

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
      toast(translate("k8sConfig.cannotReveal"), errorMessage(reason, t));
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
    <ChangeReview title={object ? translate("k8sConfig.save", { name }) : translate("k8sConfig.create", { name })}
      description={remove.length ? translate("k8sConfig.theseKeysWillBe", { keys: remove.join(", ") }) : undefined}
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
          <DialogTitle>{object ? translate("k8sConfig.edit", { name }) : secret ? translate("k8sConfig.newSecret") : translate("k8sConfig.newConfigmap")}</DialogTitle>
          <DialogDescription>{secret ? translate("k8sConfig.valuesStayHiddenUntouched") : translate("k8sConfig.workloadsUsingItCan")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="block space-y-1"><span className="font-medium">{translate("k8sConfig.name")}</span><Input className={`w-auto ${field}`} value={name} disabled={Boolean(object)} onChange={(event) => setName(event.target.value.toLowerCase())} /></label>
            {!object && (
              <label className="block space-y-1"><span className="font-medium">{translate("k8sConfig.namespace")}</span>
                <Select className={`w-auto ${field}`} value={namespace} onChange={(event) => setNamespace(event.target.value)}>
                  {[...sortObjects(namespaces.items)].sort((a, b) => Number(SYSTEM_NAMESPACES.has(meta(a).name || "")) - Number(SYSTEM_NAMESPACES.has(meta(b).name || ""))).map((item) => <option key={meta(item).name} value={meta(item).name}>{meta(item).name}{SYSTEM_NAMESPACES.has(meta(item).name || "") ? translate("k8sConfig.system") : ""}</option>)}
                  {!namespaces.items.some((item) => meta(item).name === namespace) && <option value={namespace}>{namespace}</option>}
                </Select>
              </label>
            )}
            {secret && !object && (
              <label className="block space-y-1"><span className="font-medium">{translate("k8sConfig.type")}</span>
                <Select className={`w-auto ${field}`} value={type} onChange={(event) => setType(event.target.value)}>
                  <option value="Opaque">{translate("k8sConfig.opaque")}</option>
                  <option value="kubernetes.io/tls">{translate("k8sConfig.tls")}</option>
                  <option value="kubernetes.io/dockerconfigjson">{translate("k8sConfig.registryCredentials")}</option>
                </Select>
              </label>
            )}
          </div>
          <div className="space-y-2">
            {rows.map((row, index) => (
              <div key={index} className={cn("space-y-1.5 rounded-lg border p-2", row.removed && "opacity-50")}>
                <div className="flex gap-2">
                  <Input className={`w-auto ${cn(field, "font-mono")}`} value={row.key} disabled={!row.isNew} onChange={(event) => update(index, { key: event.target.value })} placeholder="KEY" />
                  {secret && !row.known && !row.isNew && canReveal && <Button size="sm" variant="ghost" onClick={() => reveal(index)} aria-label={translate("k8sConfig.reveal")}><Eye className="h-4 w-4" /></Button>}
                  <Button size="sm" variant="ghost" onClick={() => row.isNew ? setRows(rows.filter((_, i) => i !== index)) : update(index, { removed: !row.removed })} aria-label={row.removed ? translate("k8sConfig.undo") : translate("k8sConfig.delete")}>{row.removed ? <Undo2 className="h-4 w-4" /> : <Trash2 className="h-4 w-4" />}</Button>
                </div>
                {!row.removed && (row.multiline
                  ? <Textarea rows={5} className="font-mono text-xs" value={row.value} placeholder={secret && !row.known && !row.isNew ? translate("k8sConfig.leaveEmptyToKeep") : ""} onChange={(event) => update(index, { value: event.target.value, changed: event.target.value !== row.original || row.isNew })} />
                  : <div className="flex gap-2">
                      <Input className={`w-auto ${cn(field, "font-mono")}`} type={secret && !row.shown ? "password" : "text"} autoComplete="off" value={row.value} placeholder={secret && !row.known && !row.isNew ? translate("k8sConfig.leaveEmptyToKeep") : ""} onChange={(event) => update(index, { value: event.target.value, changed: secret && !row.known ? event.target.value !== "" : event.target.value !== row.original })} />
                      {secret && row.known && <PlainButton type="button" className="shrink-0 text-xs text-primary" onClick={() => update(index, { shown: !row.shown })}>{row.shown ? translate("k8sConfig.hide") : translate("k8sConfig.show")}</PlainButton>}
                      <PlainButton type="button" className="shrink-0 text-xs text-primary" onClick={() => update(index, { multiline: true })}>{translate("k8sConfig.multiline")}</PlainButton>
                    </div>)}
              </div>
            ))}
            <Button size="sm" variant="outline" onClick={() => setRows([...rows, { key: "", value: "", original: "", known: true, changed: true, removed: false, isNew: true, multiline: false }])}><Plus className="h-4 w-4" />{translate("k8sConfig.addKey")}</Button>
          </div>
          {object && (
            <div className="space-y-1 rounded-md bg-muted px-3 py-2 text-xs">
              <p>{users.data?.length ? translate("k8sConfig.usedBy", { list: users.data.map((item) => `${item.kind}/${item.name}`).join(", ") }) : translate("k8sConfig.noWorkloadUsesIt")}</p>
              {users.data?.length ? <label className="flex items-center gap-2"><Checkbox checked={redeploy} onChange={(event) => setRedeploy(event.target.checked)} />{translate("k8sConfig.restartThemAfterSaving")}</label> : null}
            </div>
          )}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{translate("k8sConfig.cancel")}</Button>
          <Button disabled={invalid || (Boolean(object) && nothing)} onClick={() => setReview(true)}>{translate("k8sConfig.preview")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
