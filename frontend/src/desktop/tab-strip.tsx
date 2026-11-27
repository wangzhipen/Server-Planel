import { tabKeyAction } from "@/desktop/tab-keys";
import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";
import { ChevronDown, Columns2, Plus, X } from "lucide-react";
import { appRelativePath } from "@/app/routes";
import { useI18n } from "@/i18n";
import "@/i18n/pages/desktop-tabs";
import { desktopPost, isDetachedWindow, isStickyPath, type DesktopActions } from "@/lib/desktop";
import { announceHandoff } from "@/lib/terminal-handoff";
import { cn } from "@/lib/utils";
import { Menu, type MenuEntry } from "@/desktop/menu";
import { useNativeState } from "@/desktop/native";
import { dragHandlers } from "@/desktop/window-controls";
import { moveTabToWindow } from "@/desktop/tab-transfer";
import { WorkspaceButton } from "@/desktop/workspace-menu";
import { PlainButton } from "@/components/ui/plain-button";

export type StripTab = { path: string; title: string; host?: string; offline?: boolean };

const TAB_WIDTH = 144;
// Dragged this far below the title bar, a tab comes off into its own window.
const TEAR_DISTANCE = 44;

/** Moves a tab to a window of its own, terminals with their shells running. */
export function popOutTab(path: string, actions: DesktopActions) {
  moveTabToWindow(path, (moved) => actions.close(moved));
}

/** Sends a tab back to its panel's full window; a window left with nothing closes. */
export function returnTab(path: string, alone: boolean, actions: DesktopActions, target: string) {
  desktopPost({ t: "adopt", path: appRelativePath(announceHandoff(path, target || "main")) });
  if (alone) desktopPost({ t: "close" });
  else actions.close(path);
}

export function canPopOut(path: string, tabCount: number) {
  if (tabCount > 1) return true;
  return !isDetachedWindow() && appRelativePath(path).split("?", 1)[0] !== "/";
}

