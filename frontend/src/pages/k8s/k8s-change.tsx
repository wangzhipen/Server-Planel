import { useEffect, useState } from "react";
import { AlertTriangle, CheckCircle2, ShieldAlert } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { errorMessage } from "@/errors";
import { localize, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import "@/i18n/pages/k8s-change";
import { translate } from "@/i18n";

export type Finding = { index: number; kind: string; namespace?: string; name: string; code: string; zh: string; en: string };
export type ObjectPlan = { kind: string; namespace?: string; name: string; action: "create" | "update" | "unchanged"; diff?: string; changedSecretKeys?: string[]; conflicts?: string[] };
export type Plan = { decision: { allowed: boolean; denials?: Finding[]; confirmations?: Finding[] }; checks?: Finding[]; objects: ObjectPlan[]; digest: string; blocked: boolean };
export type ApplyResult = { kind: string; namespace?: string; name: string; action: string; error?: string };

export type ApplyOptions = { digest: string; confirmed: string[]; takeOver: boolean };

const actionLabel = (action: string) => action === "create" ? translate("k8sChange.create") : action === "update" ? translate("k8sChange.update") : translate("k8sChange.noChange");

/** A colored unified diff. */
export function DiffView({ diff }: { diff: string }) {
  return (
    <pre className="max-h-[45vh] overflow-auto rounded-md bg-muted/50 p-2 font-mono text-micro leading-5">
      {diff.split("\n").filter((line, index, all) => line || index < all.length - 1).map((line, index) => (
        <div key={index} className={cn("whitespace-pre px-1", line.startsWith("+ ") && "bg-success/10 text-success", line.startsWith("- ") && "bg-destructive/10 text-destructive", line === "@@" && "text-muted-foreground")}>{line === "@@" ? "⋯" : line}</div>
      ))}
    </pre>
  );
}

/**
 * Previews a change (dry run as the user, diff, policy, checks) and applies
 * it only after the user has seen it. Every confirmation the policy asks for
 * is a separate checkbox; taking over fields managed elsewhere is too.
 */
export function ChangeReview({ title, description, preview, initialPlan, apply, onClose, onApplied }: {
  title: string;
  description?: string;
  preview: () => Promise<Plan>;
  /** A plan the caller already has (its own preview step): shown as is, not dry-run again. */
  initialPlan?: Plan;
  apply: (options: ApplyOptions) => Promise<ApplyResult[]>;
  onClose: () => void;
  onApplied?: (results: ApplyResult[]) => void;
}) {
  const { t } = useI18n();
  const [plan, setPlan] = useState<Plan | null>(initialPlan || null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(!initialPlan);
  const [confirmed, setConfirmed] = useState<Record<string, boolean>>({});
  const [takeOver, setTakeOver] = useState(false);
  const [results, setResults] = useState<ApplyResult[] | null>(null);
  useEffect(() => {
    if (initialPlan) return;
    let active = true;
    setBusy(true);
    preview().then((value) => { if (active) setPlan(value); }).catch((reason) => { if (active) setError(errorMessage(reason, t)); }).finally(() => { if (active) setBusy(false); });
    return () => { active = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const confirmations = plan?.decision.confirmations || [];
  const conflicts = (plan?.objects || []).some((item) => item.conflicts?.length);
  const changed = (plan?.objects || []).some((item) => item.action !== "unchanged");
  const ready = Boolean(plan && !plan.blocked && changed && confirmations.every((item) => confirmed[`${item.index}:${item.code}`]) && (!conflicts || takeOver));
  const submit = async () => {
    if (!plan) return;
    setBusy(true);
    setError("");
    try {
      const applied = await apply({ digest: plan.digest, confirmed: Object.keys(confirmed).filter((key) => confirmed[key]), takeOver });
      setResults(applied);
      onApplied?.(applied);
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const denials = plan?.decision.denials || [];
  const checks = plan?.checks || [];
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-3xl [&>*]:min-w-0">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description || (plan ? translate("k8sChange.theClusterDryRan") : translate("k8sChange.dryRunningThisChange"))}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          {busy && !plan && !error && <p className="text-muted-foreground">{translate("k8sChange.dryRunning")}</p>}
          {results ? (
            <div className="space-y-2">
              {results.map((item) => (
                <p key={`${item.kind}/${item.namespace}/${item.name}`} className={cn("flex items-center gap-2", item.error && "text-destructive")}>
                  {item.error ? <AlertTriangle className="h-4 w-4" /> : <CheckCircle2 className="h-4 w-4 text-success" />}
                  {item.kind} {item.namespace ? `${item.namespace}/` : ""}{item.name}：{item.error || actionLabel(item.action)}
                </p>
              ))}
              <p className="text-xs text-muted-foreground">{translate("k8sChange.appliedTheListsShow")}</p>
            </div>
          ) : plan && (
            <>
              {denials.length > 0 && (
                <div className="space-y-1 rounded-md border border-destructive/30 bg-destructive/5 p-3">
                  <p className="flex items-center gap-1.5 font-medium text-destructive"><ShieldAlert className="h-4 w-4" />{translate("k8sChange.notAllowed")}</p>
                  {denials.map((item, index) => <p key={index} className="text-xs">{item.kind} {item.name}：{localize(item.zh, item.en)}</p>)}
                </div>
              )}
              {checks.length > 0 && (
                <div className="space-y-1 rounded-md border border-warning/30 bg-warning/5 p-3">
                  {checks.map((item, index) => (
                    <p key={index} className={cn("flex gap-1.5 text-xs", item.code.startsWith("BLOCK_") && "font-medium text-destructive")}>
                      <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />{item.kind} {item.name}：{localize(item.zh, item.en)}
                    </p>
                  ))}
                </div>
              )}
              {confirmations.length > 0 && (
                <div className="space-y-1.5 rounded-md border p-3">
                  <p className="font-medium">{translate("k8sChange.confirmEachItem")}</p>
                  {confirmations.map((item) => {
                    const key = `${item.index}:${item.code}`;
                    return (
                      <label key={key} className="flex items-start gap-2 text-xs">
                        <Checkbox className="mt-0.5" checked={Boolean(confirmed[key])} onChange={(event) => setConfirmed((current) => ({ ...current, [key]: event.target.checked }))} />
                        <span>{item.kind} {item.name}：{localize(item.zh, item.en)}</span>
                      </label>
                    );
                  })}
                </div>
              )}
              {plan.objects.map((item) => (
                <div key={`${item.kind}/${item.namespace}/${item.name}`} className="space-y-1.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant={item.action === "create" ? "success" : item.action === "update" ? "warning" : "secondary"}>{actionLabel(item.action)}</Badge>
                    <span className="font-medium">{item.kind} {item.namespace ? `${item.namespace}/` : ""}{item.name}</span>
                  </div>
                  {item.changedSecretKeys?.length ? <p className="text-xs text-muted-foreground">{translate("k8sChange.secretKeysWhoseValues")}{item.changedSecretKeys.join(", ")}</p> : null}
                  {item.conflicts?.length ? <p className="text-xs text-warning">{translate("k8sChange.fieldsManagedByAnother")}{item.conflicts.join("；")}</p> : null}
                  {item.diff ? <DiffView diff={item.diff} /> : null}
                </div>
              ))}
              {conflicts && (
                <label className="flex items-start gap-2 rounded-md bg-warning/10 p-2 text-xs">
                  <Checkbox className="mt-0.5" checked={takeOver} onChange={(event) => setTakeOver(event.target.checked)} />
                  <span>{translate("k8sChange.takeOverTheseFields")}</span>
                </label>
              )}
              {!changed && <p className="text-muted-foreground">{translate("k8sChange.nothingToChange")}</p>}
            </>
          )}
        </DialogBody>
        {/* Outside the scrolling body: under a long preview an error at
            its end was out of view, and a failed apply looked like nothing. */}
        {error && <p role="alert" className="max-h-32 shrink-0 overflow-auto whitespace-pre-wrap rounded-md bg-destructive/10 px-3 py-2 text-sm text-destructive">{error}</p>}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy && Boolean(plan)}>{results ? translate("k8sChange.done") : translate("k8sChange.cancel")}</Button>
          {!results && <Button onClick={submit} disabled={!ready || busy}>{busy && plan ? translate("k8sChange.applying") : translate("k8sChange.apply")}</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
