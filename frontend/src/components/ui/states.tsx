import type { ReactNode } from "react";
import { Inbox, Loader2 } from "lucide-react";
import { ErrorNotice } from "@/components/error-notice";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";

/** The one loading look: a spinner with an optional line of text. */
export function LoadingState({ label, className }: { label?: string; className?: string }) {
  const { tx } = useI18n();
  return (
    <div role="status" className={cn("flex flex-col items-center justify-center gap-2 py-10 text-sm text-muted-foreground", className)}>
      <Loader2 className="h-5 w-5 animate-spin" />
      <span>{label || tx("加载中…", "Loading…")}</span>
    </div>
  );
}

/** The one empty look: what is missing, and what to do about it. */
export function EmptyState({ title, hint, action, icon, className }: { title?: string; hint?: ReactNode; action?: ReactNode; icon?: ReactNode; className?: string }) {
  const { tx } = useI18n();
  return (
    <div className={cn("flex flex-col items-center justify-center gap-2 py-10 text-center text-sm text-muted-foreground", className)}>
      {icon || <Inbox className="h-6 w-6 opacity-70" />}
      <p className="font-medium text-foreground/80">{title || tx("暂无数据", "Nothing here yet")}</p>
      {hint && <p className="max-w-md text-xs">{hint}</p>}
      {action}
    </div>
  );
}

/**
 * Loading, error and empty for one query, in that order; children render
 * only when there is data. Data already shown stays while it reloads.
 */
export function QueryState({ loading, error, empty, onRetry, emptyTitle, emptyHint, emptyAction, children }: {
  loading: boolean;
  error?: unknown;
  empty: boolean;
  onRetry?: () => void;
  emptyTitle?: string;
  emptyHint?: ReactNode;
  emptyAction?: ReactNode;
  children: ReactNode;
}) {
  if (error && empty) return <ErrorNotice error={error} onRetry={onRetry} />;
  if (loading && empty) return <LoadingState />;
  if (empty) return <EmptyState title={emptyTitle} hint={emptyHint} action={emptyAction} />;
  return <>{children}</>;
}
