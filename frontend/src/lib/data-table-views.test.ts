import { describe, expect, it } from "vitest";
import { defaultPrefs, putView, sameView, sanitizeViews, type TableView } from "./data-table";

const view = (name: string, extra: Partial<TableView> = {}): TableView => ({ name, query: "", filters: {}, ...defaultPrefs(), ...extra });

describe("saved views", () => {
  it("drops what no longer makes sense", () => {
    const views = sanitizeViews([view("a", { hidden: ["gone", "b"], filters: { state: ["up"] } }), view("a"), { name: " " }, null], ["a", "b"], defaultPrefs());
    expect(views).toHaveLength(1);
    expect(views[0].hidden).toEqual(["b"]);
    expect(views[0].filters).toEqual({ state: ["up"] });
    expect(sanitizeViews({}, [], defaultPrefs())).toEqual([]);
  });
  it("replaces a view of the same name in place", () => {
    const views = putView([view("a"), view("b")], view("a", { query: "x" }));
    expect(views.map((item) => item.name + item.query)).toEqual(["ax", "b"]);
  });
  it("recognises the view being shown", () => {
    expect(sameView(view("a", { filters: { state: [] } }), view("b"))).toBe(true);
    expect(sameView(view("a"), view("a", { query: "x" }))).toBe(false);
  });
});
