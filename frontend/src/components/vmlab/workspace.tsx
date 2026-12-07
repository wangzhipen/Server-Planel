import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { ArrowLeft, CheckSquare, ChevronDown, ChevronRight, Loader2, MoreHorizontal, Search, Square, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { MenuItem, MenuSeparator, Popover } from "@/components/ui/popover";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/workspace";

// The VM lab's shared layout: a list of machines on the left and the chosen
// machine on the right. The lab on this computer, the panel server's KVM lab
// and the computers seen from the panel all use it with their own data.

export type MachineStatus = "running" | "stopped" | "paused" | "busy" | "error" | "offline";

export type WorkspaceRow = {
  id: string;
  name: string;
  status: MachineStatus;
  statusText: string;
  /** Rows with the same group are listed together; empty means ungrouped. */
  group?: string;
  /** One line under the name: system, size. */
  subtitle?: string;
  address?: string;
  /** Percentages, shown as small bars while running. */
  cpu?: number;
  memory?: number;
  busy?: boolean;
  /** Something needs a look: shown as a warning dot with this text. */
  attention?: string;
};

export type LabAction = {
  key: string;
  label: string;
  icon?: ReactNode;
  tone?: "primary" | "danger";
  disabled?: boolean;
  hint?: string;
  run: () => void;
};

const dot: Record<MachineStatus, string> = {
  running: "online",
  stopped: "idle",
  paused: "unknown",
  busy: "busy",
  error: "offline",
  offline: "idle",
};

export function statusVariant(status: MachineStatus) {
  return ({ running: "success", stopped: "secondary", paused: "warning", busy: "default", error: "danger", offline: "secondary" } as const)[status];
}

function stored(key: string, fallback: string) {
  try {
    return window.localStorage.getItem(key) || fallback;
  } catch {
    return fallback;
  }
}

function store(key: string, value: string) {
  try {
    window.localStorage.setItem(key, value);
  } catch {
    /* not kept */
  }
}

/** A tab choice kept across visits. */
export function useStoredTab(key: string, fallback: string) {
  const [tab, setTab] = useState(() => stored(key, fallback));
  return [tab, (next: string) => { setTab(next); store(key, next); }] as const;
}

// ---- context menu ----

type MenuState = { x: number; y: number; actions: LabAction[] } | null;

function ContextMenu({ menu, onClose }: { menu: MenuState; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState({ left: 0, top: 0 });
  useEffect(() => {
    if (!menu) return;
    const close = (event: Event) => {
      if (event instanceof MouseEvent && ref.current?.contains(event.target as Node)) return;
      onClose();
    };
    const key = (event: KeyboardEvent) => { if (event.key === "Escape") onClose(); };
    window.addEventListener("mousedown", close);
    window.addEventListener("scroll", close, true);
    window.addEventListener("resize", close);
    window.addEventListener("keydown", key);
    return () => {
      window.removeEventListener("mousedown", close);
      window.removeEventListener("scroll", close, true);
      window.removeEventListener("resize", close);
      window.removeEventListener("keydown", key);
    };
  }, [menu, onClose]);
  useEffect(() => {
    if (!menu || !ref.current) return;
    const box = ref.current.getBoundingClientRect();
    setPosition({ left: Math.max(4, Math.min(menu.x, window.innerWidth - box.width - 4)), top: Math.max(4, Math.min(menu.y, window.innerHeight - box.height - 4)) });
  }, [menu]);
  if (!menu) return null;
  return createPortal(
    <div ref={ref} role="menu" className="fixed z-[60] w-56 rounded-2xl border bg-card p-1.5 shadow-elev3" style={position}>
      <ActionList actions={menu.actions} onDone={onClose} />
    </div>,
    document.body,
  );
}

/** Menu entries; danger actions go last behind a separator. */
function ActionList({ actions, onDone }: { actions: LabAction[]; onDone: () => void }) {
  const normal = actions.filter((action) => action.tone !== "danger");
  const danger = actions.filter((action) => action.tone === "danger");
  const item = (action: LabAction) => (
    <MenuItem key={action.key} icon={action.icon} hint={action.hint} destructive={action.tone === "danger"} disabled={action.disabled} onSelect={() => { onDone(); action.run(); }}>{action.label}</MenuItem>
  );
  return <>{normal.map(item)}{normal.length > 0 && danger.length > 0 && <MenuSeparator />}{danger.map(item)}</>;
}

/** "More" button with the actions in a menu. */
export function MoreActions({ actions, label }: { actions: LabAction[]; label?: string }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  if (actions.length === 0) return null;
  return (
    <Popover open={open} onOpenChange={setOpen} className="w-60"
      trigger={<Button size="sm" variant="outline" aria-expanded={open} onClick={() => setOpen((value) => !value)}><MoreHorizontal className="h-4 w-4" />{label || t("workspace.more")}</Button>}>
      <ActionList actions={actions} onDone={() => setOpen(false)} />
    </Popover>
  );
}

function ActionButton({ action, size = "sm" }: { action: LabAction; size?: "sm" | "default" }) {
  return (
    <Button size={size} variant={action.tone === "primary" ? "default" : action.tone === "danger" ? "destructive" : "outline"} disabled={action.disabled} title={action.hint} onClick={action.run}>
      {action.icon}{action.label}
    </Button>
  );
}

// ---- list ----

function MiniBar({ value, label }: { value: number; label: string }) {
  const level = value >= 90 ? "bg-destructive" : value >= 75 ? "bg-warning" : "bg-primary";
  return (
    <span className="flex min-w-0 flex-1 items-center gap-1" title={`${label} ${Math.round(value)}%`}>
      <span className="w-6 shrink-0 text-micro text-muted-foreground">{label}</span>
      <span className="h-1 flex-1 rounded-full bg-muted"><span className={cn("block h-1 rounded-full", level)} style={{ width: `${Math.max(2, Math.min(100, value))}%` }} /></span>
    </span>
  );
}

function Row({ row, selected, checked, selecting, onSelect, onCheck, onMenu }: {
  row: WorkspaceRow; selected: boolean; checked: boolean; selecting: boolean;
  onSelect: () => void; onCheck: () => void; onMenu: (x: number, y: number) => void;
}) {
  const { t } = useI18n();
  return (
    <div role="option" aria-selected={selected} tabIndex={-1}
      onClick={onSelect} onContextMenu={(event) => { event.preventDefault(); onMenu(event.clientX, event.clientY); }}
      className={cn("group flex cursor-pointer items-start gap-2 rounded-lg px-2 py-1.5 text-sm transition-colors", selected ? "bg-primary/10" : "hover:bg-muted")}>
      <PlainButton type="button" aria-label={checked ? t("workspace.unselect") : t("workspace.select")}
        className={cn("mt-0.5 shrink-0 text-muted-foreground hover:text-foreground", !selecting && !checked && "opacity-0 group-hover:opacity-100 max-md:opacity-100")}
        onClick={(event) => { event.stopPropagation(); onCheck(); }}>
        {checked ? <CheckSquare className="h-4 w-4 text-primary" /> : <Square className="h-4 w-4" />}
      </PlainButton>
      <span className="status-dot mt-1.5" data-status={dot[row.status]} />
      <span className="min-w-0 flex-1">
        <span className="flex items-center gap-1.5">
          <span className="truncate font-medium">{row.name}</span>
          {row.busy && <Loader2 className="h-3 w-3 shrink-0 animate-spin text-muted-foreground" />}
          {row.attention && <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-warning" title={row.attention} />}
          <span className="ml-auto shrink-0 text-micro text-muted-foreground">{row.statusText}</span>
        </span>
        {(row.subtitle || row.address) && <span className="num block truncate text-micro text-muted-foreground">{[row.address, row.subtitle].filter(Boolean).join(" · ")}</span>}
        {row.status === "running" && (row.cpu !== undefined || row.memory !== undefined) && (
          <span className="mt-1 flex gap-2">
            {row.cpu !== undefined && <MiniBar value={row.cpu} label="CPU" />}
            {row.memory !== undefined && <MiniBar value={row.memory} label={t("workspace.mem")} />}
          </span>
        )}
      </span>
    </div>
  );
}

/** The left column: search, groups, multi-select with batch actions. */
function MachineList({ rows, selectedId, onSelect, rowActions, batchActions, header, collapseKey }: {
  rows: WorkspaceRow[]; selectedId: string; onSelect: (id: string) => void;
  rowActions?: (row: WorkspaceRow) => LabAction[]; batchActions?: (ids: string[]) => LabAction[];
  header?: ReactNode; collapseKey: string;
}) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const [checked, setChecked] = useState<string[]>([]);
  const [menu, setMenu] = useState<MenuState>(null);
  const [collapsed, setCollapsed] = useState<string[]>(() => stored(collapseKey, "").split("\n").filter(Boolean));
  const ids = new Set(rows.map((row) => row.id));
  const live = checked.filter((id) => ids.has(id));
  const filtered = rows.filter((row) => {
    const text = query.trim().toLowerCase();
    return !text || [row.name, row.group, row.address, row.subtitle, row.statusText].some((value) => value?.toLowerCase().includes(text));
  });
  const groups = useMemo(() => {
    const out = new Map<string, WorkspaceRow[]>();
    for (const row of filtered) {
      const key = row.group || "";
      out.set(key, [...(out.get(key) || []), row]);
    }
    return [...out.entries()].sort(([a], [b]) => (a === "" ? 1 : b === "" ? -1 : a.localeCompare(b)));
  }, [filtered]);
  const toggleGroup = (group: string) => {
    const next = collapsed.includes(group) ? collapsed.filter((item) => item !== group) : [...collapsed, group];
    setCollapsed(next);
    store(collapseKey, next.join("\n"));
  };
  const visible = groups.flatMap(([group, items]) => (collapsed.includes(group) && !query ? [] : items));
  const move = (step: number) => {
    if (visible.length === 0) return;
    const at = visible.findIndex((row) => row.id === selectedId);
    const next = visible[Math.max(0, Math.min(visible.length - 1, at < 0 ? 0 : at + step))];
    onSelect(next.id);
  };
  const showGroups = groups.length > 1 || (groups.length === 1 && groups[0][0] !== "");
  const batch = live.length > 0 && batchActions ? batchActions(live) : [];
  return (
    <div className="flex min-h-0 flex-col gap-2">
      {header}
      <label className="relative block">
        <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
        <Input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={t("workspace.searchNameGroupAddress")}
          onKeyDown={(event) => { if (event.key === "ArrowDown") { event.preventDefault(); move(1); } else if (event.key === "ArrowUp") { event.preventDefault(); move(-1); } }}
          className="h-9 w-full rounded-lg border border-input bg-background pl-8 pr-2 text-sm" />
      </label>
      {live.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-primary/30 bg-primary/5 p-2 text-xs">
          <span className="font-medium">{t("workspace.selected", { n: live.length })}</span>
          <PlainButton type="button" className="text-primary hover:underline" onClick={() => setChecked(filtered.map((row) => row.id))}>{t("workspace.all")}</PlainButton>
          <PlainButton type="button" className="ml-auto text-muted-foreground hover:text-foreground" aria-label={t("workspace.clearSelection")} onClick={() => setChecked([])}><X className="h-3.5 w-3.5" /></PlainButton>
          <span className="flex w-full flex-wrap gap-1">
            {batch.map((action) => (
              <Button key={action.key} size="sm" variant={action.tone === "danger" ? "destructive" : "outline"} className="h-7 px-2 text-xs" disabled={action.disabled} title={action.hint}
                onClick={() => { action.run(); if (action.tone === "danger") setChecked([]); }}>{action.icon}{action.label}</Button>
            ))}
          </span>
        </div>
      )}
      <div role="listbox" aria-label={t("workspace.machines")} className="min-h-0 flex-1 space-y-0.5 overflow-y-auto">
        {groups.map(([group, items]) => (
          <div key={group || "-"}>
            {showGroups && (
              <PlainButton type="button" className="flex w-full items-center gap-1 px-1 pb-0.5 pt-2 text-micro font-medium uppercase tracking-wide text-muted-foreground hover:text-foreground" onClick={() => toggleGroup(group)}>
                {collapsed.includes(group) && !query ? <ChevronRight className="h-3 w-3" /> : <ChevronDown className="h-3 w-3" />}
                {group || t("workspace.ungrouped")}<span className="num ml-1 font-normal">{items.length}</span>
              </PlainButton>
            )}
            {!(collapsed.includes(group) && !query) && items.map((row) => (
              <Row key={row.id} row={row} selected={row.id === selectedId} checked={live.includes(row.id)} selecting={live.length > 0}
                onSelect={() => onSelect(row.id)}
                onCheck={() => setChecked((current) => (current.includes(row.id) ? current.filter((id) => id !== row.id) : [...current, row.id]))}
                onMenu={(x, y) => { const actions = rowActions?.(row) || []; if (actions.length) setMenu({ x, y, actions }); }} />
            ))}
          </div>
        ))}
        {filtered.length === 0 && <p className="px-2 py-6 text-center text-xs text-muted-foreground">{query ? t("workspace.noMachineMatches") : t("workspace.noMachinesYet")}</p>}
      </div>
      <ContextMenu menu={menu} onClose={() => setMenu(null)} />
    </div>
  );
}

/**
 * List on the left, the chosen machine on the right. On narrow screens one
 * at a time, with a way back to the list.
 */
export function LabWorkspace({ rows, selectedId, onSelect, renderDetail, rowActions, batchActions, listHeader, empty, storageKey }: {
  rows: WorkspaceRow[];
  selectedId: string;
  onSelect: (id: string) => void;
  renderDetail: (id: string) => ReactNode;
  rowActions?: (row: WorkspaceRow) => LabAction[];
  batchActions?: (ids: string[]) => LabAction[];
  listHeader?: ReactNode;
  /** Shown instead of the workspace when there are no rows. */
  empty?: ReactNode;
  storageKey: string;
}) {
  const { t } = useI18n();
  const [showDetail, setShowDetail] = useState(false);
  const chosen = rows.find((row) => row.id === selectedId);
  // Keep a machine chosen: the first, or the next one after a delete.
  useEffect(() => {
    if (!chosen && rows.length > 0) onSelect(rows[0].id);
  }, [chosen, rows, onSelect]);
  if (rows.length === 0 && empty) return <>{empty}</>;
  return (
    <div className="grid gap-4 lg:grid-cols-[19rem_minmax(0,1fr)]">
      <div className={cn("rounded-xl border bg-card p-2 lg:sticky lg:top-2 lg:flex lg:max-h-[calc(100dvh-9rem)] lg:flex-col", showDetail && "max-lg:hidden")}>
        <MachineList rows={rows} selectedId={selectedId} rowActions={rowActions} batchActions={batchActions} header={listHeader} collapseKey={`${storageKey}-collapsed`}
          onSelect={(id) => { onSelect(id); setShowDetail(true); }} />
      </div>
      <div className={cn("min-w-0", !showDetail && "max-lg:hidden")}>
        <Button variant="ghost" size="sm" className="mb-2 lg:hidden" onClick={() => setShowDetail(false)}><ArrowLeft className="h-4 w-4" />{t("workspace.backToTheList")}</Button>
        {chosen ? renderDetail(chosen.id) : <p className="rounded-xl border border-dashed p-8 text-center text-sm text-muted-foreground">{t("workspace.chooseAMachineOn")}</p>}
      </div>
    </div>
  );
}

// ---- detail ----

/** The chosen machine's name, state and main actions; the rest under More. */
export function DetailHeader({ name, status, statusText, subtitle, badges, primary, more, busy }: {
  name: string; status: MachineStatus; statusText: string; subtitle?: ReactNode; badges?: ReactNode;
  primary: LabAction[]; more: LabAction[]; busy?: boolean;
}) {
  return (
    <div className="flex flex-wrap items-start gap-3">
      <div className="min-w-[min(100%,14rem)] flex-1">
        <h2 className="flex flex-wrap items-center gap-2 text-lg font-semibold">
          <span className="status-dot" data-status={dot[status]} />
          <span className="truncate">{name}</span>
          <Badge variant={statusVariant(status)}>{statusText}</Badge>
          {badges}
          {busy && <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />}
        </h2>
        {subtitle && <div className="num mt-0.5 text-xs text-muted-foreground">{subtitle}</div>}
      </div>
      <div className="flex flex-wrap gap-1.5">
        {primary.map((action) => <ActionButton key={action.key} action={action} />)}
        <MoreActions actions={more} />
      </div>
    </div>
  );
}

export type DetailTab = { key: string; label: string; badge?: ReactNode; content: ReactNode };

/** Tabs of the chosen machine; the tab stays when another machine is chosen. */
export function DetailTabs({ tabs, storageKey }: { tabs: DetailTab[]; storageKey: string }) {
  const [tab, setTab] = useStoredTab(storageKey, tabs[0]?.key || "");
  const current = tabs.some((item) => item.key === tab) ? tab : tabs[0]?.key;
  return (
    <Tabs value={current} onValueChange={setTab}>
      <TabsList className="max-w-full justify-start overflow-x-auto overflow-y-hidden">
        {tabs.map((item) => <TabsTrigger key={item.key} value={item.key} className="shrink-0 whitespace-nowrap">{item.label}{item.badge}</TabsTrigger>)}
      </TabsList>
      {tabs.map((item) => <TabsContent key={item.key} value={item.key} className="mt-3">{item.content}</TabsContent>)}
    </Tabs>
  );
}

/** A labelled block of the detail page. */
export function Section({ title, action, children, className }: { title?: ReactNode; action?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section className={cn("rounded-xl border bg-card p-3", className)}>
      {(title || action) && <div className="mb-2 flex items-center gap-2"><h3 className="text-sm font-medium">{title}</h3><span className="ml-auto">{action}</span></div>}
      {children}
    </section>
  );
}

/** Label / value pairs. */
export function Facts({ items }: { items: Array<{ label: string; value: ReactNode; hint?: string }> }) {
  return (
    <dl className="grid gap-x-4 gap-y-2 text-sm sm:grid-cols-2">
      {items.map((item) => (
        <div key={item.label} className="min-w-0" title={item.hint}>
          <dt className="text-xs text-muted-foreground">{item.label}</dt>
          <dd className="num truncate">{item.value}</dd>
        </div>
      ))}
    </dl>
  );
}
