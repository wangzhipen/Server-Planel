// "Insert into this terminal" (plan CA5): the terminal the user last worked
// in, for a command the assistant suggested. Inserting puts the text at the
// prompt and never presses Enter; several lines go in only when the shell
// takes them as one paste (bracketed paste), so nothing runs by itself.
import { useSyncExternalStore } from "react";

export type InsertOutcome = "inserted" | "multiline" | "offline";
export type TerminalTarget = { id: string; label: string; insert(text: string): InsertOutcome };

const targets = new Map<string, { target: TerminalTarget; at: number }>();
const listeners = new Set<() => void>();
let clock = 0;
let current: TerminalTarget | null = null;

function changed() {
  let best: { target: TerminalTarget; at: number } | null = null;
  for (const entry of targets.values()) if (!best || entry.at > best.at) best = entry;
  current = best?.target ?? null;
  listeners.forEach((listener) => listener());
}

/** A terminal the user is working in now; the latest one wins. The returned
 * function removes it (the terminal closed or was disconnected). */
export function registerTerminalTarget(target: TerminalTarget) {
  clock += 1;
  targets.set(target.id, { target, at: clock });
  changed();
  return () => {
    if (targets.get(target.id)?.target !== target) return;
    targets.delete(target.id);
    changed();
  };
}

export function terminalTarget() {
  return current;
}

export function useTerminalTarget() {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => current,
  );
}

/** A code block worth offering to a terminal: a shell language, or none, and
 * not too long to read before running. */
export function isShellBlock(language: string, text: string) {
  const name = language.trim().toLowerCase();
  if (name && !["bash", "sh", "shell", "zsh", "console", "powershell", "ps1", "cmd", "bat"].includes(name)) return false;
  const lines = text.trim().split("\n");
  return Boolean(text.trim()) && lines.length <= 30 && text.length <= 4000;
}

/** The command as it goes to the prompt: no trailing newline (that would run
 * it), and a console transcript's "$ " prompts dropped. */
export function insertableCommand(text: string) {
  const lines = text.replace(/\r\n?/g, "\n").replace(/\n+$/, "").split("\n");
  const prompted = lines.filter((line) => line.trim()).every((line) => /^\s*[$#] /.test(line));
  return (prompted ? lines.map((line) => line.replace(/^\s*[$#] /, "")) : lines).join("\n").replace(/\n+$/, "");
}
