import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { createTranslator } from "@/i18n";
import { hostDisplayName } from "@/lib/host-name";

// Pages named a host they knew only by id with the raw id, so a deleted host
// showed as "host-33ba1440-8df3-…" (found in acceptance, r390).
describe("host names", () => {
  const t = createTranslator("zh-CN");
  const hosts = [{ id: "host-aaaa1111-2222", name: "web02" }, { id: "host-bbbb", address: "10.0.0.2" }];
  it("names a known host, a deleted one and one while the list loads", () => {
    expect(hostDisplayName("host-aaaa1111-2222", hosts, t)).toBe("web02");
    expect(hostDisplayName("host-bbbb", hosts, t)).toBe("10.0.0.2");
    expect(hostDisplayName("host-33ba1440-8df3-4eef", hosts, t)).toBe("已删除的主机 · 33ba1440");
    expect(hostDisplayName("host-33ba1440-8df3-4eef", undefined, t)).toBe("33ba1440");
    expect(hostDisplayName("", hosts, t)).toBe("");
  });

  it("is used instead of falling back to the raw id when looking a host up", () => {
    const files: string[] = [];
    const walk = (dir: string) => {
      for (const name of readdirSync(dir)) {
        const path = join(dir, name);
        if (statSync(path).isDirectory()) { if (name !== "generated") walk(path); }
        else if (/\.tsx?$/.test(name) && !name.includes(".test.")) files.push(path);
      }
    };
    walk("src");
    // hosts.find((host) => host.id === id)?.name || id, and the same with host?.name || host?.address || id.
    const fallback = /\.find\(\(?host\)? => host\.id === (\w+)\)\?\.name \|\| \1\b|const host = \w+\.find\(\(item\) => item\.id === (\w+)\);\s*return host\?\.name \|\| host\?\.address \|\| \2\b/;
    const offenders = files.filter((path) => fallback.test(readFileSync(path, "utf8")));
    expect(offenders).toEqual([]);
  });
  it("tells two hosts with the same name apart", async () => {
    const { hostChoice } = await import("@/lib/host-name");
    const twins = [{ id: "host-aaaa1111", name: "web", address: "10.0.0.1" }, { id: "host-bbbb2222", name: "web" }, { id: "host-c", name: "db" }];
    expect(hostChoice(twins[0], twins)).toBe("web · 10.0.0.1");
    expect(hostChoice(twins[1], twins)).toBe("web · bbbb2222");
    expect(hostChoice(twins[2], twins)).toBe("db");
  });
});
