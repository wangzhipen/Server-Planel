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

/** parentId and branch are set on a worktree (DA10). */
export type PanelWorkspace = { id: string; hostId: string; root: string; git: boolean; writable: boolean; parentId?: string; branch?: string };

/** Where a sub-agent that changes files worked (DA10). */
export type AgentWorktree = { workspaceId: string; branch: string };

function parseWorktree(value: unknown): AgentWorktree | undefined {
  if (!value || typeof value !== "object") return undefined;
  const item = value as Record<string, unknown>;
  return typeof item.workspaceId === "string" && item.workspaceId ? { workspaceId: item.workspaceId, branch: String(item.branch || "") } : undefined;
}

/** The conversation's worktrees, and the workspace each was made from. */
export function panelWorktrees(workspaces: PanelWorkspace[]): Array<PanelWorkspace & { parent?: PanelWorkspace }> {
  return workspaces.filter((ws) => ws.parentId).map((ws) => ({ ...ws, parent: workspaces.find((item) => item.id === ws.parentId) }));
}

/** One of the latest run's sub-agents (DA5). */
export type PanelAgent = {
  id: string;
  agent: string;
  title: string;
  status: AgentStatus;
  writes: boolean;
  tools: number;
  lastTool?: string;
  worktree?: AgentWorktree;
  tokens: number;
  budget: number;
  startedAt: string;
  finishedAt?: string;
  error?: string;
};

export const AGENT_STATUSES = ["queued", "running", "done", "failed", "stopped", "over_budget", "timeout"] as const;
export type AgentStatus = (typeof AGENT_STATUSES)[number];

export function agentStatus(value: unknown): AgentStatus {
  return (AGENT_STATUSES as readonly string[]).includes(String(value)) ? (value as AgentStatus) : "failed";
}

/** A sub-agent that has not finished yet. */
export function agentActive(agent: { status: AgentStatus }): boolean {
  return agent.status === "queued" || agent.status === "running";
}

export type RunPanel = {
  run?: AIRun;
  runs: number;
  compactions: number;
  files: PanelFile[];
  added: number;
  removed: number;
  workspaces: PanelWorkspace[];
  agents: PanelAgent[];
  /** Edits waiting for review in this conversation (DA7). */
  staged: number;
};

export const EMPTY_PANEL: RunPanel = { runs: 0, compactions: 0, files: [], added: 0, removed: 0, workspaces: [], agents: [], staged: 0 };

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
  const workspaces = list(panel.workspaces).map((item) => ({ id: String(item.id || ""), hostId: String(item.hostId || ""), root: String(item.root || ""), git: Boolean(item.git), writable: Boolean(item.writable), parentId: item.parentId ? String(item.parentId) : undefined, branch: item.branch ? String(item.branch) : undefined }));
  const agents = list(panel.agents)
    .filter((item) => typeof item.id === "string" && item.id)
    .map((item) => ({
      id: String(item.id),
      agent: String(item.agent || ""),
      title: String(item.title || ""),
      status: agentStatus(item.status),
      writes: Boolean(item.writes),
      tools: Number(item.tools) || 0,
      lastTool: item.lastTool ? String(item.lastTool) : undefined,
      worktree: parseWorktree(item.worktree),
      tokens: Number(item.tokens) || 0,
      budget: Number(item.budget) || 0,
      startedAt: String(item.startedAt || ""),
      finishedAt: item.finishedAt ? String(item.finishedAt) : undefined,
      error: item.error ? String(item.error) : undefined,
    }));
  return { run, runs: Number(panel.runs) || 0, compactions: Number(panel.compactions) || 0, files, added: Number(panel.added) || 0, removed: Number(panel.removed) || 0, workspaces, agents, staged: Number(panel.staged) || 0 };
}

/** Tools whose success changes what the panel lists. */
export const PANEL_TOOLS = new Set(["code_edit", "code_multi_edit", "code_write", "code_move", "code_delete", "ws_revert", "ws_open", "project_to_workspace", "preview_start", "preview_stop", "git_commit", "git_pull", "git_branch", "todo_update", "term_open", "term_close", "memory_save", "agent_task", "ws_worktree", "ws_worktree_merge", "ws_worktree_discard"]);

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
  return panel.files.length > 0 || panel.staged > 0 || hasChecklist || panel.agents.some(agentActive);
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

/** A terminal of one of the conversation's workspaces (DA3). */
export type PanelTerminal = { workspaceId: string; id: string; name: string; shell: string; dir: string; alive: boolean; exit?: number; closed?: string; runId: string };

