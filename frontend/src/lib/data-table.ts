// The logic behind <DataTable>: sorting, searching, CSV export and the
// per-table preferences (hidden columns, widths, sort, page size) kept in the
// browser. Kept free of React so it can be tested on its own.

export type SortDirection = "asc" | "desc";
export type SortState = { key: string; direction: SortDirection } | null;

export type TablePrefs = {
  hidden: string[];
  widths: Record<string, number>;
  sort: SortState;
  pageSize: number;
};

export const PAGE_SIZES = [20, 50, 100, 200] as const;
export const DEFAULT_PAGE_SIZE = 50;
export const MIN_COLUMN_WIDTH = 60;
export const MAX_COLUMN_WIDTH = 900;

const PREFIX = "sp.table.";

export function defaultPrefs(defaultHidden: string[] = [], sort: SortState = null): TablePrefs {
  return { hidden: [...defaultHidden], widths: {}, sort, pageSize: DEFAULT_PAGE_SIZE };
}

/** Reads what was stored, keeping only what still makes sense for these columns. */
export function sanitizePrefs(raw: unknown, columnKeys: readonly string[], fallback: TablePrefs): TablePrefs {
  if (!raw || typeof raw !== "object") return fallback;
  const value = raw as Partial<Record<keyof TablePrefs, unknown>>;
  const known = new Set(columnKeys);
  const hidden = Array.isArray(value.hidden) ? value.hidden.filter((key): key is string => typeof key === "string" && known.has(key)) : fallback.hidden;
  const widths: Record<string, number> = {};
  if (value.widths && typeof value.widths === "object") {
    for (const [key, width] of Object.entries(value.widths as Record<string, unknown>)) {
      if (known.has(key) && typeof width === "number" && Number.isFinite(width)) widths[key] = clampWidth(width);
    }
  }
  let sort = fallback.sort;
  if (value.sort === null) sort = null;
  else if (value.sort && typeof value.sort === "object") {
    const candidate = value.sort as { key?: unknown; direction?: unknown };
    if (typeof candidate.key === "string" && known.has(candidate.key) && (candidate.direction === "asc" || candidate.direction === "desc")) sort = { key: candidate.key, direction: candidate.direction };
  }
  const pageSize = typeof value.pageSize === "number" && (PAGE_SIZES as readonly number[]).includes(value.pageSize) ? value.pageSize : fallback.pageSize;
  // Never hide every column: a table with nothing to show cannot be fixed from the table itself.
  return { hidden: hidden.length >= columnKeys.length ? [] : hidden, widths, sort, pageSize };
}

export function loadPrefs(id: string, columnKeys: readonly string[], fallback: TablePrefs): TablePrefs {
  if (!id) return fallback;
  try {
    const raw = window.localStorage.getItem(PREFIX + id);
    return raw ? sanitizePrefs(JSON.parse(raw), columnKeys, fallback) : fallback;
  } catch {
    return fallback;
  }
}

export function savePrefs(id: string, prefs: TablePrefs) {
  if (!id) return;
  try {
    window.localStorage.setItem(PREFIX + id, JSON.stringify(prefs));
  } catch {
    /* Storage full or blocked: the table still works, it just won't remember. */
  }
}

export function clampWidth(width: number) {
  return Math.round(Math.min(MAX_COLUMN_WIDTH, Math.max(MIN_COLUMN_WIDTH, width)));
}

/** Header click: ascending, then descending, then back to the list's own order. */
export function nextSort(current: SortState, key: string): SortState {
  if (!current || current.key !== key) return { key, direction: "asc" };
  if (current.direction === "asc") return { key, direction: "desc" };
  return null;
}

export type SortValue = string | number | boolean | Date | null | undefined;

const collator = typeof Intl !== "undefined" ? new Intl.Collator(undefined, { numeric: true, sensitivity: "base" }) : null;

