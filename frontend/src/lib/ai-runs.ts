// AI runs as background work (plan I6): the run history the server keeps
// (A1) mapped onto what the task tray and task center show. Kept free of
// React for testing.
import type { TrayTask } from "@/lib/task-tray";

export type AIRunTodo = { title: string; status: string };

export type AIRun = {
  id: string;
  conversationId?: string;
  hostId?: string;
  kind?: string;
  title: string;
  status: string;
  steps: number;
  waiting: number;
  todo?: { items?: AIRunTodo[]; done?: number; total?: number } | null;
  tokens: number;
  error?: string;
  startedAt: string;
  updatedAt: string;
  finishedAt?: string;
  live?: boolean;
};

export type AIRunStep = { seq: number; tool: string; status: string; mutating: boolean; verified?: string; risk?: string; summary?: string; startedAt: string; durationMs: number };

/** A waiting or paused run stays open business for this long after its last step. */
const OPEN_FOR_MS = 24 * 60 * 60 * 1000;

/** The run's checklist: how far it is, and the step it is on. */
export function runChecklist(run: Pick<AIRun, "todo">) {
  const raw = run.todo?.items;
  const items = Array.isArray(raw) ? raw.filter((item) => item && typeof item.title === "string") : [];
  if (!items.length) return undefined;
  const done = items.filter((item) => item.status === "done" || item.status === "skipped").length;
  const current = items.find((item) => item.status === "in_progress") || items.find((item) => item.status === "pending");
  return { done, total: items.length, current: current?.title, items };
}

/** What the run is doing in the tray's terms: running (also after a panel
 * restart, which it continues by itself), waiting for a confirmation,
 * paused, or finished one way or another. */
export function runState(run: Pick<AIRun, "status" | "updatedAt">, now: number): string {
  const status = String(run.status || "").toLowerCase();
  const open = now - (Date.parse(run.updatedAt || "") || 0) < OPEN_FOR_MS;
  switch (status) {
    case "running":
    case "interrupted":
      return "running";
    case "waiting":
    case "paused":
      // A card nobody answered or a pause nobody continued stops counting as
      // open after a day; the run stays in the task center.
      return open ? status : "stopped";
    case "done":
      return "completed";
    case "attention":
      return "failed";
    default:
      return status;
  }
}

export type RunGroup = "active" | "waiting" | "done";

/** The Agent panel's run list (plan CA4): running or paused, waiting for a
 * confirmation, and finished; newest first, as the history comes. */
export function groupRuns(runs: AIRun[], now: number): Record<RunGroup, AIRun[]> {
  const groups: Record<RunGroup, AIRun[]> = { active: [], waiting: [], done: [] };
  for (const run of runs) {
    const state = runState(run, now);
    if (state === "waiting") groups.waiting.push(run);
    else if (state === "running" || state === "paused") groups.active.push(run);
    else groups.done.push(run);
  }
  return groups;
}

/** Whether pause, continue and stop apply. */
export function runActions(run: Pick<AIRun, "status" | "live">) {
  const status = String(run.status || "").toLowerCase();
  return {
    pause: status === "running" && Boolean(run.live),
    // The server continues these under the same id with a note on what ran;
    // after an interrupted change the model is told to check first.
    resume: !run.live && ["paused", "interrupted", "attention", "failed"].includes(status),
    cancel: status === "running" || status === "waiting" || status === "paused" || status === "interrupted",
  };
}

export const AI_TASK_PREFIX = "ai:";

export type AIRunTask = TrayTask & { run: AIRun };

/** One run as a tray entry. Its id is prefixed so it never meets a task id. */
export function runToTray(run: AIRun, now: number): AIRunTask {
  const list = runChecklist(run);
  return {
    id: AI_TASK_PREFIX + run.id,
    name: run.title || run.id,
    source: "ai",
    status: runState(run, now),
    progress: list && list.total ? Math.round((list.done / list.total) * 100) : undefined,
    message: list?.current,
    errorMessage: run.error,
    hostId: run.hostId,
    createdAt: run.startedAt,
    updatedAt: run.updatedAt,
    finishedAt: run.finishedAt,
    run,
  };
}

/** Runs from the history response, newest first; diagnostics have their own page. */
export function parseRuns(raw: unknown): AIRun[] {
  const list = raw && Array.isArray((raw as { runs?: unknown }).runs) ? (raw as { runs: unknown[] }).runs : [];
  return list
    .filter((item): item is AIRun => Boolean(item) && typeof (item as AIRun).id === "string")
    .filter((item) => !String(item.conversationId || "").startsWith("diagnostic:"))
    .map((item) => ({ ...item, steps: Number(item.steps) || 0, waiting: Number(item.waiting) || 0, tokens: Number(item.tokens) || 0, title: String(item.title || ""), status: String(item.status || "") }))
    .sort((a, b) => String(b.startedAt || "").localeCompare(String(a.startedAt || "")));
}
