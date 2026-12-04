import { describe, expect, it } from "vitest";
import { distName, distTargets } from "./file-dist";

describe("file distribution", () => {
  it("offers enabled Linux Agent hosts other than the source", () => {
    const hosts = [
      { id: "a", connectionMode: "agent", os: "ubuntu" },
      { id: "b", connectionMode: "agent", os: "Ubuntu 24.04" },
      { id: "c", connectionMode: "ssh", os: "debian" },
      { id: "d", connectionMode: "Agent", os: "Windows Server" },
      { id: "e", connectionMode: "agent", os: "rocky", enabled: false },
    ];
    expect(distTargets(hosts, "a").map((host) => host.id)).toEqual(["b"]);
  });
  it("names a job after the last part of its path", () => {
    expect(distName("/srv/www/conf/")).toBe("conf");
    expect(distName("/etc/nginx/nginx.conf")).toBe("nginx.conf");
    expect(distName("/")).toBe("/");
  });
});
