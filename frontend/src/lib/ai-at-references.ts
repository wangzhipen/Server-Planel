// "@" in the composer (DA9): pick a workspace file or folder, a terminal's
// output or the last error, and it goes with the message as an attachment.
// The text is read when the message is sent, so it is the current version.
// Kept free of React for testing.

export type AtReference =
  | { kind: "file"; workspaceId: string; path: string; label: string }
  | { kind: "dir"; workspaceId: string; path: string; label: string }
  | { kind: "terminal"; workspaceId: string; termId: string; label: string }
  | { kind: "error"; text: string; label: string };

export const AT_FILE_LIMIT = 16_000;
export const AT_TERMINAL_LIMIT = 8_000;
export const AT_TOTAL_LIMIT = 48_000;
export const AT_MAX = 8;

/** The "@word" being typed before the caret, or null. */
export function atQuery(input: string, caret: number): { query: string; start: number } | null {
  const before = input.slice(0, Math.max(0, Math.min(caret, input.length)));
  const match = /(^|\s)@([^\s@]{0,120})$/.exec(before);
  if (!match) return null;
  return { query: match[2], start: before.length - match[2].length - 1 };
}

/** Where to list for a query: the folder part and the name being typed. */
export function atFolder(query: string): { dir: string; name: string } {
  const clean = query.replace(/^\.?\/+/, "");
  const cut = clean.lastIndexOf("/");
  return cut < 0 ? { dir: ".", name: clean } : { dir: clean.slice(0, cut) || ".", name: clean.slice(cut + 1) };
}

/** The input with the "@query" at start replaced by "@label ". */
export function placeReference(input: string, start: number, caret: number, label: string): { text: string; caret: number } {
  const inserted = "@" + label + " ";
  const text = input.slice(0, start) + inserted + input.slice(caret).replace(/^\s+/, "");
  return { text, caret: start + inserted.length };
}

type ErrorSource = { role: string; content?: string; failed?: boolean; tool?: { toolName?: string; status?: string; resolution?: string; result?: unknown } };

function errorOf(result: unknown): string {
  if (!result || typeof result !== "object") return typeof result === "string" ? result : "";
  const data = result as Record<string, unknown>;
  for (const key of ["error", "message", "stderr", "output"]) {
    if (typeof data[key] === "string" && data[key]) return data[key] as string;
  }
  return data.result ? errorOf(data.result) : "";
}

/** The last error in the transcript: a failed tool call or a failed answer. */
export function lastError(items: ErrorSource[]): string {
  for (let index = items.length - 1; index >= 0; index -= 1) {
    const item = items[index];
    const tool = item.tool;
    if (tool && (tool.resolution === "failed" || tool.status === "error" || tool.status === "failed")) {
      const text = errorOf(tool.result);
      if (text) return `${tool.toolName || "tool"}: ${text}`;
    }
    if (item.failed && item.content) return item.content;
  }
  return "";
}

const FENCE_LANG: Record<string, string> = { ts: "ts", tsx: "tsx", js: "js", jsx: "jsx", go: "go", py: "python", rs: "rust", java: "java", json: "json", yaml: "yaml", yml: "yaml", md: "markdown", sh: "sh", css: "css", html: "html", sql: "sql", c: "c", h: "c", cpp: "cpp", toml: "toml" };

function fence(text: string, lang = ""): string {
  const ticks = text.includes("```") ? "````" : "```";
  return `${ticks}${lang}\n${text.replace(/\s+$/, "")}\n${ticks}`;
}

/** The headings of the attachments, translated by the caller. */
export type ReferenceWords = { file: string; dir: string; terminal: string; error: string; partial: string; tooLong: string };

/** One attachment as the message carries it. */
export function referenceBlock(reference: AtReference, body: string, truncated: boolean, words: ReferenceWords): string {
  const head = (template: string) => template.replace("{label}", "@" + reference.label) + (truncated ? " " + words.partial : "") + ":";
  if (reference.kind === "file") {
    const ext = reference.path.split(".").pop()?.toLowerCase() || "";
    return `${head(words.file)}\n${fence(body, FENCE_LANG[ext] || "")}`;
  }
  const heading = reference.kind === "dir" ? words.dir : reference.kind === "terminal" ? words.terminal : words.error;
  return `${head(heading)}\n${fence(body)}`;
}

/** The message with the attachments after it, within the total limit. */
export function withReferences(message: string, blocks: string[], tooLong: string): string {
  if (!blocks.length) return message;
  let used = 0;
  const kept: string[] = [];
  for (const block of blocks) {
    if (used + block.length > AT_TOTAL_LIMIT) {
      kept.push(tooLong);
      break;
    }
    used += block.length;
    kept.push(block);
  }
  return `${message.trim()}\n\n${kept.join("\n\n")}`;
}

/** The end of a text, at most limit characters, cut at a line. */
export function tail(text: string, limit: number): { text: string; truncated: boolean } {
  if (text.length <= limit) return { text, truncated: false };
  const cut = text.slice(text.length - limit);
  const line = cut.indexOf("\n");
  return { text: line >= 0 && line < 200 ? cut.slice(line + 1) : cut, truncated: true };
}
