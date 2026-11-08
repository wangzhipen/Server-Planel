import { describe, expect, it } from "vitest";
import { mergeBigKeys } from "@/pages/redis-bigkeys";

describe("big keys", () => {
  it("keeps the biggest, newest size per key", () => {
    const merged = mergeBigKeys([{ name: "a", type: "string", length: 1, bytes: 10 }, { name: "b", type: "hash", length: 5, bytes: 50 }], [{ name: "a", type: "string", length: 9, bytes: 90 }, { name: "c", type: "set", length: 2, bytes: 20 }], 2);
    expect(merged.map((key) => key.name)).toEqual(["a", "b"]);
  });
});
