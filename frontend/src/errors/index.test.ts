import { describe, expect, it } from "vitest";
import { errorMessage, toAppError } from "./index";

describe("toAppError", () => {
  it("does not read 'failed' or plain timeouts as AI problems", () => {
    expect(toAppError(new Error("upload begin failed")).code).toBe("UNKNOWN_ERROR");
    expect(toAppError(new Error("ssh command timed out")).code).toBe("REQUEST_TIMEOUT");
  });

  it("still recognises AI provider errors", () => {
    expect(toAppError(new Error("AI provider is unavailable")).code).toBe("AI_UNAVAILABLE");
    expect(toAppError(new Error("AI provider request timed out")).code).toBe("AI_PROVIDER_TIMEOUT");
  });

  it("keeps an explained failure that only quotes a lower-level timeout", () => {
    const pull =
      "任务执行失败: image pull failed: Docker 1.13.1 cannot read OCI image indexes used by most current images; Use an older tag or upgrade Docker (18.06+). Detail: Get https://registry-1.docker.io/v2/: net/http: request canceled (Client.Timeout exceeded while awaiting headers)";
    expect(toAppError(new Error(pull)).code).toBe("UNKNOWN_ERROR");
    const shown = errorMessage(new Error(pull), (key) => key);
    expect(shown).toContain("Docker 1.13.1 cannot read OCI image indexes");
  });
});
