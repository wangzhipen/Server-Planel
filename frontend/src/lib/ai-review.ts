// Review mode's staged edits (DA7, GET /api/v8/ai/workspaces/{id}/staged).

export type StagedHunk = { index: number; line: number; lines: string[] };

export type StagedFile = {
  id: string;
  path: string;
  /** edit or create */
  kind: string;
  conversationId: string;
  runId: string;
  updatedAt: string;
  added: number;
  removed: number;
  hunks: StagedHunk[];
};

function list(value: unknown): Record<string, unknown>[] {
  return Array.isArray(value) ? value.filter((item): item is Record<string, unknown> => Boolean(item) && typeof item === "object") : [];
}

/** The staged edits of one workspace, only this conversation's when given. */
export function parseStaged(data: unknown, conversationId?: string): StagedFile[] {
  const body = data && typeof data === "object" ? (data as Record<string, unknown>) : {};
  const result = body.result && typeof body.result === "object" ? (body.result as Record<string, unknown>) : body;
  return list(result.staged)
    .filter((item) => typeof item.id === "string" && item.id && typeof item.path === "string")
    .map((item) => ({
      id: String(item.id),
      path: String(item.path),
      kind: String(item.kind || "edit"),
      conversationId: String(item.conversationId || ""),
      runId: String(item.runId || ""),
      updatedAt: String(item.updatedAt || ""),
      added: Number(item.added) || 0,
      removed: Number(item.removed) || 0,
      hunks: list(item.hunks).map((hunk, index) => ({ index: Number.isInteger(hunk.index) ? Number(hunk.index) : index, line: Number(hunk.line) || 1, lines: Array.isArray(hunk.lines) ? hunk.lines.map(String) : [] })),
    }))
    .filter((item) => !conversationId || !item.conversationId || item.conversationId === conversationId);
}

/** How a block line shows: added, removed or context, and its text. */
export function hunkLine(line: string): { kind: "add" | "remove" | "context"; text: string } {
  if (line.startsWith("+ ")) return { kind: "add", text: line.slice(2) };
  if (line.startsWith("- ")) return { kind: "remove", text: line.slice(2) };
  return { kind: "context", text: line.startsWith("  ") ? line.slice(2) : line };
}

/** The blocks to send when accepting: none means the whole file. */
export function pickedBlocks(file: StagedFile, picked: Set<number> | undefined): number[] | undefined {
  if (!picked || file.hunks.length < 2) return undefined;
  const blocks = [...picked].filter((index) => file.hunks.some((hunk) => hunk.index === index)).sort((a, b) => a - b);
  return blocks.length === file.hunks.length ? undefined : blocks;
}

/** How many files a rewind's per-workspace reverts restored and skipped. */
export function rewindCounts(files: unknown): { restored: number; skipped: number } {
  let restored = 0;
  let skipped = 0;
  for (const item of list(files)) {
    const result = item.result && typeof item.result === "object" ? (item.result as Record<string, unknown>) : {};
    restored += Array.isArray(result.restored) ? result.restored.length : 0;
    skipped += Array.isArray(result.skipped) ? result.skipped.length : 0;
  }
  return { restored, skipped };
}
