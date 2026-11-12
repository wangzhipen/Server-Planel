import { describe, expect, it } from "vitest";
import { cn } from "@/lib/utils";

describe("cn", () => {
  it("keeps a scale size beside a text colour", () => {
    expect(cn("text-caption text-muted-foreground")).toBe("text-caption text-muted-foreground");
    expect(cn("text-micro", "text-destructive")).toBe("text-micro text-destructive");
  });
  it("lets a later size win over an earlier one", () => {
    expect(cn("text-sm", "text-caption")).toBe("text-caption");
    expect(cn("text-body-sm", "text-xs")).toBe("text-xs");
  });
});
