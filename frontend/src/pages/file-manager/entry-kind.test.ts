import { describe, expect, it } from "vitest";
import { entryKind } from "./shared";

describe("entryKind", () => {
  it("shows links as links, including a link to a directory", () => {
    expect(entryKind({ name: "bin", symlink: true, directory: true, target: "usr/bin" })).toBe("link");
    expect(entryKind({ name: "dangling", symlink: true })).toBe("link");
  });
  it("names ordinary entries", () => {
    expect(entryKind({ name: "etc", directory: true })).toBe("directory");
    expect(entryKind({ name: "a.PNG" })).toBe("image");
    expect(entryKind({ name: "x.tar.gz" })).toBe("archive");
    expect(entryKind({ name: "nginx.conf" })).toBe("text");
  });
  it("calls a file of unknown kind a file", () => {
    expect(entryKind({ name: ".autorelabel" })).toBe("file");
    // A name that merely ends in the letters of an extension is no such file.
    expect(entryKind({ name: "xpng" })).toBe("file");
  });
});
