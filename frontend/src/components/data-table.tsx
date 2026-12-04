import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type HTMLAttributes, type KeyboardEvent, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { ArrowDown, ArrowUp, ArrowUpDown, Columns3, Download, Search, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Popover } from "@/components/ui/popover";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Pager } from "@/components/ui/pager";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { QueryState } from "@/components/ui/states";
import { useI18n } from "@/i18n";
import { usePageTable } from "@/lib/page-context";
import { onPanelNavigate, tableLink } from "@/lib/panel-links";
import { cn } from "@/lib/utils";
import { useNarrowScreen } from "@/lib/use-narrow-screen";
import {
  PAGE_SIZES,
  VIRTUAL_THRESHOLD,
  applyFilters,
  filterCounts,
  virtualWindow,
  type FilterState,
  clampWidth,
  csvFileName,
  defaultPrefs,
  loadPrefs,
  matchesQuery,
  nextSort,
  pruneSelection,
  savePrefs,
  sortRows,
  toCsv,
  type SortState,
  type SortValue,
  type TablePrefs,
} from "@/lib/data-table";
import { PlainButton } from "@/components/ui/plain-button";
import { TableViews } from "@/components/table-views";
import { LazyBatchAIButton } from "@/components/ai-entry/lazy";

export type DataColumn<T> = {
  key: string;
  header: string;
  cell: (row: T) => ReactNode;
  /** Makes the column sortable; also the default for search and export. */
  value?: (row: T) => SortValue;
  /** Text for CSV export when it differs from value. */
  csv?: (row: T) => unknown;
  width?: number;
  align?: "left" | "right" | "center";
  /** Columns that cannot be hidden: the name, usually. */
  required?: boolean;
  defaultHidden?: boolean;
  className?: string;
};

/** A choice filter shown left of the search box: "All states", "Running"… */
export type DataFilter<T> = {
  key: string;
  /** The filter's name, shown as "All {label}" when nothing is chosen. */
  label: string;
  /** Without options, the values found in the rows are offered. */
  options?: Array<{ value: string; label: string }>;
  value: (row: T) => string | readonly string[] | null | undefined;
};

export type DataTableProps<T> = {
  /** Remembers hidden columns, widths, sort and page size under this name. */
  id: string;
  columns: DataColumn<T>[];
  rows: readonly T[] | undefined;
  rowKey: (row: T) => string;
  loading?: boolean;
  error?: unknown;
  onRetry?: () => void;
  emptyTitle?: string;
  emptyHint?: ReactNode;
  emptyAction?: ReactNode;
  /** Shows a search box; the text searched is the row's column values unless given. */
  searchable?: boolean;
  searchPlaceholder?: string;
  searchText?: (row: T) => string;
  /** Choice filters, left of the search box. */
  filters?: DataFilter<T>[];
  /** Other controls left of the search box. */
  toolbar?: ReactNode;
  /** Buttons at the right end of the toolbar. */
  actions?: ReactNode;
  /** Makes rows selectable; the bar shows these actions for the selected rows. */
  bulkActions?: (selected: T[], clear: () => void) => ReactNode;
  /** Makes rows selectable for "Let AI handle these" even without other batch actions. */
  aiBatch?: boolean;
  onRowClick?: (row: T) => void;
  /** A right click on a row: the row's context menu. */
  onRowContextMenu?: (event: ReactMouseEvent, row: T) => void;
  /** More attributes for a row: drag and drop, data-* hooks. */
  rowProps?: (row: T) => HTMLAttributes<HTMLTableRowElement> & { [key: `data-${string}`]: string | undefined };
  /** The row whose details are open, highlighted. */
  activeKey?: string;
  rowClassName?: (row: T) => string | undefined;
  /** Base name of the exported CSV; no export button without it. */
  exportName?: string;
  initialSort?: SortState;
  /** Rows per page; false shows every row in one scrolling list, drawn as a
   * window when there are more than VIRTUAL_THRESHOLD rows. */
  paged?: boolean;
  /** On phones rows show as cards (title, then label/value pairs); false keeps the table. */
  phoneCards?: boolean;
  /** Row height in pixels for the windowed list (rows must not wrap). */
  rowHeight?: number;
  className?: string;
};

