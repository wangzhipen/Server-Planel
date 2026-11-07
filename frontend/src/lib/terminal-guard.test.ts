import { describe, expect, it } from "vitest";
import { riskInText, riskOf, submitsLine, szFiles, zmodemStart } from "./terminal-guard";

describe("riskOf", () => {
  it("flags destructive commands after a prompt", () => {
    for (const line of [
      "root@web01:~# rm -rf /",
      "rm -rf /*",
      "sudo rm -fr ~",
      "rm -r -f /etc",
      "rm --recursive -rf --no-preserve-root /",
      "mkfs.ext4 /dev/sdb1",
      "dd if=/dev/zero of=/dev/sda bs=1M",
      "echo x > /dev/sda",
      "reboot",
      "$ sudo shutdown -h now",
      "systemctl reboot",
      "init 0",
      ":(){ :|:& };:",
      "chmod -R 777 /",
      "iptables -F",
      "mysql -e 'DROP DATABASE shop'",
      "PS C:\\> Restart-Computer -Force",
      "uptime; reboot",
    ]) {
      expect(riskOf(line), line).not.toBeNull();
    }
  });
  it("leaves ordinary commands alone", () => {
    for (const line of [
      "rm -rf ./build",
      "rm -rf /tmp/cache",
      "rm /etc/foo.conf",
      "ls -la /",
      "dd if=/dev/sda of=disk.img",
      "cat reboot.log",
      "systemctl status nginx",
      "grep shutdown /var/log/syslog",
      "chmod -R 755 /var/www",
      "iptables -L",
      "echo hello > /dev/null",
      "",
    ]) {
      expect(riskOf(line), line).toBeNull();
    }
  });
  it("checks every line of pasted text", () => {
    expect(riskInText("cd /srv\nrm -rf /\n")?.line).toBe("rm -rf /");
    expect(riskInText("ls\npwd")).toBeNull();
    expect(submitsLine("\r")).toBe(true);
    expect(submitsLine("abc")).toBe(false);
  });
});

describe("zmodem", () => {
  it("recognises rz and sz", () => {
    expect(zmodemStart("rz waiting to receive.**\x18B0100000023be50\r\n")).toBe("upload");
    expect(zmodemStart("**\x18B00000000000000\r\n")).toBe("download");
    expect(zmodemStart("plain output")).toBeNull();
  });
  it("reads file names from an sz line", () => {
    expect(szFiles("root@h:~# sz -be app.log 'my file.txt'")).toEqual(["app.log", "my file.txt"]);
    expect(szFiles("ls")).toEqual([]);
  });
});

describe("resolveRemotePath", () => {
  it("joins relative names to the directory", async () => {
    const { resolveRemotePath } = await import("./terminal-guard");
    expect(resolveRemotePath("/var/log", "app.log")).toBe("/var/log/app.log");
    expect(resolveRemotePath("/var/log", "../tmp/./x")).toBe("/var/tmp/x");
    expect(resolveRemotePath("", "app.log")).toBe("");
    expect(resolveRemotePath("", "/etc/hosts")).toBe("/etc/hosts");
  });
});
