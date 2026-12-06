import type { LucideIcon } from "lucide-react";
import {
  ArchiveRestore,
  ArrowLeftRight,
  BarChart3,
  Bell,
  Sparkles,
  Boxes,
  CheckSquare,
  ClipboardCheck,
  Clock3,
  Cpu,
  Database,
  Files,
  FileCode2,
  Gauge,
  HardDrive,
  Globe2,
  LayoutDashboard,
  Inbox,
  ListTodo,
  Monitor,
  Network,
  PackageCheck,
  Puzzle,
  Radar,
  Search,
  Server,
  Settings2,
  Siren,
  ShieldCheck,
  TerminalSquare,
  Users,
  Wrench,
  Workflow,
  ShipWheel,
} from "lucide-react";

export type RouteKey =
  | "dashboard"
  | "hosts"
  | "search"
  | "notifications"
  | "monitor"
  | "alerts"
  | "inbox"
  | "terminal"
  | "files"
  | "ide"
  | "transfers"
  | "services"
  | "accounts"
  | "processes"
  | "ports"
  | "software"
  | "cron"
  | "network"
  | "storage"
  | "penetration"
  | "docker"
  | "compose"
  | "websites"
  | "database"
  | "backups"
  | "deployments"
  | "apps"
  | "k8s"
  | "vmlab"
  | "plugins"
  | "ai"
  | "desktop"
  | "diagnostic"
  | "mcp"
  | "tasks"
  | "audit"
  | "security"
  | "probe"
  | "users"
  | "settings";

/** The stable product navigation. Feature routes remain linkable but do not
 * compete with the six primary product areas. */
export const PRIMARY_NAV_KEYS = [
  "dashboard",
  "hosts",
  "apps",
  "monitor",
  "tasks",
  "settings",
] as const satisfies readonly RouteKey[];

export interface AppRoute {
  key: RouteKey;
  labelKey: string;
  descriptionKey: string;
  path: string;
  icon: LucideIcon;
  titleKey?: string;
  navGroup?: string;
  requiresHost?: boolean;
  requiresCapability?: string;
  settingsSection?: string;
  /** Keep feature routes available for direct links while omitting them from primary navigation. */
  navHidden?: boolean;
}