/**
 * The list every page uses: sort by clicking a header, search, hide and resize
 * columns, select rows for batch actions, page through, export CSV. What the
 * user set up is remembered per table.
 */
export function DataTable<T>({
  id,
  columns,
  rows,
  rowKey,
  loading = false,
  error,
  onRetry,
  emptyTitle,
  emptyHint,
  emptyAction,
  searchable = true,
  searchPlaceholder,
  searchText,
  filters,
  toolbar,
  actions,
  bulkActions,
  aiBatch,
  onRowClick,
  onRowContextMenu,
  rowProps,
  activeKey,
  rowClassName,
  exportName,
  initialSort = null,
  paged: pagedProp = true,
  phoneCards = true,
  rowHeight = 41,
  className,
}: DataTableProps<T>) {
  const { tx } = useI18n();
  const columnKeys = useMemo(() => columns.map((column) => column.key), [columns]);
  const fallback = useMemo(() => defaultPrefs(columns.filter((column) => column.defaultHidden).map((column) => column.key), initialSort), [columns, initialSort]);
  const [prefs, setPrefs] = useState<TablePrefs>(() => loadPrefs(id, columnKeys, fallback));
  const update = useCallback((change: (current: TablePrefs) => TablePrefs) => {
    setPrefs((current) => {
      const next = change(current);
      savePrefs(id, next);
      return next;
    });
  }, [id]);

  const [query, setQuery] = useState("");
  const [filterState, setFilterState] = useState<FilterState>({});
  // The AI assistant reads the active filters and search (page context).
  usePageTable(id, Object.fromEntries((filters || []).map((filter) => [filter.label, (filterState[filter.key] || []).map((value) => filter.options?.find((option) => option.value === value)?.label || value).join(", ")])), query);
  const filterByKey = useMemo(() => new Map((filters || []).map((filter) => [filter.key, filter])), [filters]);
  const filtering = Object.values(filterState).some((chosen) => chosen.length > 0);
  const [offset, setOffset] = useState(0);
  const selectable = Boolean(bulkActions || aiBatch);
  const [selected, setSelected] = useState<ReadonlySet<string>>(() => new Set());
  const [columnsOpen, setColumnsOpen] = useState(false);

  const visible = columns.filter((column) => !prefs.hidden.includes(column.key) || column.required);
  const columnByKey = useMemo(() => new Map(columns.map((column) => [column.key, column])), [columns]);

  const allRows = useMemo(() => rows || [], [rows]);
  // A link from the assistant (plan I2) can set this table's search and
  // filters and open one row, as if the user had.
  const [linkedRow, setLinkedRow] = useState("");
  useEffect(() => {
    const apply = (search: string) => {
      const link = tableLink(search, id);
      if (!link) return;
      if (link.search !== undefined) setQuery(link.search);
      const known = Object.entries(link.filters).filter(([key]) => (filters || []).some((filter) => filter.key === key));
      if (known.length) setFilterState((current) => ({ ...current, ...Object.fromEntries(known) }));
      if (link.open) setLinkedRow(link.open);
    };
    apply(window.location.search);
    return onPanelNavigate(apply);
    // The filters are read when a link arrives.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);
  useEffect(() => {
    if (!linkedRow || !onRowClick) return;
    // A short ID (the first 12 characters of a container ID) finds its row too.
    const row = allRows.find((item) => rowKey(item) === linkedRow) || (linkedRow.length >= 12 ? allRows.find((item) => rowKey(item).startsWith(linkedRow)) : undefined);
    if (!row) return;
    setLinkedRow("");
    onRowClick(row);
  }, [linkedRow, allRows, onRowClick, rowKey]);
  const textOf = useCallback((row: T) => {
    if (searchText) return searchText(row);
    return columns.map((column) => {
      const value = column.csv ? column.csv(row) : column.value?.(row);
      return value === null || value === undefined ? "" : String(value);
    }).join(" ");
  }, [columns, searchText]);
  const chosenRows = useMemo(() => applyFilters(allRows, filterState, (row, key) => filterByKey.get(key)?.value(row)), [allRows, filterState, filterByKey]);
  const filtered = useMemo(() => (query.trim() ? chosenRows.filter((row) => matchesQuery(textOf(row), query)) : chosenRows), [chosenRows, query, textOf]);
  const sorted = useMemo(() => {
    const sortColumn = prefs.sort ? columnByKey.get(prefs.sort.key) : undefined;
    if (!sortColumn?.value) return filtered;
    return sortRows(filtered, prefs.sort, (row) => sortColumn.value?.(row));
  }, [filtered, prefs.sort, columnByKey]);

  // Phones: a table wider than the screen cuts its columns off, so rows
  // become cards, and a long unpaged list is paged instead of windowed.
  const narrow = useNarrowScreen() && phoneCards;
  const paged = pagedProp || (narrow && sorted.length > VIRTUAL_THRESHOLD);
  // Back to the first page when the search changes; stay in range when rows go away.
  useEffect(() => setOffset(0), [query, filterState]);
  const pageSize = paged ? prefs.pageSize : Math.max(1, sorted.length);
  const start = offset >= sorted.length ? Math.max(0, Math.floor((sorted.length - 1) / pageSize) * pageSize) : offset;
  // A long unpaged list draws only the rows in view.
  const [scroll, setScroll] = useState({ top: 0, height: 600 });
  const windowed = !paged && sorted.length > VIRTUAL_THRESHOLD;
  // The real height of a drawn row wins over the given one (fonts, density
  // and row content decide it), so the spacers and the window stay aligned.
  const scroller = useRef<HTMLDivElement>(null);
  const [measuredHeight, setMeasuredHeight] = useState(rowHeight);
  const slice = windowed ? virtualWindow(scroll.top, scroll.height, measuredHeight, sorted.length) : null;
  useLayoutEffect(() => {
    if (!windowed) return;
    const row = scroller.current?.querySelector<HTMLElement>("tbody tr[data-row]");
    const height = row?.getBoundingClientRect().height;
    if (height && Math.abs(height - measuredHeight) > 0.5) setMeasuredHeight(height);
  });
  const page = paged ? sorted.slice(start, start + pageSize) : slice ? sorted.slice(slice.start, slice.end) : sorted;
  const clearFilters = () => { setFilterState({}); setQuery(""); };

  // Selection only keeps rows that still exist.
  const keys = useMemo(() => allRows.map(rowKey), [allRows, rowKey]);
  useEffect(() => setSelected((current) => pruneSelection(current, keys)), [keys]);
  // A selected row as text for the assistant: its key and column values.
  const describeRow = useCallback((row: T) => [`id: ${rowKey(row)}`, ...columns.filter((column) => column.value || column.csv).map((column) => {
    const value = column.csv ? column.csv(row) : column.value?.(row);
    return value === null || value === undefined || value === "" ? "" : `${column.header}: ${String(value).slice(0, 120)}`;
  }).filter(Boolean)].join("; "), [columns, rowKey]);
  const selectedRows = useMemo(() => allRows.filter((row) => selected.has(rowKey(row))), [allRows, selected, rowKey]);
  // A windowed list has no pages: its header box selects every row.
  const pageKeys = (windowed ? sorted : page).map(rowKey);
  const pageAllSelected = pageKeys.length > 0 && pageKeys.every((key) => selected.has(key));
  const pageSomeSelected = pageKeys.some((key) => selected.has(key));
  const clear = useCallback(() => setSelected(new Set()), []);
  const toggle = (key: string) => setSelected((current) => {
    const next = new Set(current);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    return next;
  });
  const togglePage = () => setSelected((current) => {
    const next = new Set(current);
    if (pageAllSelected) pageKeys.forEach((key) => next.delete(key));
    else pageKeys.forEach((key) => next.add(key));
    return next;
  });

  function exportCsv() {
    const exported = visible;
    const body = sorted.map((row) => exported.map((column) => (column.csv ? column.csv(row) : column.value?.(row))));
    const blob = new Blob([toCsv(exported.map((column) => column.header), body)], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = csvFileName(exportName || id);
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  // Dragging a header's right edge resizes the column.
  const resizing = useRef<{ key: string; startX: number; startWidth: number } | null>(null);
  function startResize(event: ReactPointerEvent<HTMLSpanElement>, key: string) {
    event.preventDefault();
    event.stopPropagation();
    const header = (event.currentTarget.parentElement as HTMLElement | null)?.getBoundingClientRect();
    resizing.current = { key, startX: event.clientX, startWidth: header?.width || prefs.widths[key] || 160 };
    event.currentTarget.setPointerCapture(event.pointerId);
  }
  function moveResize(event: ReactPointerEvent<HTMLSpanElement>) {
    const state = resizing.current;
    if (!state) return;
    const width = clampWidth(state.startWidth + event.clientX - state.startX);
    setPrefs((current) => ({ ...current, widths: { ...current.widths, [state.key]: width } }));
  }
  function endResize(event: ReactPointerEvent<HTMLSpanElement>) {
    if (!resizing.current) return;
    resizing.current = null;
    event.currentTarget.releasePointerCapture(event.pointerId);
    setPrefs((current) => {
      savePrefs(id, current);
      return current;
    });
  }

  function rowKeyDown(event: KeyboardEvent<HTMLTableRowElement>, row: T) {
    if (event.target !== event.currentTarget) return;
    if (event.key === "Enter" && onRowClick) {
      event.preventDefault();
      onRowClick(row);
    } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const sibling = event.key === "ArrowDown" ? event.currentTarget.nextElementSibling : event.currentTarget.previousElementSibling;
      (sibling as HTMLElement | null)?.focus();
    } else if (event.key === " " && selectable) {
      event.preventDefault();
      toggle(rowKey(row));
    }
  }

  const hideable = columns.filter((column) => !column.required);
  const empty = allRows.length === 0;

  return (
    <div className={cn("space-y-3", className)} data-table={id}>
      <div className="flex flex-wrap items-center gap-2">
        {filters?.map((filter) => {
          // Counts follow the other filters, so they say what choosing gives.
          const others = applyFilters(allRows, { ...filterState, [filter.key]: [] }, (row, key) => filterByKey.get(key)?.value(row));
          const counts = filterCounts(others, filter.value);
          const options = filter.options ?? [...counts.keys()].sort().map((value) => ({ value, label: value }));
          const chosen = filterState[filter.key]?.[0] ?? "";
          return (
            <Select
              key={filter.key}
              aria-label={filter.label}
              value={chosen}
              onChange={(event) => setFilterState((current) => ({ ...current, [filter.key]: event.target.value ? [event.target.value] : [] }))}
              className={cn("h-9 w-auto max-w-[12rem] bg-card max-md:min-w-0 max-md:max-w-none max-md:flex-1 max-md:basis-[calc(50%-0.25rem)]", chosen && "border-primary/50")}
            >
              <option value="">{tx("全部{label}", "All {label}", { label: filter.label })}</option>
              {options.map((option) => <option key={option.value} value={option.value}>{option.label} ({counts.get(option.value) ?? 0})</option>)}
            </Select>
          );
        })}
        {toolbar}
        {searchable && (
          <label className="relative min-w-[12rem] flex-1 max-md:order-first max-md:basis-full sm:max-w-xs">
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              onKeyDown={(event) => { if (event.key === "Escape" && query) { event.stopPropagation(); setQuery(""); } }}
              placeholder={searchPlaceholder || tx("搜索", "Search")}
              aria-label={searchPlaceholder || tx("搜索", "Search")}
              className="border-input bg-card pl-9 pr-8"
            />
            {query && <PlainButton type="button" aria-label={tx("清除搜索", "Clear search")} className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-0.5 text-muted-foreground hover:text-foreground" onClick={() => setQuery("")}><X className="h-3.5 w-3.5" /></PlainButton>}
          </label>
        )}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {actions}
          {(hideable.length > 0 || searchable) && id && (
            <TableViews
              id={id}
              columnKeys={columnKeys}
              fallback={fallback}
              current={{ query, filters: filterState, ...prefs }}
              onApply={(view) => {
                setQuery(searchable ? view.query : "");
                setFilterState(Object.fromEntries(Object.entries(view.filters).filter(([key]) => filterByKey.has(key))));
                update(() => ({ hidden: view.hidden, widths: view.widths, sort: view.sort, pageSize: view.pageSize }));
              }}
            />
          )}
          {hideable.length > 0 && (
            <Popover
              open={columnsOpen}
              onOpenChange={setColumnsOpen}
              trigger={<Button type="button" size="sm" variant="outline" aria-label={tx("显示的列", "Columns")} title={tx("显示的列", "Columns")} onClick={() => setColumnsOpen((open) => !open)}><Columns3 className="h-4 w-4" /></Button>}
              className="w-56 p-2"
            >
              <p className="px-2 pb-1 text-xs font-medium text-muted-foreground">{tx("显示的列", "Columns")}</p>
              {hideable.map((column) => {
                const shown = !prefs.hidden.includes(column.key);
                const last = shown && visible.length <= 1;
                return (
                  <label key={column.key} className={cn("flex items-center gap-2 rounded-md px-2 py-1.5 text-sm hover:bg-accent", last && "opacity-60")}>
                    <Checkbox checked={shown} disabled={last} onChange={() => update((current) => ({ ...current, hidden: shown ? [...current.hidden, column.key] : current.hidden.filter((key) => key !== column.key) }))} />
                    {column.header}
                  </label>
                );
              })}
              <PlainButton type="button" className="mt-1 w-full rounded-md px-2 py-1.5 text-left text-xs text-muted-foreground hover:bg-accent hover:text-foreground" onClick={() => update(() => fallback)}>{tx("恢复默认列、宽度和排序", "Reset columns, widths and sort")}</PlainButton>
            </Popover>
          )}
          {exportName !== undefined && (
            <Button type="button" size="sm" variant="outline" disabled={sorted.length === 0} onClick={exportCsv} title={tx("导出当前筛选结果为 CSV", "Export the filtered rows as CSV")}>
              <Download className="h-4 w-4" />{tx("导出", "Export")}
            </Button>
          )}
        </div>
      </div>

      {selectable && selectedRows.length > 0 && (
        <div role="region" aria-label={tx("批量操作", "Batch actions")} className="flex flex-wrap items-center gap-2 rounded-lg border border-primary/30 bg-primary/5 px-3 py-2 text-sm">
          <span className="font-medium">{tx("已选 {count} 项", "{count} selected", { count: selectedRows.length })}</span>
          {selectedRows.length < sorted.length && <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setSelected(new Set(sorted.map(rowKey)))}>{tx("选择全部 {count} 项", "Select all {count}", { count: sorted.length })}</PlainButton>}
          <div className="ml-auto flex flex-wrap items-center gap-2">
            {bulkActions?.(selectedRows, clear)}
            <LazyBatchAIButton rows={selectedRows.map(describeRow)} table={id} />
            <Button type="button" size="sm" variant="ghost" onClick={clear}>{tx("取消选择", "Clear")}</Button>
          </div>
        </div>
      )}

      <QueryState loading={loading} error={error} empty={empty} onRetry={onRetry} emptyTitle={emptyTitle} emptyHint={emptyHint} emptyAction={emptyAction}>
        {sorted.length === 0 ? (
          <div className="rounded-lg border border-dashed py-8 text-center text-sm text-muted-foreground">
            {tx("没有符合条件的结果", "No matching rows")}
            {(query || filtering) && <PlainButton type="button" className="ml-2 text-primary hover:underline" onClick={clearFilters}>{tx("清除筛选和搜索", "Clear filters and search")}</PlainButton>}
          </div>
        ) : narrow ? (
          <ul className="space-y-2" aria-label={id}>
            {page.map((row) => {
              const key = rowKey(row);
              const checked = selected.has(key);
              const [title, ...rest] = visible;
              // Row actions (the "actions" column, or one without a header) get
              // their own row under the fields instead of a cramped cell.
              const isAction = (column: DataColumn<T>) => column.key === "actions" || !column.header.trim();
              const actionsColumns = rest.filter(isAction);
              const fields = rest.filter((column) => !isAction(column));
              return (
                <li
                  key={key}
                  data-row=""
                  tabIndex={onRowClick ? 0 : undefined}
                  aria-selected={selectable ? checked : undefined}
                  data-active={activeKey === key || undefined}
                  className={cn("rounded-lg border border-border/70 bg-card p-3 text-sm", onRowClick && "cursor-pointer active:bg-accent/60", (activeKey === key || checked) && "border-primary/40 bg-primary/5", rowClassName?.(row))}
                  onClick={onRowClick ? (event) => {
                    if ((event.target as HTMLElement).closest("a,button,input,select,textarea,label,[role=menuitem]")) return;
                    onRowClick(row);
                  } : undefined}
                  onKeyDown={(event) => { if (event.target === event.currentTarget && event.key === "Enter" && onRowClick) { event.preventDefault(); onRowClick(row); } }}
                  onContextMenu={onRowContextMenu ? (event) => onRowContextMenu(event, row) : undefined}
                >
                  <div className="flex min-w-0 items-center gap-2">
                    {selectable && <Checkbox aria-label={tx("选择", "Select")} checked={checked} onChange={() => toggle(key)} />}
                    <div className="min-w-0 flex-1 truncate font-medium">{title?.cell(row)}</div>
                  </div>
                  {fields.length > 0 && (
                    <dl className="mt-2 grid grid-cols-2 gap-x-3 gap-y-1.5 text-xs">
                      {fields.map((column) => (
                        <div key={column.key} className="min-w-0">
                          <dt className="truncate text-muted-foreground">{column.header}</dt>
                          <dd className="mt-0.5 min-w-0 truncate text-foreground [&>*]:max-w-full">{column.cell(row)}</dd>
                        </div>
                      ))}
                    </dl>
                  )}
                  {actionsColumns.length > 0 && (
                    <div className="mt-2 flex flex-wrap items-center justify-end gap-2 border-t border-border/60 pt-2 [&_button]:whitespace-nowrap">
                      {actionsColumns.map((column) => <div key={column.key} className="flex min-w-0 flex-wrap items-center justify-end gap-2">{column.cell(row)}</div>)}
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        ) : (
          <Table wrapper={windowed ? {
            ref: scroller,
            className: "max-h-[calc(var(--panel-viewport-height,100dvh)-14rem)]",
            onScroll: (event) => { const box = event.currentTarget; setScroll({ top: box.scrollTop, height: box.clientHeight }); },
          } : undefined}>
            <TableHeader className={windowed ? "sticky top-0 z-[1] bg-card" : undefined}>
              <TableRow>
                {selectable && (
                  <TableHead className="w-10 px-3">
                    <Checkbox
                      aria-label={windowed ? tx("全选", "Select all") : tx("选择本页", "Select this page")}
                      checked={pageAllSelected}
                      ref={(input) => { if (input) input.indeterminate = pageSomeSelected && !pageAllSelected; }}
                      onChange={togglePage}
                    />
                  </TableHead>
                )}
                {visible.map((column) => {
                  const sortable = Boolean(column.value);
                  const direction = prefs.sort?.key === column.key ? prefs.sort.direction : undefined;
                  const width = prefs.widths[column.key] || column.width;
                  return (
                    <TableHead
                      key={column.key}
                      style={width ? { width, minWidth: width, maxWidth: width } : undefined}
                      className={cn("relative select-none", column.align === "right" && "text-right", column.align === "center" && "text-center")}
                      aria-sort={direction ? (direction === "asc" ? "ascending" : "descending") : undefined}
                    >
                      {sortable ? (
                        <PlainButton type="button" className={cn("inline-flex max-w-full items-center gap-1 hover:text-foreground", direction && "text-foreground")} onClick={() => update((current) => ({ ...current, sort: nextSort(current.sort, column.key) }))}>
                          <span className="truncate">{column.header}</span>
                          {direction === "asc" ? <ArrowUp className="h-3 w-3 shrink-0" /> : direction === "desc" ? <ArrowDown className="h-3 w-3 shrink-0" /> : <ArrowUpDown className="h-3 w-3 shrink-0 opacity-40" />}
                        </PlainButton>
                      ) : <span className="truncate">{column.header}</span>}
                      <span
                        role="separator"
                        aria-orientation="vertical"
                        aria-label={tx("拖动调整列宽", "Drag to resize")}
                        className="absolute right-0 top-1/4 h-1/2 w-1.5 cursor-col-resize rounded bg-transparent hover:bg-primary/40"
                        onPointerDown={(event) => startResize(event, column.key)}
                        onPointerMove={moveResize}
                        onPointerUp={endResize}
                        onPointerCancel={endResize}
                        onDoubleClick={() => update((current) => { const widths = { ...current.widths }; delete widths[column.key]; return { ...current, widths }; })}
                      />
                    </TableHead>
                  );
                })}
              </TableRow>
            </TableHeader>
            <TableBody>
              {slice && slice.before > 0 && <tr aria-hidden style={{ height: slice.before }} />}
              {page.map((row) => {
                const key = rowKey(row);
                const checked = selected.has(key);
                return (
                  <TableRow
                    {...rowProps?.(row)}
                    key={key}
                    tabIndex={onRowClick ? 0 : undefined}
                    aria-selected={selectable ? checked : undefined}
                    data-active={activeKey === key || undefined}
                    data-row=""
                    style={windowed ? { height: measuredHeight } : undefined}
                    className={cn(windowed && "whitespace-nowrap", onRowClick && "cursor-pointer focus-visible:bg-accent/60 focus-visible:outline-none", activeKey === key && "bg-primary/5", checked && "bg-primary/5", rowClassName?.(row))}
                    onClick={onRowClick ? (event) => {
                      // Clicks on the row's own buttons, links and inputs are theirs.
                      if ((event.target as HTMLElement).closest("a,button,input,select,textarea,label,[role=menuitem]")) return;
                      if (window.getSelection()?.toString()) return;
                      onRowClick(row);
                    } : undefined}
                    onKeyDown={(event) => rowKeyDown(event, row)}
                    onContextMenu={onRowContextMenu ? (event) => onRowContextMenu(event, row) : undefined}
                  >
                    {selectable && (
                      <TableCell className="w-10 px-3">
                        <Checkbox aria-label={tx("选择", "Select")} checked={checked} onChange={() => toggle(key)} />
                      </TableCell>
                    )}
                    {visible.map((column) => {
                      const width = prefs.widths[column.key] || column.width;
                      return (
                        <TableCell
                          key={column.key}
                          style={width ? { width, minWidth: width, maxWidth: width } : undefined}
                          className={cn(width && "truncate", column.align === "right" && "text-right", column.align === "center" && "text-center", column.className)}
                        >
                          {column.cell(row)}
                        </TableCell>
                      );
                    })}
                  </TableRow>
                );
              })}
              {slice && slice.after > 0 && <tr aria-hidden style={{ height: slice.after }} />}
            </TableBody>
          </Table>
        )}
        {paged && sorted.length > 0 && (
          <div className="flex flex-wrap items-center justify-end gap-3">
            {sorted.length > PAGE_SIZES[0] && (
              <label className="flex items-center gap-1.5 pt-3 text-xs text-muted-foreground">
                {tx("每页", "Per page")}
                <Select value={prefs.pageSize} onChange={(event) => { const size = Number(event.target.value); update((current) => ({ ...current, pageSize: size })); setOffset(0); }} className="h-8 w-auto bg-card text-xs">
                  {PAGE_SIZES.map((size) => <option key={size} value={size}>{size}</option>)}
                </Select>
              </label>
            )}
            <Pager offset={start} limit={pageSize} total={sorted.length} onChange={setOffset} />
          </div>
        )}
      </QueryState>
    </div>
  );
}
