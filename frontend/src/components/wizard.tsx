import { useState, type ReactNode } from "react";
import { ArrowLeft, ArrowRight, Loader2 } from "lucide-react";
import { ErrorNotice } from "@/components/error-notice";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Stepper, type StepStatus } from "@/components/ui/stepper";
import { localize } from "@/i18n";
import "@/i18n/pages/wizard";
import { translate } from "@/i18n";

export interface WizardStep {
  id: string;
  title: ReactNode;
  description?: ReactNode;
  content: ReactNode;
  /** Why the user cannot go on yet, or nothing when they can. Runs on Next. */
  validate?: () => string | undefined | Promise<string | undefined>;
  /** May be skipped with "Skip" (the step is marked as not done). */
  optional?: boolean;
  /** Runs when the step is skipped: forget what was entered in it. */
  onSkip?: () => void;
}

/** Where Next, Back or a click on the stepper leads: only to finished steps
 * or the one after the current; never out of range. */
export function wizardTarget(current: number, count: number, target: number, furthest: number): number {
  if (count <= 0) return 0;
  const clamped = Math.max(0, Math.min(count - 1, target));
  return clamped <= furthest || clamped === current + 1 ? clamped : current;
}

/**
 * A multi-step form: the steps on top, one step's content, then Back and
 * Next (Finish on the last step). Next checks the step first and says why it
 * cannot go on; finished steps can be revisited from the stepper. A failed
 * Finish shows the error and keeps everything entered.
 */
export function Wizard({ steps, onFinish, finishLabel, onCancel, className }: {
  steps: WizardStep[];
  /** Throw to show the error and stay. */
  onFinish: () => void | Promise<void>;
  finishLabel?: ReactNode;
  onCancel?: () => void;
  className?: string;
}) {
  const [current, setCurrent] = useState(0);
  const [furthest, setFurthest] = useState(0);
  const [skipped, setSkipped] = useState<ReadonlySet<string>>(() => new Set());
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<unknown>(null);
  const step = steps[current];
  const last = current === steps.length - 1;
  const go = (target: number) => {
    const next = wizardTarget(current, steps.length, target, furthest);
    setProblem("");
    setFailure(null);
    setCurrent(next);
    setFurthest((value) => Math.max(value, next));
  };
  const next = async (skip = false) => {
    if (busy || !step) return;
    setBusy(true);
    setProblem("");
    setFailure(null);
    try {
      if (!skip) {
        const reason = await step.validate?.();
        if (reason) { setProblem(reason); return; }
      }
      setSkipped((value) => { const copy = new Set(value); if (skip) copy.add(step.id); else copy.delete(step.id); return copy; });
      if (skip) step.onSkip?.();
      if (last) await onFinish();
      else go(current + 1);
    } catch (error) {
      setFailure(error);
    } finally {
      setBusy(false);
    }
  };
  const statuses = steps.map((item, index): StepStatus | undefined => (index < furthest && index !== current && skipped.has(item.id) ? "todo" : undefined));
  if (!step) return null;
  return (
    <div className={className}>
      <Stepper
        label={translate("wizard.steps")}
        current={current}
        steps={steps.map((item, index) => ({ id: item.id, title: item.title, status: statuses[index] }))}
        onStepClick={(index) => { if (index <= furthest) go(index); }}
        className="mb-6"
      />
      <section aria-labelledby={`wizard-${step.id}`} className="grid gap-4">
        <div>
          <h2 id={`wizard-${step.id}`} className="text-title font-medium">{step.title}</h2>
          {step.description && <p className="mt-1 text-sm text-muted-foreground">{step.description}</p>}
        </div>
        {step.content}
        {problem && <Alert tone="warning">{problem}</Alert>}
        {failure ? <ErrorNotice error={failure} compact /> : null}
      </section>
      <div className="mt-6 flex flex-wrap items-center gap-2">
        {onCancel && <Button type="button" variant="ghost" onClick={onCancel} disabled={busy}>{translate("wizard.cancel")}</Button>}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {current > 0 && <Button type="button" variant="outline" onClick={() => go(current - 1)} disabled={busy}><ArrowLeft className="h-4 w-4" />{translate("wizard.back")}</Button>}
          {step.optional && !last && <Button type="button" variant="ghost" onClick={() => void next(true)} disabled={busy}>{translate("wizard.skip")}</Button>}
          <Button type="button" onClick={() => void next()} disabled={busy}>
            {busy && <Loader2 className="h-4 w-4 animate-spin" />}
            {last ? finishLabel || translate("wizard.finish") : <>{translate("wizard.next")}<ArrowRight className="h-4 w-4" /></>}
          </Button>
        </div>
      </div>
    </div>
  );
}
