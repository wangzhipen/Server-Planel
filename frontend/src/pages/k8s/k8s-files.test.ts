import { describe, expect, it } from "vitest";

import { crumbs, joinPath, parentPath } from "./k8s-files";

describe("container file paths", () => {
  it("joins and walks up", () => {
    expect(joinPath("/", "etc")).toBe("/etc");
    expect(joinPath("/etc", "nginx")).toBe("/etc/nginx");
    expect(parentPath("/etc/nginx")).toBe("/etc");
    expect(parentPath("/etc")).toBe("/");
    expect(parentPath("/")).toBe("/");
  });
  it("builds the breadcrumb", () => {
    expect(crumbs("/")).toEqual([["/", "/"]]);
    expect(crumbs("/var/log")).toEqual([["/", "/"], ["var", "/var"], ["log", "/var/log"]]);
  });
});
