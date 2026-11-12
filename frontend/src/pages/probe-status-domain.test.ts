import { describe, expect, it } from "vitest";
import { cleanStatusDomain, nginxSnippet } from "./probe-status-domain";

describe("status page domain", () => {
  it("cleans like the server", () => {
    expect(cleanStatusDomain(" Status.Example.COM. ")).toBe("status.example.com");
    expect(cleanStatusDomain("")).toBe("");
    for (const bad of ["localhost", "1.2.3.4", "a_b.example.com", "-x.example.com", "status.example.com:8443", "https://x.example.com"]) expect(cleanStatusDomain(bad)).toBeNull();
  });
  it("keeps the Host in the proxy example", () => {
    const text = nginxSnippet("status.example.com", "https://203.0.113.1:8443");
    expect(text).toContain("server_name status.example.com;");
    expect(text).toContain("proxy_set_header Host $host;");
    expect(text).toContain("proxy_pass https://203.0.113.1:8443;");
  });
});
