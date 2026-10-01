import { describe, expect, it } from "vitest";
import { backupArtifactIDFromPath } from "./backup-artifact-route";

describe("backup artifact navigation", () => {
  it("keeps artifact identity in restore deep links and survives encoded IDs", () => {
    expect(backupArtifactIDFromPath("/app/backups/restore?artifactId=artifact-1")).toBe("artifact-1");
    expect(backupArtifactIDFromPath("/app/backups/artifacts/artifact%2F1")).toBe("artifact/1");
  });
  it("does not infer an artifact ID from unrelated routes", () => {
    expect(backupArtifactIDFromPath("/app/backups/restore")).toBe("");
  });
});
