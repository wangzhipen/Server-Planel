import { appPath } from "@/app/routes";
import { openAppPath } from "@/lib/app-navigate";
// Lets other pages open the terminal in a new tab that types one command,
// e.g. Docker's "enter container". The request waits in sessionStorage until
// the terminal page takes it (it may not be mounted yet).
const key = "server-panel:terminal-run";
export const terminalRunEvent = "server-panel:terminal-run";

export type TerminalRun = { hostId: string; command: string; title: string };

export function openTerminalWith(hostId: string, command: string, title: string) {
  try {
    window.sessionStorage.setItem(key, JSON.stringify({ hostId, command, title }));
  } catch {
    return;
  }
  // Its own tab, and Back returns to the page it came from.
  openAppPath(appPath("/terminal"), { newTab: true });
  window.setTimeout(() => window.dispatchEvent(new Event(terminalRunEvent)), 50);
}

export function peekTerminalRun(): TerminalRun | null {
  try {
    const value = JSON.parse(window.sessionStorage.getItem(key) || "null") as Partial<TerminalRun> | null;
    return value?.hostId && value.command ? { hostId: value.hostId, command: value.command, title: value.title || "cmd" } : null;
  } catch {
    return null;
  }
}

export function takeTerminalRun() {
  try {
    window.sessionStorage.removeItem(key);
  } catch {
    /* nothing to take */
  }
}
