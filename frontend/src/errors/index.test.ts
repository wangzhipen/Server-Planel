import { describe, expect, it } from "vitest";
import { toAppError } from "./index";

describe("toAppError", () => {
  it("does not read 'failed' or plain timeouts as AI problems", () => {
    expect(toAppError(new Error("upload begin failed")).code).toBe("UNKNOWN_ERROR");
    expect(toAppError(new Error("ssh command timed out")).code).toBe("REQUEST_TIMEOUT");
  });

  it("still recognises AI provider errors", () => {
    expect(toAppError(new Error("AI provider is unavailable")).code).toBe("AI_UNAVAILABLE");
    expect(toAppError(new Error("AI provider request timed out")).code).toBe("AI_PROVIDER_TIMEOUT");
  });
});
