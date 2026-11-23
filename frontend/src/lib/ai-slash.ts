// The composer's "/" commands (DA9): the built-in ones, the workspace's and
// the person's own commands (.server-panel/commands/*.md), then the prompt
// library. A built-in runs an action in the page; a file command is sent as
// its text with $ARGUMENTS replaced. Kept free of React for testing.
import type { SavedPrompt } from "@/components/ai-prompts";

export const BUILTIN_SLASH = ["init", "plan", "review", "compact", "clear", "model", "memory", "agents", "permissions", "cost", "rewind", "skills", "mcp"] as const;
export type BuiltinSlash = (typeof BUILTIN_SLASH)[number];

/** Built-ins that take words after them: picking one puts it in the composer. */
export const SLASH_WITH_ARGS: ReadonlySet<BuiltinSlash> = new Set(["init", "review", "model"]);

export const BUILTIN_SLASH_PREFIX = "builtin:";
export const COMMAND_SLASH_PREFIX = "command:";

export type ExtensionCommand = { name: string; description: string; argumentHint?: string; body: string; source: "user" | "workspace"; workspaceId?: string };
export type ExtensionSkill = { name: string; description: string; source: "builtin" | "user" | "workspace"; workspaceId?: string; dir?: string; files?: string[]; truncated?: boolean };
export type ExtensionMCP = {
  key: string; name: string; source: "user" | "workspace"; workspaceId?: string; deviceId?: string; transport: "stdio" | "http";
  command?: string; args?: string[]; cwd?: string; url?: string; runsOn: "client" | "panel"; fingerprint: string; problem?: string;
  envNames: string[]; headerNames: string[]; approved: boolean; changed: boolean; serverName?: string; toolNames?: string[]; lastError?: string;
};
export type Extensions = { skills: ExtensionSkill[]; commands: ExtensionCommand[]; mcp: ExtensionMCP[] };

const NAME = /^[a-z0-9][a-z0-9_-]{0,63}$/;

function asList(value: unknown): Array<Record<string, unknown>> {
  return Array.isArray(value) ? value.filter((item): item is Record<string, unknown> => Boolean(item) && typeof item === "object") : [];
}
const text = (value: unknown) => (typeof value === "string" ? value : "");
const strings = (value: unknown) => (Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : []);

/** GET /api/v8/ai/extensions. */
export function parseExtensions(data: unknown): Extensions {
  const raw = data && typeof data === "object" ? (data as Record<string, unknown>) : {};
  return {
    skills: asList(raw.skills).filter((item) => NAME.test(text(item.name))).map((item) => ({ name: text(item.name), description: text(item.description), source: (["builtin", "user", "workspace"].includes(text(item.source)) ? text(item.source) : "builtin") as ExtensionSkill["source"], workspaceId: text(item.workspaceId) || undefined, dir: text(item.dir) || undefined, files: strings(item.files), truncated: Boolean(item.truncated) })),
    commands: asList(raw.commands).filter((item) => NAME.test(text(item.name)) && text(item.body)).map((item) => ({ name: text(item.name), description: text(item.description), argumentHint: text(item.argumentHint) || undefined, body: text(item.body), source: text(item.source) === "workspace" ? "workspace" : "user", workspaceId: text(item.workspaceId) || undefined })),
    mcp: asList(raw.mcp).filter((item) => text(item.key)).map((item) => ({
      key: text(item.key), name: text(item.name), source: text(item.source) === "workspace" ? "workspace" : "user", workspaceId: text(item.workspaceId) || undefined, deviceId: text(item.deviceId) || undefined,
      transport: text(item.transport) === "http" ? "http" : "stdio", command: text(item.command) || undefined, args: strings(item.args), cwd: text(item.cwd) || undefined, url: text(item.url) || undefined,
      runsOn: text(item.runsOn) === "panel" ? "panel" : "client", fingerprint: text(item.fingerprint), problem: text(item.problem) || undefined, envNames: strings(item.envNames), headerNames: strings(item.headerNames),
      approved: Boolean(item.approved), changed: Boolean(item.changed), serverName: text(item.serverName) || undefined, toolNames: strings(item.toolNames), lastError: text(item.lastError) || undefined,
    })),
  };
}

function entry(id: string, title: string, body: string): SavedPrompt {
  return { id, title, body, shared: false, variables: [], updatedAt: "", uses: 0 };
}

/** The "/" menu's commands for the filter: built-ins first (their
 * descriptions come from the caller, translated), then the file commands.
 * The title is the command; the body line is what it does. */
export function slashEntries(query: string | null, titles: Record<BuiltinSlash, string>, commands: ExtensionCommand[]): SavedPrompt[] {
  if (query === null) return [];
  const needle = query.trim().toLowerCase();
  const matches = (name: string, description: string) => !needle || name.startsWith(needle) || (needle.length > 1 && (name.includes(needle) || description.toLowerCase().includes(needle)));
  const builtins = BUILTIN_SLASH.filter((name) => matches(name, titles[name])).map((name) => entry(BUILTIN_SLASH_PREFIX + name, `/${name}`, titles[name]));
  const taken = new Set<string>(BUILTIN_SLASH);
  const files = commands.filter((command) => !taken.has(command.name) && matches(command.name, command.description)).slice(0, 12).map((command) => entry(COMMAND_SLASH_PREFIX + command.name, `/${command.name}${command.argumentHint ? " " + command.argumentHint : ""}`, command.description));
  return [...builtins, ...files];
}

/** "/name words…" typed in the composer, or null. */
export function parseSlash(input: string): { name: string; args: string } | null {
  const match = /^\/([a-z0-9][a-z0-9_-]{0,63})(?:\s+([\s\S]*))?$/i.exec(input.trim());
  return match ? { name: match[1].toLowerCase(), args: (match[2] || "").trim() } : null;
}

export function isBuiltinSlash(name: string): name is BuiltinSlash {
  return (BUILTIN_SLASH as readonly string[]).includes(name);
}

/** A file command's text for the words after it: $ARGUMENTS (and $1…$9,
 * the words one by one) are replaced; with neither, the words follow. */
export function expandCommand(body: string, args: string): string {
  const words = args.split(/\s+/).filter(Boolean);
  let used = false;
  let out = body.replace(/\$ARGUMENTS\b/g, () => { used = true; return args; });
  out = out.replace(/\$([1-9])\b/g, (_whole, digit: string) => { used = true; return words[Number(digit) - 1] || ""; });
  if (!used && args) out = out.trimEnd() + "\n\n" + args;
  return out.trim();
}
