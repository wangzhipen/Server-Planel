import { describe, expect, it } from "vitest";
import { filterKeys, readKeyAudit, type KeyRow } from "@/pages/security-sshkeys";

const keys: KeyRow[] = [
  { fingerprint: "SHA256:old", type: "RSA", bits: 1024, comments: ["legacy"], weak: true, root: false, placements: [{ hostId: "h1", hostName: "web01", user: "deploy" }] },
  { fingerprint: "SHA256:ops", type: "ED25519", bits: 256, comments: ["alice@laptop"], weak: false, root: true, placements: [
    { hostId: "h1", hostName: "web01", user: "root", lastUsed: "t", from: "10.0.0.1" },
    { hostId: "h2", hostName: "web02", user: "root" },
    { hostId: "h3", hostName: "web03", user: "admin" },
  ] },
];

describe("ssh key audit", () => {
  it("filters by kind and search text", () => {
    expect(filterKeys(keys, "", "weak").map((key) => key.fingerprint)).toEqual(["SHA256:old"]);
    expect(filterKeys(keys, "", "root").map((key) => key.fingerprint)).toEqual(["SHA256:ops"]);
    expect(filterKeys(keys, "", "wide").map((key) => key.fingerprint)).toEqual(["SHA256:ops"]);
    expect(filterKeys(keys, "", "unused").map((key) => key.fingerprint)).toEqual(["SHA256:old"]);
    expect(filterKeys(keys, "ALICE", "").map((key) => key.fingerprint)).toEqual(["SHA256:ops"]);
    expect(filterKeys(keys, "admin@web03", "").map((key) => key.fingerprint)).toEqual(["SHA256:ops"]);
    expect(filterKeys(keys, "deploy", "root")).toEqual([]);
  });

  it("reads a missing or malformed response as empty", () => {
    expect(readKeyAudit(null)).toEqual({ keys: [], hosts: [] });
    expect(readKeyAudit({ audit: { keys: "x" } })).toEqual({ keys: [], hosts: [] });
    expect(readKeyAudit({ audit: { keys, hosts: [] } }).keys).toHaveLength(2);
  });
});
