// Debugging in the code editor (Go with Delve, Python with debugpy): the
// answers of the debug route, the breakpoints kept per project in this
// browser, and what to debug by default for the open file.
import { parentOf } from "@/lib/ide";

export type DebugLanguage = "go" | "python";
export type DebugRunState = "none" | "starting" | "running" | "stopped" | "ended" | "missing";
export type DebugFrame = { id: number; name: string; path: string; line: number; column: number; external: boolean };
export type DebugVar = { name: string; value: string; type: string; ref: number };
export type DebugScope = { name: string; ref: number; expensive: boolean; variables: DebugVar[] | null };
export type DebugStop = { reason: string; description: string; text: string; threadId: number; frames: DebugFrame[] };
export type DebugSnapshot = { state: DebugRunState; language: string; stopped: DebugStop | null; output: string; outputDropped: boolean; exitCode: number | null; install: string; breakpoints: Record<string, number[]> | null };
export type Breakpoints = Record<string, number[]>;

const record = (value: unknown): Record<string, unknown> => (value && typeof value === "object" ? (value as Record<string, unknown>) : {});
const num = (value: unknown) => (typeof value === "number" && Number.isFinite(value) ? value : 0);
const str = (value: unknown) => (typeof value === "string" ? value : "");
const STATES: DebugRunState[] = ["none", "starting", "running", "stopped", "ended", "missing"];

export function parseFrames(value: unknown): DebugFrame[] {
  return (Array.isArray(value) ? value : []).map(record).map((frame) => ({ id: num(frame.id), name: str(frame.name), path: str(frame.path), line: num(frame.line), column: num(frame.column) || 1, external: frame.external === true }));
}

export function parseVars(value: unknown): DebugVar[] {
  return (Array.isArray(value) ? value : []).map(record).map((item) => ({ name: str(item.name), value: str(item.value), type: str(item.type), ref: num(item.ref) }));
}

export function parseScopes(value: unknown): DebugScope[] {
  return (Array.isArray(value) ? value : []).map(record).map((scope) => ({ name: str(scope.name), ref: num(scope.ref), expensive: scope.expensive === true, variables: Array.isArray(scope.variables) ? parseVars(scope.variables) : null }));
}

function parseBreakpointMap(value: unknown): Breakpoints | null {
  if (!value || typeof value !== "object") return null;
  const out: Breakpoints = {};
  for (const [path, lines] of Object.entries(value as Record<string, unknown>)) out[path] = cleanLines(Array.isArray(lines) ? lines : []);
  return out;
}

export function parseSnapshot(value: unknown): DebugSnapshot {
  const data = record(value);
  const state = STATES.includes(data.state as DebugRunState) ? (data.state as DebugRunState) : "none";
  const stop = data.stopped ? record(data.stopped) : null;
  return {
    state,
    language: str(data.language),
    stopped: stop ? { reason: str(stop.reason), description: str(stop.description), text: str(stop.text), threadId: num(stop.threadId), frames: parseFrames(stop.frames) } : null,
    output: str(data.output),
    outputDropped: data.outputDropped === true,
    exitCode: typeof data.exitCode === "number" ? data.exitCode : null,
    install: str(data.install),
    breakpoints: parseBreakpointMap(data.breakpoints),
  };
}

export function cleanLines(lines: unknown[]): number[] {
  return [...new Set(lines.filter((line): line is number => typeof line === "number" && Number.isInteger(line) && line > 0))].sort((a, b) => a - b);
}

/** The language a file is debugged with, when it can be. */
export function debugLanguageOf(path: string): DebugLanguage | null {
  if (/\.go$/i.test(path)) return "go";
  if (/\.py$/i.test(path)) return "python";
  return null;
}

/** What to debug for the open file: a Python file itself, a Go file's
 * package (its folder). */
export function defaultProgram(path: string, language: DebugLanguage): string {
  if (language === "python") return /\.py$/i.test(path) ? path : "";
  if (!path) return ".";
  return /\.go$/i.test(path) ? parentOf(path) || "." : path;
}

/** Arguments typed on one line: spaces split them, quotes keep them. */
export function splitArgs(line: string): string[] {
  const out: string[] = [];
  let current = "";
  let quote = "";
  let started = false;
  for (let index = 0; index < line.length; index++) {
    const char = line[index];
    if (quote) {
      if (char === quote) quote = "";
      else if (char === "\\" && quote === '"' && index + 1 < line.length) current += line[++index];
      else current += char;
    } else if (char === '"' || char === "'") {
      quote = char;
      started = true;
    } else if (/\s/.test(char)) {
      if (started) out.push(current);
      current = "";
      started = false;
    } else if (char === "\\" && index + 1 < line.length) {
      current += line[++index];
      started = true;
    } else {
      current += char;
      started = true;
    }
  }
  if (started) out.push(current);
  return out;
}

export function toggleLine(lines: number[], line: number): number[] {
  return lines.includes(line) ? lines.filter((item) => item !== line) : cleanLines([...lines, line]);
}

/** Breakpoints with the file's lines replaced; a file with none drops out. */
export function withLines(points: Breakpoints, path: string, lines: number[]): Breakpoints {
  const next = { ...points };
  if (lines.length) next[path] = cleanLines(lines);
  else delete next[path];
  return next;
}

export function breakpointCount(points: Breakpoints): number {
  return Object.values(points).reduce((sum, lines) => sum + lines.length, 0);
}

/** Breakpoints follow a file that was renamed or moved, and go with one
 * that was deleted. */
export function movedBreakpoints(points: Breakpoints, from: string, to: string | null): Breakpoints {
  const next: Breakpoints = {};
  for (const [path, lines] of Object.entries(points)) {
    const inside = path === from || path.startsWith(from + "/");
    if (!inside) next[path] = lines;
    else if (to !== null) next[to + path.slice(from.length)] = lines;
  }
  return next;
}

const key = (workspaceId: string) => `sp.ide.bp.${workspaceId}`;

export function loadBreakpoints(workspaceId: string): Breakpoints {
  try {
    return parseBreakpointMap(JSON.parse(window.localStorage.getItem(key(workspaceId)) || "{}")) || {};
  } catch {
    return {};
  }
}

export function saveBreakpoints(workspaceId: string, points: Breakpoints) {
  try {
    window.localStorage.setItem(key(workspaceId), JSON.stringify(points));
  } catch {
    // Private mode: they last until the page closes.
  }
}

export type DebugConfig = { language: DebugLanguage; program: string; args: string };
const configKey = (workspaceId: string) => `sp.ide.debug.${workspaceId}`;

export function loadDebugConfig(workspaceId: string): DebugConfig | null {
  try {
    const data = record(JSON.parse(window.localStorage.getItem(configKey(workspaceId)) || "null"));
    if (data.language !== "go" && data.language !== "python") return null;
    return { language: data.language, program: str(data.program), args: str(data.args) };
  } catch {
    return null;
  }
}

export function saveDebugConfig(workspaceId: string, config: DebugConfig) {
  try {
    window.localStorage.setItem(configKey(workspaceId), JSON.stringify(config));
  } catch {
    // Not kept.
  }
}

/** The console keeps its last lines. */
export function appendOutput(text: string, more: string, limit = 200_000): string {
  const next = text + more;
  if (next.length <= limit) return next;
  const cut = next.slice(next.length - limit);
  const newline = cut.indexOf("\n");
  return newline >= 0 ? cut.slice(newline + 1) : cut;
}
