import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { auditTitle } from "./audit-describe";

// Actions the server writes as literals in audit.Event{...} must have a label,
// so a new action fails here instead of showing a raw code in the audit log.
function goFiles(dir: string, out: string[] = []) {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) goFiles(path, out);
    else if (name.endsWith(".go") && !name.endsWith("_test.go")) out.push(path);
  }
  return out;
}

describe("audit actions in the server source", () => {
  it("all have labels", () => {
    const root = join(__dirname, "..", "..", "..");
    const pattern = /audit\.Event\{[^}]*?Action:\s*"([a-z_][a-z0-9_.-]*\.[a-z0-9_.-]*[a-z0-9-])"(?!\s*\+)/g;
    const actions = new Set<string>();
    for (const dir of ["internal", "cmd"]) {
      for (const file of goFiles(join(root, dir))) {
        for (const match of readFileSync(file, "utf8").matchAll(pattern)) actions.add(match[1]);
      }
    }
    expect(actions.size).toBeGreaterThan(50);
    const unlabelled = [...actions].filter((action) => auditTitle({ id: "", userId: "", username: "", role: "", action, outcome: "success", createdAt: "" }) === action);
    expect(unlabelled).toEqual([]);
  });
});
