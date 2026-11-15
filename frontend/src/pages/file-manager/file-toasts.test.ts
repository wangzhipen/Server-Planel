import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { freeName } from "@/pages/file-manager/free-name";

// Creating said "Created and confirmed" without naming anything, rename said
// "操作已提交" after it had finished, and extracting hello.txt.tar.gz
// suggested the taken name "hello.txt" (found in acceptance, r390).
describe("file manager names what it did", () => {
  it("suggests an extract folder that is not taken", () => {
    expect(freeName("hello.txt", ["hello.txt", "hello.txt.tar.gz"])).toBe("hello.txt-1");
    expect(freeName("hello.txt", ["hello.txt", "hello.txt-1"])).toBe("hello.txt-2");
    expect(freeName("site", ["other"])).toBe("site");
  });
  it("names what was created, renamed or moved", () => {
    const commands = readFileSync("src/pages/file-manager/use-file-commands.ts", "utf8");
    const actions = readFileSync("src/pages/file-manager/use-file-actions.ts", "utf8");
    expect(commands).not.toContain("Created and confirmed");
    expect(commands).toContain('"fileToasts.createdFolder" : "fileToasts.createdFile", { name: newName }');
    expect(commands).toContain("freeName(String(entry.name");
    expect(actions).toContain('t("fileToasts.renamed", { name: renameName })');
  });
});
