import { appRelativePath, routeFromPath, type RouteKey } from "@/app/routes";

/** A chapter of the user manual (docs/manual/<doc>.md) and the section in it,
 * marked in the file as a heading ending in {#anchor}. */
export interface HelpTopic {
  doc: string;
  anchor: string;
}

const topics: Record<RouteKey, HelpTopic> = {
  dashboard: { doc: "overview", anchor: "dashboard" },
  search: { doc: "overview", anchor: "search" },
  notifications: { doc: "overview", anchor: "notifications" },
  tasks: { doc: "overview", anchor: "tasks" },
  transfers: { doc: "overview", anchor: "transfers" },
  hosts: { doc: "hosts", anchor: "hosts" },
  terminal: { doc: "hosts", anchor: "terminal" },
  files: { doc: "hosts", anchor: "files" },
  ide: { doc: "hosts", anchor: "ide" },
  desktop: { doc: "hosts", anchor: "desktop" },
  penetration: { doc: "hosts", anchor: "penetration" },
  services: { doc: "system", anchor: "services" },
  accounts: { doc: "system", anchor: "accounts" },
  processes: { doc: "system", anchor: "processes" },
  ports: { doc: "system", anchor: "ports" },
  network: { doc: "system", anchor: "network" },
  storage: { doc: "system", anchor: "storage" },
  cron: { doc: "system", anchor: "cron" },
  software: { doc: "system", anchor: "software" },
  monitor: { doc: "monitoring", anchor: "monitor" },
  alerts: { doc: "monitoring", anchor: "alerts" },
  inbox: { doc: "monitoring", anchor: "alerts" },
  probe: { doc: "monitoring", anchor: "probe" },
  apps: { doc: "apps", anchor: "apps" },
  docker: { doc: "apps", anchor: "docker" },
  compose: { doc: "apps", anchor: "compose" },
  deployments: { doc: "apps", anchor: "deployments" },
  websites: { doc: "apps", anchor: "websites" },
  database: { doc: "apps", anchor: "database" },
  k8s: { doc: "apps", anchor: "k8s" },
  plugins: { doc: "apps", anchor: "plugins" },
  backups: { doc: "backups", anchor: "backups" },
  ai: { doc: "ai", anchor: "ai" },
  diagnostic: { doc: "ai", anchor: "diagnostic" },
  mcp: { doc: "ai", anchor: "mcp" },
  security: { doc: "security", anchor: "security" },
  audit: { doc: "security", anchor: "audit" },
  users: { doc: "security", anchor: "users" },
  vmlab: { doc: "vmlab", anchor: "vmlab" },
  settings: { doc: "settings", anchor: "settings" },
};

/** Settings sections that have their own section in the manual. */
export const SETTINGS_HELP_SECTIONS = ["account", "general", "appearance", "terminal", "members", "credentials", "notifications", "security", "system", "ai", "advanced", "about"];

export function helpTopicFor(pathname: string): HelpTopic {
  const relative = appRelativePath(pathname);
  if (relative.startsWith("/setup")) return { doc: "settings", anchor: "settings-system" };
  const section = /^\/settings\/([a-z-]+)/.exec(relative)?.[1];
  if (section) return { doc: "settings", anchor: SETTINGS_HELP_SECTIONS.includes(section) ? `settings-${section}` : "settings" };
  return topics[routeFromPath(pathname)] || topics.dashboard;
}

export function helpTopicForRoute(key: RouteKey): HelpTopic | undefined {
  return topics[key];
}

const anchorPattern = /\s*\{#([a-z0-9-]+)\}\s*$/;

/** The section of a manual chapter that the anchor marks: its heading and
 * everything up to the next heading of the same or a higher level, with the
 * {#anchor} markers removed. Empty when the anchor is not in the chapter. */
export function helpSection(markdown: string, anchor: string): { title: string; body: string } {
  const lines = markdown.replace(/\r\n/g, "\n").split("\n");
  let start = -1;
  let level = 0;
  let title = "";
  for (let i = 0; i < lines.length; i++) {
    const heading = /^(#{1,6})\s+(.*)$/.exec(lines[i]);
    if (!heading) continue;
    const id = anchorPattern.exec(heading[2])?.[1];
    if (start < 0) {
      if (id === anchor) {
        start = i;
        level = heading[1].length;
        title = heading[2].replace(anchorPattern, "");
      }
      continue;
    }
    if (heading[1].length <= level) {
      return { title, body: clean(lines.slice(start + 1, i)) };
    }
  }
  return start < 0 ? { title: "", body: "" } : { title, body: clean(lines.slice(start + 1)) };
}

/** Every {#anchor} a chapter defines. */
export function helpAnchors(markdown: string): string[] {
  const out: string[] = [];
  for (const line of markdown.split(/\r?\n/)) {
    const heading = /^#{1,6}\s+(.*)$/.exec(line);
    const id = heading && anchorPattern.exec(heading[1])?.[1];
    if (id) out.push(id);
  }
  return out;
}

function clean(lines: string[]): string {
  return lines.map((line) => line.replace(/^(#{1,6}\s+.*?)\s*\{#[a-z0-9-]+\}\s*$/, "$1")).join("\n").trim();
}