/** Empty values always go last, whichever way the column is sorted. */
export function compareValues(left: SortValue, right: SortValue, direction: SortDirection) {
  const leftEmpty = left === null || left === undefined || left === "";
  const rightEmpty = right === null || right === undefined || right === "";
  if (leftEmpty || rightEmpty) return leftEmpty === rightEmpty ? 0 : leftEmpty ? 1 : -1;
  const sign = direction === "asc" ? 1 : -1;
  const a = left instanceof Date ? left.getTime() : typeof left === "boolean" ? Number(left) : left;
  const b = right instanceof Date ? right.getTime() : typeof right === "boolean" ? Number(right) : right;
  if (typeof a === "number" && typeof b === "number") return (a - b) * sign;
  const text = collator ? collator.compare(String(a), String(b)) : String(a).localeCompare(String(b));
  return text * sign;
}

/** A stable sort: rows that compare equal keep the order the list gave them. */
export function sortRows<T>(rows: readonly T[], sort: SortState, valueOf: (row: T, key: string) => SortValue): T[] {
  if (!sort) return [...rows];
  return rows
    .map((row, index) => ({ row, index }))
    .sort((left, right) => compareValues(valueOf(left.row, sort.key), valueOf(right.row, sort.key), sort.direction) || left.index - right.index)
    .map((entry) => entry.row);
}

/** Every word of the query must appear somewhere in the row's text. */
export function matchesQuery(text: string, query: string) {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return true;
  const haystack = text.toLowerCase();
  return words.every((word) => haystack.includes(word));
}

