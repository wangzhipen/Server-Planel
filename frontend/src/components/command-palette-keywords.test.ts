import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

// Searching "通知渠道" found nothing; only "Webhook" reached the channels
// (found in acceptance, r390).
describe("palette keywords for notification channels", () => {
  it("cover the words people type", () => {
    const line = readFileSync("src/components/command-palette.tsx", "utf8").split("\n").find((text) => text.includes('["notifications",')) || "";
    for (const word of ["通知渠道", "邮件", "qq", "smtp", "webhook"]) expect(line.toLowerCase()).toContain(word);
  });
});
