import type { LucideIcon } from "lucide-react";
import { Bot, Boxes, LayoutDashboard, Server } from "lucide-react";

export type RouteKey = "dashboard" | "hosts" | "docker" | "ai";

export interface AppRoute {
  key: RouteKey;
  label: string;
  description: string;
  path: string;
  icon: LucideIcon;
}

export const APP_ROUTES: AppRoute[] = [
  { key: "dashboard", label: "总览", description: "运行状态与风险", path: "/", icon: LayoutDashboard },
  { key: "hosts", label: "主机", description: "主机与 Agent", path: "/hosts", icon: Server },
  { key: "docker", label: "Docker", description: "容器与镜像", path: "/docker", icon: Boxes },
  { key: "ai", label: "AI 助手", description: "AI 运维工作台", path: "/ai", icon: Bot },
];

export function routeFromPath(pathname: string): RouteKey {
  if (pathname.startsWith("/hosts")) return "hosts";
  if (pathname.startsWith("/docker")) return "docker";
  if (pathname.startsWith("/ai")) return "ai";
  return "dashboard";
}
