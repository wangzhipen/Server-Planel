import { describe, expect, it } from "vitest";
import { diagnoseFailure } from "./failure-reason";

describe("diagnoseFailure", () => {
  it("names common causes", () => {
    expect(diagnoseFailure("ERROR 1146 (42S02): Table 'blog.posts' doesn't exist")?.kind).toBe("tableMissing");
    expect(diagnoseFailure("dial tcp 10.0.0.2:3306: connect: connection refused")?.kind).toBe("connection");
    expect(diagnoseFailure("mkdir /etc/foo: permission denied")?.kind).toBe("permission");
    expect(diagnoseFailure("ERROR 1045 (28000): Access denied for user 'root'@'localhost'")?.kind).toBe("auth");
    expect(diagnoseFailure(["installing", "Error: Failed to download metadata for repo 'epel'"])?.kind).toBe("package");
    expect(diagnoseFailure("write /var/lib/x: no space left on device")?.kind).toBe("disk");
  });
  it("returns null when nothing matches", () => {
    expect(diagnoseFailure("all good", undefined)).toBeNull();
  });
});
