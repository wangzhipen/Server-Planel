// Column widths in the client. Pages render their tables as they do on the web;
// this works from the outside, so every table gets it without knowing about it.

const STORE = "sp.desktop.columns";
const STORE_LIMIT = 200;
const EDGE = 6;
const MIN_WIDTH = 48;

type Saved = Record<string, number[]>;

/** One table's name: its page (any host) and its columns. */
export function columnKey(path: string, labels: string[]) {
  return `${path.split("?", 1)[0].replace(/\/hosts\/[^/]+/, "/hosts/*")}|${labels.join(",")}`;
}

/** Newest last, so the oldest go first when too many are kept. */
export function withWidths(saved: Saved, key: string, widths: number[] | null): Saved {
  const next = { ...saved };
  delete next[key];
  if (widths) next[key] = widths;
  const keys = Object.keys(next);
  for (const old of keys.slice(0, Math.max(0, keys.length - STORE_LIMIT))) delete next[old];
  return next;
}

function load(): Saved {
  try {
    const value = JSON.parse(window.localStorage.getItem(STORE) || "{}") as Saved;
    return value && typeof value === "object" ? value : {};
  } catch {
    return {};
  }
}

function store(key: string, widths: number[] | null) {
  try {
    window.localStorage.setItem(STORE, JSON.stringify(withWidths(load(), key, widths)));
  } catch {
    /* Storage is full or blocked; the widths just last until the page reloads. */
  }
}

/** The header cells, for a table simple enough to size by column. */
function headerCells(table: HTMLTableElement) {
  const head = table.tHead;
  if (!head || head.rows.length !== 1) return null;
  const cells = Array.from(head.rows[0].cells);
  return cells.length > 1 && cells.every((cell) => cell.colSpan === 1) ? cells : null;
}

function keyOf(table: HTMLTableElement, cells: HTMLTableCellElement[]) {
  const page = table.closest<HTMLElement>("[data-workbench-page]")?.dataset.workbenchPage || "";
  return columnKey(page, cells.map((cell) => (cell.textContent || "").trim()));
}

function applyWidths(table: HTMLTableElement, cells: HTMLTableCellElement[], widths: number[]) {
  cells.forEach((cell, index) => { cell.style.width = `${widths[index]}px`; });
  table.style.tableLayout = "fixed";
  table.style.width = `${widths.reduce((sum, width) => sum + width, 0)}px`;
  table.dataset.dtSized = "1";
}

function clearWidths(table: HTMLTableElement, cells: HTMLTableCellElement[]) {
  cells.forEach((cell) => { cell.style.width = ""; });
  table.style.tableLayout = "";
  table.style.width = "";
  delete table.dataset.dtSized;
}

function edgeCell(event: PointerEvent | MouseEvent) {
  const cell = (event.target as Element | null)?.closest?.("th");
  if (!(cell instanceof HTMLTableCellElement)) return null;
  if (event.clientX < cell.getBoundingClientRect().right - EDGE) return null;
  const table = cell.closest("table");
  const cells = table && headerCells(table);
  return table && cells && cells.includes(cell) ? { cell, table, cells } : null;
}

/** Drag a header's right edge to size the column; double-click it to reset the table. */
export function installColumnResize(root: HTMLElement) {
  const onDown = (event: PointerEvent) => {
    if (event.button !== 0) return;
    const hit = edgeCell(event);
    if (!hit) return;
    event.preventDefault();
    event.stopPropagation();
    const { cell, table, cells } = hit;
    const widths = cells.map((item) => Math.round(item.getBoundingClientRect().width));
    const index = cells.indexOf(cell);
    const startX = event.clientX;
    const start = widths[index];
    applyWidths(table, cells, widths);
    const move = (next: PointerEvent) => {
      widths[index] = Math.max(MIN_WIDTH, start + next.clientX - startX);
      applyWidths(table, cells, widths);
    };
    const stop = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", stop);
      window.removeEventListener("pointercancel", stop);
      table.dataset.dtKey = keyOf(table, cells);
      store(table.dataset.dtKey, widths);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", stop);
    window.addEventListener("pointercancel", stop);
  };
  // The click that ends a drag or lands on the edge must not sort the column.
  const onClick = (event: MouseEvent) => {
    if (edgeCell(event)) { event.preventDefault(); event.stopPropagation(); }
  };
  const onDouble = (event: MouseEvent) => {
    const hit = edgeCell(event);
    if (!hit) return;
    event.preventDefault();
    event.stopPropagation();
    store(keyOf(hit.table, hit.cells), null);
    clearWidths(hit.table, hit.cells);
  };
  // Tables come and go, and a table's columns can change under it.
  const scan = () => {
    const saved = load();
    root.querySelectorAll<HTMLTableElement>("table").forEach((table) => {
      const cells = headerCells(table);
      if (!cells) return;
      const key = keyOf(table, cells);
      if (table.dataset.dtKey === key) return;
      table.dataset.dtKey = key;
      const widths = saved[key];
      if (widths?.length === cells.length) applyWidths(table, cells, widths);
      else if (table.dataset.dtSized) clearWidths(table, cells);
    });
  };
  let timer = 0;
  const observer = new MutationObserver(() => {
    if (!timer) timer = window.setTimeout(() => { timer = 0; scan(); }, 500);
  });
  observer.observe(root, { childList: true, subtree: true });
  scan();
  root.addEventListener("pointerdown", onDown, true);
  root.addEventListener("click", onClick, true);
  root.addEventListener("dblclick", onDouble, true);
  return () => {
    observer.disconnect();
    window.clearTimeout(timer);
    root.removeEventListener("pointerdown", onDown, true);
    root.removeEventListener("click", onClick, true);
    root.removeEventListener("dblclick", onDouble, true);
  };
}