export const APP_ROUTES: AppRoute[] = [
  {
    key: "dashboard",
    labelKey: "nav.dashboard.label",
    descriptionKey: "nav.dashboard.description",
    path: "/",
    icon: LayoutDashboard,
  },
  {
    key: "hosts",
    labelKey: "nav.hosts.label",
    descriptionKey: "nav.hosts.description",
    path: "/hosts",
    icon: Server,
  },
  {
    key: "search",
    labelKey: "nav.search.label",
    descriptionKey: "nav.search.description",
    path: "/search",
    icon: Search,
  },
  {
    key: "notifications",
    labelKey: "nav.notifications.label",
    descriptionKey: "nav.notifications.description",
    path: "/notifications",
    icon: Bell,
  },
  {
    // 待处理: alerts, notifications and tasks in one place; it opens the
    // alert center and the three pages share a tab strip.
    key: "inbox",
    labelKey: "nav.inbox.label",
    descriptionKey: "nav.inbox.description",
    path: "/alerts",
    icon: Inbox,
  },
  {
    key: "alerts",
    labelKey: "nav.alerts.label",
    descriptionKey: "nav.alerts.description",
    path: "/alerts",
    icon: Siren,
  },
  {
    key: "monitor",
    labelKey: "nav.monitor.label",
    descriptionKey: "nav.monitor.description",
    path: "/monitor",
    icon: Gauge,
  },
  {
    key: "terminal",
    labelKey: "nav.terminal.label",
    descriptionKey: "nav.terminal.description",
    path: "/terminal",
    icon: TerminalSquare,
  },
  {
    key: "files",
    labelKey: "nav.files.label",
    descriptionKey: "nav.files.description",
    path: "/files",
    icon: Files,
  },
  {
    key: "ide",
    labelKey: "nav.ide.label",
    descriptionKey: "nav.ide.description",
    path: "/ide",
    icon: FileCode2,
    requiresHost: false,
  },
  {
    key: "transfers",
    labelKey: "nav.transfers.label",
    descriptionKey: "nav.transfers.description",
    path: "/transfers",
    icon: ArrowLeftRight,
  },
  {
    key: "services",
    labelKey: "nav.services.label",
    descriptionKey: "nav.services.description",
    path: "/services",
    icon: Wrench,
  },
  {
    key: "accounts",
    labelKey: "nav.accounts.label",
    descriptionKey: "nav.accounts.description",
    path: "/accounts",
    icon: Users,
    navHidden: true,
  },
  {
    key: "processes",
    labelKey: "nav.processes.label",
    descriptionKey: "nav.processes.description",
    path: "/processes",
    icon: ListTodo,
  },
  {
    key: "ports",
    labelKey: "nav.ports.label",
    descriptionKey: "nav.ports.description",
    path: "/ports",
    icon: Network,
  },
  {
    key: "software",
    labelKey: "nav.software.label",
    descriptionKey: "nav.software.description",
    path: "/software",
    icon: PackageCheck,
    navHidden: true,
  },
  {
    key: "cron",
    labelKey: "nav.cron.label",
    descriptionKey: "nav.cron.description",
    path: "/cron",
    icon: Clock3,
  },
  {
    key: "network",
    labelKey: "nav.network.label",
    descriptionKey: "nav.network.description",
    path: "/network",
    icon: Network,
  },
  {
    key: "storage",
    labelKey: "nav.storage.label",
    descriptionKey: "nav.storage.description",
    path: "/storage",
    icon: HardDrive,
    navHidden: true,
  },
  {
    key: "penetration",
    labelKey: "nav.penetration.label",
    descriptionKey: "nav.penetration.description",
    path: "/penetration",
    icon: Network,
    navHidden: true,
  },
  {
    key: "docker",
    labelKey: "nav.docker.label",
    descriptionKey: "nav.docker.description",
    path: "/docker",
    icon: Boxes,
    navHidden: true,
  },
  {
    key: "compose",
    labelKey: "nav.compose.label",
    descriptionKey: "nav.compose.description",
    path: "/compose",
    icon: Workflow,
    navHidden: true,
  },
  {
    key: "websites",
    labelKey: "nav.websites.label",
    descriptionKey: "nav.websites.description",
    path: "/websites",
    icon: Globe2,
  },
  {
    key: "database",
    labelKey: "nav.database.label",
    descriptionKey: "nav.database.description",
    path: "/database",
    icon: Database,
  },
  {
    key: "backups",
    labelKey: "nav.backups.label",
    descriptionKey: "nav.backups.description",
    path: "/backups",
    icon: ArchiveRestore,
  },
  {
    key: "deployments",
    labelKey: "nav.deployments.label",
    descriptionKey: "nav.deployments.description",
    path: "/deployments",
    icon: PackageCheck,
    navHidden: true,
  },
  {
    key: "apps",
    labelKey: "nav.apps.label",
    descriptionKey: "nav.apps.description",
    path: "/apps",
    icon: Boxes,
  },
  {
    key: "k8s",
    labelKey: "nav.k8s.label",
    descriptionKey: "nav.k8s.description",
    path: "/k8s",
    icon: ShipWheel,
  },
  {
    key: "vmlab",
    labelKey: "nav.vmlab.label",
    descriptionKey: "nav.vmlab.description",
    path: "/vmlab",
    icon: Cpu,
  },
  {
    key: "plugins",
    labelKey: "nav.plugins.label",
    descriptionKey: "nav.plugins.description",
    path: "/plugins",
    navHidden: true,
    icon: Puzzle,
  },
  {
    key: "ai",
    labelKey: "nav.ai.label",
    descriptionKey: "nav.ai.description",
    path: "/ai",
    icon: Sparkles,
    navHidden: true,
  },
  {
    key: "desktop",
    labelKey: "nav.desktop.label",
    descriptionKey: "nav.desktop.description",
    titleKey: "remoteDesktop.title",
    path: "/remote-desktop",
    icon: Monitor,
    requiresHost: true,
    requiresCapability: "remote_desktop",
    navHidden: true,
  },
  {
    key: "diagnostic",
    labelKey: "nav.diagnostic.label",
    descriptionKey: "nav.diagnostic.description",
    path: "/diagnostic",
    icon: ClipboardCheck,
  },
  {
    key: "mcp",
    labelKey: "nav.extensions.label",
    descriptionKey: "nav.extensions.description",
    path: "/mcp",
    icon: Workflow,
    navHidden: true,
  },
  {
    key: "tasks",
    labelKey: "nav.tasks.label",
    descriptionKey: "nav.tasks.description",
    path: "/tasks",
    icon: CheckSquare,
  },
  {
    key: "security",
    labelKey: "nav.security.label",
    descriptionKey: "nav.security.description",
    path: "/security",
    icon: ShieldCheck,
  },
  {
    key: "probe",
    labelKey: "nav.probe.label",
    descriptionKey: "nav.probe.description",
    path: "/probe",
    icon: Radar,
  },
  {
    key: "audit",
    labelKey: "nav.audit.label",
    descriptionKey: "nav.audit.description",
    path: "/audit",
    icon: BarChart3,
  },
  {
    key: "users",
    labelKey: "nav.users.label",
    descriptionKey: "nav.users.description",
    path: "/users",
    icon: Users,
  },
  {
    key: "settings",
    labelKey: "nav.settings.label",
    descriptionKey: "nav.settings.description",
    path: "/settings/general",
    icon: Settings2,
  },
];

