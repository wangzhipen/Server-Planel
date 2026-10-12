import { describe, expect, it } from "vitest";
import { artifactExtension, parseRules } from "./backup-center-page";

describe("backup center helpers", () => {
  it("parses comma and newline separated rules", () => {
    expect(parseRules(" node_modules, *.log\ncache ,, ")).toEqual(["node_modules", "*.log", "cache"]);
  });
  it("names downloads after the archive format", () => {
    expect(artifactExtension("tar.gz")).toBe("tar.gz");
    expect(artifactExtension("sql")).toBe("sql");
    expect(artifactExtension("")).toBe("bin");
  });
});
