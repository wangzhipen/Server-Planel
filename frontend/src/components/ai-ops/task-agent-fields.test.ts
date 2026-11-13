import { describe, expect, it, vi } from "vitest";
import { allowedAutonomies, taskTriggers, withTrigger } from "./task-agent-fields";

vi.mock("@/i18n", () => ({ definePageMessages: () => undefined, useI18n: () => ({ t: (key: string) => key }) }));

describe("agent task settings", () => {
  it("never lets a webhook task run changes by itself", () => {
    expect(allowedAutonomies("webhook")).not.toContain("auto");
    for (const trigger of taskTriggers.filter((item) => item !== "webhook")) expect(allowedAutonomies(trigger)).toContain("auto");
    expect(withTrigger({ autonomy: "auto" as const }, "webhook").autonomy).toBe("confirm");
    expect(withTrigger({ autonomy: "readonly" as const }, "webhook").autonomy).toBe("readonly");
    expect(withTrigger({ autonomy: "auto" as const }, "alert").autonomy).toBe("auto");
    expect(withTrigger({}, "manual")).toEqual({ trigger: "manual", autonomy: "readonly" });
  });
});
