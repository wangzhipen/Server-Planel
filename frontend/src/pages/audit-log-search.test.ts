import { describe, expect, it } from "vitest";
import { validSource } from "@/pages/audit-log-search";

describe("validSource", () => {
  it("matches the panel's source check", () => {
    const win = String.fromCharCode(92);
    expect(validSource("service", "nginx.service", "linux")).toBe(true);
    expect(validSource("pod", "kube-system", "linux")).toBe(true);
    expect(validSource("pod", "Bad_NS", "linux")).toBe(false);
    expect(validSource("pod", "default", "windows")).toBe(false);
    expect(validSource("service", "nginx; rm -rf /", "linux")).toBe(false);
    expect(validSource("service", "w3svc", "windows")).toBe(false);
    expect(validSource("file", "/var/log/app/app.log", "linux")).toBe(true);
    expect(validSource("access", "/www/wwwlogs/site.log", "linux")).toBe(true);
    expect(validSource("file", "/etc/shadow.log", "linux")).toBe(false);
    expect(validSource("file", "/var/log/../../etc/passwd.log", "linux")).toBe(false);
    expect(validSource("file", "/home/u/.ssh/id_rsa", "linux")).toBe(false);
    expect(validSource("file", ["C:", "inetpub", "logs", "LogFiles", "W3SVC1", "u_ex261118.log"].join(win), "windows")).toBe(true);
    expect(validSource("file", ["C:", "inetpub", "..", "Windows", "x.log"].join(win), "windows")).toBe(false);
    expect(validSource("docker", "web-1", "linux")).toBe(true);
    expect(validSource("docker", "-web", "linux")).toBe(false);
  });
});
