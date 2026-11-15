import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { footerChannel } from "@/pages/terminal/terminal-shared";

// The footer read "Agent · Agent" and kept 82×24 after the split pane closed
// (found in acceptance, r390).
describe("terminal footer", () => {
  it("names the channel only when it says more than the mode", () => {
    expect(footerChannel("Agent", "Agent")).toBe("Agent");
    expect(footerChannel("SSH", "ssh")).toBe("SSH");
    expect(footerChannel("Agent", "Agent relay")).toBe("Agent · Agent relay");
    expect(footerChannel("SSH")).toBe("SSH");
  });
  it("reports the size on every fit", () => {
    const session = readFileSync("src/pages/terminal/terminal-session.tsx", "utf8");
    const resize = session.slice(session.indexOf("const resize = useCallback"), session.indexOf("const disconnect = useCallback"));
    expect(resize).toContain("onStateRef.current({ ...last, size:");
  });
});
