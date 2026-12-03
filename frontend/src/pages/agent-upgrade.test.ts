import { describe, expect, it } from "vitest";
import { agentChanges, defaultRollout, rolloutRequest } from "./agent-upgrade";

const changelog = [
  { release: 349, date: "", items: [{ area: "agent", zh: "新", en: "new" }, { area: "panel", zh: "面板", en: "panel" }] },
  { release: 348, date: "", items: [{ area: "agent", zh: "中", en: "middle" }] },
  { release: 340, date: "", items: [{ area: "agent", zh: "旧", en: "old" }] },
];

describe("agent changes", () => {
  it("lists the Agent's own changes after the oldest host, newest first", () => {
    expect(agentChanges(changelog, ["v1.1.0-aaa-r345", "v1.1.0-bbb-r347"], "v1.1.0-ccc-r349").map((item) => item.en)).toEqual(["new", "middle"]);
  });
  it("is empty when nothing is behind or versions are unreadable", () => {
    expect(agentChanges(changelog, ["v1.1.0-ccc-r349"], "v1.1.0-ccc-r349")).toEqual([]);
    expect(agentChanges(changelog, ["dev"], "v1.1.0-ccc-r349")).toEqual([]);
  });
});

describe("staged upgrade request", () => {
  it("sends one host without a plan", () => {
    expect(rolloutRequest(["a"], defaultRollout(["a"]))).toEqual({ hostIds: ["a"] });
  });
  it("moves the canary to the front and sends the plan", () => {
    const request = rolloutRequest(["a", "b", "c"], { canary: "c", batchSize: 2, soakSeconds: 60 });
    expect(request.hostIds).toEqual(["c", "a", "b"]);
    expect(JSON.parse(request.param || "")).toEqual({ canary: 1, batchSize: 2, soakSeconds: 60 });
  });
  it("keeps the order and sends no canary when none is chosen", () => {
    const request = rolloutRequest(["a", "b"], { canary: "", batchSize: 1, soakSeconds: 0 });
    expect(request.hostIds).toEqual(["a", "b"]);
    expect(JSON.parse(request.param || "")).toEqual({ canary: 0, batchSize: 1, soakSeconds: 0 });
  });
  it("defaults to the first host as canary, batches of 3, 2 minutes", () => {
    expect(defaultRollout(["x", "y"])).toEqual({ canary: "x", batchSize: 3, soakSeconds: 120 });
  });
});
