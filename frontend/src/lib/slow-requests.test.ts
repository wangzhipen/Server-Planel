import { describe, expect, it } from "vitest";
import { isRead, tracked } from "./slow-requests";

describe("slow request tracking", () => {
  it("tracks panel API calls only", () => {
    expect(tracked("/api/v8/hosts/h1/docker")).toBe(true);
    expect(tracked("/assets/index.js")).toBe(false);
  });
  it("only reads can be cancelled", () => {
    expect(isRead("GET")).toBe(true);
    expect(isRead("POST")).toBe(false);
  });
});
