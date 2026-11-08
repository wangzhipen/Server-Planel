import { describe, expect, it } from "vitest";
import { localParent, parseLocalDrag } from "./local-files";
import { applyDownloadEvent } from "./client-downloads";

describe("local pane", () => {
  it("goes up a folder", () => {
    expect(localParent("a/b/c")).toBe("a/b");
    expect(localParent("a")).toBe("");
  });
  it("accepts only a dragged local file", () => {
    expect(parseLocalDrag(JSON.stringify({ root: "r", entry: { name: "a.txt", path: "x/a.txt", size: 3 } }))?.entry.path).toBe("x/a.txt");
    expect(parseLocalDrag(JSON.stringify({ root: "r", entry: { name: "x", path: "x", dir: true } }))).toBeNull();
    expect(parseLocalDrag("{oops")).toBeNull();
  });
  it("keeps where a download came from, to retry it", () => {
    const [item] = applyDownloadEvent([], { id: "1", name: "a", state: "queued", host: "h1", path: "/a" });
    expect(item).toMatchObject({ state: "queued", host: "h1", path: "/a" });
  });
});
