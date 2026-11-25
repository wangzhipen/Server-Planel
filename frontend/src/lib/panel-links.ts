// Buttons in the assistant's answers (plan I2). An answer links to a place
// in the panel with a "panel:" link — a page, an object's drawer, a table
// with filters, a time range, or a form filled in for the user to check.
// Only pages of the route table and a fixed set of parameters are
// accepted; anything else is shown as plain text. A link never submits
// anything: prefilled forms wait for the user.
import { APP_ROUTES } from "@/app/routes";
import { openAppPath } from "@/lib/app-navigate";

/** Sections of a host's workspace (/hosts/{id}/{section}). The server's
 * ui_link tool keeps the same list (a Go test compares them). */
export const HOST_SECTIONS = ["overview", "monitoring", "terminal", "files", "transfers", "services", "accounts", "processes", "ports", "software", "cron", "network", "storage", "docker", "compose", "websites", "database", "backups", "apps", "diagnostic", "penetration", "desktop"];

/** Query parameters a link may carry. */
const PARAMS = new Set(["q", "open", "table", "tab", "range", "from", "to", "prefill", "task", "event", "path"]);

const SEGMENT = /^[A-Za-z0-9._~-]{1,128}$/;

function topLevel() {
  return new Set(APP_ROUTES.map((route) => route.path.split("/")[1]).filter(Boolean));
}

/** The in-app path of a "panel:" link, or undefined when it is not one the
 * panel accepts. */
export function panelLinkPath(href: string): string | undefined {
  if (!href.startsWith("panel:")) return undefined;
  const raw = href.slice("panel:".length);
  if (!raw.startsWith("/") || raw.startsWith("//") || raw.length > 2000) return undefined;
  let url: URL;
  try {
    url = new URL(raw, "http://panel.invalid");
  } catch {
    return undefined;
  }
  // A path the parser had to normalise (dot segments, encoded dots) is not
  // taken: the link must say exactly where it goes.
  if (url.origin !== "http://panel.invalid" || url.hash || url.pathname !== raw.split(/[?#]/, 1)[0]) return undefined;
  const segments = url.pathname.split("/").slice(1).map((part) => {
    try {
      return decodeURIComponent(part);
    } catch {
      return "\u0000";
    }
  });
  if (segments.some((part) => !SEGMENT.test(part))) return undefined;
  if (segments[0] === "hosts" && segments.length >= 2) {
    if (segments.length > 2 && !HOST_SECTIONS.includes(segments[2])) return undefined;
    if (segments.length > 3) return undefined;
  } else if (!topLevel().has(segments[0]) || segments.length > 2) {
    return undefined;
  }
  for (const key of url.searchParams.keys()) {
    if (!PARAMS.has(key) && !/^f\.[A-Za-z0-9_-]{1,40}$/.test(key)) return undefined;
  }
  return url.pathname + url.search;
}

export function openPanelLink(href: string) {
  const path = panelLinkPath(href);
  if (path) openAppPath(path);
  return Boolean(path);
}

/** What a link asks a table to show: its search, filters and the row to open. */
export type TableLink = { search?: string; filters: Record<string, string[]>; open?: string };

export function tableLink(search: string, tableId: string): TableLink | undefined {
  const params = new URLSearchParams(search);
  const table = params.get("table");
  if (table && table !== tableId) return undefined;
  const filters: Record<string, string[]> = {};
  params.forEach((value, key) => {
    if (key.startsWith("f.") && value) filters[key.slice(2)] = value.split(",").filter(Boolean);
  });
  const link: TableLink = { filters };
  if (params.get("q")) link.search = params.get("q") || "";
  if (params.get("open")) link.open = params.get("open") || "";
  return link.search || link.open || Object.keys(filters).length ? link : undefined;
}

/** The values a link filled in for one form, if it names that form. */
export function prefillFor(search: string, form: string): Record<string, string> | undefined {
  const raw = new URLSearchParams(search).get("prefill");
  if (!raw) return undefined;
  try {
    const padded = raw.replace(/-/g, "+").replace(/_/g, "/");
    const text = decodeURIComponent(escape(atob(padded + "===".slice((padded.length + 3) % 4))));
    const value = JSON.parse(text) as { form?: unknown; values?: unknown };
    if (value.form !== form || !value.values || typeof value.values !== "object") return undefined;
    const out: Record<string, string> = {};
    for (const [key, item] of Object.entries(value.values as Record<string, unknown>)) {
      if (typeof item === "string" || typeof item === "number" || typeof item === "boolean") out[key] = String(item).slice(0, 4000);
    }
    return out;
  } catch {
    return undefined;
  }
}

/** Runs once per link: on mount and whenever a link opens the page again
 * (a link to the page already shown does not remount it). */
export function onPanelNavigate(listener: (search: string) => void) {
  const handler = () => listener(window.location.search);
  window.addEventListener("server-panel:navigate", handler);
  return () => window.removeEventListener("server-panel:navigate", handler);
}

/** An object named in an answer (plan I3): "entity:host/<id>",
 * "entity:container/<hostId>/<id>", "entity:site/<hostId>/<domain>" or
 * "entity:alert/<id>", with the page that shows it. */
export type EntityTarget = { kind: "host" | "container" | "site" | "alert"; id: string; hostId?: string; path: string };

export function entityTarget(href: string): EntityTarget | undefined {
  if (!href.startsWith("entity:")) return undefined;
  const parts = href.slice("entity:".length).split("/");
  if (parts.some((part) => !SEGMENT.test(part))) return undefined;
  const [kind, first, second] = parts;
  const host = encodeURIComponent(first || "");
  if (kind === "host" && parts.length === 2) return { kind, id: first, path: `/hosts/${host}/overview` };
  if (kind === "container" && parts.length === 3) return { kind, id: second, hostId: first, path: `/hosts/${host}/docker?open=${encodeURIComponent(second)}` };
  if (kind === "site" && parts.length === 3) return { kind, id: second, hostId: first, path: `/hosts/${host}/websites?q=${encodeURIComponent(second)}` };
  if (kind === "alert" && parts.length === 2) return { kind, id: first, path: `/alerts?event=${encodeURIComponent(first)}` };
  return undefined;
}
