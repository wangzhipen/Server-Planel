import { describe, expect, it } from "vitest";
import { autoConnectGate, emptyListState } from "./shared";

describe("file session auto-connect", () => {
  it("connects once per ready host", () => {
    const gate = autoConnectGate();
    expect(gate.shouldConnect(false, "web02")).toBe(false);
    expect(gate.shouldConnect(true, "")).toBe(false);
    expect(gate.shouldConnect(true, "web02")).toBe(true);
    expect(gate.shouldConnect(true, "web02")).toBe(false);
    expect(gate.shouldConnect(true, "web03")).toBe(true);
  });
  it("connects again after an unmount closed the session", () => {
    // The page stayed "not connected" after a remount because the gate
    // still remembered the host whose session the unmount had closed.
    const gate = autoConnectGate();
    expect(gate.shouldConnect(true, "web02")).toBe(true);
    gate.reset();
    expect(gate.shouldConnect(true, "web02")).toBe(true);
  });
});

describe("empty file list", () => {
  const base = { search: false, path: "", socket: false, connecting: false };
  it("says why there is nothing to show instead of a bare 'Connect'", () => {
    expect(emptyListState(base)).toBe("notConnected");
    expect(emptyListState({ ...base, connecting: true })).toBe("connecting");
    expect(emptyListState({ ...base, socket: true })).toBe("loading");
    expect(emptyListState({ ...base, socket: true, path: "/srv" })).toBe("emptyDirectory");
    expect(emptyListState({ ...base, socket: true, path: "/srv", search: true })).toBe("noMatch");
  });
});
