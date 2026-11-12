// Terminal tabs: their state, saved scrollback and the touch key row.

export interface TabState {
  id: string;
  title: string;
  /** Typed once when the session opens, e.g. entering a container. */
  initial?: string;
  relay?: string;
  /** A tab opened on another host than the page's; not kept across reloads. */
  hostId?: string;
  connected: boolean;
  connecting: boolean;
  label: string;
  size?: string;
  channel?: string;
  restored?: string;
}

// What each terminal of a page showed, so a client restart doesn't lose it.
// Kept per page and host; leaving the page on purpose forgets it.
export const scrollbackKey = (page: string, hostId: string) => `server-panel-terminal-scrollback:${page}:${hostId}`;

const scrollbackLimit = 120_000;

export function readScrollback(page: string, hostId: string): Array<{ title: string; text: string }> {
  try {
    const stored = JSON.parse(window.localStorage.getItem(scrollbackKey(page, hostId)) || "[]") as Array<{ title?: unknown; text?: unknown }>;
    return Array.isArray(stored) ? stored.filter((item) => typeof item?.title === "string" && typeof item?.text === "string").slice(0, 8) as Array<{ title: string; text: string }> : [];
  } catch {
    return [];
  }
}

export function writeScrollback(page: string, hostId: string, tabs: Array<{ title: string; text: string }>) {
  try {
    let budget = scrollbackLimit;
    const kept = tabs.map((tab) => {
      const text = tab.text.slice(-Math.max(0, Math.min(budget, scrollbackLimit / Math.max(1, tabs.length))));
      budget -= text.length;
      return { title: tab.title, text };
    });
    if (kept.some((tab) => tab.text.trim())) window.localStorage.setItem(scrollbackKey(page, hostId), JSON.stringify(kept));
    else window.localStorage.removeItem(scrollbackKey(page, hostId));
  } catch {
    /* Storage full or off: a restart then starts clean. */
  }
}

// Keys a phone keyboard lacks, as the bytes a terminal sends for them.
export const touchKeys: Array<[string, string]> = [
  ["Esc", "\x1b"], ["Tab", "\t"], ["↑", "\x1b[A"], ["↓", "\x1b[B"], ["←", "\x1b[D"], ["→", "\x1b[C"],
  ["^C", "\x03"], ["^D", "\x04"], ["^Z", "\x1a"], ["^L", "\x0c"], ["^R", "\x12"],
  ["|", "|"], ["/", "/"], ["-", "-"], ["~", "~"], ["Home", "\x1b[H"], ["End", "\x1b[F"], ["PgUp", "\x1b[5~"], ["PgDn", "\x1b[6~"],
];
