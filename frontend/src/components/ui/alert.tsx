import type { ReactNode } from "react";
import { AlertTriangle, CheckCircle2, Info, XCircle } from "lucide-react";
import { cn } from "@/lib/utils";

export type AlertTone = "info" | "success" | "warning" | "destructive";

const tones: Record<AlertTone, { box: string; icon: ReactNode }> = {
  info: { box: "border-info/30 bg-info/5", icon: <Info className="h-4 w-4 text-info" /> },
  success: { box: "border-success/30 bg-success/5", icon: <CheckCircle2 className="h-4 w-4 text-success" /> },
  warning: { box: "border-warning/40 bg-warning/10", icon: <AlertTriangle className="h-4 w-4 text-warning" /> },
  destructive: { box: "border-destructive/30 bg-destructive/5", icon: <XCircle className="h-4 w-4 text-destructive" /> },
};

/** A notice inside the page: what happened or what to know, and optionally
 * what to do. Warnings and errors are announced to screen readers when they
 * appear; information and success are read politely. */
export function Alert({ tone = "info", title, children, action, icon, className }: {
  tone?: AlertTone;
  title?: ReactNode;
  children?: ReactNode;
  /** A button or link placed at the end, such as "Retry" or "Open settings". */
  action?: ReactNode;
  icon?: ReactNode;
  className?: string;
}) {
  const urgent = tone === "warning" || tone === "destructive";
  return (
    <div role={urgent ? "alert" : "status"} data-tone={tone} className={cn("flex items-start gap-3 rounded-lg border px-3.5 py-3 text-sm", tones[tone].box, className)}>
      <span aria-hidden className="mt-0.5 shrink-0">{icon ?? tones[tone].icon}</span>
      <div className="min-w-0 flex-1 space-y-1">
        {title && <p className="font-medium">{title}</p>}
        {children && <div className="text-muted-foreground [&_a]:underline">{children}</div>}
      </div>
      {action && <div className="shrink-0 self-center">{action}</div>}
    </div>
  );
}
