import { describe, expect, it } from "vitest";
import { copySuggestions, sortByExpiry } from "./website-ssl-extras";
import type { SiteCert } from "./website-ssl";

const cert = (domain: string, days?: number): SiteCert => ({
  id: "h|" + domain, hostId: "h", domain, names: [domain], state: "active", forceHttps: true, hsts: false, autoRenew: true,
  notAfter: days === undefined ? undefined : new Date(Date.now() + days * 86_400_000).toISOString(),
});

describe("certificate overview helpers", () => {
  it("puts unissued and soon-expiring certificates first", () => {
    const sorted = sortByExpiry([cert("later.com", 80), cert("none.com"), cert("soon.com", 5), cert("expired.com", -2)]);
    expect(sorted.map((item) => item.domain)).toEqual(["none.com", "expired.com", "soon.com", "later.com"]);
  });

  it("suggests copy targets from the certificate names", () => {
    expect(copySuggestions({ ...cert("example.com", 10), names: ["example.com", "*.example.com"] })).toEqual(["example.com", "app.example.com"]);
  });
});