export function TabStrip({ tabs, active, split, actions }: { tabs: StripTab[]; active: string; split: string; actions: DesktopActions }) {
  const { tx, t } = useI18n();
  const { canAdopt, adoptTo } = useNativeState();
  const box = useRef<HTMLDivElement>(null);
  const [menu, setMenu] = useState<{ path: string; x: number; y: number } | null>(null);
  const [overflowMenu, setOverflowMenu] = useState<{ x: number; y: number } | null>(null);
  const [overflowing, setOverflowing] = useState(false);

  useEffect(() => {
    box.current?.querySelector<HTMLElement>("[aria-selected='true']")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [active, tabs.length]);
  // U-15: tabs scrolled out of view left no trace; fade the edge that hides some.
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const mark = () => {
      el.dataset.moreLeft = String(el.scrollLeft > 1);
      el.dataset.moreRight = String(el.scrollLeft + el.clientWidth < el.scrollWidth - 1);
      setOverflowing(el.scrollWidth > el.clientWidth + 2);
    };
    // A window made narrower must not leave the shown tab out of sight.
    const keepShown = () => {
      const shown = el.querySelector<HTMLElement>("[aria-selected='true']");
      if (shown) {
        const left = shown.getBoundingClientRect().left - el.getBoundingClientRect().left + el.scrollLeft;
        if (left < el.scrollLeft) el.scrollLeft = left;
        else if (left + shown.offsetWidth > el.scrollLeft + el.clientWidth) el.scrollLeft = left + shown.offsetWidth - el.clientWidth;
      }
      mark();
    };
    mark();
    el.addEventListener("scroll", mark, { passive: true });
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(keepShown);
    observer?.observe(el);
    return () => { el.removeEventListener("scroll", mark); observer?.disconnect(); };
  }, [tabs.length]);

  // The tab follows the pointer and the others slide out of the way; only the
  // final order reaches the workbench.
  const beginDrag = (event: ReactPointerEvent<HTMLDivElement>, path: string) => {
    const node = event.currentTarget;
    const strip = box.current;
    if (!strip) return;
    const order = Array.from(strip.querySelectorAll<HTMLElement>("[data-tab]"));
    const from = order.indexOf(node);
    const width = node.getBoundingClientRect().width;
    const startX = event.clientX;
    const startY = event.clientY;
    const barBottom = strip.getBoundingClientRect().bottom;
    let to = from;
    let moved = false;
    let tear = false;
    node.setPointerCapture(event.pointerId);
    const move = (next: PointerEvent) => {
      const dx = next.clientX - startX;
      if (!moved && Math.abs(dx) < 4 && Math.abs(next.clientY - startY) < 8) return;
      if (!moved) { moved = true; node.classList.add("dt-tab-dragging"); }
      const bounds = strip.getBoundingClientRect();
      const left = order[0].getBoundingClientRect().left + strip.scrollLeft * 0;
      const min = bounds.left - (left + from * width);
      const max = bounds.right - (left + (from + 1) * width);
      node.style.transform = `translateX(${Math.max(min, Math.min(max, dx))}px)`;
      to = Math.max(0, Math.min(order.length - 1, from + Math.round(dx / width)));
      order.forEach((other, index) => {
        if (other === node) return;
        let shift = 0;
        if (from < to && index > from && index <= to) shift = -width;
        if (from > to && index >= to && index < from) shift = width;
        other.style.transform = shift ? `translateX(${shift}px)` : "";
      });
      tear = canPopOut(path, tabs.length) && next.clientY > barBottom + TEAR_DISTANCE;
      node.classList.toggle("dt-tab-tear", tear);
    };
    const finish = () => {
      node.removeEventListener("pointermove", move);
      node.removeEventListener("pointerup", finish);
      node.removeEventListener("pointercancel", finish);
      order.forEach((other) => { other.style.transform = ""; });
      node.classList.remove("dt-tab-dragging", "dt-tab-tear");
      if (!moved) return;
      if (tear) popOutTab(path, actions);
      else if (to !== from) actions.reorder(path, order[to].dataset.tab || "");
    };
    node.addEventListener("pointermove", move);
    node.addEventListener("pointerup", finish);
    node.addEventListener("pointercancel", finish);
  };

  const menuEntries = (path: string): MenuEntry[] => {
    const last = tabs[tabs.length - 1]?.path === path;
    const alone = tabs.length < 2;
    return [
      { label: tx("移到独立窗口", "Move to its own window"), hint: "Ctrl+Shift+D", disabled: !canPopOut(path, tabs.length), onSelect: () => popOutTab(path, actions) },
      ...(isDetachedWindow() && canAdopt ? [{ label: tx("移回主窗口", "Move back to main window"), onSelect: () => returnTab(path, alone, actions, adoptTo) }] : []),
      { label: split === path ? tx("取消并排显示", "Stop showing side by side") : tx("与当前页并排显示", "Show side by side"), disabled: path === active && !split, onSelect: () => actions.splitWith(path) },
      { label: tx("复制页面链接", "Copy page link"), onSelect: () => actions.copyLink(path) },
      { separator: true },
      { label: tx("关闭", "Close"), hint: "Ctrl+W", disabled: alone, onSelect: () => actions.close(path) },
      { label: tx("关闭其他标签", "Close other tabs"), disabled: alone, onSelect: () => actions.closeOthers(path) },
      { label: tx("关闭右侧标签", "Close tabs to the right"), disabled: last, onSelect: () => actions.closeRight(path) },
      { separator: true },
      { label: tx("重新打开关闭的标签", "Reopen closed tab"), hint: "Ctrl+Shift+T", onSelect: () => actions.reopenClosed() },
    ];
  };

  return (
    <div className="dt-tabs-wrap" {...dragHandlers()}>
      <div
        ref={box}
        role="tablist"
        aria-label={tx("打开的页面", "Open pages")}
        className="dt-tabs"
        style={{ flexBasis: tabs.length * TAB_WIDTH }}
        onWheel={(event) => { if (box.current) box.current.scrollLeft += event.deltaY; }}
        onKeyDown={(event) => {
          const index = tabs.findIndex((tab) => tab.path === (event.target as HTMLElement).dataset.tab);
          const action = tabKeyAction(event.key, event.shiftKey, index, tabs.length);
          if (!action) return;
          event.preventDefault();
          const tab = tabs[index];
          if (action.kind === "close") actions.close(tab.path);
          else if (action.kind === "menu") {
            const rect = (event.target as HTMLElement).getBoundingClientRect();
            setMenu({ path: tab.path, x: rect.left + 8, y: rect.bottom });
          } else {
            const next = tabs[action.index].path;
            actions.activate(next);
            box.current?.querySelector<HTMLElement>(`[data-tab="${CSS.escape(next)}"]`)?.focus();
          }
        }}
        {...dragHandlers()}
      >
        {tabs.map((tab) => (
          <div
            key={tab.path}
            data-tab={tab.path}
            role="tab"
            tabIndex={tab.path === active ? 0 : -1}
            aria-selected={tab.path === active}
            title={tab.host ? `${tab.title} · ${tab.host}${tab.offline ? tx("（离线）", " (offline)") : ""}` : tab.title}
            className={cn("dt-tab", tab.path === active && "dt-tab-active", tab.path === split && "dt-tab-split")}
            onPointerDown={(event) => {
              if (event.button !== 0 || (event.target as HTMLElement).closest("button")) return;
              if (tab.path !== active) actions.activate(tab.path);
              beginDrag(event, tab.path);
            }}
            onAuxClick={(event) => { if (event.button === 1 && tabs.length > 1) { event.preventDefault(); actions.close(tab.path); } }}
            onMouseDown={(event) => { if (event.button === 1) event.preventDefault(); }}
            onContextMenu={(event) => { event.preventDefault(); setMenu({ path: tab.path, x: event.clientX, y: event.clientY }); }}
          >
            {tab.offline ? <span className="dt-tab-dot" aria-hidden="true" /> : isStickyPath(tab.path) && <span className="dt-tab-dot dt-tab-dot-live" aria-hidden="true" />}
            <span className="dt-tab-label">{tab.title}{tab.host && <span className="dt-tab-host">{tab.host}</span>}</span>
            {tabs.length > 1 && (
              <PlainButton type="button" tabIndex={-1} className="dt-tab-close" title={tx("关闭（Ctrl+W）", "Close (Ctrl+W)")} aria-label={tx("关闭 {title}", "Close {title}", { title: tab.title })} onClick={() => actions.close(tab.path)}>
                <X className="h-3 w-3" />
              </PlainButton>
            )}
          </div>
        ))}
      </div>
      {(tabs.length > 4 || overflowing) && (
        <PlainButton
          type="button"
          className={cn("dt-bar-button dt-tab-overflow", overflowMenu && "dt-bar-button-on")}
          title={t("desktopTabs.overflowLabel", { count: tabs.length })}
          aria-label={t("desktopTabs.overflowLabel", { count: tabs.length })}
          aria-expanded={Boolean(overflowMenu)}
          onClick={(event) => {
            const rect = event.currentTarget.getBoundingClientRect();
            setOverflowMenu((cur) => cur ? null : { x: rect.left, y: rect.bottom + 4 });
          }}
        >
          <span>{tabs.length}</span>
          <ChevronDown className="h-3 w-3" />
        </PlainButton>
      )}
      {!isDetachedWindow() && <WorkspaceButton tabs={tabs.map(({ path, title }) => ({ path, title }))} active={active} actions={actions} />}
      <PlainButton type="button" className="dt-bar-button" title={tx("打开页面（Ctrl+T）", "Open a page (Ctrl+T)")} aria-label={tx("打开页面", "Open a page")} onClick={() => actions.newTab()}><Plus className="h-4 w-4" /></PlainButton>
      {tabs.length > 1 && <PlainButton type="button" className={cn("dt-bar-button", split && "dt-bar-button-on")} aria-pressed={Boolean(split)} title={split ? tx("取消并排显示", "Stop side by side") : tx("并排显示两个标签", "Show two tabs side by side")} aria-label={tx("并排显示", "Side by side")} onClick={() => actions.toggleSplit()}><Columns2 className="h-4 w-4" /></PlainButton>}
      {menu && <Menu x={menu.x} y={menu.y} entries={menuEntries(menu.path)} onClose={() => setMenu(null)} />}
      {overflowMenu && (
        <Menu
          x={overflowMenu.x}
          y={overflowMenu.y}
          entries={[
            ...tabs.map<MenuEntry>((tab) => ({
              label: tab.host ? `${tab.title} · ${tab.host}` : tab.title,
              hint: tab.path === active ? t("desktopTabs.overflowActiveBadge") : undefined,
              onSelect: () => actions.activate(tab.path),
            })),
            { separator: true },
            { label: t("desktopTabs.overflowCloseOthers"), disabled: tabs.length < 2, onSelect: () => actions.closeOthers(active) },
            { label: t("desktopTabs.overflowReopenClosed"), hint: "Ctrl+Shift+T", onSelect: () => actions.reopenClosed() },
          ]}
          onClose={() => setOverflowMenu(null)}
        />
      )}
    </div>
  );
}
