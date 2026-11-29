import { ErrorNotice } from "@/components/error-notice";
import "@/i18n/pages/k8s-delivery";
import { useRef, useState } from "react";
import { ExternalLink, LayoutTemplate } from "lucide-react";

import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { pickLanguage, useI18n } from "@/i18n";
import { ChangeReview, type ApplyOptions, type ApplyResult, type Plan } from "./k8s-change";
import type { K8sCluster } from "./k8s-format";

type Text = { zh: string; en: string };
type Param = { name: string; type: string; required: boolean; default?: string; options?: string[]; ask: Text };
type Blueprint = { id: string; version: string; name: Text; description: Text; params: Param[] };
type SheetLine = { label: Text; value: string; valueEn?: string; link?: string };
type Layout = { blueprint: string; values: Record<string, string>; objects: Array<Record<string, unknown>>; steps: Text[]; notes: Text[]; sheet: SheetLine[] };

const text = (value: Text) => pickLanguage(value.zh, value.en);
const path = (cluster: K8sCluster, id: string, action: string) => `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/blueprints/${encodeURIComponent(id)}/${action}`;

/** The four K8s blueprints: fill the values, preview through the pipeline, confirm once. */
export function K8sBlueprints({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const list = useV8Query("k8s-blueprints", async (signal) => (await v8Api.call<{ blueprints: Blueprint[] }>("GET", "/api/v8/k8s/blueprints", undefined, { signal })).blueprints, []);
  const [open, setOpen] = useState<Blueprint | null>(null);
  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex items-center gap-2">
          <LayoutTemplate className="h-4 w-4 text-primary" />
          <h3 className="text-base font-semibold">{t("k8sDelivery.blueprints.title")}</h3>
        </div>
        <p className="text-sm text-muted-foreground">{t("k8sDelivery.blueprints.intro")}</p>
        {list.error && !list.data && <ErrorNotice error={list.error} onRetry={list.reload} compact />}
        <div className="grid gap-2 sm:grid-cols-2">
          {(list.data || []).map((item) => (
            <div key={item.id} className="flex flex-col gap-2 rounded-md border p-3">
              <p className="text-sm font-medium">{text(item.name)}</p>
              <p className="flex-1 text-xs text-muted-foreground">{text(item.description)}</p>
              <Button size="sm" variant="outline" className="self-start" onClick={() => setOpen(item)}>{t("k8sDelivery.blueprints.start")}</Button>
            </div>
          ))}
        </div>
      </CardContent>
      {open && <BlueprintRun cluster={cluster} blueprint={open} onClose={() => setOpen(null)} />}
    </Card>
  );
}

function SheetDialog({ title, sheet, onClose }: { title: string; sheet: SheetLine[]; onClose: () => void }) {
  const { t } = useI18n();
  return (
    <Dialog open onOpenChange={(value) => { if (!value) onClose(); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{t("k8sDelivery.blueprints.sheet")}</DialogTitle>
          <DialogDescription>{t("k8sDelivery.blueprints.done", { name: title })}</DialogDescription>
        </DialogHeader>
        <DialogBody>
          <dl className="divide-y rounded-md border text-sm">
            {sheet.map((line) => (
              <div key={line.label.en} className="grid gap-1 px-3 py-2 sm:grid-cols-[10rem_1fr]">
                <dt className="text-muted-foreground">{text(line.label)}</dt>
                <dd className="break-words">
                  {line.link ? <a className="inline-flex items-center gap-1 text-primary hover:underline" href={line.link} target="_blank" rel="noreferrer">{pickLanguage(line.value, line.valueEn || line.value)}<ExternalLink className="h-3 w-3" /></a> : pickLanguage(line.value, line.valueEn || line.value)}
                </dd>
              </div>
            ))}
          </dl>
        </DialogBody>
        <DialogFooter><Button onClick={onClose}>OK</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function BlueprintRun({ cluster, blueprint, onClose }: { cluster: K8sCluster; blueprint: Blueprint; onClose: () => void }) {
  const { t } = useI18n();
  const [values, setValues] = useState<Record<string, string>>(() => Object.fromEntries(blueprint.params.filter((param) => param.default && !param.default.includes("{")).map((param) => [param.name, param.default as string])));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [planned, setPlanned] = useState<{ layout: Layout; plan: Plan } | null>(null);
  const [sheet, setSheet] = useState<SheetLine[] | null>(null);
  const delivered = useRef<SheetLine[] | null>(null);
  const preview = async () => {
    setBusy(true);
    setError("");
    try {
      const response = await v8Api.call<{ blueprint: Layout; plan: Plan }>("POST", path(cluster, blueprint.id, "plan"), { values });
      setPlanned({ layout: response.blueprint, plan: response.plan });
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  if (sheet) return <SheetDialog title={text(blueprint.name)} sheet={sheet} onClose={onClose} />;
  if (planned) {
    const { layout } = planned;
    const description = [layout.steps.map(text).join(" → "), ...layout.notes.map((note) => `${t("k8sDelivery.blueprints.notes")}: ${text(note)}`)].join(" · ");
    return (
      <ChangeReview title={`${text(blueprint.name)} · ${t("k8sDelivery.blueprints.plan")}`} description={description} initialPlan={planned.plan}
        preview={async () => planned.plan}
        apply={async (options: ApplyOptions) => {
          const response = await v8Api.call<{ results: ApplyResult[]; sheet: SheetLine[] }>("POST", path(cluster, blueprint.id, "apply"), { values: layout.values, objects: layout.objects, ...options });
          delivered.current = response.sheet || layout.sheet;
          return response.results;
        }}
        onApplied={() => { if (delivered.current) setSheet(delivered.current); }}
        onClose={() => setPlanned(null)} />
    );
  }
  return (
    <Dialog open onOpenChange={(value) => { if (!value) onClose(); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{text(blueprint.name)}</DialogTitle>
          <DialogDescription>{text(blueprint.description)}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          {blueprint.params.map((param) => (
            <label key={param.name} className="block space-y-1 text-sm">
              <span className="font-medium">{text(param.ask)}{param.required && <span className="text-destructive"> *</span>}</span>
              {param.type === "enum" && param.options
                ? (
                  <Select className="h-9 w-full rounded-md border bg-background px-2.5 text-sm" value={values[param.name] || param.default || ""} onChange={(event) => setValues({ ...values, [param.name]: event.target.value })}>
                    {param.options.map((option) => <option key={option} value={option}>{option}</option>)}
                  </Select>
                )
                : <Input value={values[param.name] || ""} placeholder={(param.default || "").replace(/\{(\w+)\}/g, (_, key: string) => values[key] || key)} onChange={(event) => setValues({ ...values, [param.name]: event.target.value })} />}
            </label>
          ))}
          {error && <p className="whitespace-pre-wrap text-sm text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{t("k8sDelivery.blueprints.back")}</Button>
          <Button onClick={preview} disabled={busy}>{t("k8sDelivery.blueprints.plan")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
