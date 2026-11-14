import { describe, expect, it } from "vitest";
import { defaultHost } from "./host-availability";

describe("default host of a page", () => {
  it("opens on the first online host instead of an offline one listed first", () => {
    const hosts = [{ id: "web01", status: "offline" }, { id: "web02", status: "online" }, { id: "web03", status: "online" }];
    expect(defaultHost(hosts)?.id).toBe("web02");
  });
  it("falls back to the first host when none is online, and to nothing for no hosts", () => {
    expect(defaultHost([{ id: "web01", status: "offline" }, { id: "web03" }])?.id).toBe("web01");
    expect(defaultHost([])).toBeUndefined();
    expect(defaultHost(undefined)).toBeUndefined();
  });
  it("reads online state from the monitoring overview by host id", () => {
    const hosts = [{ id: "web01" }, { id: "web02" }];
    expect(defaultHost(hosts, { web01: "stale", web02: "online" })?.id).toBe("web02");
  });
  it("skips a disabled host even if its status still reads online", () => {
    expect(defaultHost([{ id: "a", status: "online", enabled: false }, { id: "b", status: "online" }])?.id).toBe("b");
  });
});

describe("pages choose their default host through useDefaultHost", () => {
  it("has no page that selects the first listed host directly", async () => {
    const { readdirSync, readFileSync, statSync } = await import("node:fs");
    const { join } = await import("node:path");
    const offenders: string[] = [];
    const walk = (dir: string) => {
      for (const name of readdirSync(dir)) {
        const path = join(dir, name);
        if (statSync(path).isDirectory()) walk(path);
        else if (/\.tsx?$/.test(name) && !name.includes(".test.") && /setSelectedHostId\(hosts\.data!?\.hosts\[0\]/.test(readFileSync(path, "utf8"))) offenders.push(path);
      }
    };
    walk(join(__dirname, ".."));
    expect(offenders).toEqual([]);
  });
});
