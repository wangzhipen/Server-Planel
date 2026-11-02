import { describe, expect, it } from "vitest";
import { applyDownloadEvent, downloadPercent, type ClientDownload } from "@/lib/client-downloads";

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
