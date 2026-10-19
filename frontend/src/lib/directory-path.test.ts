import { describe, expect, it } from "vitest";
import { absoluteDirectory, directoryCanonical, directoryJoin, directoryParent, directoryWithin } from "./directory-path";
describe("managed directory paths", () => {
  it("recognizes Windows drives and UNC without accepting relative paths", () => {
    expect(absoluteDirectory("C:\\")).toBe(true);
    expect(absoluteDirectory("D:/Backups")).toBe(true);
    expect(absoluteDirectory("\\\\server\\share")).toBe(true);
    expect(absoluteDirectory("C:relative")).toBe(false);
  });
  it("compares Windows boundaries case-insensitively and POSIX case-sensitively", () => {
    expect(directoryWithin("c:/Backups/a", "C:\\Backups")).toBe(true);
    expect(directoryWithin("C:\\Backups-other", "C:\\Backups")).toBe(false);
    expect(directoryWithin("C:\\Backups\\..\\secret", "C:\\Backups")).toBe(false);
    expect(directoryWithin("D:\\x", "C:\\")).toBe(false);
    expect(directoryWithin("/var/WWW", "/var/www")).toBe(false);
    expect(directoryCanonical("C:\\")).toBe("c:");
  });
  it("keeps parent and crumbs on the right drive", () => {
    expect(directoryParent("C:\\Users\\root")).toBe("C:\\Users");
    expect(directoryParent("C:\\Users")).toBe("C:\\");
    expect(directoryParent("C:\\")).toBe("C:\\");
    expect(directoryParent("/tmp/a")).toBe("/tmp");
    expect(directoryJoin("C:\\", ["Users", "root"])).toBe("C:\\Users\\root");
  });
});
