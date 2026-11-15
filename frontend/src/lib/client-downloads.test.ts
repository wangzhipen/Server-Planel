import { describe, expect, it, vi } from "vitest";
import { applyDownloadEvent, currentDownloads, downloadPercent, expectSaveAck, SAVE_ACK_TIMEOUT, type ClientDownload } from "@/lib/client-downloads";

// A download the client never answered vanished without a word (found in
// acceptance, r390).
describe("unanswered client downloads", () => {
  it("fail with a reason when the client does not acknowledge them", () => {
    vi.useFakeTimers();
    try {
      expectSaveAck("lost-1", "hi.txt", "h1", "/root/hi.txt", true);
      vi.advanceTimersByTime(SAVE_ACK_TIMEOUT - 1);
      expect(currentDownloads().find((item) => item.id === "lost-1")).toBeUndefined();
      vi.advanceTimersByTime(1);
      expect(currentDownloads().find((item) => item.id === "lost-1")).toMatchObject({ state: "failed", noAnswer: true, host: "h1", path: "/root/hi.txt" });
      // An older client that never acknowledges is not timed.
      expectSaveAck("old-1", "a.txt", "h1", "/a.txt", false);
      vi.advanceTimersByTime(SAVE_ACK_TIMEOUT * 2);
      expect(currentDownloads().find((item) => item.id === "old-1")).toBeUndefined();
    } finally {
      vi.useRealTimers();
    }
  });
});

const item = (patch: Partial<ClientDownload>): ClientDownload => ({ id: "a", name: "f", state: "receiving", bytes: 0, total: 0, ...patch });

describe("client downloads", () => {
  it("adds, updates and drops a dismissed save dialog", () => {
    let list = applyDownloadEvent([], { id: "a", state: "preparing", name: "f", total: -1 });
    expect(list).toHaveLength(1);
    list = applyDownloadEvent(list, { id: "a", state: "receiving", name: "f", bytes: 5, total: 10 });
    expect(list).toEqual([item({ bytes: 5, total: 10 })]);
    expect(applyDownloadEvent(list, { id: "a", state: "dismissed" })).toEqual([]);
  });
  it("shows a percent only once a size is known", () => {
    expect(downloadPercent([item({ total: -1 })])).toBe("…");
    expect(downloadPercent([item({ bytes: 1, total: 4 }), item({ id: "b", bytes: 1, total: 4 })])).toBe("25%");
  });
});
