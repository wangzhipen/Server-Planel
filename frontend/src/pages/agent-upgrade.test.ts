import { describe, expect, it } from "vitest";
import { agentChanges } from "./agent-upgrade";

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
