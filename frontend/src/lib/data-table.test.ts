import { describe, expect, it } from "vitest";
import { clampWidth, compareValues, csvCell, csvFileName, defaultPrefs, matchesQuery, nextSort, pruneSelection, sanitizePrefs, sortRows, toCsv } from "./data-table";

describe("sorting", () => {
  it("cycles ascending, descending, off", () => {
    expect(nextSort(null, "a")).toEqual({ key: "a", direction: "asc" });
    expect(nextSort({ key: "a", direction: "asc" }, "a")).toEqual({ key: "a", direction: "desc" });
    expect(nextSort({ key: "a", direction: "desc" }, "a")).toBeNull();
    expect(nextSort({ key: "a", direction: "desc" }, "b")).toEqual({ key: "b", direction: "asc" });
  });
  it("sorts numbers numerically and text naturally", () => {
    expect(compareValues(2, 10, "asc")).toBeLessThan(0);
    expect(compareValues("web2", "web10", "asc")).toBeLessThan(0);
    expect(compareValues(new Date(1), new Date(2), "desc")).toBeGreaterThan(0);
  });
  it("puts empty values last both ways", () => {
    const rows = [{ v: "" }, { v: "b" }, { v: undefined }, { v: "a" }];
    expect(sortRows(rows, { key: "v", direction: "asc" }, (row) => row.v).map((row) => row.v)).toEqual(["a", "b", "", undefined]);
    expect(sortRows(rows, { key: "v", direction: "desc" }, (row) => row.v).map((row) => row.v)).toEqual(["b", "a", "", undefined]);
  });
  it("is stable and leaves the list alone without a sort", () => {
    const rows = [{ id: 1, v: 1 }, { id: 2, v: 0 }, { id: 3, v: 1 }];
    expect(sortRows(rows, { key: "v", direction: "asc" }, (row) => row.v).map((row) => row.id)).toEqual([2, 1, 3]);
    expect(sortRows(rows, null, (row) => row.v)).toEqual(rows);
  });
});

describe("search", () => {
  it("needs every word, in any order and case", () => {
    expect(matchesQuery("nginx running web01", "WEB01 nginx")).toBe(true);
    expect(matchesQuery("nginx running", "nginx stopped")).toBe(false);
    expect(matchesQuery("anything", "   ")).toBe(true);
  });
});

describe("csv", () => {
  it("quotes what needs quoting and defuses formulas", () => {
    expect(csvCell('a,"b"')).toBe('"a,""b"""');
    expect(csvCell("=SUM(A1)")).toBe("'=SUM(A1)");
    expect(csvCell(null)).toBe("");
    expect(csvCell("line\nbreak")).toBe('"line\nbreak"');
  });
  it("starts with a BOM and uses CRLF", () => {
    expect(toCsv(["名称"], [["主机"]])).toBe("﻿名称\r\n主机\r\n");
  });
  it("makes a safe file name", () => {
    expect(csvFileName("主机 列表/web", new Date(2026, 10, 8, 9, 5))).toBe("主机-列表-web-20261108-0905.csv");
  });
});

describe("preferences", () => {
  const keys = ["name", "status", "cpu"];
  it("drops unknown columns and bad values", () => {
    const prefs = sanitizePrefs({ hidden: ["status", "gone", 3], widths: { name: 5, cpu: 99999, gone: 100 }, sort: { key: "gone", direction: "asc" }, pageSize: 7 }, keys, defaultPrefs());
    expect(prefs).toEqual({ hidden: ["status"], widths: { name: 60, cpu: 900 }, sort: null, pageSize: 50 });
  });
  it("never hides every column", () => {
    expect(sanitizePrefs({ hidden: keys }, keys, defaultPrefs()).hidden).toEqual([]);
  });
  it("keeps a valid sort and page size", () => {
    expect(sanitizePrefs({ sort: { key: "cpu", direction: "desc" }, pageSize: 100 }, keys, defaultPrefs())).toMatchObject({ sort: { key: "cpu", direction: "desc" }, pageSize: 100 });
  });
  it("falls back on junk", () => {
    const fallback = defaultPrefs(["cpu"]);
    expect(sanitizePrefs("x", keys, fallback)).toBe(fallback);
  });
  it("clamps widths", () => {
    expect(clampWidth(10.4)).toBe(60);
    expect(clampWidth(123.6)).toBe(124);
  });
});

describe("selection", () => {
  it("drops keys whose rows are gone and keeps identity otherwise", () => {
    const selected = new Set(["a", "b"]);
    expect([...pruneSelection(selected, ["a"])]).toEqual(["a"]);
    expect(pruneSelection(selected, ["a", "b", "c"])).toBe(selected);
  });
});
