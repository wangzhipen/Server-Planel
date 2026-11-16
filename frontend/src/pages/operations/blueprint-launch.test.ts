import { beforeEach, describe, expect, it, vi } from "vitest";
import { createTranslator } from "@/i18n";
import "@/i18n/pages/blueprints";
const { call, api } = vi.hoisted(() => ({ call: vi.fn(), api: { fail: "" } }));
vi.mock("@/api/v8", () => ({ v8Api: { call: (...args: unknown[]) => (api.fail ? Promise.reject({ message: api.fail }) : call(...args)) } }));
import { blueprintApi, sheetMarkdown, type BlueprintRun } from "@/pages/operations/blueprint-launch";

describe("blueprints (design B)", () => {
  beforeEach(() => { call.mockReset(); api.fail = ""; });

  it("runs only with the confirmation and undoes only with one", async () => {
    call.mockResolvedValue({ success: true, run: { id: "bp_1" } });
    await blueprintApi.run("wordpress", "h 1", { domain: "blog.example.com" });
    expect(call).toHaveBeenCalledWith("POST", "/api/v8/blueprints/wordpress/run", { hostId: "h 1", values: { domain: "blog.example.com" }, confirm: true });
    await blueprintApi.undo("bp_1");
    expect(call).toHaveBeenLastCalledWith("POST", "/api/v8/blueprints/runs/bp_1/undo", { confirm: true });
    await blueprintApi.plan("project app", "h1", {});
    expect(call).toHaveBeenLastCalledWith("POST", "/api/v8/blueprints/project%20app/plan", { hostId: "h1", values: {} });
  });

  it("passes a blocked run's reason on", async () => {
    api.fail = "同名站点已存在：blog.example.com";
    const failure = await blueprintApi.run("wordpress", "h1", {}).then(() => null, (error: { message: string }) => error.message);
    expect(failure).toBe("同名站点已存在：blog.example.com");
  });

  it("exports the delivery sheet in one language, links only for web addresses", () => {
    const run = { id: "bp_1", blueprint: "wordpress", name: { zh: "WordPress", en: "WordPress" }, hostId: "h1", status: "succeeded", values: { domain: "blog.example.com" }, steps: [],
      sheet: [{ label: { zh: "访问地址", en: "Address" }, value: "https://blog.example.com/", link: "https://blog.example.com/" }, { label: { zh: "口令在哪里", en: "Where the password is" }, value: "凭据库 Credentials", link: "/settings?tab=credentials&credential=k1" }] } as BlueprintRun;
    const en = sheetMarkdown(run, (text) => text?.en || "");
    expect(en).toBe("# WordPress · blog.example.com\n\n- **Address**: [https://blog.example.com/](https://blog.example.com/)\n- **Where the password is**: 凭据库 Credentials\n");
    expect(sheetMarkdown(run, (text) => text?.zh || "")).toContain("- **访问地址**:");
  });

  it("names every step and run state in both languages", () => {
    for (const language of ["zh-CN", "en-US"] as const) {
      const t = createTranslator(language);
      for (const state of ["pending", "running", "done", "skipped", "failed", "later", "undone", "undo_failed", "kept"]) expect(t(`blueprints.step_${state}`)).not.toBe(`blueprints.step_${state}`);
      for (const state of ["running", "succeeded", "failed", "undoing", "undone", "needs_decision"]) expect(t(`blueprints.status_${state}`)).not.toBe(`blueprints.status_${state}`);
    }
  });
});
