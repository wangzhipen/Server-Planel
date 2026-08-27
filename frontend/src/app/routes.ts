import type { LucideIcon } from "lucide-react";
import { Bot, Boxes, ClipboardCheck, LayoutDashboard, Network, PackageCheck, Puzzle, Server, Wrench, Workflow } from "lucide-react";

export type RouteKey = "dashboard" | "hosts" | "docker" | "ai" | "diagnostic" | "services" | "software" | "mcp" | "plugins" | "deployments";

export interface AppRoute {
  key: RouteKey;
  labelKey: string;
  descriptionKey: string;
  path: string;
  icon: LucideIcon;
}

export const APP_ROUTES: AppRoute[] = [
  { key: "dashboard", labelKey: "nav.dashboard.label", descriptionKey: "nav.dashboard.description", path: "/", icon: LayoutDashboard },
  { key: "hosts", labelKey: "nav.hosts.label", descriptionKey: "nav.hosts.description", path: "/hosts", icon: Server },
  { key: "docker", labelKey: "nav.docker.label", descriptionKey: "nav.docker.description", path: "/docker", icon: Boxes },
  { key: "ai", labelKey: "nav.ai.label", descriptionKey: "nav.ai.description", path: "/ai", icon: Bot },
  { key: "diagnostic", labelKey: "nav.diagnostic.label", descriptionKey: "nav.diagnostic.description", path: "/diagnostic", icon: ClipboardCheck },
  { key: "services", labelKey: "nav.services.label", descriptionKey: "nav.services.description", path: "/services", icon: Wrench },
  { key: "software", labelKey: "nav.software.label", descriptionKey: "nav.software.description", path: "/software", icon: Network },
  { key: "mcp", labelKey: "nav.mcp.label", descriptionKey: "nav.mcp.description", path: "/mcp", icon: Workflow },
  { key: "plugins", labelKey: "nav.plugins.label", descriptionKey: "nav.plugins.description", path: "/plugins", icon: Puzzle },
  { key: "deployments", labelKey: "nav.deployments.label", descriptionKey: "nav.deployments.description", path: "/deployments", icon: PackageCheck },
];

export function routeFromPath(pathname: string): RouteKey {
  if (pathname.startsWith("/hosts")) return "hosts";
  if (pathname.startsWith("/docker")) return "docker";
  if (pathname.startsWith("/ai")) return "ai";
  if (pathname.startsWith("/diagnostic")) return "diagnostic";
  if (pathname.startsWith("/services")) return "services";
  if (pathname.startsWith("/software")) return "software";
  if (pathname.startsWith("/mcp")) return "mcp";
  if (pathname.startsWith("/plugins")) return "plugins";
  if (pathname.startsWith("/deployments")) return "deployments";
  return "dashboard";
}
