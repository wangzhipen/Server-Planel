import { describe, expect, it } from "vitest";
import { comparePanel, formatFingerprint, isPlainHttp, isPrivateAddress, isProxyAddress } from "@/desktop/panel-connection";

describe("isPrivateAddress", () => {
  it.each(["http://10.0.0.5:8080", "http://192.168.1.10", "http://172.16.0.1", "http://172.31.255.1", "http://100.100.1.1", "http://127.0.0.1:8080", "http://panel", "https://panel.lan", "https://panel.corp.internal", "http://[fd00::1]:8080", "http://[fe80::1]"])("%s is private", (url) => {
    expect(isPrivateAddress(url)).toBe(true);
  });
  it.each(["http://111.229.222.68:8080", "http://172.32.0.1", "http://11.0.0.1", "https://panel.example.com", "http://[2001:db8::1]", "not a url"])("%s is not", (url) => {
    expect(isPrivateAddress(url)).toBe(false);
  });
});

describe("isPlainHttp", () => {
  it("is about the scheme", () => {
    expect(isPlainHttp("http://x")).toBe(true);
    expect(isPlainHttp("https://x")).toBe(false);
  });
});

describe("formatFingerprint", () => {
  it("reads like openssl", () => {
    expect(formatFingerprint("ab01ef")).toBe("AB:01:EF");
  });
});

describe("comparePanel", () => {
  const client = { version: "2.0.276", contract: "c" };
  it("says nothing while the contract is the same, whatever the builds", () => {
    expect(comparePanel({ version: "v1.1.0-abc-r200", contract: "c" }, client).kind).toBe("same");
  });
  it("says nothing when the panel doesn't say", () => {
    expect(comparePanel({}, client).kind).toBe("same");
  });
  it("names the older side", () => {
    expect(comparePanel({ version: "v1.1.0-abc-r270", contract: "x" }, client)).toEqual({ kind: "panelOlder", panel: "r270", client: "r276" });
    expect(comparePanel({ version: "v1.1.0-abc-r280", contract: "x" }, client)).toEqual({ kind: "clientOlder", panel: "r280", client: "r276" });
  });
  it("can't name a side without build numbers", () => {
    expect(comparePanel({ version: "v1.1.0", contract: "x" }, client).kind).toBe("different");
    expect(comparePanel({ version: "v1.1.0-abc-r270", contract: "x" }, { version: "2.0.0", contract: "c" }).kind).toBe("different");
    expect(comparePanel({ version: "v1.1.0-abc-r276", contract: "x" }, client).kind).toBe("different");
  });
});

describe("isProxyAddress", () => {
  it("takes the addresses the client accepts", () => {
    for (const ok of ["http://10.0.0.1:3128", "https://p.lan", "socks5://proxy.lan:1080", "http://p:1/"]) expect(isProxyAddress(ok)).toBe(true);
  });
  it("refuses passwords, paths and other schemes", () => {
    for (const bad of ["http://user:pass@p:1", "ftp://p:1", "p:3128", "http://p:1/path", "http://p:1?x=1", "", "system"]) expect(isProxyAddress(bad)).toBe(false);
  });
});
