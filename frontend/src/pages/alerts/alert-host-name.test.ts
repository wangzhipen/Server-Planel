import { describe, expect, it } from "vitest";
import { alertHostName } from "./shared";

// The alert statistics listed hosts that had since been deleted by their raw
// ids, such as host-fd2c6c98-d6c3-… (found in acceptance, r390).
describe("alertHostName", () => {
  const hosts = [{ id: "host-1", name: "web02" }, { id: "host-2", address: "10.0.0.2" }];
  const deleted = (shortId: string) => `deleted ${shortId}`;

  it("names a host the panel still has", () => {
    expect(alertHostName("host-1", hosts, deleted)).toBe("web02");
    expect(alertHostName("host-2", hosts, deleted)).toBe("10.0.0.2");
  });

  it("calls an id the panel no longer has a deleted host, with a short id", () => {
    expect(alertHostName("host-fd2c6c98-d6c3-4fdb-9715-f5586eff0358", hosts, deleted)).toBe("deleted fd2c6c98");
    expect(alertHostName("dv2Dff3_498wFWHv3TNtSAOqP5dRegRNR8tK5kz0GLU", hosts, deleted)).toBe("deleted dv2Dff3_");
  });

  it("shows the id as is while the host list is still loading, and nothing for no id", () => {
    expect(alertHostName("host-9", undefined, deleted)).toBe("host-9");
    expect(alertHostName(undefined, hosts, deleted)).toBe("");
  });
});