export const APP_BASE_PATH = (
  // The release bundle is served from /app. Keep that prefix in client-side
  // navigation so a deep-link refresh stays in the V8 React application
  // instead of falling through to the legacy server-rendered UI.
  import.meta.env.VITE_APP_BASE_PATH || "/app"
).replace(/\/+$/, "");

export function appPath(path: string): string {
  const normalized = path.startsWith("/") ? path : `/${path}`;
  if (!APP_BASE_PATH) return normalized;
  return normalized === "/"
    ? `${APP_BASE_PATH}/`
    : `${APP_BASE_PATH}${normalized}`;
}

export function appRelativePath(pathname: string): string {
  if (!APP_BASE_PATH) return pathname || "/";
  if (pathname === APP_BASE_PATH) return "/";
  if (pathname.startsWith(`${APP_BASE_PATH}/`))
    return pathname.slice(APP_BASE_PATH.length) || "/";
  return pathname || "/";
}

/** Containers, Compose, deployments and server software are tabs of 应用;
 * their old addresses (with anything after them) open the tab. Returns the
 * new app-relative address, or undefined when the address is not an old one. */
export function mergedAppsPath(relative: string): string | undefined {
  const match = relative.match(/^\/(docker|compose|deployments|software)(?=$|[/?#])(.*)$/);
  if (!match) return undefined;
  const tab = match[1] === "docker" ? "containers" : match[1];
  return `/apps/${tab}${match[2]}`;
}

/** The pages the 待处理 entry stands for. */
export const INBOX_KEYS: readonly RouteKey[] = ["alerts", "notifications", "tasks"];

/** The navigation entry a page lights up: alerts, notifications and tasks
 * share 待处理. */
export function navKeyOf(route: RouteKey): RouteKey {
  return INBOX_KEYS.includes(route) ? "inbox" : route;
}

export function hostIdFromPath(pathname: string): string | undefined {
  const queryIndex = pathname.indexOf("?");
  if (queryIndex < 0) return undefined;
  const hostId = new URLSearchParams(pathname.slice(queryIndex + 1)).get("hostId")?.trim();
  return hostId || undefined;
}

export function routeFromPath(pathname: string): RouteKey {
  pathname = appRelativePath(pathname);
  if (pathname.startsWith("/hosts")) return "hosts";
  // The Agent setup guide belongs to Hosts but is not a host workspace.
  if (pathname.startsWith("/agent-guide")) return "hosts";
  if (pathname.startsWith("/search")) return "search";
  if (pathname.startsWith("/notifications")) return "notifications";
  if (pathname.startsWith("/monitor")) return "monitor";
  if (pathname.startsWith("/alerts")) return "alerts";
  if (pathname.startsWith("/terminal")) return "terminal";
  if (pathname.startsWith("/files")) return "files";
  if (pathname.startsWith("/ide")) return "ide";
  if (pathname.startsWith("/transfers")) return "transfers";
  if (pathname.startsWith("/processes")) return "processes";
  if (pathname.startsWith("/ports")) return "ports";
  if (pathname.startsWith("/cron")) return "cron";
  if (pathname.startsWith("/network")) return "network";
  if (pathname.startsWith("/storage")) return "storage";
  if (pathname.startsWith("/penetration")) return "penetration";
  if (pathname.startsWith("/docker")) return "docker";
  if (pathname.startsWith("/compose")) return "compose";
  if (pathname.startsWith("/websites")) return "websites";
  if (pathname.startsWith("/database")) return "database";
  if (pathname.startsWith("/backups")) return "backups";
  if (pathname.startsWith("/tasks")) return "tasks";
  if (pathname.startsWith("/audit")) return "audit";
  if (pathname.startsWith("/security")) return "security";
  if (pathname.startsWith("/probe")) return "probe";
  if (pathname.startsWith("/users")) return "users";
  if (pathname.startsWith("/settings")) return "settings";
  // The first-run wizard belongs to the settings, where it can be reopened.
  if (pathname.startsWith("/setup")) return "settings";
  if (pathname.startsWith("/ai")) return "ai";
  if (pathname.startsWith("/remote-desktop")) return "desktop";
  if (pathname.startsWith("/diagnostic")) return "diagnostic";
  if (pathname.startsWith("/services")) return "services";
  if (pathname.startsWith("/accounts")) return "accounts";
  if (pathname.startsWith("/software")) return "software";
  if (pathname.startsWith("/mcp")) return "mcp";
  if (pathname.startsWith("/plugins")) return "plugins";
  if (pathname.startsWith("/deployments")) return "deployments";
  if (pathname.startsWith("/apps")) return "apps";
  if (pathname.startsWith("/k8s")) return "k8s";
  if (pathname.startsWith("/vmlab")) return "vmlab";
  return "dashboard";
}

/** Resolve the context shown to the global AI assistant without changing the current URL. */
export function aiContextFromPath(pathname: string, fallback: RouteKey): RouteKey {
  const relative = appRelativePath(pathname).split("?", 1)[0] || "/";
  const workspaceMatch = relative.match(/^\/hosts\/[^/]+(?:\/([^/]+))?/);
  if (!workspaceMatch) return routeFromPath(relative) || fallback;
  const section = workspaceMatch[1] || "dashboard";
  const normalized = section === "overview" ? "dashboard" : section === "monitoring" ? "monitor" : section;
  const valid: RouteKey[] = [
    "dashboard", "monitor", "terminal", "files", "transfers", "services", "accounts",
    "processes", "ports", "software", "cron", "network", "storage", "docker", "compose",
    "websites", "database", "backups", "apps", "diagnostic", "penetration", "desktop",
  ];
  return valid.includes(normalized as RouteKey) ? normalized as RouteKey : fallback;
}

export function settingsSectionFromPath(pathname: string) {
  const relative = appRelativePath(pathname).split(/[?#]/, 1)[0];
  const match = relative.match(/^\/settings(?:\/([^/]+))?/);
  const section = match?.[1];
  return section === "account" || section === "system" || section === "appearance" || section === "terminal" || section === "runtime" || section === "agent" || section === "ai" || section === "members" || section === "credentials" || section === "notifications" || section === "security" || section === "advanced" || section === "about" ? section : "general";
}

export function routeMetadata(route: AppRoute, pathname = "") {
  const capabilityByRoute: Partial<Record<RouteKey, string>> = {
    monitor: "monitoring", terminal: "terminal", files: "files", services: "services", processes: "processes", ports: "network", software: "software", cron: "cron", network: "network", docker: "docker", compose: "docker", websites: "website", database: "database", backups: "backup", diagnostic: "monitoring", desktop: "remote_desktop",
  };
  return {
    ...route,
    titleKey: route.titleKey || route.labelKey,
    navGroup: route.navGroup || (route.key === "settings" ? "settings" : "workspace"),
    requiresHost: route.requiresHost ?? ["monitor", "terminal", "files", "services", "accounts", "processes", "ports", "software", "cron", "network", "storage", "docker", "compose", "websites", "database", "backups", "diagnostic", "desktop"].includes(route.key),
    requiresCapability: route.requiresCapability || capabilityByRoute[route.key],
    settingsSection: route.key === "settings" ? settingsSectionFromPath(pathname) : undefined,
  };
}

/** Where an address opens today. Containers, Compose, deployments and
 * software moved into 应用's tabs, so old links land there. Settings → AI
 * (light model, usage by purpose, model evaluation) stays a settings tab: it
 * used to send people to the assistant, where none of that is. */
export function currentPagePath(path: string) {
  const merged = mergedAppsPath(appRelativePath(path));
  return merged ? appPath(merged) : path;
}
