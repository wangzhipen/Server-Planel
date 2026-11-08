import { describe, expect, it } from "vitest";
import { WORKSPACE_LIMIT, moveWorkspace, parseWorkspaces, renameWorkspace, saveWorkspace, type Workspace } from "@/desktop/workspaces";

const tabs = [{ path: "/app/hosts", title: "Hosts" }, { path: "/app/hosts/h1/terminal", title: "Terminal" }];

describe("workspaces", () => {
  it("saves new workspaces first and replaces one of the same name in place", () => {
    const first = saveWorkspace([], "web01", tabs, "/app/hosts/h1/terminal", 1)!;
    expect(first).toHaveLength(1);
    expect(first[0]).toMatchObject({ name: "web01", active: "/app/hosts/h1/terminal", savedAt: 1 });
    const second = saveWorkspace(first, "logs", [tabs[0]], "/elsewhere", 2)!;
    expect(second.map((item) => item.name)).toEqual(["logs", "web01"]);
    expect(second[0].active).toBe("/app/hosts");
    const replaced = saveWorkspace(second, "WEB01", [tabs[0]], "/app/hosts", 3)!;
    expect(replaced).toHaveLength(2);
    expect(replaced[1]).toMatchObject({ id: first[0].id, name: "WEB01", savedAt: 3 });
    expect(replaced[1].tabs).toHaveLength(1);
  });

  it("refuses empty names, no tabs and a full list", () => {
    expect(saveWorkspace([], "  ", tabs, "")).toBeNull();
    expect(saveWorkspace([], "x", [{ path: "//evil", title: "" }], "")).toBeNull();
    let list: Workspace[] = [];
    for (let index = 0; index < WORKSPACE_LIMIT; index += 1) list = saveWorkspace(list, `w${index}`, tabs, "", index)!;
    expect(saveWorkspace(list, "one more", tabs, "")).toBeNull();
    expect(saveWorkspace(list, "w3", tabs, "")).toHaveLength(WORKSPACE_LIMIT);
  });

  it("parses only well-formed workspaces", () => {
    expect(parseWorkspaces("not json")).toEqual([]);
    expect(parseWorkspaces('{"id":"a"}')).toEqual([]);
    const parsed = parseWorkspaces(JSON.stringify([
      { id: "a1", name: " A ", tabs: [{ path: "/app/x", title: "X" }, { path: "/app/x" }, { path: "https://evil" }], active: "/app/missing" },
      { id: "a1", name: "duplicate", tabs: [{ path: "/app/y" }] },
      { id: "BAD ID", name: "b", tabs: [{ path: "/app/y" }] },
      { id: "c", name: "c", tabs: [] },
    ]));
    expect(parsed).toEqual([{ id: "a1", name: "A", tabs: [{ path: "/app/x", title: "X" }], active: "/app/x", savedAt: 0 }]);
  });

  it("renames without clashing and reorders", () => {
    const list = saveWorkspace(saveWorkspace([], "a", tabs, "")!, "b", tabs, "")!;
    expect(renameWorkspace(list, list[0].id, "A")).toBeNull();
    expect(renameWorkspace(list, list[0].id, "")).toBeNull();
    expect(renameWorkspace(list, list[0].id, "c")![0].name).toBe("c");
    expect(moveWorkspace(list, list[0].id, 1).map((item) => item.name)).toEqual(["a", "b"]);
    expect(moveWorkspace(list, list[0].id, -1)).toBe(list);
  });
});
