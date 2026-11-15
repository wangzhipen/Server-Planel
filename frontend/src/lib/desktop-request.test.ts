import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";

let deliver: (event: Record<string, unknown>) => void = () => undefined;
const sent: Array<Record<string, unknown>> = [];
vi.mock("@/desktop/native", () => ({ onNativeEvent: (listener: typeof deliver) => { deliver = listener; return () => undefined; } }));
vi.mock("@/lib/desktop", () => ({ desktopPost: (message: Record<string, unknown>) => { sent.push(message); } }));

// A request the native side never answered left the page waiting for ever:
// a window that never opened (B4), a download that vanished (B10).
describe("requests to the client", () => {
  it("report no answer after the timeout and stay quiet once acknowledged", async () => {
    const { desktopRequest, NATIVE_ACK_TIMEOUT } = await import("@/lib/desktop-request");
    vi.useFakeTimers();
    try {
      const lost = vi.fn();
      desktopRequest({ t: "mstsc", address: "127.0.0.1:3390" }, lost, true);
      vi.advanceTimersByTime(NATIVE_ACK_TIMEOUT - 1);
      expect(lost).not.toHaveBeenCalled();
      vi.advanceTimersByTime(1);
      expect(lost).toHaveBeenCalledTimes(1);

      const answered = vi.fn();
      desktopRequest({ t: "forwardSave" }, answered, true);
      deliver({ t: "ack", req: sent[sent.length - 1].req });
      vi.advanceTimersByTime(NATIVE_ACK_TIMEOUT * 2);
      expect(answered).not.toHaveBeenCalled();

      // A client too old to acknowledge is not timed, and gets no req.
      const old = vi.fn();
      desktopRequest({ t: "checkUpdate" }, old, false);
      vi.advanceTimersByTime(NATIVE_ACK_TIMEOUT * 2);
      expect(old).not.toHaveBeenCalled();
      expect(sent[sent.length - 1]).toEqual({ t: "checkUpdate" });
    } finally {
      vi.useRealTimers();
    }
  });

  it("is used for remote desktop, forwards, diagnostics, updates and local folders", () => {
    const forwards = readFileSync("src/desktop/forwards-dialog.tsx", "utf8");
    expect(forwards).not.toMatch(/desktopPost\(\{ t: "(mstsc|forwardSave)"/);
    const settings = readFileSync("src/desktop/client-dialogs.tsx", "utf8");
    expect(settings).not.toMatch(/desktopPost\(\{ t: "(exportDiagnostics|checkUpdate)"/);
    expect(readFileSync("src/pages/local-pane.tsx", "utf8")).not.toMatch(/desktopPost\(\{ t: "localRootAdd"/);
  });
});
