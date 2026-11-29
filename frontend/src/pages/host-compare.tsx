// One host compared with another (O3): what only one has, what differs,
// and a confirmed plan that brings this host in line with the other.
import { ErrorNotice } from "@/components/error-notice";
import { EmptyState } from "@/components/ui/states";
import { useEffect, useRef, useState } from "react";
import { CheckCircle2, Loader2, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import "@/i18n/pages/changes";
import { stateSubject } from "@/pages/change-text";
import { stateValue } from "@/pages/host-state-compare";
import { useV8Query } from "@/hooks/use-v8-query";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Select } from "@/components/ui/select";

type T = (key: string, values?: Record<string, string | number>) => string;
type AlignStep = { tool: string; arguments: Record<string, unknown> };
export type HostDifference = { category: string; key: string; kind: "only_this" | "only_other" | "different"; this?: string; other?: string; align?: AlignStep };
export type HostCompareResult = { withId: string; withName: string; differences: HostDifference[]; alignable: number; fingerprint: boolean; crossDistro: boolean };
type HostRow = { id: string; name: string };
type PlanStep = { stepId: string; tool: string; arguments?: Record<string, unknown>; status: string; errorMessage?: string };
export type AlignPlan = { planId: string; state: string; steps: PlanStep[] };

const RUNNING = new Set(["EXECUTING", "WAITING_TASK", "VERIFYING"]);
const identity = (row: { category: string; key: string }) => `${row.category}\u0000${row.key}`;

/** What one plan step does, in words: "Install redis". */
export function stepText(step: { tool: string; arguments?: Record<string, unknown> }, t: T) {
  const name = String(step.arguments?.software ?? step.arguments?.service ?? "");
  const key = `changes.tool_${step.tool.replace(".", "_")}`;
  return ["software.install", "service.enable", "service.start"].includes(step.tool) ? t(key, { name }) : `${step.tool} ${name}`.trim();
}

function shown(category: string, value: string | undefined, t: T) {
  return value === undefined || value === "" ? t("changes.missingEntry") : stateValue(category, "value", value, t);
}

