import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

// After scaling 1 → 2 the result read "副本数 2 → 2" (found in acceptance, r390).
describe("scale review title", () => {
  it("keeps the count from before the change", () => {
    const source = readFileSync("src/pages/k8s/k8s-actions.tsx", "utf8");
    expect(source).toContain("const [from] = useState<number>(object.spec?.replicas ?? 1);");
    expect(source).toContain("{ from, to: replicas }");
  });
});
