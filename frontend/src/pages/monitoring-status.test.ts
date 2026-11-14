import { describe, expect, it } from "vitest";
import type { Translator } from "@/i18n";
import { connectionLabel, readinessLabel } from "./monitoring-status";

const t = ((key: string) => key) as unknown as Translator;

describe("monitoring status labels", () => {
  it("names the states the server sends instead of showing its codes", () => {
    expect(connectionLabel("stale", t)).toBe("monitoringStatus.stale");
    expect(connectionLabel("online", t)).toBe("monitoringStatus.online");
    expect(readinessLabel("READY", t)).toBe("monitoringStatus.ready");
    expect(readinessLabel("DEGRADED", t)).toBe("monitoringStatus.degraded");
  });
  it("falls back to words for empty or unexpected values", () => {
    expect(connectionLabel("", t)).toBe("monitoringStatus.unknown");
    expect(readinessLabel("", t)).toBe("monitoringStatus.unknown");
    expect(readinessLabel("COLLECTING", t)).toBe("monitoringStatus.pending");
  });
});
