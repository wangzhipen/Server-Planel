import { describe, expect, it } from "vitest";

import { v8VMLabConsoleURL } from "@/api/v8";

describe("v8VMLabConsoleURL", () => {
  it("uses the versioned instance-scoped console route and encodes the identifier", () => {
    expect(v8VMLabConsoleURL("vm/a")).toBe("/ws/v8/vmlab/instances/vm%2Fa/console");
  });
});
