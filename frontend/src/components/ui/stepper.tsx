import type { ReactNode } from "react";
import { Check, CircleAlert } from "lucide-react";
import { cn } from "@/lib/utils";

export type StepStatus = "done" | "current" | "todo" | "error";

export interface Step {
  id: string;
  title: ReactNode;
  description?: ReactNode;
  /** Defaults from the position: before current is done, after is todo. */
  status?: StepStatus;
}

/** The status of each step: given ones win, otherwise done before the
 * current step and todo after it. */
export function stepStatuses(steps: Step[], current: number): StepStatus[] {
  return steps.map((step, index) => step.status ?? (index < current ? "done" : index === current ? "current" : "todo"));
}

/** The steps of a wizard and where the user is. With onStepClick, finished
 * steps can be revisited. */
export function Stepper({ steps, current, onStepClick, orientation = "horizontal", className, label }: {
  steps: Step[];
  current: number;
  onStepClick?: (index: number) => void;
  orientation?: "horizontal" | "vertical";
  className?: string;
  label?: string;
}) {
  const statuses = stepStatuses(steps, current);
  return (
    <ol aria-label={label} className={cn(orientation === "horizontal" ? "flex flex-wrap items-start gap-x-2 gap-y-3" : "grid gap-3", className)}>
      {steps.map((step, index) => {
        const status = statuses[index];
        const clickable = Boolean(onStepClick) && status !== "todo" && index !== current;
        const marker = (
          <span
            aria-hidden
            className={cn(
              "grid h-6 w-6 shrink-0 place-items-center rounded-full border text-xs font-semibold tabular-nums",
              status === "done" && "border-primary bg-primary text-primary-foreground",
              status === "current" && "border-primary text-primary",
              status === "todo" && "border-input text-muted-foreground",
              status === "error" && "border-destructive bg-destructive/10 text-destructive",
            )}
          >
            {status === "done" ? <Check className="h-3.5 w-3.5" /> : status === "error" ? <CircleAlert className="h-3.5 w-3.5" /> : index + 1}
          </span>
        );
        const body = (
          <span className="flex min-w-0 items-start gap-2 text-left">
            {marker}
            <span className="min-w-0">
              <span className={cn("block text-sm", status === "current" ? "font-medium text-foreground" : "text-muted-foreground")}>{step.title}</span>
              {step.description && <span className="block text-xs text-muted-foreground">{step.description}</span>}
            </span>
          </span>
        );
        return (
          <li key={step.id} data-status={status} aria-current={index === current ? "step" : undefined} className={cn("flex min-w-0 items-start gap-2", orientation === "horizontal" && "flex-1")}>
            {clickable ? (
              <button type="button" onClick={() => onStepClick?.(index)} className="min-h-0 rounded-md focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">{body}</button>
            ) : body}
            {orientation === "horizontal" && index < steps.length - 1 && <span aria-hidden className={cn("mt-3 hidden h-px min-w-4 flex-1 sm:block", status === "done" ? "bg-primary/60" : "bg-border")} />}
          </li>
        );
      })}
    </ol>
  );
}
