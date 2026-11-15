import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";

vi.mock("@/api/v8", () => ({ v8Api: {} }));
const { guideStage } = await import("@/pages/linux-desktop-guide");

// A Linux Agent host without a graphical session only got the reason; the
// page now walks through installing Xfce + xrdp (r391 optimisation 12).
describe("Linux desktop guide", () => {
  const base = { session: "none", xrdp: false, fullDesktop: false, installAvailable: true };
  it("follows the install from start to the Agent reconnecting", () => {
    expect(guideStage(undefined)).toBe("install");
    expect(guideStage({ ...base, install: "" })).toBe("install");
    expect(guideStage({ ...base, install: "running" })).toBe("installing");
    expect(guideStage({ ...base, install: "failed" })).toBe("failed");
    // An old "done" with the desktop gone again offers the install once more.
    expect(guideStage({ ...base, install: "done" })).toBe("install");
    expect(guideStage({ ...base, install: "done", xrdp: true, fullDesktop: true })).toBe("done");
  });
  it("shows on an Agent host reporting NO_GUI, in place of the accounts card's own offer", () => {
    const page = readFileSync("src/pages/remote-desktop-page.tsx", "utf8");
    expect(page).toContain('const noGui = !direct && Boolean(statusData?.agentOnline) && !statusData?.desktopReady && statusData?.reasonCode === "NO_GUI";');
    expect(page).toContain("{noGui && hostId && <LinuxDesktopGuide hostId={hostId} onReady={() => status.reload()} />}");
    expect(page).toContain("hideInstall={noGui}");
    const guide = readFileSync("src/pages/linux-desktop-guide.tsx", "utf8");
    expect(guide).toContain('usePolling(onReady, stage === "done", 8000);');
  });
});
