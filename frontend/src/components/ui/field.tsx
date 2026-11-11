import { cloneElement, isValidElement, useId, type ReactElement, type ReactNode } from "react";
import { cn } from "@/lib/utils";

/** A form control with its label, an optional hint and an error. The label
 * is tied to the control, and the hint and error become its description, so
 * pages never wire ids by hand. The child is one control (Input, Select,
 * Textarea, Combobox…); its own id, if any, is kept. */
export function Field({ label, hint, error, required, optional, children, className, labelSuffix }: {
  label: ReactNode;
  hint?: ReactNode;
  /** Shown in red under the control and marks it invalid. */
  error?: ReactNode;
  required?: boolean;
  /** Adds "(optional)" after the label; mutually exclusive with required. */
  optional?: string;
  children: ReactElement<Record<string, unknown>>;
  className?: string;
  /** Something placed at the end of the label row, such as a "Generate" link. */
  labelSuffix?: ReactNode;
}) {
  const generated = useId();
  const props = isValidElement(children) ? children.props : {};
  const id = (props.id as string | undefined) || generated;
  const hintId = hint ? `${id}-hint` : undefined;
  const errorId = error ? `${id}-error` : undefined;
  const describedBy = [props["aria-describedby"], hintId, errorId].filter(Boolean).join(" ") || undefined;
  const control = isValidElement(children)
    ? cloneElement(children, {
      id,
      "aria-describedby": describedBy,
      "aria-invalid": error ? true : props["aria-invalid"],
      "aria-required": required || props["aria-required"] ? true : undefined,
    })
    : children;
  return (
    <div className={cn("grid gap-1.5", className)} data-invalid={error ? "" : undefined}>
      <div className="flex items-baseline justify-between gap-2">
        <label htmlFor={id} className="text-sm font-medium">
          {label}
          {required && <span aria-hidden className="ml-0.5 text-destructive">*</span>}
          {optional && !required && <span className="ml-1 text-xs font-normal text-muted-foreground">{optional}</span>}
        </label>
        {labelSuffix}
      </div>
      {control}
      {hint && <p id={hintId} className="text-xs text-muted-foreground">{hint}</p>}
      {error && <p id={errorId} className="text-xs text-destructive">{error}</p>}
    </div>
  );
}
