import { describe, expect, it } from "vitest";
import { auditActionLabel } from "./audit-format";

describe("auditActionLabel", () => {
  it("labels known codes", () => {
    expect(auditActionLabel("file.agent.list")).toBe("文件 · 浏览目录");
    expect(auditActionLabel("host_operation.cron.run")).toBe("定时任务 · 立即执行");
    expect(auditActionLabel("terminal.agent.shell.session.open")).toBe("终端 · 打开终端");
    expect(auditActionLabel("security.batch.webshell")).toBe("安全 · Webshell 扫描");
    expect(auditActionLabel("auth.login")).toBe("账号 · 登录");
    expect(auditActionLabel("api.v8.request")).toBe("接口请求");
  });
  it("keeps unknown codes", () => {
    expect(auditActionLabel("weird.thing")).toBe("weird.thing");
  });
});

describe("isSensitiveAction", () => {
  it("matches the server's sensitive action patterns", async () => {
    const { isSensitiveAction } = await import("@/pages/audit-format");
    for (const action of ["host_operation.files.delete", "user.create", "account.api_token.create", "settings.https.update", "security.guard.close", "backup.restore", "ai.host_exec", "Security.Policy.Save"]) expect(isSensitiveAction(action)).toBe(true);
    for (const action of ["service.restart", "auth.login", "file.agent.list", "username.view", "settingsXupdate"]) expect(isSensitiveAction(action)).toBe(false);
  });
});
