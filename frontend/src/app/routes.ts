import type { LucideIcon } from "lucide-react";
import { Bot, Boxes, ClipboardCheck, LayoutDashboard, Network, Server, Wrench } from "lucide-react";

export type RouteKey = "dashboard" | "hosts" | "docker" | "ai" | "diagnostic" | "services" | "software";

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
  { key: "diagnostic", label: "诊断任务", description: "AI 只读诊断流程", path: "/diagnostic", icon: ClipboardCheck },
  { key: "services", label: "服务管理", description: "服务状态与生命周期", path: "/services", icon: Wrench },
  { key: "software", label: "软件清单", description: "Agent 能力发现", path: "/software", icon: Network },
];

export function routeFromPath(pathname: string): RouteKey {
  if (pathname.startsWith("/hosts")) return "hosts";
  if (pathname.startsWith("/docker")) return "docker";
  if (pathname.startsWith("/ai")) return "ai";
  if (pathname.startsWith("/diagnostic")) return "diagnostic";
  if (pathname.startsWith("/services")) return "services";
  if (pathname.startsWith("/software")) return "software";
  return "dashboard";
}
