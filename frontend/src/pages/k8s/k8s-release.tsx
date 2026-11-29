import { ErrorNotice } from "@/components/error-notice";
import "@/i18n/pages/k8s-release";
import { useEffect, useState } from "react";
import { GitBranch, RotateCcw, ShieldCheck, Trash2 } from "lucide-react";

import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { RadioGroup } from "@/components/ui/radio-group";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { pickLanguage, useI18n } from "@/i18n";
import { ChangeReview, type ApplyOptions, type Plan } from "./k8s-change";
import { age, meta, type K8sCluster, type K8sObject } from "./k8s-format";

type Signal = { name: string; state: string };
export type Release = {
  id: string; clusterId: string; namespace: string; workload: string; container: string; image: string; oldImage: string;
  strategy: "canary" | "blue-green"; weights: number[]; stepMinutes: number; step: number; weight: number; pending?: number;
  state: "preparing" | "watching" | "undecided" | "promoting" | "promoted" | "reverted" | "failed";
  reason?: string; reasonEn?: string; verdict?: { state: string; signals?: Signal[] }; cleaned?: boolean;
  startedAt: string; stepAt: string; finishedAt?: string;
};
type Options = { containers: Array<{ name: string; image: string }>; canary: boolean; blueGreen: boolean; why?: string; whyEn?: string; replicas: number; active?: Release };

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";
const releasesPath = (cluster: K8sCluster) => `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/releases`;
const presets = ["10,50,100", "5,25,50,100", "20,100", "50,100"];
const tone: Record<Release["state"], "success" | "warning" | "danger" | "secondary" | "default"> = {
  preparing: "secondary", watching: "default", undecided: "warning", promoting: "default", promoted: "success", reverted: "warning", failed: "danger",
};
const live = (release: Release) => release.state === "preparing" || release.state === "watching" || release.state === "undecided" || release.state === "promoting";

