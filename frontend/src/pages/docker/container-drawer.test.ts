import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { createTranslator } from "@/i18n";
import { containerStateText } from "@/pages/docker/shared";

// The drawer showed docker's frozen English ("Up Less than a second" half a
// minute later), its buttons moved when the state changed, and the shell
// replaced the Docker tab (found in acceptance, r390).
describe("container drawer", () => {
  const t = createTranslator("zh-CN");
  it("states the container's state in words without the frozen time", () => {
    expect(containerStateText("Up Less than a second", t)).toBe("运行中");
    expect(containerStateText("Up 3 minutes (healthy)", t)).toBe("运行中 · 健康");
    expect(containerStateText("Exited (137) Less than a second ago", t)).toBe("已停止（退出码 137）");
    expect(containerStateText("Up 2 hours (Paused)", t)).toBe("已暂停");
    expect(containerStateText("Created", t)).toBe("已创建，未启动");
    expect(containerStateText("something else", t)).toBe("something else");
  });
  it("keeps the buttons in place and opens the shell in its own tab", () => {
    const drawer = readFileSync("src/pages/docker/container-table.tsx", "utf8");
    expect(drawer).not.toContain("{isUp(open) && activeHostId && <Button");
    expect(drawer).toContain("{activeHostId && <Button size=\"sm\" variant=\"outline\" disabled={!isUp(open)}");
    expect(drawer).toContain("containerName: nameOf(container)");
    expect(readFileSync("src/lib/terminal-run.ts", "utf8")).toContain('openAppPath(appPath("/terminal"), { newTab: true })');
    expect(readFileSync("src/app/shell/app.tsx", "utf8")).toContain("if (detail.newTab) pendingNewTab.current = true;");
  });
});
