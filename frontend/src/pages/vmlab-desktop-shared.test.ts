import { describe, expect, it } from "vitest";
import { labErrorText } from "./vmlab-desktop-shared";

const zh = (zhText: string) => zhText;
const en = (_zh: string, enText: string) => enText;

describe("labErrorText", () => {
  it("names the machine in disk and security-software errors (V-06)", () => {
    expect(labErrorText("web-1: the disk was damaged when it last stopped", zh)).toMatch(/^web-1 在上次没有正常关机时损坏了/);
    expect(labErrorText("web-1: the disk check did not complete", zh)).toMatch(/^web-1 的硬盘检查没有完成/);
    expect(labErrorText("security software blocked or removed qemu-system-x86_64.exe", zh)).toMatch(/^qemu-system-x86_64\.exe 被杀毒软件/);
  });

  it("explains first-boot failures read from the machine's log (V-04)", () => {
    const error = "insp-rocky is running but not ready: the panel refused the Agent's registration (the token expired or was already used); use Join the panel to try again | registration failed: 401";
    expect(labErrorText(error, zh)).toBe("面板拒绝了 Agent 注册（令牌过期或已被用过）：点「重新接入面板」再试。");
    expect(labErrorText(error, en)).toBe(error);
    expect(labErrorText("the machine could not reach the package mirror; check this computer's network or proxy | E: Unable to locate package curl", zh)).toMatch(/^虚拟机连不上软件源/);
  });
});
