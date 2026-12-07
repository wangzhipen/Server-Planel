import { useEffect, useState, type ReactNode } from "react";
import { AlertTriangle, CheckCircle2, ListChecks, Loader2, X } from "lucide-react";
import { statusText } from "@/i18n/status";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Drawer, DrawerClose, DrawerContent } from "@/components/ui/drawer";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/task-center";

// Every background job of the VM lab (downloads, creating, cloning, exports,
// imports) in one drawer: running ones with progress, then the history with
// what failed and what to do next.

export type LabTask = {
  id: string;
  title: string;
  state: "running" | "done" | "failed" | "cancelled";
  /** 0–1; undefined when not known. */
  progress?: number;
  message?: string;
  error?: string;
  started?: string;
  /** Steps of a server task. */
  stages?: Array<{ name: string; state: string; message?: string }>;
  actions?: Array<{ key: string; label: string; run: () => void; tone?: "primary" | "danger" }>;
};

function seenKey(scope: string) {
  return `server-panel-vmlab-tasks-seen-${scope}`;
}

function readSeen(scope: string) {
  try { return window.localStorage.getItem(seenKey(scope)) || ""; } catch { return ""; }
}

function ago(at: string | undefined, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  if (!at) return "";
  const seconds = Math.max(0, (Date.now() - new Date(at).getTime()) / 1000);
  if (seconds < 60) return tx("刚刚", "just now");
  if (seconds < 3600) return tx("{n} 分钟前", "{n} min ago", { n: Math.floor(seconds / 60) });
  if (seconds < 86400) return tx("{n} 小时前", "{n} h ago", { n: Math.floor(seconds / 3600) });
  return new Date(at).toLocaleString();
}

function TaskRow({ task }: { task: LabTask }) {
  const { t, tx } = useI18n();
  const [open, setOpen] = useState(task.state === "failed");
  const icon = task.state === "running" ? <Loader2 className="h-4 w-4 animate-spin text-primary" />
    : task.state === "failed" ? <AlertTriangle className="h-4 w-4 text-destructive" />
    : task.state === "cancelled" ? <X className="h-4 w-4 text-muted-foreground" />
    : <CheckCircle2 className="h-4 w-4 text-success" />;
  return (
    <li className={cn("rounded-lg border p-2.5 text-sm", task.state === "failed" && "border-destructive/40")}>
      <PlainButton type="button" className="flex w-full items-start gap-2 text-left" onClick={() => setOpen((value) => !value)}>
        <span className="mt-0.5">{icon}</span>
        <span className="min-w-0 flex-1">
          <span className="block truncate font-medium">{task.title}</span>
          <span className={cn("block text-xs", task.state === "failed" ? "text-destructive" : "text-muted-foreground", !open && "truncate")}>{task.state === "failed" ? task.error || task.message : task.message}</span>
        </span>
        <span className="shrink-0 text-micro text-muted-foreground">{ago(task.started, tx)}</span>
      </PlainButton>
      {task.state === "running" && task.progress !== undefined && (
        <div className="mt-2 flex items-center gap-2">
          <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted"><div className="h-full rounded-full bg-primary transition-[width] duration-500" style={{ width: `${Math.max(2, task.progress * 100)}%` }} /></div>
          <span className="num w-9 text-right text-micro text-muted-foreground">{Math.round(task.progress * 100)}%</span>
        </div>
      )}
      {open && task.stages && task.stages.length > 0 && (
        <ol className="mt-2 space-y-1 border-l pl-3 text-xs">
          {task.stages.map((stage, index) => (
            <li key={index} className="flex gap-2"><span className="flex-1">{stage.name}{stage.message ? <span className="text-muted-foreground"> — {stage.message}</span> : null}</span>
              <Badge variant={stage.state === "success" ? "success" : stage.state === "failed" ? "danger" : "secondary"}>{statusText(stage.state, t)}</Badge></li>
          ))}
        </ol>
      )}
      {task.actions && task.actions.length > 0 && (
        <div className="mt-2 flex flex-wrap gap-1.5">
          {task.actions.map((action) => <Button key={action.key} size="sm" variant={action.tone === "primary" ? "default" : action.tone === "danger" ? "destructive" : "outline"} className="h-7 px-2 text-xs" onClick={action.run}>{action.label}</Button>)}
        </div>
      )}
    </li>
  );
}

/**
 * A button for the lab's top bar that opens the task drawer. It shows how
 * many run, and turns red when something failed since the drawer was last
 * opened.
 */
export function TaskCenter({ tasks, scope, footer }: { tasks: LabTask[]; scope: string; footer?: ReactNode }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [seen, setSeen] = useState(() => readSeen(scope));
  const running = tasks.filter((task) => task.state === "running");
  const history = tasks.filter((task) => task.state !== "running");
  const unseenFailures = history.filter((task) => task.state === "failed" && (task.started || "") > seen).length;
  useEffect(() => {
    if (!open) return;
    const latest = tasks.reduce((max, task) => ((task.started || "") > max ? task.started || "" : max), seen);
    if (latest !== seen) {
      setSeen(latest);
      try { window.localStorage.setItem(seenKey(scope), latest); } catch { /* not kept */ }
    }
  }, [open, tasks, scope, seen]);
  return (
    <Drawer open={open} onOpenChange={setOpen}>
      <Button variant={unseenFailures ? "destructive" : "outline"} size="sm" onClick={() => setOpen(true)} aria-label={t("taskCenter.tasks")}>
        {running.length ? <Loader2 className="h-4 w-4 animate-spin" /> : <ListChecks className="h-4 w-4" />}
        {t("taskCenter.tasks2")}
        {running.length > 0 && <span className="num rounded-full bg-primary/15 px-1.5 text-micro">{running.length}</span>}
        {unseenFailures > 0 && <span className="num rounded-full bg-background/30 px-1.5 text-micro">{t("taskCenter.failed", { n: unseenFailures })}</span>}
      </Button>
      <DrawerContent aria-describedby={undefined} className="space-y-4">
        <div className="flex items-center gap-2">
          <DialogPrimitive.Title className="text-base font-semibold">{t("taskCenter.tasks")}</DialogPrimitive.Title>
          <DrawerClose asChild><Button variant="ghost" size="icon" className="ml-auto h-8 w-8" aria-label={t("taskCenter.close")}><X className="h-4 w-4" /></Button></DrawerClose>
        </div>
        <div>
          <h3 className="mb-2 text-xs font-medium text-muted-foreground">{t("taskCenter.running")} · {running.length}</h3>
          {running.length ? <ul className="space-y-2">{running.map((task) => <TaskRow key={task.id} task={task} />)}</ul>
            : <p className="text-xs text-muted-foreground">{t("taskCenter.nothingRunning")}</p>}
        </div>
        <div>
          <h3 className="mb-2 text-xs font-medium text-muted-foreground">{t("taskCenter.recent")} · {history.length}</h3>
          {history.length ? <ul className="space-y-2">{history.map((task) => <TaskRow key={task.id} task={task} />)}</ul>
            : <p className="text-xs text-muted-foreground">{t("taskCenter.noTasksYet")}</p>}
        </div>
        {footer}
      </DrawerContent>
    </Drawer>
  );
}