/** GET /api/v8/ai/workspaces/{id}/terminals, newest first. */
export function parseTerminals(workspaceId: string, data: unknown): PanelTerminal[] {
  const terminals = data && typeof data === "object" ? (data as { terminals?: unknown }).terminals : undefined;
  return list(terminals)
    .filter((item) => typeof item.id === "string" && item.id)
    .map((item) => ({
      terminal: {
        workspaceId,
        id: String(item.id),
        name: String(item.name || ""),
        shell: String(item.shell || ""),
        dir: String(item.dir || ""),
        alive: Boolean(item.alive),
        exit: typeof item.exit === "number" ? item.exit : undefined,
        closed: typeof item.closed === "string" && item.closed ? item.closed : undefined,
        runId: String(item.runId || ""),
      },
      created: Number(item.created) || 0,
    }))
    .sort((a, b) => b.created - a.created)
    .map((item) => item.terminal);
}

export type TerminalRead = { text: string; next: number; fresh: boolean; alive: boolean; exit?: number; closed?: string; waiting?: "password" | "shell" | "input" };

/** GET …/terminals/{termId}: the output since the asked offset. */
export function parseTerminalRead(data: unknown): TerminalRead {
  const raw = data && typeof data === "object" ? (data as { terminal?: unknown }).terminal : undefined;
  const item = raw && typeof raw === "object" ? (raw as Record<string, unknown>) : {};
  const waiting = item.waiting === "password" || item.waiting === "shell" || item.waiting === "input" ? item.waiting : undefined;
  return {
    text: typeof item.text === "string" ? item.text : "",
    next: Number(item.next) || 0,
    fresh: Boolean(item.fresh),
    alive: Boolean(item.alive),
    exit: typeof item.exit === "number" ? item.exit : undefined,
    closed: typeof item.closed === "string" && item.closed ? item.closed : undefined,
    waiting,
  };
}

/** How much terminal text the panel keeps. */
export const TERMINAL_KEEP = 60_000;

/** The shown text after a read: a fresh read replaces it, others add to it;
 * only the last TERMINAL_KEEP characters stay, from a line start. */
export function appendTerminal(shown: string, read: Pick<TerminalRead, "text" | "fresh">): string {
  const text = read.fresh ? read.text : shown + read.text;
  if (text.length <= TERMINAL_KEEP) return text;
  const cut = text.slice(text.length - TERMINAL_KEEP);
  const line = cut.indexOf("\n");
  return line >= 0 && line < 2000 ? cut.slice(line + 1) : cut;
}

/** A workspace's instruction files and remembered facts (DA4). */
export type ProjectMemory = {
  files: Array<{ path: string; size: number; truncated: boolean }>;
  memories: Array<{ id: string; content: string; source: "user" | "assistant"; updatedAt: string }>;
  limit: number;
};

/** GET /api/v8/ai/workspaces/{id}/memories. */
export function parseProjectMemory(data: unknown): ProjectMemory {
  const item = data && typeof data === "object" ? (data as Record<string, unknown>) : {};
  return {
    files: list(item.files).filter((file) => typeof file.path === "string" && file.path).map((file) => ({ path: String(file.path), size: Number(file.size) || 0, truncated: Boolean(file.truncated) })),
    memories: list(item.memories)
      .filter((memory) => typeof memory.id === "string" && typeof memory.content === "string")
      .map((memory) => ({ id: String(memory.id), content: String(memory.content), source: memory.source === "user" ? ("user" as const) : ("assistant" as const), updatedAt: String(memory.updatedAt || "") })),
    limit: Number(item.limit) || 200,
  };
}

/** The page is following sub-agents at work: the run said it started them,
 * or the panel lists one still running. The panel then fetches every few
 * seconds until they finish. */
export function agentsLive(items: Array<{ pending?: boolean; status?: string }>, panel: RunPanel): boolean {
  return items.some((item) => item.pending && item.status === "agents_started") || panel.agents.some(agentActive);
}

/** One row of agent_task's result, as the transcript card shows it. */
export type AgentResultRow = { id: string; agent: string; title: string; status: AgentStatus; answer: string; tokens: number; elapsedMs: number; tools: string[]; truncated?: boolean; error?: string; worktree?: AgentWorktree };

/** The rows of an agent_task result, wherever the card keeps them. */
export function agentResultRows(result: unknown): AgentResultRow[] {
  const data = result && typeof result === "object" ? (result as Record<string, unknown>) : {};
  const inner = Array.isArray(data.agents) ? data : data.result && typeof data.result === "object" ? (data.result as Record<string, unknown>) : {};
  return list(inner.agents).map((row, index) => ({
    id: String(row.id || index),
    agent: String(row.agent || ""),
    title: String(row.title || ""),
    status: agentStatus(row.status),
    answer: typeof row.answer === "string" ? row.answer : "",
    tokens: Number(row.tokens) || 0,
    elapsedMs: Number(row.elapsedMs) || 0,
    tools: Array.isArray(row.tools) ? row.tools.map(String) : [],
    truncated: row.truncated === true || undefined,
    error: typeof row.error === "string" && row.error ? row.error : undefined,
    worktree: parseWorktree(row.worktree),
  }));
}
