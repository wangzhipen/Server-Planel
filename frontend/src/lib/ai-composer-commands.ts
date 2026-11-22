// Commands typed in the AI composer (DA4): a single line starting with "#"
// is remembered instead of sent (for the conversation's workspace when it
// has one, otherwise for the user), and "/init" asks the assistant to write
// the project's AGENTS.md. Kept free of React for testing.
import type { SavedPrompt } from "@/components/ai-prompts";

export type ComposerCommand = { kind: "memory"; content: string } | { kind: "init"; focus: string };

/** What the composer's text asks for, or null for an ordinary message. */
export function composerCommand(text: string): ComposerCommand | null {
  const value = text.trim();
  const init = /^\/init(?:\s+([\s\S]*))?$/i.exec(value);
  if (init) return { kind: "init", focus: (init[1] || "").trim() };
  // One line; "##" and "#!" stay messages (a heading or a shebang pasted on purpose).
  const memory = /^#(?![#!])\s*(\S[^\n]*)$/.exec(value);
  if (memory && memory[1].trim().length <= 2000) return { kind: "memory", content: memory[1].trim() };
  return null;
}

export const INIT_PROMPT_ID = "builtin:init";

/** The "/" menu's built-in entry for /init; the title is translated by the caller. */
export function initPromptEntry(title: string): SavedPrompt {
  return { id: INIT_PROMPT_ID, title, body: "/init ", shared: false, variables: [], updatedAt: "", uses: 0 };
}

/** Whether the "/" filter matches /init. */
export function initMatches(query: string | null): boolean {
  return query !== null && "init".startsWith(query.trim().toLowerCase());
}
