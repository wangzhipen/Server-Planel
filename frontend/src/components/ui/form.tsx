import { useState, type FormEvent, type ReactNode } from "react";
import { Loader2 } from "lucide-react";
import { Button } from "./button";
import { cn } from "@/lib/utils";
import { ErrorNotice } from "@/components/error-notice";

/** A form that submits once at a time: the submit button shows progress and
 * is disabled while the handler runs, and a thrown error is shown above the
 * actions instead of being lost. Enter in a field submits, as usual. */
export function Form({ onSubmit, children, submitLabel, cancel, className, disabled, actionsClassName }: {
  /** Throw to show the error; resolve to finish. */
  onSubmit: () => void | Promise<void>;
  children: ReactNode;
  submitLabel: ReactNode;
  /** Usually a ghost "Cancel" button. */
  cancel?: ReactNode;
  disabled?: boolean;
  className?: string;
  actionsClassName?: string;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || disabled) return;
    setBusy(true);
    setError(null);
    try {
      await onSubmit();
    } catch (cause) {
      setError(cause);
    } finally {
      setBusy(false);
    }
  };
  return (
    <form noValidate onSubmit={submit} aria-busy={busy || undefined} className={cn("grid gap-4", className)}>
      {children}
      {error ? <ErrorNotice error={error} compact /> : null}
      <FormActions className={actionsClassName}>
        {cancel}
        <Button type="submit" disabled={busy || disabled}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{submitLabel}</Button>
      </FormActions>
    </form>
  );
}

/** The row of buttons at the end of a form or dialog: the main action last,
 * on the right. */
export function FormActions({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn("flex flex-wrap items-center justify-end gap-2", className)}>{children}</div>;
}
