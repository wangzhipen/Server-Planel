import { useState } from "react";

import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { YamlEdit } from "./k8s-actions";
import { type K8sCluster } from "./k8s-format";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/k8s-import";
import { translate } from "@/i18n";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

type Note = { zh: string; en: string };
type App = { id: string; name: string; problems: Note[] };
type Converted = { app: string; name: string; namespace: string; yaml?: string; problems: Note[]; notes: Note[] };

/** Deploys a software-market Docker app to the cluster: convert, review the YAML, apply. */
export function ImportApp({ cluster, initial, onClose }: { cluster: K8sCluster; initial?: string; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const apps = useV8Query("k8s-convertible-apps", async (signal) => ((await v8Api.listK8sConvertibleApps({ signal })).apps || []) as App[], [], { staleWhileRevalidate: true });
  const [picked, setPicked] = useState(initial || "");
  const [namespace, setNamespace] = useState(initial || "");
  const [mirror, setMirror] = useState(true);
  const [result, setResult] = useState<Converted | null>(null);
  const [editing, setEditing] = useState(false);
  const [busy, setBusy] = useState(false);
  const app = apps.data?.find((item) => item.id === picked);
  const convert = async () => {
    setBusy(true);
    try {
      const response = await v8Api.convertK8sApp({ app: picked, namespace, mirror });
      if (!response.success || !response.result) throw new Error(response.message || "failed");
      setResult(response.result as Converted);
    } catch (reason) {
      toast(translate("k8sImport.conversionFailed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  if (editing && result?.yaml) return <YamlEdit cluster={cluster} initial={result.yaml} title={translate("k8sImport.deployToK8s", { name: result.name })} onClose={onClose} />;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-2xl [&>*]:min-w-0">
        <DialogHeader>
          <DialogTitle>{translate("k8sImport.deployFromTheSoftware")}</DialogTitle>
          <DialogDescription>{translate("k8sImport.convertsADockerApp")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          {apps.error && !apps.data ? <ErrorNotice error={apps.error} onRetry={apps.reload} /> : result ? (
            <div className="space-y-2">
              {result.problems.length > 0
                ? <div className="space-y-1 rounded-md bg-destructive/10 px-3 py-2 text-destructive">{result.problems.map((item, index) => <p key={index}>{localize(item.zh, item.en)}</p>)}</div>
                : <p>{translate("k8sImport.goesToTheNamespace", { name: result.name, ns: result.namespace })}</p>}
              {result.notes.map((item, index) => <p key={index} className="text-muted-foreground">· {localize(item.zh, item.en)}</p>)}
              {result.yaml && <p className="text-xs text-warning">{translate("k8sImport.theYamlContainsGenerated")}</p>}
            </div>
          ) : (<>
            <div className="grid max-h-72 gap-1.5 overflow-auto sm:grid-cols-3">
              {(apps.data || []).map((item) => (
                <PlainButton key={item.id} type="button" disabled={item.problems.length > 0} onClick={() => { setPicked(item.id); setNamespace(item.id); }}
                  title={item.problems.map((problem) => localize(problem.zh, problem.en)).join("\n") || undefined}
                  className={cn("rounded-md border px-2.5 py-2 text-left", picked === item.id ? "border-primary bg-primary/5" : "hover:bg-muted/50", item.problems.length > 0 && "cursor-not-allowed opacity-50")}>
                  <p className="truncate font-medium">{item.name}</p>
                  {item.problems.length > 0 && <p className="truncate text-xs text-muted-foreground">{translate("k8sImport.notConvertible")}</p>}
                </PlainButton>
              ))}
            </div>
            {app?.problems.length ? <div className="rounded-md bg-destructive/10 px-3 py-2 text-destructive">{app.problems.map((item, index) => <p key={index}>{localize(item.zh, item.en)}</p>)}</div> : null}
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="block space-y-1"><span className="font-medium">{translate("k8sImport.namespace")}</span><Input className={`w-auto ${field}`} value={namespace} onChange={(event) => setNamespace(event.target.value.trim().toLowerCase())} /></label>
              <label className="flex items-end gap-2 pb-2"><Checkbox checked={mirror} onChange={(event) => setMirror(event.target.checked)} />{translate("k8sImport.pullImagesThroughA")}</label>
            </div>
          </>)}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={result ? () => setResult(null) : onClose}>{result ? translate("k8sImport.back") : translate("k8sImport.cancel")}</Button>
          {result ? <Button disabled={result.problems.length > 0 || !result.yaml} onClick={() => setEditing(true)}>{translate("k8sImport.reviewYamlAndDeploy")}</Button>
            : <Button disabled={!app || app.problems.length > 0 || !/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(namespace) || busy} onClick={convert}>{translate("k8sImport.convert")}</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