export function csvCell(value: unknown) {
  if (value === null || value === undefined) return "";
  let text = value instanceof Date ? value.toISOString() : String(value);
  // A cell that starts like a formula would run in a spreadsheet.
  if (/^[=+\-@\t\r]/.test(text)) text = `'${text}`;
  return /[",\r\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
}

/** CSV with a BOM, so Excel opens Chinese text correctly. */
export function toCsv(headers: readonly string[], rows: readonly (readonly unknown[])[]) {
  const lines = [headers.map(csvCell).join(","), ...rows.map((row) => row.map(csvCell).join(","))];
  return `﻿${lines.join("\r\n")}\r\n`;
}

export function csvFileName(base: string, now = new Date()) {
  const safe = base.replace(/[\\/:*?"<>|\s]+/g, "-").replace(/^-+|-+$/g, "") || "export";
  const stamp = `${now.getFullYear()}${String(now.getMonth() + 1).padStart(2, "0")}${String(now.getDate()).padStart(2, "0")}-${String(now.getHours()).padStart(2, "0")}${String(now.getMinutes()).padStart(2, "0")}`;
  return `${safe}-${stamp}.csv`;
}

/** Selection follows the rows: keys whose rows are gone are dropped. */
export function pruneSelection(selected: ReadonlySet<string>, keys: readonly string[]) {
  const live = new Set(keys);
  let changed = false;
  const next = new Set<string>();
  selected.forEach((key) => {
    if (live.has(key)) next.add(key);
    else changed = true;
  });
  return changed ? next : selected;
}

/** A choice filter above a table: rows whose value (or one of their values)
 * is among the chosen ones. An empty choice shows every row. */
export type FilterState = Record<string, readonly string[]>;

export function applyFilters<T>(rows: readonly T[], state: FilterState, valueOf: (row: T, key: string) => string | readonly string[] | null | undefined): T[] {
  const active = Object.entries(state).filter(([, chosen]) => chosen.length > 0);
  if (!active.length) return [...rows];
  return rows.filter((row) => active.every(([key, chosen]) => {
    const value = valueOf(row, key);
    const values = value === null || value === undefined ? [] : typeof value === "string" ? [value] : value;
    return values.some((item) => chosen.includes(item));
  }));
}

/** How many rows have each value of a filter, for the counts in its menu. */
export function filterCounts<T>(rows: readonly T[], valueOf: (row: T) => string | readonly string[] | null | undefined): Map<string, number> {
  const counts = new Map<string, number>();
  for (const row of rows) {
    const value = valueOf(row);
    const values = value === null || value === undefined ? [] : typeof value === "string" ? [value] : value;
    for (const item of new Set(values)) counts.set(item, (counts.get(item) ?? 0) + 1);
  }
  return counts;
}

/** Rows above this count are drawn as a window when a table is not paged. */
export const VIRTUAL_THRESHOLD = 200;

/** The rows to draw in a scrolled list of fixed-height rows, with a few extra
 * above and below, and the empty space to leave before and after them. */
export function virtualWindow(scrollTop: number, viewport: number, rowHeight: number, count: number, overscan = 8): { start: number; end: number; before: number; after: number } {
  if (count <= 0 || rowHeight <= 0) return { start: 0, end: 0, before: 0, after: 0 };
  const first = Math.floor(Math.max(0, scrollTop) / rowHeight);
  const visible = Math.ceil(Math.max(0, viewport) / rowHeight) + 1;
  const start = Math.max(0, Math.min(count - 1, first - overscan));
  const end = Math.min(count, first + visible + overscan);
  return { start, end, before: start * rowHeight, after: (count - end) * rowHeight };
}

/** A named set of search, filters, columns and sort the user saved for a table. */
export type TableView = { name: string; query: string; filters: FilterState; hidden: string[]; widths: Record<string, number>; sort: SortState; pageSize: number };

const VIEWS_PREFIX = "sp.table-views.";
export const MAX_TABLE_VIEWS = 20;
export const MAX_VIEW_NAME = 40;

export function sanitizeViews(raw: unknown, columnKeys: readonly string[], fallback: TablePrefs): TableView[] {
  if (!Array.isArray(raw)) return [];
  const views: TableView[] = [];
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const value = item as Partial<Record<keyof TableView, unknown>>;
    const name = typeof value.name === "string" ? value.name.trim().slice(0, MAX_VIEW_NAME) : "";
    if (!name || views.some((view) => view.name === name)) continue;
    const filters: FilterState = {};
    if (value.filters && typeof value.filters === "object") {
      for (const [key, chosen] of Object.entries(value.filters as Record<string, unknown>)) {
        if (Array.isArray(chosen)) filters[key] = chosen.filter((entry): entry is string => typeof entry === "string");
      }
    }
    views.push({ name, query: typeof value.query === "string" ? value.query : "", filters, ...sanitizePrefs(item, columnKeys, fallback) });
    if (views.length === MAX_TABLE_VIEWS) break;
  }
  return views;
}

export function loadViews(id: string, columnKeys: readonly string[], fallback: TablePrefs): TableView[] {
  try {
    return sanitizeViews(JSON.parse(window.localStorage.getItem(VIEWS_PREFIX + id) || "[]"), columnKeys, fallback);
  } catch {
    return [];
  }
}

/** Says whether the browser kept them. */
export function saveViews(id: string, views: readonly TableView[]): boolean {
  try {
    if (views.length) window.localStorage.setItem(VIEWS_PREFIX + id, JSON.stringify(views));
    else window.localStorage.removeItem(VIEWS_PREFIX + id);
    return true;
  } catch {
    return false;
  }
}

/** Adds a view, or replaces the one of that name in place. */
export function putView(views: readonly TableView[], view: TableView): TableView[] {
  return views.some((item) => item.name === view.name) ? views.map((item) => (item.name === view.name ? view : item)) : [...views, view].slice(0, MAX_TABLE_VIEWS);
}

/** Whether the table shows what the view would show. */
export function sameView(left: TableView, right: TableView): boolean {
  const key = (view: TableView) => JSON.stringify([view.query.trim(), Object.entries(view.filters).filter(([, chosen]) => chosen.length).sort(([a], [b]) => a.localeCompare(b)), [...view.hidden].sort(), view.sort, view.pageSize]);
  return key(left) === key(right);
}
