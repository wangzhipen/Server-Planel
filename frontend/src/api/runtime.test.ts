import { describe, expect, it } from "vitest";
import { compareRuntimeContract } from "@/api/runtime";
import { V8_CONTRACT_HASH } from "@/api/v8";

describe("Runtime Contract gate", () => {
  it("accepts the generated V8 hash in development mode", () => {
    const state = compareRuntimeContract({ v8ContractHash: V8_CONTRACT_HASH });
    expect(state.v8Match).toBe(true);
    expect(state.status).toBe("development");
  });

  it("flags a backend contract mismatch", () => {
    const state = compareRuntimeContract({ v8ContractHash: "stale-contract" });
    expect(state.v8Match).toBe(false);
    expect(state.status).toBe("mismatch");
  });
});
