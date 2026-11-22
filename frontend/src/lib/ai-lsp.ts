// The editor's language features (DA8): what the panel's language-server
// endpoint answers, and where its problems go in the document.

export type LSPProblem = { path: string; line: number; column: number; severity: "error" | "warning" | "info" | "hint"; message: string; source?: string; code?: string };

export type LSPPlace = { path: string; line: number; column: number };

export type LSPStatus = {
  supported: boolean;
  language?: string;
  running?: boolean;
  server?: string;
  /** false: no server for the language is installed. */
  available?: boolean;
  reason?: string;
  install?: string;
  problems?: LSPProblem[];
  hover?: string;
  definitions?: LSPPlace[];
};

export type LSPOp = "status" | "start" | "diagnostics" | "hover" | "definition";

/** The languages the panel has a server for (the same list as aitools/lsp.go). */
const LSP_EXTENSIONS: Record<string, string> = {
  go: "go",
  ts: "typescript", mts: "typescript", cts: "typescript", tsx: "typescript", js: "typescript", mjs: "typescript", cjs: "typescript", jsx: "typescript",
  py: "python", pyi: "python",
  rs: "rust",
  c: "c", h: "c", cc: "c", cpp: "c", cxx: "c", hpp: "c", hh: "c", hxx: "c",
  java: "java",
};

/** The language-server language of a file, or "" when there is none. */
export function lspLanguage(path: string): string {
  const name = path.split("/").pop() || "";
  const dot = name.lastIndexOf(".");
  return dot > 0 ? LSP_EXTENSIONS[name.slice(dot + 1).toLowerCase()] || "" : "";
}

type DocLike = { lines: number; line(n: number): { from: number; to: number; text: string } };

const WORD = /[\p{L}\p{N}_$]/u;

/** Where a problem is underlined: the word at its place, or one character. */
export function problemRange(doc: DocLike, problem: Pick<LSPProblem, "line" | "column">): { from: number; to: number } {
  const line = doc.line(Math.min(Math.max(problem.line, 1), doc.lines));
  const chars = Array.from(line.text);
  let index = Math.min(Math.max(problem.column - 1, 0), chars.length);
  let end = index;
  while (end < chars.length && WORD.test(chars[end])) end++;
  if (end === index && index < chars.length) end = index + 1;
  if (end === index && index > 0) index -= 1;
  const offset = (count: number) => chars.slice(0, count).join("").length;
  return { from: line.from + offset(index), to: line.from + offset(end) };
}

/** A document position as the endpoint takes it: 1-based line and column (in characters). */
export function lspWhere(doc: { lineAt(pos: number): { number: number; from: number; text: string } }, pos: number): { line: number; column: number } {
  const line = doc.lineAt(pos);
  return { line: line.number, column: Array.from(line.text.slice(0, pos - line.from)).length + 1 };
}

/** The document offset of a 1-based line and column. */
export function lspOffset(doc: DocLike, line: number, column: number): number {
  const target = doc.line(Math.min(Math.max(line, 1), doc.lines));
  const chars = Array.from(target.text);
  return target.from + chars.slice(0, Math.min(Math.max(column - 1, 0), chars.length)).join("").length;
}
