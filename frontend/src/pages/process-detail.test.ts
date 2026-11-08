import { describe, expect, it } from "vitest";
import { flattenTree, type TreeProcess } from "./process-detail";

const item = (pid: number, ppid: number, name: string, cpu = 0): TreeProcess => ({ pid, ppid, user: "root", cpu, memory: 0, name, command: name });
const items = [item(1, 0, "systemd"), item(500, 1, "nginx", 1), item(501, 500, "worker", 2), item(600, 1, "sshd", 5), item(700, 999, "orphan")];

describe("flattenTree", () => {
  it("puts children under their parents, busiest sibling first", () => {
    expect(flattenTree(items, new Set()).map((row) => [row.pid, row.depth])).toEqual([[1, 0], [600, 1], [500, 1], [501, 2], [700, 0]]);
  });
  it("hides the children of a collapsed process", () => {
    expect(flattenTree(items, new Set([500])).map((row) => row.pid)).toEqual([1, 600, 500, 700]);
  });
  it("keeps the parents of what a search finds", () => {
    expect(flattenTree(items, new Set([1]), "worker").map((row) => row.pid)).toEqual([1, 500, 501]);
  });
});
