// What one tool card shows (plan I11): the same parts in the same order for
// every tool — what will change (before approval) or what changed (after),
// the result, the check made after the change, and whether and how it can be
// undone. Kept free of React for testing.
import { changeFacts, record, resultText, type ToolCall } from "@/pages/ai/transcript";

/** One of the four steps a change goes through: plan, preview, run, read-back. */
export type ChangeStep = "done" | "current" | "failed" | "skipped" | "waiting";
export type ChangeSteps = { plan: ChangeStep; preview: ChangeStep; run: ChangeStep; readBack: ChangeStep };

export type ToolCardView = {
  pending: boolean;
  running: boolean;
  failed: boolean;
  summary: string;
  firstLine: string;
  command: string;
  exitCode?: number;
  hostId: string;
  destructive: boolean;
  autoApproved: boolean;
  /** The change as it was reviewed, kept on the card after it ran. */
  changes?: string;
  /** What the tool returned (the error when it failed). */
  result: string;
  /** The check made after the change. */
  check?: { ok: boolean; detail?: string };
  /** Before approval: whether the change can be undone afterwards. */
  undoPreview?: { available: boolean; reason?: string };
  /** After it ran: why it cannot be undone. */
  notUndoable?: string;
  changeId?: string;
  /** For a change (not a plain read): where it stands in plan → preview → run → read-back. */
  steps?: ChangeSteps;
};

export function toolCardView(tool: ToolCall): ToolCardView {
  const data = record(tool.result);
  const pending = tool.status === "confirmation_required" && !tool.resolution;
  const running = tool.resolution === "running";
  const failed = tool.status === "failed" || tool.resolution === "failed";
  const summary = typeof data.summary === "string" ? data.summary : "";
  const facts = changeFacts(tool);
  const change = data.change ? record(data.change) : data;
  const preview = record(data.undo);
  const done = !pending && !running && !failed;
  const view: ToolCardView = {
    pending,
    running,
    failed,
    summary,
    firstLine: summary.split("\n", 1)[0],
    command: typeof data.command === "string" ? data.command : "",
    hostId: String(data.hostId || tool.host || ""),
    destructive: String(data.risk || "").toUpperCase() === "L3",
    autoApproved: data.autoApproved === true,
    result: pending || running ? "" : (failed && typeof data.detail === "string" && data.detail) || resultText(tool.result),
  };
  if (typeof data.exitCode === "number") view.exitCode = data.exitCode;
  // A one-line summary is already the card's subtitle; a longer one (a diff,
  // a list of objects) is kept as its own part after the change ran.
  if (!pending && summary.includes("\n")) view.changes = summary;
  if (done && facts.verified !== undefined) view.check = { ok: facts.verified, ...(facts.verification ? { detail: facts.verification } : {}) };
  if (pending && typeof preview.available === "boolean") view.undoPreview = { available: preview.available, ...(typeof preview.reason === "string" && preview.reason ? { reason: preview.reason } : {}) };
  if (done && !tool.undone && facts.undoReason) view.notUndoable = facts.undoReason;
  if (typeof change.changeId === "string" && change.changeId) view.changeId = change.changeId;
  if (pending || tool.resolution || view.autoApproved || view.check || view.changeId) view.steps = changeSteps(tool, view);
  return view;
}

/** The four steps of a change as the card shows them. A change approved by a
 * rule skips the preview; one rejected or expired never runs; a run with no
 * read-back declared shows that step skipped rather than passed. */
export function changeSteps(tool: ToolCall, view: Pick<ToolCardView, "pending" | "running" | "failed" | "autoApproved" | "check">): ChangeSteps {
  const stopped = tool.resolution === "rejected" || tool.resolution === "expired";
  const preview: ChangeStep = view.pending ? "current" : view.autoApproved ? "skipped" : "done";
  if (view.pending) return { plan: "done", preview, run: "waiting", readBack: "waiting" };
  if (stopped) return { plan: "done", preview: "done", run: "skipped", readBack: "skipped" };
  if (view.running) return { plan: "done", preview, run: "current", readBack: "waiting" };
  if (view.failed) return { plan: "done", preview, run: "failed", readBack: "skipped" };
  return { plan: "done", preview, run: "done", readBack: view.check ? (view.check.ok ? "done" : "failed") : "skipped" };
}
