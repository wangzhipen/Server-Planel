// The chat's side panel (AG5): what the conversation's latest run is doing
// and the files its runs changed. GET /api/v8/ai/conversations/{id}/panel
// gives it in one go (internal/ai/run_panel.go); while a run works, the
// transcript's tool results say when to fetch it again. Kept free of React
// for testing.
import { parseRuns, runChecklist, type AIRun, type AIRunTodo } from "@/lib/ai-runs";

export type PanelFile = {
  workspaceId: string;
  path: string;
  /** A added, M modified, D deleted, R moved to toPath. */
  kind: "A" | "M" | "D" | "R";
  toPath?: string;
  added: number;
  removed: number;
  changeIds: string[];
  updatedAt: string;
};

export type PanelWorkspace = { id: string; hostId: string; root: string; git: boolean; writable: boolean };

export type RunPanel = {
  run?: AIRun;
  runs: number;
  compactions: number;
  files: PanelFile[];
  added: number;
  removed: number;
  workspaces: PanelWorkspace[];
};

export const EMPTY_PANEL: RunPanel = { runs: 0, compactions: 0, files: [], added: 0, removed: 0, workspaces: [] };

function list(value: unknown): Record<string, unknown>[] {
  return Array.isArray(value) ? value.filter((item): item is Record<string, unknown> => Boolean(item) && typeof item === "object") : [];
}

export function parsePanel(raw: unknown): RunPanel {
  const panel = raw && typeof raw === "object" ? ((raw as { panel?: unknown }).panel as Record<string, unknown> | undefined) : undefined;
  if (!panel || typeof panel !== "object") return EMPTY_PANEL;
  const run = panel.run ? parseRuns({ runs: [panel.run] })[0] : undefined;
  const files = list(panel.files)
    .filter((item) => typeof item.path === "string")
    .map((item) => ({
      workspaceId: String(item.workspaceId || ""),
      path: String(item.path),
      kind: (["A", "M", "D", "R"].includes(String(item.kind)) ? item.kind : "M") as PanelFile["kind"],
      toPath: item.toPath ? String(item.toPath) : undefined,
      added: Number(item.added) || 0,
      removed: Number(item.removed) || 0,
      changeIds: Array.isArray(item.changeIds) ? item.changeIds.map(String) : [],
      updatedAt: String(item.updatedAt || ""),
    }));
  const workspaces = list(panel.workspaces).map((item) => ({ id: String(item.id || ""), hostId: String(item.hostId || ""), root: String(item.root || ""), git: Boolean(item.git), writable: Boolean(item.writable) }));
  return { run, runs: Number(panel.runs) || 0, compactions: Number(panel.compactions) || 0, files, added: Number(panel.added) || 0, removed: Number(panel.removed) || 0, workspaces };
}

/** Tools whose success changes what the panel lists. */
export const PANEL_TOOLS = new Set(["code_edit", "code_multi_edit", "code_write", "code_move", "code_delete", "ws_revert", "ws_open", "project_to_workspace", "preview_start", "preview_stop", "git_commit", "git_pull", "git_branch", "todo_update"]);

type ToolLike = { tool?: { toolName: string; status: string; result?: unknown } };

/** A key that changes whenever a tool finished that the panel shows the
 * effect of, so the panel fetches again. */
export function panelTick(items: ToolLike[]): string {
  let count = 0;
  let last = "";
  for (const item of items) {
    const tool = item.tool;
    if (tool && PANEL_TOOLS.has(tool.toolName) && tool.status === "success") {
      count++;
      last = tool.toolName;
    }
  }
  return `${count}:${last}`;
}

export type PanelBrowser = { url: string; title: string; problems: number };

/** The page the AI browser (DA2) is on: the last browser tool that said
 * where it was, until it closed the window. */
export function panelBrowser(items: ToolLike[]): PanelBrowser | undefined {
  for (let index = items.length - 1; index >= 0; index--) {
    const tool = items[index].tool;
    if (!tool || !tool.toolName.startsWith("browser_") || tool.status !== "success") continue;
    if (tool.toolName === "browser_close") return undefined;
    const result = tool.result && typeof tool.result === "object" ? (tool.result as Record<string, unknown>) : undefined;
    if (!result || typeof result.url !== "string" || !result.url) continue;
    return { url: result.url, title: typeof result.title === "string" ? result.title : "", problems: Array.isArray(result.problems) ? result.problems.length : 0 };
  }
  return undefined;
}

/** The newest checklist: the transcript's last todo_update while the run
 * works, otherwise what the run stored. */
export function panelChecklist(items: ToolLike[], run?: AIRun): { done: number; total: number; items: AIRunTodo[] } | undefined {
  for (let index = items.length - 1; index >= 0; index--) {
    const tool = items[index].tool;
    if (tool?.toolName !== "todo_update" || tool.status !== "success") continue;
    const result = tool.result && typeof tool.result === "object" ? (tool.result as { items?: unknown }).items : undefined;
    const todos = list(result).filter((item) => typeof item.title === "string").map((item) => ({ title: String(item.title), status: String(item.status || "pending") }));
    if (todos.length) return runChecklist({ todo: { items: todos } });
  }
  return run ? runChecklist(run) : undefined;
}

/** Whether the panel opens by itself: the user's last choice, else only when
 * there is work to show (files changed, or a checklist). Plain questions keep
 * the chat quiet. */
export function panelOpenByDefault(choice: string | null, panel: RunPanel, hasChecklist: boolean): boolean {
  if (choice === "open") return true;
  if (choice === "closed") return false;
  return panel.files.length > 0 || hasChecklist;
}

/** The files of one workspace, for reverting them together. */
export function changeIdsByWorkspace(files: PanelFile[]): Map<string, string[]> {
  const out = new Map<string, string[]>();
  for (const file of files) {
    if (!file.workspaceId) continue;
    out.set(file.workspaceId, [...(out.get(file.workspaceId) || []), ...file.changeIds]);
  }
  return out;
}

/** How long the run has been going, or went. */
export function runElapsedMs(run: Pick<AIRun, "startedAt" | "finishedAt" | "updatedAt" | "live">, now: number): number {
  const start = Date.parse(run.startedAt || "");
  if (!start) return 0;
  const end = run.live ? now : Date.parse(run.finishedAt || "") || Date.parse(run.updatedAt || "") || now;
  return Math.max(0, end - start);
}