/** Starts a canary or blue-green release of a Deployment, or shows the one in progress. */
export function ReleaseDialog({ cluster, object, onClose }: { cluster: K8sCluster; object: K8sObject; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const namespace = meta(object).namespace || "";
  const name = meta(object).name || "";
  const options = useV8Query(`k8s-release-options:${cluster.id}:${namespace}:${name}`, async (signal) =>
    (await v8Api.call<{ options: Options }>("GET", releasesPath(cluster) + "/options", undefined, { signal, query: { namespace, name } })).options, [cluster.id, namespace, name]);
  const data = options.data;
  const [container, setContainer] = useState("");
  const [image, setImage] = useState("");
  const [strategy, setStrategy] = useState<"canary" | "blue-green">("canary");
  const [steps, setSteps] = useState(presets[0]);
  const [minutes, setMinutes] = useState("10");
  const [review, setReview] = useState(false);
  const [releaseId, setReleaseId] = useState("");
  useEffect(() => {
    if (!data) return;
    const first = data.containers[0];
    setContainer(first?.name || "");
    setImage(first?.image || "");
    if (!data.canary && data.blueGreen) setStrategy("blue-green");
  }, [data]);
  const current = data?.containers.find((item) => item.name === container)?.image || "";
  const body = () => ({
    namespace, name, container, image: image.trim(), strategy,
    weights: strategy === "canary" ? steps.split(",").map(Number) : undefined,
    stepMinutes: Number(minutes) || 10,
  });
  if (data?.active) {
    return (
      <Dialog open onOpenChange={(value) => !value && onClose()}>
        <DialogContent className="max-w-lg">
          <DialogHeader><DialogTitle>{t("k8sRelease.active")}</DialogTitle></DialogHeader>
          <DialogBody><ReleaseCard cluster={cluster} release={data.active} onChanged={options.reload} /></DialogBody>
          <DialogFooter><Button variant="outline" onClick={onClose}>{t("common.close")}</Button></DialogFooter>
        </DialogContent>
      </Dialog>
    );
  }
  if (review) {
    return (
      <ChangeReview
        title={t("k8sRelease.reviewTitle", { name })}
        description={t("k8sRelease.reviewDescription")}
        preview={async () => {
          const response = await v8Api.call<{ id: string; plan: Plan }>("POST", releasesPath(cluster), { ...body(), preview: true });
          setReleaseId(response.id);
          return response.plan;
        }}
        apply={async (applyOptions: ApplyOptions) => {
          await v8Api.call<{ release: Release }>("POST", releasesPath(cluster), { ...body(), id: releaseId, ...applyOptions });
          return [];
        }}
        onApplied={() => { toast(t("k8sRelease.started", { name })); onClose(); }}
        onClose={onClose}
      />
    );
  }
  const why = data ? pickLanguage(data.why || "", data.whyEn || "") : "";
  const blocked = Boolean(data && !data.canary && !data.blueGreen);
  const minutesValue = Number(minutes);
  const ready = Boolean(data) && !blocked && Boolean(container) && Boolean(image.trim()) && image.trim() !== current && minutesValue >= 2 && minutesValue <= 120;
  return (
    <Dialog open onOpenChange={(value) => !value && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("k8sRelease.title")}</DialogTitle>
          <DialogDescription>{t("k8sRelease.intro")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          {options.loading && !data && <p className="text-sm text-muted-foreground">{t("k8sRelease.loading")}</p>}
          {options.error && <ErrorNotice error={options.error} onRetry={options.reload} compact />}
          {blocked && <p className="rounded-md bg-warning/10 px-3 py-2 text-sm">{t("k8sRelease.noRelease", { why })}</p>}
          {data && !blocked && (
            <>
              {data.containers.length > 1 && (
                <label className="block space-y-1 text-sm">
                  <span className="font-medium">{t("k8sRelease.container")}</span>
                  <Select className={field} value={container} onChange={(event) => { setContainer(event.target.value); setImage(data.containers.find((item) => item.name === event.target.value)?.image || ""); }}>
                    {data.containers.map((item) => <option key={item.name} value={item.name}>{item.name}</option>)}
                  </Select>
                </label>
              )}
              <label className="block space-y-1 text-sm">
                <span className="font-medium">{t("k8sRelease.image")}</span>
                <Input className={field} value={image} onChange={(event) => setImage(event.target.value)} />
                <span className="block break-all text-xs text-muted-foreground">{t("k8sRelease.current", { image: current })}</span>
              </label>
              <div className="space-y-1 text-sm">
                <span className="font-medium">{t("k8sRelease.strategy")}</span>
                <RadioGroup label={t("k8sRelease.strategy")} value={strategy} onValueChange={setStrategy} options={[
                  { value: "canary", label: t("k8sRelease.canary"), description: t("k8sRelease.canaryHint"), disabled: !data.canary },
                  { value: "blue-green", label: t("k8sRelease.blueGreen"), description: t("k8sRelease.blueGreenHint"), disabled: !data.blueGreen },
                ]} />
                {!data.canary && why && <p className="text-xs text-muted-foreground">{t("k8sRelease.unavailable", { why })}</p>}
              </div>
              <div className="grid gap-3 sm:grid-cols-2">
                {strategy === "canary" && (
                  <label className="block space-y-1 text-sm">
                    <span className="font-medium">{t("k8sRelease.steps")}</span>
                    <Select className={field} value={steps} onChange={(event) => setSteps(event.target.value)}>
                      {presets.map((item) => <option key={item} value={item}>{item.split(",").map((value) => `${value}%`).join(" → ")}</option>)}
                    </Select>
                  </label>
                )}
                <label className="block space-y-1 text-sm">
                  <span className="font-medium">{t("k8sRelease.minutes")}</span>
                  <Input className={field} type="number" min={2} max={120} value={minutes} onChange={(event) => setMinutes(event.target.value)} />
                  <span className="block text-xs text-muted-foreground">{t("k8sRelease.minutesHint")}</span>
                </label>
              </div>
            </>
          )}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{t("common.cancel")}</Button>
          <Button disabled={!ready} onClick={() => setReview(true)}>{t("k8sRelease.next")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** One release: where it stands and what can be done about it. */
export function ReleaseCard({ cluster, release, onChanged }: { cluster: K8sCluster; release: Release; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const name = `${release.namespace}/${release.workload}`;
  const decide = async (action: "promote" | "revert" | "cleanup") => {
    const question = t(`k8sRelease.${action}Confirm`, { name });
    if (!(await confirm(question, { title: t(`k8sRelease.${action}`), confirmLabel: t(`k8sRelease.${action}`), destructive: action !== "promote" }))) return;
    setBusy(action);
    try {
      await v8Api.call("POST", `${releasesPath(cluster)}/${encodeURIComponent(release.id)}/${action}`, {});
      toast(t(action === "promote" ? "k8sRelease.promoted" : action === "revert" ? "k8sRelease.reverted" : "k8sRelease.cleaned"), name);
      onChanged();
    } catch (error) {
      toast(t("k8sRelease.failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const total = release.weights.length;
  const reason = pickLanguage(release.reason || "", release.reasonEn || "");
  const canDecide = release.state === "watching" || release.state === "undecided";
  const canRevert = release.state === "preparing" || canDecide || release.state === "failed";
  const canClean = (release.state === "reverted" || release.state === "failed") && !release.cleaned;
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <GitBranch className="h-4 w-4 text-muted-foreground" />
        <span className="font-medium">{name}</span>
        <Badge variant={tone[release.state]}>{t(`k8sRelease.states.${release.state}`)}</Badge>
        <span className="text-xs text-muted-foreground">{release.strategy === "canary" ? t("k8sRelease.canary") : t("k8sRelease.blueGreen")} · {age(release.startedAt)}</span>
        {release.cleaned && <span className="text-xs text-muted-foreground">{t("k8sRelease.cleanedTag")}</span>}
      </div>
      <p className="break-all font-mono text-xs">{release.image}</p>
      <p className="break-all text-xs text-muted-foreground">{t("k8sRelease.oldImage", { image: release.oldImage })}</p>
      {live(release) && (
        <div className="space-y-1">
          <div className="flex flex-wrap justify-between gap-2 text-xs text-muted-foreground">
            <span>{t("k8sRelease.step", { step: Math.min(release.step + 1, total), total })}</span>
            <span>{release.pending ? t("k8sRelease.pending", { weight: release.pending }) : t("k8sRelease.traffic", { weight: release.weight })}</span>
          </div>
          <div className="h-1.5 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={release.weight}>
            <div className="h-full rounded-full bg-primary transition-all" style={{ width: `${release.weight}%` }} />
          </div>
        </div>
      )}
      {Boolean(release.verdict?.signals?.length) && (
        <div className="flex flex-wrap gap-1.5 text-xs">
          {release.verdict!.signals!.map((signal) => (
            <span key={signal.name} className={signal.state === "worse" ? "rounded bg-destructive/10 px-1.5 py-0.5 text-destructive" : "rounded bg-muted px-1.5 py-0.5"}>
              {t(`k8sRelease.signals.${signal.name}`)} · {t(`k8sRelease.verdict.${signal.state}`)}
            </span>
          ))}
        </div>
      )}
      {reason && <p className="text-sm">{reason}</p>}
      {(canDecide || canRevert || canClean) && (
        <div className="flex flex-wrap gap-2">
          {canDecide && <Button size="sm" disabled={Boolean(busy)} onClick={() => void decide("promote")}><ShieldCheck className="h-4 w-4" />{t("k8sRelease.promote")}</Button>}
          {canRevert && <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void decide("revert")}><RotateCcw className="h-4 w-4" />{t("k8sRelease.revert")}</Button>}
          {canClean && <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void decide("cleanup")}><Trash2 className="h-4 w-4" />{t("k8sRelease.cleanup")}</Button>}
        </div>
      )}
      {confirmDialog}
    </div>
  );
}

/** The cluster's recent releases (delivery section). */
export function K8sReleases({ cluster }: { cluster: K8sCluster }) {
  const { t } = useI18n();
  const list = useV8Query(`k8s-releases:${cluster.id}`, async (signal) => (await v8Api.call<{ releases: Release[] }>("GET", releasesPath(cluster), undefined, { signal })).releases || [], [cluster.id]);
  const releases = list.data || [];
  const moving = releases.some(live);
  useEffect(() => {
    if (!moving) return;
    const timer = window.setInterval(list.reload, 10_000);
    return () => window.clearInterval(timer);
  }, [moving, list.reload]);
  return (
    <Card>
      <CardContent className="space-y-3 p-4">
        <div className="flex items-center gap-2">
          <GitBranch className="h-4 w-4 text-primary" />
          <h3 className="text-base font-semibold">{t("k8sRelease.section")}</h3>
        </div>
        <p className="text-sm text-muted-foreground">{t("k8sRelease.sectionIntro")}</p>
        {list.error && <ErrorNotice error={list.error} onRetry={list.reload} compact />}
        {!list.loading && !list.error && releases.length === 0 && <p className="text-sm text-muted-foreground">{t("k8sRelease.none")}</p>}
        {releases.length > 0 && (
          <ul className="divide-y rounded-lg border">
            {releases.slice(0, 20).map((release) => (
              <li key={release.id} className="px-3 py-3"><ReleaseCard cluster={cluster} release={release} onChanged={list.reload} /></li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}
