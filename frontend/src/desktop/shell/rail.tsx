// The shell's rail, panel switcher, saved layout and gateway health.
import { Fragment, useCallback, useEffect, useRef, useState } from "react";
import { forgetOffline } from "@/lib/ai-offline-cache";
import { CircleUser, Languages, LogOut, MonitorCog, Moon, MoreHorizontal, PanelLeftClose, PanelLeftOpen, Pencil, Plus, Sun, UserRound } from "lucide-react";
import { APP_ROUTES, navKeyOf, type RouteKey } from "@/app/routes";
import { NAV_GROUPS, NAV_SECONDARY } from "@/components/sidebar";
import { filterNavGroups, usePanelModules } from "@/lib/panel-modules";
import { initials } from "@/hooks/use-shell-session";
import { useI18n } from "@/i18n";
import type { WorkbenchTab } from "@/layouts/workbench-layout";
import { desktopPost } from "@/lib/desktop";
import { cn } from "@/lib/utils";
import { useTheme } from "@/themes/theme-provider";
import { PanelIdentityDialog, PanelMark, panelTitle } from "@/desktop/panel-identity";
import { settleHealth, type HealthStreak } from "@/desktop/health-streak";
import { Menu, type MenuEntry } from "@/desktop/menu";
import { useNativeState } from "@/desktop/native";
import { PlainButton } from "@/components/ui/plain-button";
import { useSlidingIndicator } from "@/lib/use-sliding-indicator";
import { preloadPage } from "@/app/shell/pages";
import { useMoreBelow } from "@/lib/scroll-more";

export const layoutKey = "server-panel-desktop-layout-v1";

const routeByKey = new Map(APP_ROUTES.map((route) => [route.key, route]));

// The sidebar is either icons alone or wide enough to read its labels.
export const RAIL_NARROW = 56;

const RAIL_MIN_WIDE = 148;

const RAIL_MAX = 300;

export const clampRail = (value: number) => value < (RAIL_NARROW + RAIL_MIN_WIDE) / 2 ? RAIL_NARROW : Math.min(RAIL_MAX, Math.max(RAIL_MIN_WIDE, value));

export function readLayout() {
  const defaults = { railWidth: 196, railWide: 196, treeWidth: 264, treeCollapsed: false, aiOpen: false, dockHeight: 280, dockOpen: false };
  try {
    const value = JSON.parse(window.localStorage.getItem(layoutKey) || "{}") as Partial<typeof defaults>;
    return {
      railWidth: clampRail(Number(value.railWidth) || defaults.railWidth),
      railWide: clampRail(Number(value.railWide) || defaults.railWide),
      treeWidth: Math.min(420, Math.max(190, Number(value.treeWidth) || defaults.treeWidth)),
      treeCollapsed: value.treeCollapsed === true,
      aiOpen: value.aiOpen === true,
      dockHeight: Math.min(480, Math.max(160, Number(value.dockHeight) || defaults.dockHeight)),
      dockOpen: value.dockOpen === true,
    };
  } catch {
    return defaults;
  }
}

/** How the panel server answers the gateway, read every 15 seconds (sooner while it is down). */
export function useGatewayHealth() {
  const [health, setHealth] = useState<{ online: boolean; latencyMs?: number; code?: string; known: boolean; lastOnline?: number }>({ online: true, known: false });
  const lastOnline = useRef<number | undefined>(undefined);
  const streak = useRef<HealthStreak>({ shown: true, known: false, against: 0 });
  const check = useCallback(async () => {
    let answer: { online: boolean; latencyMs?: number; code?: string };
    try {
      const response = await fetch("/__gateway/health", { cache: "no-store" });
      const body = (await response.json()) as { online?: boolean; latencyMs?: number; code?: string };
      answer = { online: Boolean(body.online), latencyMs: body.latencyMs, code: body.code };
    } catch {
      answer = { online: false };
    }
    // A changed certificate is a fact to act on, not a passing failure.
    streak.current = answer.code === "certificate" ? { shown: false, known: true, against: 0 } : settleHealth(streak.current, answer.online);
    if (answer.online) lastOnline.current = Date.now();
    setHealth({ ...answer, online: streak.current.shown, known: true, lastOnline: lastOnline.current });
    // A disagreeing answer is checked again soon, not at the next poll.
    if (streak.current.against > 0) window.setTimeout(() => void checkAgain.current(), 3_000);
  }, []);
  const checkAgain = useRef(check);
  checkAgain.current = check;
  useEffect(() => { void check(); }, [check]);
  useEffect(() => {
    const timer = window.setInterval(() => void check(), health.online ? 15_000 : 4_000);
    return () => window.clearInterval(timer);
  }, [check, health.online]);
  return { ...health, check };
}

