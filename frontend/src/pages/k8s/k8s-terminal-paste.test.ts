import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

// Ctrl+V in a pod's terminal sent ^V instead of pasting, and right-click did
// nothing (found in acceptance, r390).
describe("pod terminal paste", () => {
  const source = readFileSync("src/pages/k8s/k8s-terminal.tsx", "utf8");
  it("lets the browser paste on Ctrl+V instead of sending ^V", () => {
    expect(source).toContain("attachCustomKeyEventHandler");
    expect(source).toMatch(/modifier && key === "v"\) return false/);
  });
  it("pastes or copies on right-click and stops listening when closed", () => {
    expect(source).toContain('addEventListener("contextmenu", contextMenu)');
    expect(source).toContain('removeEventListener("contextmenu", contextMenu)');
    expect(source).toMatch(/readClipboard\(\)\.then\(\(text\) => \{ if \(text\) send\(text\)/);
  });
});
