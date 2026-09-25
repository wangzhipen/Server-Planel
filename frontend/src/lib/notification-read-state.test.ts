import { describe, expect, it } from "vitest";
import { withNotificationReadState } from "./notification-read-state";

describe("withNotificationReadState", () => {
  it("adds and removes one read ID without changing other notifications", () => {
    const initial = new Set(["task:one", "backup:two"]);

    const unread = withNotificationReadState(initial, "task:one", false);
    expect([...unread]).toEqual(["backup:two"]);
    expect([...initial]).toEqual(["task:one", "backup:two"]);

    const read = withNotificationReadState(unread, "deployment:three", true);
    expect([...read].sort()).toEqual(["backup:two", "deployment:three"]);
  });
});
