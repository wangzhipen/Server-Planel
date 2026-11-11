import { describe, expect, it, vi } from "vitest";

vi.mock("@/lib/app-navigate", () => ({ openAppPath: vi.fn() }));

import { openAppPath } from "@/lib/app-navigate";
import { openPanelLog, takePanelLogQuery } from "@/lib/panel-log-link";

const store = new Map<string, string>();
vi.stubGlobal("sessionStorage", { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v), removeItem: (k: string) => void store.delete(k) });

describe("panel log link", () => {
  it("hands the request ID to the log once", () => {
    openPanelLog("0f8c2d1e-aaaa");
    expect(openAppPath).toHaveBeenCalledWith("/settings/system");
    expect(takePanelLogQuery()).toBe("0f8c2d1e-aaaa");
    expect(takePanelLogQuery()).toBe("");
  });

  it("opens the log unfiltered when storage is blocked", () => {
    vi.stubGlobal("sessionStorage", { getItem: () => { throw new Error("blocked"); }, setItem: () => { throw new Error("blocked"); }, removeItem: () => undefined });
    expect(() => openPanelLog("x")).not.toThrow();
    expect(takePanelLogQuery()).toBe("");
  });
});
