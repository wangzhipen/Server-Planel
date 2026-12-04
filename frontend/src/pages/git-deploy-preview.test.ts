import { describe, expect, it } from "vitest";
import { canStartPreview, previewTone, safeLink } from "./git-deploy-preview";
import { appBody, type DeployApp } from "./git-deploy";

describe("git deploy previews", () => {
  it("sends the pre-deploy hook and the preview settings when saving", () => {
    const app: DeployApp = { id: "a", name: "web", hostId: "h1", repo: "https://x/y.git", branch: "main", dir: "/opt/apps/web", build: "", preDeploy: "pg_dump", deploy: "up", healthUrl: "", healthSeconds: 0, keep: 0, envVersion: 0, webhookPath: "", previews: true, previewDeploy: "./start.sh", previewPort: 21000, previewUrl: "http://h:{port}" };
    expect(appBody(app)).toMatchObject({ preDeploy: "pg_dump", previews: true, previewDeploy: "./start.sh", previewStop: "", previewPort: 21000, previewUrl: "http://h:{port}", healthSeconds: 60, keep: 5 });
    expect(appBody({ ...app, previews: undefined, previewPort: undefined })).toMatchObject({ previews: false, previewPort: 20000 });
  });

  it("checks a hand-started preview", () => {
    expect(canStartPreview("12", "feature/x")).toBe(true);
    expect(canStartPreview("", "feature/x")).toBe(false);
    expect(canStartPreview("0", "dev")).toBe(false);
    expect(canStartPreview("3", "a..b")).toBe(false);
    expect(canStartPreview("3", "-x")).toBe(false);
    expect(canStartPreview("3", "has space")).toBe(false);
  });

  it("links only http addresses and colours statuses", () => {
    expect(safeLink("http://h:20000")).toBe("http://h:20000");
    expect(safeLink("javascript:alert(1)")).toBe("");
    expect(safeLink(undefined)).toBe("");
    expect(previewTone("ready")).toContain("emerald");
    expect(previewTone("removing")).toContain("sky");
    expect(previewTone("failed")).toContain("destructive");
  });
});
