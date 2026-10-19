import { beforeAll, describe, expect, it } from "vitest";
import { actionLabel, statusLabel } from "./status";
import { createTranslator, loadLanguage } from "./index";

beforeAll(() => loadLanguage("en-US"));

describe("localized service labels", () => {
  it("maps every V8 service action without leaking raw tokens", () => {
    const t = createTranslator("zh-CN");
    for (const action of ["start", "stop", "restart", "reload", "enable", "disable"]) {
      expect(actionLabel(action, t)).not.toBe(action);
    }
  });

  it("maps transitional service states", () => {
    const t = createTranslator("en-US");
    expect(statusLabel("inactive", t)).toBe("Inactive");
    expect(statusLabel("activating", t)).toBe("Activating");
    expect(statusLabel("deactivating", t)).toBe("Deactivating");
    expect(statusLabel("not-a-state", t)).toBe("Unknown");
  });
});
