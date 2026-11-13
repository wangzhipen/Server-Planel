// The client's side of the Agent's client tools (plan CA2, CA3). The native
// tools run in the program behind a native question each time; local_open
// sets up the workspace in this window: it opens pages, a host's terminal,
// files or monitor, and saved port forwards (which keep their own native
// question). It only opens and fills in; it never submits anything or types
// into a terminal.
import { useEffect, useRef } from "react";
import { desktopPost, type DesktopActions } from "@/lib/desktop";
import { registerClientToolHost, type ClientToolOutcome } from "@/lib/client-tools";
import { onNativeEvent, type ForwardState, type NativeState } from "@/desktop/native";

export const NATIVE_CLIENT_TOOLS = ["local_net_check", "local_screenshot", "local_file_attach", "local_clipboard_read"] as const;
export const OPEN_LIMIT = 4;
/** The program asks, then runs; a screenshot can take a while to frame. */
export const NATIVE_TOOL_WAIT_MS = 150_000;

type Place = "tab" | "split" | "window";
export type OpenStep = { kind: "open"; path: string; place: Place } | { kind: "forward"; forward: ForwardState };
export type OpenPlan = { steps: OpenStep[]; skipped: string[] };

const hostKinds: Record<string, string> = { terminal: "/terminal", files: "/files", monitor: "/monitor", logs: "/diagnostic" };

function text(value: unknown) {
  return typeof value === "string" ? value.trim() : "";
}

/** A panel page the Agent may open: a path inside the panel, nothing that
 * leaves it or ends the session. */
export function safePagePath(value: string) {
  if (!value.startsWith("/") || value.length > 300) return "";
  if (value.includes("//") || value.includes("\\") || value.includes("..") || /[\s<>"'`]/.test(value)) return "";
  if (/^\/(login|logout|setup)(?:[/?#]|$)/.test(value)) return "";
  return value;
}

/** What local_open will do, item by item; anything it cannot do is named. */
export function planOpen(args: Record<string, unknown>, forwards: readonly ForwardState[]): OpenPlan {
  const items = Array.isArray(args.items) ? args.items : [];
  const plan: OpenPlan = { steps: [], skipped: [] };
  for (const raw of items) {
    const item = raw && typeof raw === "object" ? raw as Record<string, unknown> : {};
    const kind = text(item.kind);
    const label = kind || "?";
    if (plan.steps.length >= OPEN_LIMIT) {
      plan.skipped.push(`${label}: more than ${OPEN_LIMIT} items`);
      continue;
    }
    const place: Place = item.place === "split" || item.place === "window" ? item.place : "tab";
    if (kind === "page") {
      const path = safePagePath(text(item.path));
      if (path) plan.steps.push({ kind: "open", path, place });
      else plan.skipped.push(`page: not a panel path (${text(item.path).slice(0, 80) || "empty"})`);
    } else if (hostKinds[kind]) {
      const hostId = text(item.hostId);
      if (hostId && hostId.length <= 200) plan.steps.push({ kind: "open", path: `${hostKinds[kind]}?hostId=${encodeURIComponent(hostId)}`, place });
      else plan.skipped.push(`${kind}: no hostId`);
    } else if (kind === "forward") {
      const wanted = text(item.forward).toLowerCase();
      const forward = wanted ? forwards.find((entry) => entry.id.toLowerCase() === wanted || (entry.name || "").toLowerCase() === wanted) : undefined;
      if (forward) plan.steps.push({ kind: "forward", forward });
      else plan.skipped.push(`forward: no saved forward named ${wanted || "(empty)"}`);
    } else {
      plan.skipped.push(`${label}: unknown kind`);
    }
  }
  return plan;
}

/** Carries the plan out and says what happened, for the model. */
export function runOpen(plan: OpenPlan, actions: Pick<DesktopActions, "openTab" | "splitWith">): ClientToolOutcome {
  const lines: string[] = [];
  for (const step of plan.steps) {
    if (step.kind === "forward") {
      const { forward } = step;
      const label = `${forward.name || forward.id} (127.0.0.1:${forward.localPort} → ${forward.hostName || forward.hostId}:${forward.port})`;
      if (forward.enabled) {
        lines.push(`forward ${label}: already on`);
      } else {
        desktopPost({ t: "forwardToggle", id: forward.id, on: true });
        lines.push(`forward ${label}: asked to turn on (the user confirms it in the client)`);
      }
      continue;
    }
    if (step.place === "split") actions.splitWith(step.path);
    else if (step.place === "window") desktopPost({ t: "window", path: step.path });
    else actions.openTab(step.path);
    lines.push(`opened ${step.path} (${step.place})`);
  }
  for (const skipped of plan.skipped) lines.push(`skipped ${skipped}`);
  return plan.steps.length ? { ok: true, content: lines.join("\n") } : { ok: false, error: lines.join("; ").slice(0, 200) || "nothing to open" };
}

/** A token for a tool the user asked for in the client itself (not the model), in the form the program takes. */
export function localToken() {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return `ct_${Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("")}`;
}

/** Asks the program to run one native tool and waits for its answer. */
export function runNativeTool(tool: string, token: string, args: Record<string, unknown>, wait = NATIVE_TOOL_WAIT_MS): Promise<ClientToolOutcome> {
  return new Promise((resolve) => {
    let settled = false;
    const finish = (outcome: ClientToolOutcome) => {
      if (settled) return;
      settled = true;
      stop();
      window.clearTimeout(timer);
      resolve(outcome);
    };
    const stop = onNativeEvent((event) => {
      if (event.t !== "clientToolResult" || event.id !== token) return;
      finish({ ok: event.ok === true, content: text(event.content) || undefined, error: text(event.error) || undefined, image: text(event.image) || undefined });
    });
    const timer = window.setTimeout(() => finish({ ok: false, error: "timeout" }), wait);
    desktopPost({ t: "clientTool", id: token, tool, args });
  });
}

/** Registers the client tools while the main window's shell is mounted. */
export function useClientToolHost(actions: DesktopActions, native: NativeState, enabled: boolean) {
  const latest = useRef({ actions, forwards: native.forwards });
  latest.current = { actions, forwards: native.forwards };
  useEffect(() => {
    if (!enabled) return undefined;
    return registerClientToolHost({
      tools: [...NATIVE_CLIENT_TOOLS, "local_open"],
      run: async (tool, token, args) => {
        if (tool === "local_open") return runOpen(planOpen(args, latest.current.forwards), latest.current.actions);
        return runNativeTool(tool, token, args);
      },
    });
  }, [enabled]);
}
