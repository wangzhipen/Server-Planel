// Types and helpers shared by the terminal page and its sessions.
import type { Risk } from "@/lib/terminal-guard";

/** A tmux session name for a tab: the same tab number comes back to the same session. */
export function tmuxSession(title: string) {
  return `sp-${title.replace(/[^A-Za-z0-9_-]/g, "") || "1"}`;
}

export type RiskPrompt = { line: string; risk: Risk };

export type ZmodemRequest = { kind: "upload" | "download"; line: string; cwd: string };

export function object(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}

export function requireSuccess<T extends { success?: boolean }>(response: T, message: string) {
  if (response.success !== true) throw new Error(message);
  return response;
}

/** The clipboard's text, or null where the browser does not allow reading it. */
export async function readClipboard(): Promise<string | null> {
  if (!navigator.clipboard?.readText || !window.isSecureContext) return null;
  try {
    return await navigator.clipboard.readText();
  } catch {
    return null;
  }
}


/** The footer's connection: the mode, and the channel when it says more ("Agent · Agent" read as a stutter; found in acceptance, r390). */
export function footerChannel(mode: string, channel?: string) {
  const extra = (channel || "").trim();
  return extra && extra.toLowerCase() !== mode.toLowerCase() ? `${mode} · ${extra}` : mode;
}
