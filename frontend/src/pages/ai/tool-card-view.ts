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

export function isPanelApproval(tool: ToolCall) {
  return record(tool.result).adminApproval === true || ["panel_api_batch", "panel_api_call", "plan_submit"].includes(tool.toolName);
}

/** Use the server receipt only. A failed plan can still contain completed changes. */
export function panelSteps(tool: ToolCall) {
  if (!isPanelApproval(tool)) return [];
  const outer = record(tool.result);
  const raw = record(outer.result).steps ?? outer.steps;
  if (!Array.isArray(raw)) return [];
  return raw.map((value, i) => {
    const step = record(value);
    const result = record(step.result);
    const body = record(result.result);
    const pending = step.pending === true || result.status === 202 || body.pending === true || (Boolean(body.taskId || body.jobId) && ["pending", "running", "queued", "started"].includes(String(body.status ?? body.state ?? "")));
    const status = pending ? "unknown" : step.status === "success" && step.verified !== false ? "success" : step.status === "skipped" ? "skipped" : step.status === "failed" || step.verified === false ? "failed" : "unknown";
    return {
      index: i + 1,
      operation: String(step.operation || step.tool || "—"),
      host: String(step.hostId || ""),
      pending,
      taskId: String(step.taskId || body.taskId || ""),
      error: String(step.verification && pending ? step.verification : step.error || ""),
      status,
    };
  });
}

export function batchPreview(tool: ToolCall) {
  const rows = record(tool.result).preview;
  if (tool.toolName !== "panel_api_batch" || tool.status !== "confirmation_required" || tool.resolution || !Array.isArray(rows) || rows.length < 2 || rows.length > 20) return [];
  const steps = rows.map((item) => record(item));
  if (!steps.every((row) => typeof row.operation === "string" && row.operation && typeof row.detail === "string" && row.detail && (row.risk === "L2" || row.risk === "L3"))) return [];
  return steps.map((row) => ({ operation: String(row.operation), risk: String(row.risk), host: String(row.hostId || ""), detail: String(row.detail), warning: String(row.warning || "") }));
}

export function skippedBatch(tool: ToolCall) {
  if (tool.status !== "failed" && tool.resolution !== "failed") return;
  const outer = record(tool.result);
  const retry = record(outer.remaining ?? record(outer.result).remaining);
  const rows = panelSteps(tool);
  const skipped = rows.filter((r) => r.status === "skipped");
  if (!skipped.length || rows.some((r) => r.pending || r.status === "unknown") || !Array.isArray(retry.steps) || retry.steps.length !== skipped.length) return;
  const steps = retry.steps.map(record);
  if (!steps.every((s, i) => s.tool === "panel_api_call" && record(s.arguments).operation === skipped[i].operation)) return;
  return { steps, title: String(retry.title || ""), hostId: String(retry.hostId || "") };
}
