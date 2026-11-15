import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

// When every host was blocked, the reasons were only a 3.5 s toast (found in
// acceptance, r390). They stay on the page until dismissed.
describe("policy apply with no runnable host", () => {
  const source = readFileSync("src/pages/security-policy.tsx", "utf8");
  it("keeps the skipped hosts and their reasons on the page", () => {
    expect(source).toContain("if (!runnable.length) { setSkipped(lines); return; }");
    expect(source).not.toMatch(/if \(!runnable\.length\) \{ toast\(/);
    expect(source).toMatch(/\{skipped && <div[^>]*role="alert"/);
  });
});

// A deleted host showed as "host-33ba1440-…" in the per-host state (found in
// acceptance, r390).
describe("policy state for a deleted host", () => {
  it("names it as deleted", () => {
    const source = readFileSync("src/pages/security-policy.tsx", "utf8");
    expect(source).toMatch(/const name = \(hostId: string\) => alertHostName\(hostId,[^\n]*alertHosts\.deleted/);
  });
});
