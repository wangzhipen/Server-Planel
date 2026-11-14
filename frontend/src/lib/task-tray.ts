// What the task tray shows: work still running, and what finished a moment
// ago so the outcome is not missed. Kept free of React for testing.

export type TrayTask = {
  id: string;
  name: string;
  source: string;
  status: string;
  progress?: number;
  message?: string;
  errorMessage?: string;
  hostId?: string;
  createdAt?: string;
  finishedAt?: string;
  updatedAt?: string;
};

const ACTIVE = new Set(["queued", "pending", "running", "paused", "cancelling", "waiting"]);
const FAILED = new Set(["failed", "interrupted", "error"]);

/** Finished work stays in the tray this long. */
export const RECENT_MS = 10 * 60 * 1000;

export function isActiveStatus(status: string) {
  return ACTIVE.has(String(status || "").toLowerCase());
}

export function isFailedStatus(status: string) {
  return FAILED.has(String(status || "").toLowerCase());
}

export function toTrayTask(raw: Record<string, unknown>): TrayTask | null {
  const id = typeof raw.id === "string" ? raw.id : "";
  if (!id) return null;
  const text = (key: string) => (typeof raw[key] === "string" ? (raw[key] as string) : undefined);
  const progress = typeof raw.progress === "number" && Number.isFinite(raw.progress) ? Math.max(0, Math.min(100, Math.round(raw.progress))) : undefined;
  return { id, name: text("name") || id, source: text("source") || "", status: (text("status") || "").toLowerCase(), progress, message: text("message"), errorMessage: text("errorMessage"), hostId: text("hostId"), createdAt: text("createdAt"), finishedAt: text("finishedAt"), updatedAt: text("updatedAt") };
}

function finishedAt(task: TrayTask) {
  const value = Date.parse(task.finishedAt || task.updatedAt || "");
  return Number.isFinite(value) && value > 0 ? value : 0;
}

/**
 * Running first (newest first), then what finished in the last few minutes
 * and was not dismissed.
 */
export function trayView(tasks: readonly TrayTask[], dismissed: ReadonlySet<string>, now: number) {
  const active = tasks.filter((task) => isActiveStatus(task.status)).sort((a, b) => String(b.createdAt || "").localeCompare(String(a.createdAt || "")));
  const recent = tasks
    .filter((task) => !isActiveStatus(task.status) && !dismissed.has(task.id) && now - finishedAt(task) < RECENT_MS)
    .sort((a, b) => finishedAt(b) - finishedAt(a))
    .slice(0, 5);
  return { active, recent };
}

/**
 * Tasks seen running earlier that have now finished: the ones worth a notice.
 * Work that was already done before the tray first looked is not announced.
 */
export function newlyFinished(previouslyActive: ReadonlySet<string>, tasks: readonly TrayTask[]) {
  return tasks.filter((task) => previouslyActive.has(task.id) && !isActiveStatus(task.status));
}

/** Active work split into what runs and what waits on the person (a run that
 * stopped on a confirmation card): the tray says "waiting for you" for those
 * rather than counting them as running. */
export function activeSplit(active: readonly TrayTask[]) {
  const waiting = active.filter((task) => task.status === "waiting").length;
  return { running: active.length - waiting, waiting };
}
