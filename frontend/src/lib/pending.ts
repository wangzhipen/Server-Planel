// "Waiting for me" (plan C-11): everything that needs the signed-in user, in
// one list the inbox and the client's tray both use, each with the one step
// that handles it: acknowledge an alert, approve or decline an AI change or
// an external AI's action, cancel a running Agent rollout or retry the hosts
// a stopped one left.
import { v8Api } from "@/api/v8";
import { isHighRisk, type WaitingAction } from "@/components/inbox-waiting";

export type PendingKind = "alert" | "ai" | "mcp" | "rollout";
/** One step from the list. open shows the item in the panel instead. */
export type PendingAct = "ack" | "approve" | "reject" | "cancel" | "retry" | "open";
export type PendingItem = { id: string; kind: PendingKind; title: string; acts: PendingAct[]; path: string };

export type RolloutTask = { id: string; name: string; status: string; progress?: number; retryOf?: string; errorMessage?: string; createdAt: string; finishedAt?: string };
export type McpApproval = { id: string; tool: string; tokenName?: string; summary?: string; risk?: string; status?: string };
export type PendingAlert = { id: string; title: string; level?: string; state?: string; ackBy?: string };

/** The name the security batch gives an Agent rollout (internal/security BatchActions). */
export const ROLLOUT_NAME = "升级 Agent 到面板版本";
const STOPPED = new Set(["failed", "interrupted"]);
const RUNNING = new Set(["queued", "running", "pending"]);
/** A stopped rollout older than this is left to the task list. */
export const ROLLOUT_STALE_MS = 3 * 24 * 3600_000;

/**
 * The rollouts that need the user: one still running (it can be cancelled)
 * and one that stopped with hosts left, not retried since (the rest can be
 * retried). A rollout someone retried is followed by its retry instead.
 */
export function rolloutsNeedingYou(tasks: readonly RolloutTask[], now: number): RolloutTask[] {
  const retried = new Set(tasks.map((task) => task.retryOf).filter(Boolean) as string[]);
  return tasks.filter((task) => {
    if (!task.name.includes(ROLLOUT_NAME) || retried.has(task.id)) return false;
    if (RUNNING.has(task.status)) return true;
    if (!STOPPED.has(task.status)) return false;
    const at = Date.parse(task.finishedAt || task.createdAt);
    return Number.isFinite(at) && now - at < ROLLOUT_STALE_MS;
  });
}

export function loadRollouts(signal?: AbortSignal) {
  const query = new URLSearchParams({ source: "security", q: ROLLOUT_NAME, since: "4d", limit: "30" });
  return v8Api.call<{ tasks?: RolloutTask[] }>("GET", `/api/v8/tasks?${query}`, undefined, { signal }).then((response) => rolloutsNeedingYou(response.tasks || [], Date.now()));
}

export function loadMcpApprovals(signal?: AbortSignal) {
  return v8Api.call<{ approvals?: McpApproval[] }>("GET", "/api/v8/mcp/approvals", undefined, { signal }).then((response) => (response.approvals || []).filter((item) => item.status === "pending"));
}

type Words = (key: string, values?: Record<string, string | number>) => string;

/** The firing alerts nobody acknowledged. */
export function unackedAlerts(events: readonly PendingAlert[]) {
  return events.filter((event) => event.state === "firing" && !event.ackBy);
}

/**
 * The list in the order to handle it: what an AI or a person waits on first,
 * then stopped rollouts, alerts, running rollouts. limit keeps the tray menu
 * short. Titles are cut, never the ids.
 */
export function pendingItems(input: { alerts: readonly PendingAlert[]; waiting: readonly WaitingAction[]; approvals: readonly McpApproval[]; rollouts: readonly RolloutTask[] }, t: Words, limit = 12): PendingItem[] {
  const cut = (text: string) => { const line = text.split("\n").find((part) => part.trim()) || ""; return line.length > 72 ? `${line.slice(0, 71)}…` : line; };
  const items: PendingItem[] = [];
  for (const item of input.waiting) {
    // A high-risk change is confirmed twice, in the window, never from the list.
    items.push({ id: item.id, kind: "ai", title: t(isHighRisk(item) ? "pending.aiHigh" : "pending.ai", { what: cut(item.summary || item.tool) }), acts: isHighRisk(item) ? ["open", "reject"] : ["approve", "reject", "open"], path: `/?waiting=${encodeURIComponent(item.id)}` });
  }
  for (const item of input.approvals) {
    items.push({ id: item.id, kind: "mcp", title: t("pending.mcp", { who: cut(item.tokenName || "MCP"), what: cut(item.summary || item.tool) }), acts: ["approve", "reject", "open"], path: "/mcp" });
  }
  for (const task of input.rollouts.filter((entry) => STOPPED.has(entry.status))) {
    items.push({ id: task.id, kind: "rollout", title: t("pending.rolloutStopped"), acts: ["retry", "open"], path: `/tasks?task=${encodeURIComponent(task.id)}` });
  }
  for (const alert of input.alerts) {
    items.push({ id: alert.id, kind: "alert", title: t(alert.level === "critical" ? "pending.alertCritical" : "pending.alert", { what: cut(alert.title) }), acts: ["ack", "open"], path: `/alerts?event=${encodeURIComponent(alert.id)}` });
  }
  for (const task of input.rollouts.filter((entry) => RUNNING.has(entry.status))) {
    items.push({ id: task.id, kind: "rollout", title: t("pending.rolloutRunning", { n: Math.round(task.progress || 0) }), acts: ["cancel", "open"], path: `/tasks?task=${encodeURIComponent(task.id)}` });
  }
  return items.slice(0, limit);
}

/** Whether an act may be taken on an item from the list (the tray asks for any). */
export function actAllowed(item: PendingItem | undefined, act: string): act is PendingAct {
  return Boolean(item && (item.acts as string[]).includes(act));
}

/** Carries out one act. open is left to the caller, who navigates. Returns the result line. */
export async function runPendingAct(item: PendingItem, act: PendingAct, t: Words): Promise<{ ok: boolean; text: string }> {
  const id = encodeURIComponent(item.id);
  switch (`${item.kind}:${act}`) {
    case "alert:ack":
      await v8Api.call("POST", `/api/v8/alert-center/events/${id}/ack`);
      return { ok: true, text: t("pending.acked") };
    case "ai:approve": {
      const response = await v8Api.call<{ action?: { status?: string; error?: string } }>("POST", `/api/v8/ai/waiting/${id}/confirm`, { highRisk: false });
      const action = response.action || {};
      return action.status === "success" ? { ok: true, text: t("pending.done") } : { ok: false, text: t("pending.failed", { error: String(action.error || "").slice(0, 160) }) };
    }
    case "ai:reject":
      await v8Api.call("POST", `/api/v8/ai/waiting/${id}/reject`);
      return { ok: true, text: t("pending.rejected") };
    case "mcp:approve":
    case "mcp:reject":
      await v8Api.call("POST", `/api/v8/mcp/approvals/${id}`, { approve: act === "approve" });
      return { ok: true, text: t(act === "approve" ? "pending.approved" : "pending.rejected") };
    case "rollout:cancel":
      await v8Api.call("POST", `/api/v8/tasks/${id}/cancel`);
      return { ok: true, text: t("pending.cancelled") };
    case "rollout:retry":
      await v8Api.call("POST", `/api/v8/tasks/${id}/retry`);
      return { ok: true, text: t("pending.retried") };
    default:
      return { ok: false, text: t("pending.gone") };
  }
}
