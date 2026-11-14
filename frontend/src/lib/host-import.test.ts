import { describe, expect, it } from "vitest";
import { importedHostsToCsv, looksLikeSshConfig, markDuplicates, parseHostCsv, parseSshConfig, splitCsvLine, validAddress } from "./host-import";

describe("validAddress", () => {
  it("accepts IPv4, IPv6 and host names", () => {
    for (const value of ["10.0.0.1", "fe80::1", "[2001:db8::2]", "web01", "db.example.com"]) expect(validAddress(value)).toBe(true);
  });
  it("rejects junk", () => {
    for (const value of ["", "300.1.1.1", "a b", "-bad.com", "10.0.0"]) expect(validAddress(value)).toBe(false);
  });
});

describe("parseHostCsv", () => {
  it("reads a header in English or Chinese, any column order", () => {
    const rows = parseHostCsv("名称,地址,端口,分组,标签,方式\nweb01,10.0.0.1,2222,生产,web|nginx,直连\n");
    expect(rows).toEqual([{ line: 2, name: "web01", address: "10.0.0.1", sshPort: 2222, mode: "direct", group: "生产", tags: ["web", "nginx"] }]);
  });
  it("reads headerless address,name,port lines and address:port", () => {
    const rows = parseHostCsv("10.0.0.1\n10.0.0.2,db\n10.0.0.3:2200,cache\n# comment\n\n");
    expect(rows.map((row) => [row.address, row.name, row.sshPort])).toEqual([["10.0.0.1", "10.0.0.1", 22], ["10.0.0.2", "db", 22], ["10.0.0.3", "cache", 2200]]);
  });
  it("handles tabs, quotes and a BOM", () => {
    const rows = parseHostCsv('﻿address\tname\n10.0.0.9\t"web, primary"\n');
    expect(rows[0]).toMatchObject({ address: "10.0.0.9", name: "web, primary" });
  });
  it("flags bad addresses and ports", () => {
    const rows = parseHostCsv("address,port\n999.1.1.1,22\n10.0.0.1,70000\n");
    expect(rows.map((row) => row.problem)).toEqual(["address", "port"]);
  });
});

describe("splitCsvLine", () => {
  it("unescapes doubled quotes", () => {
    expect(splitCsvLine('"a ""b""",c', ",")).toEqual(['a "b"', "c"]);
  });
});

describe("parseSshConfig", () => {
  const config = `
Host *
  ServerAliveInterval 30
Host web01 web
  HostName 10.0.0.1
  Port 2222
  User root
Host db # the database
  HostName=db.internal
Host bastion-*
  User ops
Match host foo
  Port 1
Host plain
`;
  it("turns each concrete Host block into a host", () => {
    const rows = parseSshConfig(config);
    expect(rows.map((row) => [row.name, row.address, row.sshPort, row.mode])).toEqual([["web01", "10.0.0.1", 2222, "direct"], ["db", "db.internal", 22, "direct"], ["plain", "plain", 22, "direct"]]);
  });
  it("is detected", () => {
    expect(looksLikeSshConfig(config)).toBe(true);
    expect(looksLikeSshConfig("10.0.0.1,web")).toBe(false);
  });
});

describe("markDuplicates", () => {
  it("skips hosts the panel has and repeats in the list", () => {
    const rows = parseHostCsv("10.0.0.1\n10.0.0.2\n10.0.0.2\n10.0.0.2:2222\n");
    expect(markDuplicates(rows, [{ address: "10.0.0.1", sshPort: 22 }]).map((row) => row.problem)).toEqual(["exists", undefined, "duplicate", undefined]);
  });
});

describe("hosts found by the desktop client", () => {
  it("round-trips through the CSV reader, quoting names with commas", () => {
    const csv = importedHostsToCsv([
      { name: "web, primary", address: "10.0.0.5", port: 2222, group: "Prod/EU" },
      { name: 'say "hi"', address: "db.lan", port: 22 },
    ]);
    const rows = parseHostCsv(csv);
    expect(rows.map((row) => [row.name, row.address, row.sshPort, row.group, row.problem])).toEqual([
      ["web, primary", "10.0.0.5", 2222, "Prod/EU", undefined],
      ['say "hi"', "db.lan", 22, undefined, undefined],
    ]);
  });

  it("flags an unreadable port instead of dropping the host", () => {
    expect(parseHostCsv(importedHostsToCsv([{ name: "x", address: "x.lan", port: 0 }]))[0].sshPort).toBe(22);
    expect(parseHostCsv(importedHostsToCsv([{ name: "y", address: "bad address!", port: 22 }]))[0].problem).toBe("address");
  });

  it("gives an empty list a header only", () => {
    expect(parseHostCsv(importedHostsToCsv([]))).toEqual([]);
  });
});
