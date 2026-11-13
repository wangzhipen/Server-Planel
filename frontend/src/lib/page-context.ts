// What the user is looking at (plan I1): the route and host, the object open
// in a detail drawer and its tab, a table's filters and the time range. The
// shell, DetailDrawer, DataTable and DateRangePicker report here; the AI
// assistant reads it when a question is sent and shows it as removable
// chips above the composer.
import { useEffect, useSyncExternalStore } from "react";

export type PageObject = { type?: string; id?: string; name?: string; tab?: string };

export type PageContext = {
  route?: string;
  title?: string;
  hostId?: string;
  object?: PageObject;
  table?: string;
  filters?: Record<string, string>;
  search?: string;
  timeRange?: string;
};

type Table = { id: string; filters: Record<string, string>; search: string };

let route: Pick<PageContext, "route" | "title" | "hostId"> = {};
let objects: Array<{ key: number; object: PageObject }> = [];
let tables: Array<{ key: number; table: Table }> = [];
let ranges: Array<{ key: number; label: string }> = [];
let snapshot: PageContext = {};
let nextKey = 1;
const listeners = new Set<() => void>();

function rebuild() {
  const object = objects[objects.length - 1]?.object;
  const table = [...tables].reverse().find((item) => Object.keys(item.table.filters).length || item.table.search)?.table;
  const range = ranges[ranges.length - 1]?.label;
  const next: PageContext = { ...route };
  if (object && (object.id || object.name)) next.object = object;
  if (table) {
    next.table = table.id;
    if (Object.keys(table.filters).length) next.filters = table.filters;
    if (table.search) next.search = table.search;
  }
  if (range) next.timeRange = range;
  snapshot = next;
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

// A context the user pinned in the client's Agent panel: questions keep
// referring to it while other tabs are shown.
let pinned: PageContext | null = null;

/** The page context now: the pinned one when there is one. */
export function pageContext(): PageContext {
  return pinned ?? snapshot;
}

export function usePageContext(): PageContext {
  return useSyncExternalStore(subscribe, pageContext, pageContext);
}

/** What the shown page reports, ignoring a pin. */
export function livePageContext(): PageContext {
  return snapshot;
}

export function pinnedPageContext(): PageContext | null {
  return pinned;
}

export function usePinnedPageContext(): PageContext | null {
  return useSyncExternalStore(subscribe, pinnedPageContext, pinnedPageContext);
}

/** Pins a copy of the context (null unpins). */
export function pinPageContext(next: PageContext | null) {
  pinned = next ? JSON.parse(JSON.stringify(next)) as PageContext : null;
  listeners.forEach((listener) => listener());
}

/** The shell reports the route on every navigation. */
export function setPageRoute(next: Pick<PageContext, "route" | "title" | "hostId">) {
  if (next.route === route.route && next.title === route.title && next.hostId === route.hostId) return;
  route = { ...(next.route ? { route: next.route } : {}), ...(next.title ? { title: next.title } : {}), ...(next.hostId ? { hostId: next.hostId } : {}) };
  rebuild();
}

function useEntry<T>(list: () => Array<{ key: number } & T>, set: (items: Array<{ key: number } & T>) => void, value: T | undefined, signature: string) {
  useEffect(() => {
    if (value === undefined) return;
    const key = nextKey++;
    set([...list(), { key, ...value }]);
    rebuild();
    return () => {
      set(list().filter((item) => item.key !== key));
      rebuild();
    };
    // The signature stands for the value.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [signature]);
}

/** An open detail drawer reports the object it shows; the latest one wins. */
export function usePageObject(object: PageObject | undefined) {
  const clean = object && (object.id || object.name) ? object : undefined;
  useEntry(() => objects, (items) => { objects = items; }, clean ? { object: clean } : undefined, clean ? JSON.stringify(clean) : "");
}

/** A table reports its active filters and search. */
export function usePageTable(id: string, filters: Record<string, string>, search: string) {
  const active = Object.fromEntries(Object.entries(filters).filter(([, value]) => value));
  const used = Object.keys(active).length > 0 || search.trim() !== "";
  useEntry(() => tables, (items) => { tables = items; }, used ? { table: { id, filters: active, search: search.trim() } } : undefined, used ? JSON.stringify([id, active, search.trim()]) : "");
}

/** A time range picker reports the range it shows. */
export function usePageTimeRange(label: string | undefined) {
  useEntry(() => ranges, (items) => { ranges = items; }, label ? { label } : undefined, label || "");
}

export type PageChip = { key: "page" | "host" | "object" | "filters" | "timeRange"; label: string };

/** The chips above the composer, one per part the user can remove. */
export function pageChips(page: PageContext, hostName: (id?: string) => string): PageChip[] {
  const chips: PageChip[] = [];
  if (page.object) chips.push({ key: "object", label: [page.object.type, page.object.name || page.object.id].filter(Boolean).join(" ") + (page.object.tab ? ` · ${page.object.tab}` : "") });
  if (page.hostId) chips.push({ key: "host", label: hostName(page.hostId) || page.hostId });
  if (page.filters || page.search) chips.push({ key: "filters", label: [...Object.entries(page.filters || {}).map(([key, value]) => `${key}: ${value}`), ...(page.search ? [`“${page.search}”`] : [])].join(" · ") });
  if (page.timeRange) chips.push({ key: "timeRange", label: page.timeRange });
  if (!chips.length && (page.title || page.route)) chips.push({ key: "page", label: page.title || page.route || "" });
  return chips;
}

/** The context sent with a question, without the chips the user removed. */
export function pageWithout(page: PageContext, removed: ReadonlySet<PageChip["key"]>): PageContext | undefined {
  if (removed.has("page")) return undefined;
  const out: PageContext = { ...page };
  if (removed.has("object")) delete out.object;
  if (removed.has("host")) {
    delete out.hostId;
    delete out.object;
  }
  if (removed.has("filters")) {
    delete out.filters;
    delete out.search;
    delete out.table;
  }
  if (removed.has("timeRange")) delete out.timeRange;
  return Object.keys(out).length ? out : undefined;
}
