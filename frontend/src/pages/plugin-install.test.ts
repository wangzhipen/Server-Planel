import { describe, expect, it } from "vitest";
import { permissionLabel, readOnlyPermission } from "./plugin-install";

const tx = (zh: string, _en: string, values?: Record<string, string>) => zh.replace(/\{(\w+)\}/g, (_, key: string) => values?.[key] ?? "");

describe("plugin permissions", () => {
  it("tells reading from changing", () => {
    expect(readOnlyPermission("host.read")).toBe(true);
    expect(readOnlyPermission("host.metrics")).toBe(true);
    expect(readOnlyPermission("host.deploy")).toBe(false);
    expect(readOnlyPermission("docker.write")).toBe(false);
  });

  it("puts permissions into words", () => {
    expect(permissionLabel("host.read", tx)).toBe("读取主机");
    expect(permissionLabel("host.deploy", tx)).toBe("向主机部署");
    expect(permissionLabel("docker.exec", tx)).toBe("在容器上执行命令");
    expect(permissionLabel("widget.spin", tx)).toBe("widget：spin");
  });
});
