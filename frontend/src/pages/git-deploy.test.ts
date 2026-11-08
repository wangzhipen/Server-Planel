import { describe, expect, it } from "vitest";
import { envPayload, releaseBefore, rowsFromVars, runTone, webhookUrl, when, type DeployRun } from "./git-deploy";

describe("git deploy helpers", () => {
  it("keeps masked secrets the user did not touch", () => {
    const rows = rowsFromVars([{ key: "PORT", value: "8080", secret: false }, { key: "DB_PASSWORD", value: "••••••", secret: true }]);
    expect(rows[1]).toMatchObject({ keep: true });
    rows.push({ key: "  ", value: "x", secret: false, keep: false });
    rows.push({ key: " MODE ", value: "prod", secret: false, keep: false });
    expect(envPayload(rows)).toEqual([
      { key: "PORT", value: "8080", keep: false },
      { key: "DB_PASSWORD", value: "", keep: true },
      { key: "MODE", value: "prod", keep: false },
    ]);
  });

  it("builds the webhook address and status tones", () => {
    expect(webhookUrl("http://panel:8080/", "/hooks/deploy/abc")).toBe("http://panel:8080/hooks/deploy/abc");
    expect(runTone("success")).toContain("emerald");
    expect(runTone("rolled_back")).toContain("amber");
    expect(runTone("failed")).toContain("destructive");
  });

  it("formats unix seconds", () => {
    expect(when(0)).toBe("—");
    expect(when(1794123484)).not.toBe("—");
  });

  it("links an alert to a deploy that finished up to 10 minutes before it", () => {
    const run = (id: string, hostId: string, finished: number): DeployRun => ({ id, appId: "a", hostId, trigger: "manual", user: "u", status: "success", envVersion: 0, started: finished - 30, finished });
    const fired = Date.parse("2026-11-08T10:00:00Z") / 1000;
    const runs = [run("old", "h1", fired - 900), run("near", "h1", fired - 120), run("nearer", "h1", fired - 60), run("other", "h2", fired - 30), run("after", "h1", fired + 30)];
    expect(releaseBefore({ hostId: "h1", firstAt: "2026-11-08T10:00:00Z", source: "metric" }, runs)?.id).toBe("nearer");
    expect(releaseBefore({ hostId: "h3", firstAt: "2026-11-08T10:00:00Z", source: "metric" }, runs)).toBeUndefined();
    expect(releaseBefore({ hostId: "h1", firstAt: "2026-11-08T10:00:00Z", source: "deploy" }, runs)).toBeUndefined();
    expect(releaseBefore({ firstAt: "2026-11-08T10:00:00Z", source: "metric" }, runs)).toBeUndefined();
  });
});
