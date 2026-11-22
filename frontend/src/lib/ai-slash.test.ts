import { describe, expect, it } from "vitest";
import { BUILTIN_SLASH, expandCommand, parseExtensions, parseSlash, slashEntries, type BuiltinSlash } from "@/lib/ai-slash";

const titles = Object.fromEntries(BUILTIN_SLASH.map((name) => [name, `title of ${name}`])) as Record<BuiltinSlash, string>;
const commands = [
  { name: "ship", description: "release to production", argumentHint: "<version>", body: "Release $ARGUMENTS", source: "workspace" as const },
  { name: "plan", description: "shadows a built-in", body: "x", source: "user" as const },
];

describe("ai-slash", () => {
  it("lists the built-ins first, then file commands", () => {
    const all = slashEntries("", titles, commands);
    expect(all.slice(0, BUILTIN_SLASH.length).map((entry) => entry.id)).toEqual(BUILTIN_SLASH.map((name) => "builtin:" + name));
    expect(all.map((entry) => entry.id)).toContain("command:ship");
    expect(all.map((entry) => entry.id)).not.toContain("command:plan");
    expect(all.find((entry) => entry.id === "command:ship")).toMatchObject({ title: "/ship <version>", body: "release to production" });
    expect(all.find((entry) => entry.id === "builtin:review")).toMatchObject({ title: "/review", body: "title of review" });
  });

  it("filters by name, and by description once two letters are typed", () => {
    expect(slashEntries("co", titles, commands).map((entry) => entry.id)).toEqual(["builtin:compact", "builtin:cost"]);
    expect(slashEntries("product", titles, commands).map((entry) => entry.id)).toEqual(["command:ship"]);
    expect(slashEntries(null, titles, commands)).toEqual([]);
  });

  it("reads a typed command", () => {
    expect(parseSlash("/ship 1.2.0 now")).toEqual({ name: "ship", args: "1.2.0 now" });
    expect(parseSlash("  /Plan ")).toEqual({ name: "plan", args: "" });
    expect(parseSlash("/path/to/file")).toBeNull();
    expect(parseSlash("not /a command")).toBeNull();
  });

  it("fills a command's text", () => {
    expect(expandCommand("Release $ARGUMENTS today", "1.2")).toBe("Release 1.2 today");
    expect(expandCommand("Move $1 to $2", "a.txt b/")).toBe("Move a.txt to b/");
    expect(expandCommand("Summarise the logs", "nginx only")).toBe("Summarise the logs\n\nnginx only");
    expect(expandCommand("Summarise the logs", "")).toBe("Summarise the logs");
  });

  it("parses the extensions answer defensively", () => {
    const parsed = parseExtensions({
      skills: [{ name: "deploy", description: "d", source: "workspace", files: ["a.sh", 3] }, { name: "Bad Name" }],
      commands: [{ name: "ship", body: "x", source: "workspace" }, { name: "empty", body: "" }],
      mcp: [{ key: "ws:w1:docs", name: "docs", transport: "http", url: "https://x", runsOn: "panel", fingerprint: "f", envNames: [], headerNames: ["X-Key"], approved: true }, { name: "no key" }],
    });
    expect(parsed.skills).toHaveLength(1);
    expect(parsed.skills[0].files).toEqual(["a.sh"]);
    expect(parsed.commands.map((item) => item.name)).toEqual(["ship"]);
    expect(parsed.mcp).toHaveLength(1);
    expect(parsed.mcp[0]).toMatchObject({ transport: "http", runsOn: "panel", approved: true, headerNames: ["X-Key"] });
    expect(parseExtensions(null)).toEqual({ skills: [], commands: [], mcp: [] });
  });
});
