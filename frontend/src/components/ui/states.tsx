import type { ReactNode } from "react";
import { Inbox, Loader2 } from "lucide-react";
import { ErrorNotice } from "@/components/error-notice";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import "@/i18n/pages/states";

/** The one loading look: a spinner with an optional line of text. */
export function LoadingState({ label, className }: { label?: string; className?: string }) {
  const { t } = useI18n();
  return (
    <div role="status" className={cn("flex flex-col items-center justify-center gap-2 py-10 text-sm text-muted-foreground", className)}>
      <Loader2 className="h-5 w-5 animate-spin" />
      <span>{label || t("states.loading")}</span>
    </div>
  );
}

/** Placeholder rows shaped like the list that is loading, so the page does not jump when it arrives. */
export function SkeletonRows({ rows = 4, className }: { rows?: number; className?: string }) {
  const { t } = useI18n();
  return (
    <div role="status" aria-label={t("states.loading")} className={cn("space-y-2 py-2", className)}>
      {Array.from({ length: rows }, (_, index) => (
        <div key={index} className="flex animate-pulse items-center gap-3 rounded-lg border border-border/60 px-3 py-2.5">
          <div className="h-3 rounded bg-muted" style={{ width: `${[38, 52, 30, 46, 41, 34][index % 6]}%` }} />
          <div className="ml-auto h-3 w-16 rounded bg-muted/70" />
        </div>
      ))}
    </div>
  );
}

/** The one empty look: what is missing, and what to do about it. */
export function EmptyState({ title, hint, action, icon, className }: { title?: string; hint?: ReactNode; action?: ReactNode; icon?: ReactNode; className?: string }) {
  const { t } = useI18n();
  return (
    <div className={cn("flex flex-col items-center justify-center gap-2 py-10 text-center text-sm text-muted-foreground", className)}>
      {icon || <Inbox className="h-6 w-6 opacity-70" />}
      <p className="font-medium text-foreground/80">{title || t("states.nothingHereYet")}</p>
      {hint && <p className="max-w-md text-xs">{hint}</p>}
      {action}
    </div>
  );
}

/**
 * Loading, error and empty for one query, in that order; children render
 * only when there is data. Data already shown stays while it reloads.
 */
export function QueryState({ loading, error, empty, onRetry, emptyTitle, emptyHint, emptyAction, skeleton, compact, children }: {
  loading: boolean;
  error?: unknown;
  empty: boolean;
  onRetry?: () => void;
  emptyTitle?: string;
  emptyHint?: ReactNode;
  emptyAction?: ReactNode;
  /** Rows of placeholder instead of a spinner while the first load runs. */
  skeleton?: number;
  /** The error as an inline notice instead of a card. */
  compact?: boolean;
  children: ReactNode;
}) {
  if (error && empty) return <ErrorNotice error={error} onRetry={onRetry} compact={compact} />;
  if (loading && empty) return skeleton ? <SkeletonRows rows={skeleton} /> : <LoadingState />;
  if (empty) return <EmptyState title={emptyTitle} hint={emptyHint} action={emptyAction} />;
  return <>{children}</>;
}

/**
 * Loading or empty inside a table of a card or dialog, as one full-width row
 * with the same look as LoadingState and EmptyState. A list of its own is a
 * DataTable, which has this built in.
 */
export function TableStateRow({ colSpan, loading, title, hint }: { colSpan: number; loading?: boolean; title?: string; hint?: ReactNode }) {
  return (
    <tr>
      <td colSpan={colSpan} className="p-0">
        {loading ? <LoadingState className="py-4" /> : <EmptyState className="py-6" title={title} hint={hint} />}
      </td>
    </tr>
  );
}
