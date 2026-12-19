import { describe, expect, it, vi } from "vitest";
import { emitPanelEvent, onPanelEvent, PANEL_EVENTS } from "@/lib/events";

describe("panel event bus", () => {
  it("dispatches and cleans up typed CustomEvents", () => {
    const target = new EventTarget();
    const originalWindow = globalThis.window;
    vi.stubGlobal("window", target);
    try {
      const seen: Array<unknown> = [];
      const stop = onPanelEvent(PANEL_EVENTS.hostAccessError, (detail) => {
        seen.push(detail);
      });
      emitPanelEvent(PANEL_EVENTS.hostAccessError, { hostId: "h-1", message: "host access denied" });
      stop();
      emitPanelEvent(PANEL_EVENTS.hostAccessError, { hostId: "h-2", message: "ignored after cleanup" });
      expect(seen).toEqual([{ hostId: "h-1", message: "host access denied" }]);
    } finally {
      if (originalWindow === undefined) {
        vi.unstubAllGlobals();
      } else {
        vi.stubGlobal("window", originalWindow);
      }
    }
  });

  it("supports payload-less shell events", () => {
    const target = new EventTarget();
    const originalWindow = globalThis.window;
    vi.stubGlobal("window", target);
    try {
      let count = 0;
      const stop = onPanelEvent(PANEL_EVENTS.commandPalette, () => {
        count += 1;
      });
      emitPanelEvent(PANEL_EVENTS.commandPalette);
      stop();
      emitPanelEvent(PANEL_EVENTS.commandPalette);
      expect(count).toBe(1);
    } finally {
      if (originalWindow === undefined) {
        vi.unstubAllGlobals();
      } else {
        vi.stubGlobal("window", originalWindow);
      }
    }
  });
});
