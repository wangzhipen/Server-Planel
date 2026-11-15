import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { createTranslator } from "@/i18n";
import { composeOutcome, composeRows } from "@/pages/compose-result";

// The workbench showed raw dumps: a validate that read as "installed: false",
// escaped docker ps JSON, a log button with no logs and a restart card left
// "running"; a project could not be deleted and down asked nothing (found in
// acceptance, r390).
describe("Compose results in words", () => {
  const t = createTranslator("zh-CN");
  it("says whether the file is valid, and why not", () => {
    expect(composeOutcome("project_validate", { docker: { success: true, status: { installed: false } } }, t)).toEqual({ tone: "ok", text: "Compose 文件有效（docker compose config 通过）" });
    expect(composeOutcome("compose_validate", { docker: { success: false, error: "services.web.image must be a string" } }, t)).toMatchObject({ tone: "error", text: expect.stringContaining("services.web.image") });
  });
  it("lists services with state and ports", () => {
    const output = `{"Service":"web","Name":"sp-1-web-1","State":"running","Status":"Up 2 minutes","Publishers":[{"URL":"0.0.0.0","TargetPort":80,"PublishedPort":8080,"Protocol":"tcp"},{"URL":"::","TargetPort":80,"PublishedPort":8080,"Protocol":"tcp"}]}\n{"Service":"db","State":"exited","Status":"Exited (0)","Publishers":[]}`;
    expect(composeRows(output)).toEqual([{ service: "web", state: "Up 2 minutes", ports: "8080→80/tcp" }, { service: "db", state: "Exited (0)", ports: "" }]);
    expect(composeOutcome("project_ps", { docker: { success: true, output: "" } }, t).text).toContain("还没有容器");
  });
  it("says when there are no logs yet", () => {
    expect(composeOutcome("project_logs", { docker: { success: true, output: "" } }, t)).toEqual({ tone: "ok", text: "还没有日志输出" });
    expect(composeOutcome("project_logs", { docker: { success: true, output: "web-1 | started\n" } }, t).lines).toEqual(["web-1 | started"]);
  });
  it("follows a task to its end", () => {
    expect(composeOutcome("project_restart", { id: "t1", status: "running" }, t).tone).toBe("pending");
    expect(composeOutcome("project_restart", { id: "t1", status: "success", message: "任务执行中" }, t)).toEqual({ tone: "ok", text: "已完成" });
    expect(composeOutcome("project_up", { id: "t1", status: "failed", errorMessage: "pull failed" }, t)).toMatchObject({ tone: "error", text: "失败：pull failed" });
  });
  it("asks before down and offers delete", () => {
    const page = readFileSync("src/pages/compose-page.tsx", "utf8");
    expect(page).toMatch(/confirmAction\(t\("composeResult\.downConfirm"[\s\S]*?run\("compose_down", true\)/);
    expect(page).toMatch(/confirmAction\(t\("composeResult\.deleteConfirm"[\s\S]*?run\("project_delete", true\)/);
    expect(page).not.toContain("<ToolResultRenderer value={output} />");
  });
});
