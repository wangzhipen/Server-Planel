import { describe, expect, it } from "vitest";
import { compareRuntimeContract } from "@/api/runtime";
import { V8_CONTRACT_HASH } from "@/api/v8";

describe("FrontendHashDevelopmentModeTest", () => {
  it("accepts the generated V8 hash in development mode", () => {
    const state = compareRuntimeContract({ v8ContractHash: V8_CONTRACT_HASH });
    expect(state.v8Match).toBe(true);
    expect(state.status).toBe("development");
  });
});

describe("RuntimeClientInterfaceTest", () => {
  it("reports the client's built-in interface, not development mode", () => {
    const state = compareRuntimeContract({ v8ContractHash: V8_CONTRACT_HASH, frontendHash: "panel-hash", builtFrontendHash: "client" });
    expect(state.frontendMatch).toBeNull();
    expect(state.status).toBe("client");
  });

  it("says the client is on another release when its contract differs", () => {
    const state = compareRuntimeContract({ v8ContractHash: "stale-contract", builtFrontendHash: "client" });
    expect(state.status).toBe("client-behind");
    expect(state.v8Match).toBe(false);
  });
});

describe("RuntimeFrontendHashMatchTest", () => {
  it("accepts a matching release artifact hash", () => {
    const state = compareRuntimeContract({ v8ContractHash: V8_CONTRACT_HASH, frontendHash: "release-hash", builtFrontendHash: "release-hash" });
    expect(state.frontendMatch).toBe(true);
    expect(state.status).toBe("aligned");
  });
});

describe("RuntimeFrontendHashMismatchTest", () => {
  it("flags a backend contract mismatch", () => {
    const state = compareRuntimeContract({ v8ContractHash: "stale-contract" });
    expect(state.v8Match).toBe(false);
    expect(state.status).toBe("mismatch");
  });

  it("flags a release frontend hash mismatch", () => {
    const state = compareRuntimeContract({ v8ContractHash: V8_CONTRACT_HASH, frontendHash: "backend-hash", builtFrontendHash: "stale-hash" });
    expect(state.frontendMatch).toBe(false);
    expect(state.status).toBe("mismatch");
  });
});