/** The comparison with another host, inside the compare dialog. */
export function HostComparePanel({ hostId, isAdmin, categoryName }: { hostId: string; isAdmin: boolean; categoryName: (category: string) => string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [other, setOther] = useState("");
  const [chosen, setChosen] = useState<Set<string>>(new Set());
  const [plan, setPlan] = useState<AlignPlan | null>(null);
  const [busy, setBusy] = useState(false);
  const hosts = useV8Query<{ hosts?: HostRow[] }>((signal) => v8Api.call("GET", "/api/v8/hosts", undefined, { signal }), [], { passSignal: true, dedupKey: "host-compare-hosts" });
  const others = (hosts.data?.hosts || []).filter((host) => host.id !== hostId);
  const compare = useV8Query<HostCompareResult>(
    (signal) => v8Api.call("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/compare?with=${encodeURIComponent(other)}`, undefined, { signal }),
    [hostId, other],
    { passSignal: true, enabled: Boolean(other), dedupKey: `host-compare:${hostId}:${other}` },
  );
  const result = other ? compare.data : undefined;

  useEffect(() => {
    setChosen(new Set((compare.data?.differences || []).filter((row) => row.align).map(identity)));
    setPlan(null);
  }, [compare.data]);

  async function makePlan() {
    setBusy(true);
    try {
      const response = await v8Api.call<{ plan: AlignPlan }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/align-plan`, { from: other, keys: [...chosen] });
      setPlan(response.plan);
    } catch (error) {
      toast(t("changes.planFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="space-y-3">
      <p className="text-xs text-muted-foreground">{t("changes.hostCompareHint")}</p>
      <label className="flex flex-wrap items-center gap-2 text-sm">
        <span className="text-muted-foreground">{t("changes.pickHost")}</span>
        <Select className="h-8 w-56" value={other} onChange={(event) => setOther(event.target.value)} disabled={!others.length}>
          <option value="">{others.length ? t("changes.pickHostPlaceholder") : t("changes.noOtherHost")}</option>
          {others.map((host) => <option key={host.id} value={host.id}>{host.name || host.id}</option>)}
        </Select>
      </label>
      {!other ? null : compare.error ? <ErrorNotice error={compare.error} onRetry={compare.reload} compact /> : compare.loading && !result ? <div className="h-24 animate-pulse rounded-lg bg-muted/60" /> : result ? (
        <HostDifferences result={result} categoryName={categoryName} chosen={chosen} onChosen={setChosen} selectable={isAdmin && !plan} />
      ) : null}
      {isAdmin && result && result.alignable > 0 && !plan && (
        <div className="flex flex-wrap items-center gap-2 border-t border-border/60 pt-3">
          <p className="min-w-0 flex-1 text-xs text-muted-foreground">{t("changes.alignHint")}</p>
          <Button size="sm" disabled={busy || chosen.size === 0} onClick={() => void makePlan()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("changes.makePlan", { n: chosen.size })}</Button>
        </div>
      )}
      {plan && <AlignPlanCard plan={plan} onPlan={setPlan} onFinished={() => compare.reload()} />}
    </div>
  );
}

/** The differences, one row each; alignable rows can be ticked. */
export function HostDifferences({ result, categoryName, chosen, onChosen, selectable }: { result: HostCompareResult; categoryName: (category: string) => string; chosen: Set<string>; onChosen: (next: Set<string>) => void; selectable: boolean }) {
  const { t } = useI18n();
  const rows = result.differences;
  const toggle = (row: HostDifference) => {
    const next = new Set(chosen);
    if (next.has(identity(row))) next.delete(identity(row));
    else next.add(identity(row));
    onChosen(next);
  };
  return (
    <>
      {!result.fingerprint && <p role="note" className="rounded-lg bg-warning/10 px-3 py-2 text-xs text-warning">{t("changes.oldAgent")}</p>}
      {result.crossDistro && <p role="note" className="rounded-lg bg-muted px-3 py-2 text-xs text-muted-foreground">{t("changes.crossDistro")}</p>}
      {!rows.length ? <EmptyState title={t("changes.noHostDifference")} className="py-6" /> : (
        <ul className="divide-y divide-border/60 text-sm">
          {rows.map((row) => (
            <li key={identity(row)} className="flex flex-wrap items-baseline gap-x-3 gap-y-1 py-2">
              {selectable && row.align ? <Checkbox aria-label={stepText(row.align, t)} checked={chosen.has(identity(row))} onChange={() => toggle(row)} /> : null}
              <Badge variant={row.kind === "only_other" ? "danger" : row.kind === "only_this" ? "success" : "warning"}>{row.kind === "only_other" ? t("changes.kind_only_other", { name: result.withName }) : t(`changes.kind_${row.kind}`)}</Badge>
              <span className="text-xs text-muted-foreground">{categoryName(row.category)}</span>
              <span className="min-w-0 break-all font-medium">{stateSubject(row.category, row.key, t)}</span>
              {row.align && <Badge variant="secondary">{t("changes.alignable")}</Badge>}
              <span className="basis-full break-all pl-1 text-xs text-muted-foreground">
                {t("changes.thisHost")} {shown(row.category, row.this, t)} · {result.withName} {shown(row.category, row.other, t)}
              </span>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

/** The plan waiting for confirmation, then its progress. */
export function AlignPlanCard({ plan, onPlan, onFinished }: { plan: AlignPlan; onPlan: (plan: AlignPlan | null) => void; onFinished: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const finished = useRef(onFinished);
  finished.current = onFinished;
  const running = RUNNING.has(plan.state);

  useEffect(() => {
    if (!running) return;
    const timer = window.setInterval(async () => {
      try {
        const next = await v8Api.call<{ plan: AlignPlan }>("POST", `/api/v8/ai/ops/plans/${encodeURIComponent(plan.planId)}/observe`);
        onPlan(next.plan);
        if (!RUNNING.has(next.plan.state)) finished.current();
      } catch {
        // The next poll tries again.
      }
    }, 3000);
    return () => window.clearInterval(timer);
  }, [running, plan.planId, onPlan]);

  async function act(path: "execute" | "cancel") {
    setBusy(true);
    try {
      const response = await v8Api.call<{ plan: AlignPlan }>("POST", `/api/v8/ai/ops/plans/${encodeURIComponent(plan.planId)}/${path}`, path === "execute" ? {} : undefined);
      onPlan(response.plan);
      if (!RUNNING.has(response.plan.state) && path === "execute") onFinished();
    } catch (error) {
      toast(t("changes.runFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  const waiting = plan.state === "WAITING_CONFIRMATION" || plan.state === "READY";
  return (
    <div className="space-y-2 rounded-lg border border-border/70 p-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{t("changes.planTitle")}</span>
        <Badge variant={plan.state === "SUCCESS" ? "success" : plan.state === "FAILED" || plan.state === "PARTIAL_SUCCESS" ? "danger" : "secondary"}>{t(`changes.plan_${plan.state}`)}</Badge>
      </div>
      {waiting && <p className="text-xs text-muted-foreground">{t("changes.planHint")}</p>}
      <ol className="space-y-1">
        {plan.steps.map((step, index) => (
          <li key={step.stepId} className="flex flex-wrap items-center gap-2">
            <span className="num w-5 text-xs text-muted-foreground">{index + 1}.</span>
            {step.status === "SUCCESS" ? <CheckCircle2 className="h-4 w-4 text-success" /> : step.status === "FAILED" ? <XCircle className="h-4 w-4 text-destructive" /> : step.status === "WAITING_TASK" ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
            <span>{stepText(step, t)}</span>
            <span className="text-xs text-muted-foreground">{t(`changes.step_${step.status}`)}</span>
            {step.errorMessage && <span className="basis-full pl-7 text-xs text-destructive">{step.errorMessage}</span>}
          </li>
        ))}
      </ol>
      {waiting && (
        <div className="flex justify-end gap-2">
          <Button size="sm" variant="outline" disabled={busy} onClick={() => void act("cancel")}>{t("changes.planCancel")}</Button>
          <Button size="sm" disabled={busy} onClick={() => void act("execute")}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("changes.planConfirm")}</Button>
        </div>
      )}
    </div>
  );
}
