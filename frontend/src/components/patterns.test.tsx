import { describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { confirmAllowed } from "./confirm-dialog";
import { DataTable } from "./data-table";
import { Wizard, wizardTarget } from "./wizard";

const fill = (text: string, values?: Record<string, string | number>) => text.replace(/\{(\w+)\}/g, (_, key: string) => String(values?.[key] ?? ""));
// Page dictionaries register their English; t and translate read it back.
const pages = vi.hoisted(() => ({} as Record<string, Record<string, string>>));
const english = (key: string, values?: Record<string, string | number>) => {
  const [page, name] = key.split(".");
  return pages[page]?.[name] === undefined ? key : fill(pages[page][name], values);
};
vi.mock("@/i18n", () => ({
  definePageMessages: (page: string, _zh: Record<string, string>, en: Record<string, string>) => { pages[page] = en; },
  localize: (_zh: string, en: string, values?: Record<string, string | number>) => fill(en, values),
  translate: (key: string, values?: Record<string, string | number>) => english(key, values),
  useI18n: () => ({ tx: (_zh: string, en: string, values?: Record<string, string | number>) => fill(en, values), t: english }),
}));

describe("confirmation", () => {
  it("is allowed at once unless a name must be typed", () => {
    expect(confirmAllowed({}, "")).toBe(true);
    expect(confirmAllowed({ destructive: true }, "")).toBe(true);
    expect(confirmAllowed({ requireText: "web-01" }, "")).toBe(false);
    expect(confirmAllowed({ requireText: "web-01" }, "web-0")).toBe(false);
    expect(confirmAllowed({ requireText: "web-01" }, "WEB-01")).toBe(false);
    expect(confirmAllowed({ requireText: "web-01" }, " web-01 ")).toBe(true);
  });
});

describe("wizard movement", () => {
  it("goes forward one step at a time and back freely", () => {
    expect(wizardTarget(0, 4, 1, 0)).toBe(1);
    expect(wizardTarget(0, 4, 2, 0)).toBe(0);
    expect(wizardTarget(2, 4, 0, 2)).toBe(0);
    expect(wizardTarget(0, 4, 3, 3)).toBe(3);
  });
  it("stays in range", () => {
    expect(wizardTarget(3, 4, 4, 3)).toBe(3);
    expect(wizardTarget(0, 4, -1, 0)).toBe(0);
    expect(wizardTarget(0, 0, 1, 0)).toBe(0);
  });
  it("renders the first step with Next and no Back", () => {
    const html = renderToStaticMarkup(<Wizard onFinish={() => {}} steps={[{ id: "a", title: "Name", content: <p>first</p> }, { id: "b", title: "Plan", content: <p>second</p> }]} />);
    expect(html).toContain("first");
    expect(html).not.toContain("second");
    expect(html).toContain('aria-current="step"');
    expect(html).toContain("Next");
    expect(html).not.toContain("Back");
  });
});

describe("DataTable", () => {
  type Row = { id: string; name: string; state: string };
  const columns = [
    { key: "name", header: "Name", cell: (row: Row) => row.name, value: (row: Row) => row.name, required: true },
    { key: "state", header: "State", cell: (row: Row) => row.state, value: (row: Row) => row.state },
  ];
  const rows: Row[] = Array.from({ length: 450 }, (_, index) => ({ id: String(index), name: `host-${String(index).padStart(3, "0")}`, state: index % 3 ? "running" : "stopped" }));
  it("offers each filter with its counts", () => {
    const html = renderToStaticMarkup(<DataTable id="t-filter" columns={columns} rows={rows.slice(0, 9)} rowKey={(row) => row.id} filters={[{ key: "state", label: "states", value: (row) => row.state }]} />);
    expect(html).toContain('aria-label="states"');
    expect(html).toContain("running (6)");
    expect(html).toContain("stopped (3)");
  });
  it("draws a long unpaged list as a window", () => {
    const html = renderToStaticMarkup(<DataTable id="t-window" columns={columns} rows={rows} rowKey={(row) => row.id} paged={false} />);
    const drawn = html.match(/host-\d{3}/g) || [];
    expect(drawn.length).toBeGreaterThan(10);
    expect(drawn.length).toBeLessThan(60);
    expect(html).toContain("max-h-[calc(var(--panel-viewport-height,100dvh)-14rem)]");
    expect(html).toMatch(/<tr aria-hidden="true" style="height:\d+px"/);
  });
  it("draws every row of a short unpaged list", () => {
    const html = renderToStaticMarkup(<DataTable id="t-short" columns={columns} rows={rows.slice(0, 30)} rowKey={(row) => row.id} paged={false} />);
    expect(html.match(/host-\d{3}/g)).toHaveLength(30);
    expect(html).not.toContain("max-h-[70vh]");
  });
  it("gives rows their own attributes without losing the table's", () => {
    const html = renderToStaticMarkup(<DataTable id="t-props" columns={columns} rows={rows.slice(0, 2)} rowKey={(row) => row.id} rowProps={(row) => ({ draggable: true, "data-host-record": row.id })} />);
    expect(html.match(/draggable="true"/g)).toHaveLength(2);
    expect(html).toContain('data-host-record="1"');
    expect(html.match(/data-row=""/g)).toHaveLength(2);
  });
  it("shows rows as cards on a phone, actions in their own row", () => {
    vi.stubGlobal("window", { matchMedia: (query: string) => ({ matches: query.includes("max-width"), media: query, addEventListener() {}, removeEventListener() {} }) });
    try {
      const withActions = [...columns, { key: "actions", header: "Actions", cell: (row: Row) => <button type="button">open {row.id}</button> }];
      const html = renderToStaticMarkup(<DataTable id="t-phone" columns={withActions} rows={rows.slice(0, 3)} rowKey={(row) => row.id} />);
      expect(html).not.toContain("<table");
      expect(html.match(/<li /g)).toHaveLength(3);
      expect(html).toContain("<dt");
      expect(html).toContain(">State</dt>");
      // The actions column is a footer, not a label/value pair.
      expect(html).not.toContain(">Actions</dt>");
      expect(html).toContain("open 1");
      // A long unpaged list is paged on a phone instead of windowed.
      const long = renderToStaticMarkup(<DataTable id="t-phone-long" columns={columns} rows={rows} rowKey={(row) => row.id} paged={false} />);
      expect(long).not.toContain("<table");
      expect((long.match(/<li /g) || []).length).toBeLessThan(100);
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
