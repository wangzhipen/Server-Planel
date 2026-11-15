import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// A service made with 新建守护服务 had no way to be deleted (found in
// acceptance, r390). The button is offered only for self-made unit files and
// asks first.
describe("service unit delete", () => {
  const source = readFileSync(join(__dirname, "services-unit.tsx"), "utf8");
  it("is offered only for a unit file under /etc/systemd/system", () => {
    expect(source).toContain("{unit.override && unit.exists && <Button variant=\"destructive\"");
  });
  it("confirms before deleting and reports a refusal", () => {
    const body = source.slice(source.indexOf("async function deleteUnit()"), source.indexOf("async function saveFile()"));
    expect(body.indexOf("await confirm(")).toBeGreaterThan(-1);
    expect(body.indexOf("await confirm(")).toBeLessThan(body.indexOf("\"DELETE\""));
    expect(body).toContain("if (!ok) return;");
    expect(body).toContain("toast(t(\"serviceDelete.failed\"), errorMessage(reason, t))");
  });
});
