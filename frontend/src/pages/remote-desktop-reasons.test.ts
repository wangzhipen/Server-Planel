import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { createTranslator } from "@/i18n";
import { desktopReason, rdpMissingReason } from "@/pages/remote-desktop-reasons";

// The page showed the Agent's English in Chinese, told a Linux host about
// Windows Home, and named the host only after connecting (found in
// acceptance, r390).
describe("remote desktop reasons", () => {
  const t = createTranslator("zh-CN");
  it("puts the Agent's reasons into words and keeps unknown ones", () => {
    expect(desktopReason("Linux GUI session is unavailable", t)).toContain("图形会话");
    expect(desktopReason("No localhost VNC service returned an RFB greeting.", t)).toBe("主机本地没有可用的 VNC 服务");
    expect(desktopReason("something new", t)).toBe("something new");
    expect(desktopReason(undefined, t)).toBe("");
  });
  it("explains missing RDP for the host's own system", () => {
    expect(rdpMissingReason("Ubuntu 22.04", t)).toContain("xrdp");
    expect(rdpMissingReason("Ubuntu 22.04", t)).not.toContain("Windows");
    expect(rdpMissingReason("Windows 10 Home", t)).toContain("Windows 家庭版");
    expect(rdpMissingReason("", t)).toBe("主机没有开启 3389 远程桌面");
  });
  it("shows and lets you change the host before connecting", () => {
    const page = readFileSync("src/pages/remote-desktop-page.tsx", "utf8");
    expect(page).toContain("<HostPicker hostId={hostId}");
    expect(page).not.toContain("Windows 家庭版不带 RDP 服务）\", \"the host serves no RDP");
  });
});
