import { describe, expect, it } from "vitest";
import { collectDropped, DropTooLargeError, hasFolder } from "./drop-folders";

type Node = { name: string; children?: Node[] };

// A FileSystemEntry tree the way the browser hands one over: readEntries in
// batches, then an empty batch.
function entry(node: Node): FileSystemEntry {
  if (!node.children) {
    return { name: node.name, isFile: true, isDirectory: false, file: (ok: (file: File) => void) => ok(new File(["x"], node.name)) } as unknown as FileSystemEntry;
  }
  const children = node.children.map(entry);
  return {
    name: node.name, isFile: false, isDirectory: true,
    createReader: () => {
      let given = false;
      return { readEntries: (ok: (batch: FileSystemEntry[]) => void) => { ok(given ? [] : children); given = true; } };
    },
  } as unknown as FileSystemEntry;
}

describe("collectDropped", () => {
  it("lists every file with its folder, and empty folders", async () => {
    const dropped = [entry({ name: "site", children: [{ name: "index.html" }, { name: "css", children: [{ name: "a.css" }] }, { name: "empty", children: [] }] }), entry({ name: "notes.txt" })];
    expect(hasFolder(dropped)).toBe(true);
    const { files, dirs } = await collectDropped(dropped);
    expect(files.map((item) => `${item.dir}|${item.file.name}`)).toEqual(["site|index.html", "site/css|a.css", "|notes.txt"]);
    expect(dirs).toEqual(["site", "site/css", "site/empty"]);
  });

  it("stops past the limit", async () => {
    const dropped = [entry({ name: "many", children: [{ name: "1" }, { name: "2" }, { name: "3" }] })];
    await expect(collectDropped(dropped, 2)).rejects.toBeInstanceOf(DropTooLargeError);
  });
});
