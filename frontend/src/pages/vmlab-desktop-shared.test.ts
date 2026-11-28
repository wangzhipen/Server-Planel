import { describe, expect, it } from "vitest";
import { labErrorText, labJobText } from "./vmlab-desktop-shared";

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

describe("hardware acceleration and download messages (2026-11-28)", () => {
  it("explains DISM failures by their code", () => {
    expect(labErrorText("DISM could not turn it on: Windows has an update or restart pending (error 0x800F0922)", zh)).toMatch(/^Windows 没能开启这个功能：有更新或重启在等待/);
    expect(labErrorText("DISM could not turn it on: try Turn Windows features on or off (error 0x8000FFFF)", zh)).toMatch(/错误 0x8000FFFF/);
  });

  it("keeps the whole hint of a failed image download", () => {
    const error = "could not download ubuntu-24.04-minimal-cloudimg-amd64.img from any source (mirror.nju.edu.cn: HTTP 404; cloud-images.ubuntu.com: the download stopped: EOF)";
    const text = labErrorText(error, zh);
    expect(text).toMatch(/^镜像 ubuntu-24\.04-minimal-cloudimg-amd64\.img 从所有下载源都没能下载成功/);
    expect(text).toContain("「下载」文件夹");
    expect(text).toContain("mirror.nju.edu.cn: HTTP 404");
    expect(labErrorText(error, en)).toBe(error);
  });

  it("shows job progress in Chinese", () => {
    expect(labJobText("Downloading Ubuntu Minimal from mirror.nju.edu.cn (direct) (12 / 260 MB)", zh)).toBe("正在下载 Ubuntu Minimal：mirror.nju.edu.cn（绕过代理直连），12 / 260 MB");
    expect(labJobText("Turning on the Windows Hypervisor Platform (1m20s; it usually takes 1 to 5 minutes)", zh)).toBe("正在开启 Windows 虚拟机监控程序平台（已用 1m20s，通常需要 1–5 分钟）");
    expect(labJobText("Something new", zh)).toBe("Something new");
  });
});