export function ActivityRail({ activeRoute, username, role, wide, width, onToggle, onNavigate, onOpenSettings }: { activeRoute: RouteKey; username: string; role: string; wide: boolean; width: number; onToggle: () => void; onNavigate: (path: string) => void; onOpenSettings: () => void }) {
  const { t, tx, language, setLanguage } = useI18n();
  const { theme, toggleTheme } = useTheme();
  const [menu, setMenu] = useState<null | { kind: "more" | "user"; x: number; y: number }>(null);
  // Optional modules that are turned off are left out (lib/panel-modules.ts).
  const { modules } = usePanelModules();
  // The six areas; wide, each under its heading. Narrow, the everyday
  // entries stay as icons and the rest sit behind More.
  const groups = filterNavGroups(NAV_GROUPS, modules).map((group) => ({ ...group, keys: group.keys.filter((key) => key !== "settings" && routeByKey.has(key)) })).filter((group) => group.keys.length);
  const primary = groups.flatMap((group) => group.keys).filter((key) => !NAV_SECONDARY.includes(key));
  const moreKeys = groups.flatMap((group) => group.keys).filter((key) => NAV_SECONDARY.includes(key));
  const activeKey = navKeyOf(activeRoute);
  const item = (key: RouteKey) => {
    const route = routeByKey.get(key)!;
    const Icon = route.icon;
    const label = t(route.labelKey);
    return <PlainButton key={key} type="button" className={cn("dt-rail-item", activeKey === key && "dt-rail-item-active")} title={label} aria-label={label} aria-current={activeKey === key ? "page" : undefined} onPointerEnter={() => preloadPage(key, route.path)} onClick={() => onNavigate(route.path)}><Icon className="h-[18px] w-[18px] shrink-0" />{wide && <span className="dt-rail-label">{label}</span>}</PlainButton>;
  };
  const moreEntries: MenuEntry[] = moreKeys.map((key) => {
    const route = routeByKey.get(key)!;
    const Icon = route.icon;
    return { label: t(route.labelKey), icon: <Icon className="h-3.5 w-3.5" />, checked: activeKey === key, onSelect: () => onNavigate(route.path) };
  });
  const userEntries: MenuEntry[] = [
    { label: t("header.personalSettings"), icon: <UserRound className="h-3.5 w-3.5" />, onSelect: () => onNavigate("/settings/account") },
    { label: theme === "light" ? t("header.switchToDark") : t("header.switchToLight"), icon: theme === "light" ? <Moon className="h-3.5 w-3.5" /> : <Sun className="h-3.5 w-3.5" />, onSelect: toggleTheme },
    { label: tx("English", "中文"), icon: <Languages className="h-3.5 w-3.5" />, onSelect: () => setLanguage(language === "zh-CN" ? "en-US" : "zh-CN") },
    { label: tx("客户端设置", "Client settings"), icon: <MonitorCog className="h-3.5 w-3.5" />, hint: "Ctrl+,", onSelect: onOpenSettings },
    { separator: true },
    { label: t("header.logout"), icon: <LogOut className="h-3.5 w-3.5" />, danger: true, onSelect: () => { forgetOffline(); window.location.assign("/logout"); } },
  ];
  const open = (kind: "more" | "user") => (event: React.MouseEvent) => {
    const box = event.currentTarget.getBoundingClientRect();
    setMenu({ kind, x: box.right + 6, y: kind === "more" ? box.top : box.bottom - 8 });
  };
  const moreActive = moreKeys.includes(activeKey);
  // The sidebar's pages load their code while the client is idle, a few at a
  // time, so the first click on each opens it without a loading line.
  useEffect(() => {
    const queue = [...primary, ...moreKeys, "settings" as RouteKey];
    let handle = 0;
    const idle = (next: () => void): number => (typeof window.requestIdleCallback === "function" ? window.requestIdleCallback(next, { timeout: 4000 }) : window.setTimeout(next, 400));
    const step = () => {
      const key = queue.shift();
      if (!key) return;
      const route = routeByKey.get(key);
      if (route) preloadPage(key, route.path);
      handle = idle(step);
    };
    handle = window.setTimeout(() => { handle = idle(step); }, 2500);
    return () => { window.clearTimeout(handle); if (typeof window.cancelIdleCallback === "function") window.cancelIdleCallback(handle); };
    // Once per sidebar: the keys only change with permissions.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [primary.join(","), moreKeys.join(",")]);
  // One highlight per group slides to the page you open instead of jumping.
  const topGroup = useRef<HTMLDivElement | null>(null);
  const moreBelow = useMoreBelow(topGroup, `${wide}:${moreKeys.length}`);
  const bottomGroup = useRef<HTMLDivElement | null>(null);
  const slide = `${activeRoute}:${wide}:${width}`;
  const topSlider = useSlidingIndicator(topGroup, ".dt-rail-item-active", slide);
  const bottomSlider = useSlidingIndicator(bottomGroup, ".dt-rail-item-active", slide);
  return (
    <nav className={cn("dt-rail", wide && "dt-rail-wide")} style={{ width }} aria-label={t("app.workspace")}>
      <div ref={topGroup} className="dt-rail-group" data-more={moreBelow || undefined}><span className="dt-rail-slider" style={topSlider} aria-hidden="true" />
        {wide
          ? groups.map((group) => <Fragment key={group.en}><p className="dt-rail-heading">{tx(group.title, group.en)}</p>{group.keys.map(item)}</Fragment>)
          : <>{primary.map(item)}{moreKeys.length > 0 && <PlainButton type="button" className={cn("dt-rail-item", moreActive && "dt-rail-item-active")} title={tx("更多", "More")} aria-label={tx("更多", "More")} aria-haspopup="menu" onClick={open("more")}><MoreHorizontal className="h-[18px] w-[18px]" /></PlainButton>}</>}
      </div>
      <div ref={bottomGroup} className="dt-rail-group">
        <span className="dt-rail-slider" style={bottomSlider} aria-hidden="true" />
        {routeByKey.has("settings") && item("settings")}
        <PlainButton type="button" className="dt-rail-item" title={wide ? tx("收起侧栏（Ctrl+B）", "Collapse sidebar (Ctrl+B)") : tx("展开侧栏（Ctrl+B）", "Expand sidebar (Ctrl+B)")} aria-label={wide ? tx("收起侧栏", "Collapse sidebar") : tx("展开侧栏", "Expand sidebar")} aria-expanded={wide} onClick={onToggle}>{wide ? <PanelLeftClose className="h-[18px] w-[18px] shrink-0" /> : <PanelLeftOpen className="h-[18px] w-[18px] shrink-0" />}{wide && <span className="dt-rail-label">{tx("收起侧栏", "Collapse sidebar")}</span>}</PlainButton>
        <PlainButton type="button" className="dt-rail-user" title={`${username} · ${role}`} aria-label={t("header.userMenu")} aria-haspopup="menu" onClick={open("user")}><span className="dt-rail-avatar">{initials(username)}</span>{wide && <span className="dt-rail-who"><span className="dt-rail-label">{username}</span><small>{role}</small></span>}</PlainButton>
      </div>
      {menu?.kind === "more" && <Menu x={menu.x} y={menu.y} width={200} entries={moreEntries} onClose={() => setMenu(null)} />}
      {menu?.kind === "user" && (
        <Menu
          x={menu.x}
          y={menu.y}
          width={248}
          entries={userEntries}
          onClose={() => setMenu(null)}
          header={<div className="flex items-center gap-2.5 px-2.5 pb-2 pt-1.5"><CircleUser className="h-7 w-7 shrink-0 text-muted-foreground" /><div className="min-w-0"><p className="truncate text-body-sm font-medium">{username}</p><p className="truncate text-xs text-muted-foreground">{role}</p></div></div>}
        />
      )}
    </nav>
  );
}

export function PanelSwitcher({ panelName, onOpenSettings, onOpenShortcuts }: { panelName: string; onOpenSettings: () => void; onOpenShortcuts: () => void }) {
  const { tx } = useI18n();
  const { panels } = useNativeState();
  const [menu, setMenu] = useState<{ x: number; y: number } | null>(null);
  const [editing, setEditing] = useState(false);
  const current = panels.find((panel) => panel.current);
  const entries: MenuEntry[] = [
    ...panels.map<MenuEntry>((panel) => {
      const host = panel.url.replace(/^https?:\/\//, "");
      return { label: panel.name || host, sub: panel.name ? host : undefined, icon: panel.icon ? <PanelMark icon={panel.icon} size={16} /> : undefined, checked: panel.current, onSelect: () => { if (!panel.current) desktopPost({ t: "switchPanel", id: panel.id }); } };
    }),
    ...panels.filter((panel) => !panel.current).map<MenuEntry>((panel) => ({
      label: tx("在新窗口打开 {name}", "Open {name} in a window", { name: panel.name || panel.url.replace(/^https?:\/\//, "") }),
      onSelect: () => desktopPost({ t: "openPanel", id: panel.id }),
    })),
    { separator: true },
    ...(current ? [{ label: tx("名称、图标和地址…", "Name, picture and addresses…"), icon: <Pencil className="h-3.5 w-3.5" />, onSelect: () => setEditing(true) }] : []),
    { label: tx("连接其他面板…", "Connect to another panel…"), icon: <Plus className="h-3.5 w-3.5" />, onSelect: () => desktopPost({ t: "showConnect" }) },
    { label: tx("新建窗口", "New window"), hint: "Ctrl+Shift+N", onSelect: () => desktopPost({ t: "newWindow" }) },
    { separator: true },
    { label: tx("客户端设置", "Client settings"), hint: "Ctrl+,", onSelect: onOpenSettings },
    { label: tx("键盘快捷键", "Keyboard shortcuts"), hint: "F1", onSelect: onOpenShortcuts },
    { label: tx("退出 Server Panel", "Quit Server Panel"), onSelect: () => desktopPost({ t: "quit" }) },
  ];
  return (
    <>
      <PlainButton type="button" className="dt-brand" title={tx("切换面板、新建窗口和客户端设置", "Switch panel, new window and client settings")} aria-haspopup="menu" onClick={(event) => { const box = event.currentTarget.getBoundingClientRect(); setMenu({ x: box.left + 4, y: box.bottom + 2 }); }}>
        <PanelMark icon={current?.icon} />
        <span className="dt-brand-name">{current ? panelTitle(current) : panelName}</span>
      </PlainButton>
      <PanelIdentityDialog panel={editing && current ? current : null} onClose={() => setEditing(false)} />
      {menu && <Menu x={menu.x} y={menu.y} width={280} entries={entries} onClose={() => setMenu(null)} />}
    </>
  );
}

export type { WorkbenchTab } from "@/layouts/workbench-layout";
