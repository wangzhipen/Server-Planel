import { AlertTriangle } from "lucide-react";

import { localize } from "@/i18n";
import { diagnoseFailure } from "@/lib/failure-reason";
import { cn } from "@/lib/utils";
import "@/i18n/pages/failure-reason";
import { translate } from "@/i18n";

/** The likely cause of a failure, read from its message and log lines,
 * with what to do about it and the line it was read from. Renders nothing
 * when no known cause matches. */
export function FailureReasonCard({ sources, className }: { sources: Array<string | undefined | null | string[]>; className?: string }) {
  const reason = diagnoseFailure(...sources);
  if (!reason) return null;
  return (
    <div className={cn("flex gap-3 rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-sm", className)}>
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" />
      <div className="min-w-0 space-y-1">
        <p className="font-medium text-destructive">{translate("failureReason.cause", { title: reason.title })}</p>
        <p className="text-xs text-muted-foreground">{reason.hint}</p>
        <p className="break-all rounded bg-muted/60 px-2 py-1 font-mono text-micro leading-relaxed text-foreground/80">{reason.line}</p>
      </div>
    </div>
  );
}
