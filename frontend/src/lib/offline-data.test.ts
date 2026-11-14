import { describe, expect, it, vi } from "vitest";
import { clearOfflineAnswers, noteOfflineAnswer, offlineDataSince, subscribeOfflineAnswers } from "./offline-data";

describe("answers from the client's offline copy", () => {
  it("keeps the oldest time shown and tells listeners", () => {
    const listener = vi.fn();
    const stop = subscribeOfflineAnswers(listener);
    noteOfflineAnswer(new Headers({ "X-Gateway-Cached-At": "2026-11-15T08:00:00Z" }));
    noteOfflineAnswer(new Headers({ "X-Gateway-Cached-At": "2026-11-15T09:00:00Z" }));
    noteOfflineAnswer(new Headers({ "X-Gateway-Cached-At": "2026-11-15T07:00:00Z" }));
    expect(offlineDataSince()).toBe(Date.parse("2026-11-15T07:00:00Z"));
    expect(listener).toHaveBeenCalledTimes(2);
    expect(clearOfflineAnswers()).toBe(true);
    expect(offlineDataSince()).toBeUndefined();
    expect(clearOfflineAnswers()).toBe(false);
    stop();
  });

  it("ignores live answers and unreadable times", () => {
    noteOfflineAnswer(new Headers());
    noteOfflineAnswer(new Headers({ "X-Gateway-Cached-At": "yesterday-ish" }));
    expect(offlineDataSince()).toBeUndefined();
  });
});
