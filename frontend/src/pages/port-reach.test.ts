import { describe, expect, it } from "vitest";

import { defaultReachNodes, isPrivateAddress, outsideNodes, reachVerdict } from "./port-reach";
import type { ProbeNode, ProbeResult } from "./probe-parts";

const result = (ok: boolean, skipped = false) => ({ node: "n", nodeName: "n", at: "", ok, latencyMs: 1, skipped }) as ProbeResult;

describe("port reachability", () => {
  it("recognises private addresses", () => {
    for (const address of ["10.0.0.5", "172.16.3.4", "172.31.0.1", "192.168.1.9", "127.0.0.1", "100.64.0.1", "169.254.1.1", "::1", "[fd00::1]", "fe80::1", "localhost"]) {
      expect(isPrivateAddress(address)).toBe(true);
    }
    for (const address of ["113.44.208.126", "172.32.0.1", "8.8.8.8", "example.com", "2001:db8::1"]) {
      expect(isPrivateAddress(address)).toBe(false);
    }
  });

  it("probes from anywhere but the host itself", () => {
    const nodes: ProbeNode[] = [
      { id: "panel", name: "panel", kind: "panel", online: true },
      { id: "host-1", name: "web01", kind: "host", online: true },
      { id: "host-2", name: "web03", kind: "host", online: false },
      { id: "public-1", name: "tokyo", kind: "public", online: true },
    ];
    const outside = outsideNodes(nodes, "host-1");
    expect(outside.map((node) => node.id)).toEqual(["panel", "public-1"]);
    expect(defaultReachNodes(outside)).toEqual(["panel"]);
  });

  it("sums up the results", () => {
    expect(reachVerdict([result(true), result(true)])).toBe("open");
    expect(reachVerdict([result(false), result(false, true)])).toBe("closed");
    expect(reachVerdict([result(true), result(false)])).toBe("partial");
    expect(reachVerdict([result(false, true)])).toBe("none");
  });
});
