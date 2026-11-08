import { describe, expect, it } from "vitest";
import { envPayload, rowsFromVars, runTone, webhookUrl, when } from "./git-deploy";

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
});
