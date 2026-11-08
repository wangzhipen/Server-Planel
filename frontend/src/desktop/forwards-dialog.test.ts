import { describe, expect, it } from "vitest";
import { forwardFromDraft, rdpForwardID } from "./forwards-dialog";

const hosts = [{ id: "host-1", name: "web01" }];
const draft = { id: "", hostId: "host-1", name: "", target: "", port: "3306", localPort: "" };

describe("port forwarding", () => {
  it("turns a draft into a forward", () => {
    expect(forwardFromDraft(draft, hosts).forward).toMatchObject({ hostId: "host-1", hostName: "web01", port: 3306, localPort: 0, target: "", enabled: true });
    expect(forwardFromDraft({ ...draft, localPort: "13306", target: "10.0.0.5" }, hosts).forward).toMatchObject({ localPort: 13306, target: "10.0.0.5" });
  });

  it("says what is wrong", () => {
    expect(forwardFromDraft({ ...draft, hostId: "nope" }, hosts).problem).toBe("host");
    expect(forwardFromDraft({ ...draft, port: "0" }, hosts).problem).toBe("port");
    expect(forwardFromDraft({ ...draft, localPort: "80" }, hosts).problem).toBe("localPort");
    expect(forwardFromDraft({ ...draft, target: "db.example.com" }, hosts).problem).toBe("target");
  });

  it("gives each host one RDP forward id the client accepts", () => {
    const id = rdpForwardID("host-6f8db80c-77ac-45cd-a427-19755db8ec68");
    expect(id.length).toBeLessThanOrEqual(40);
    expect(/^[A-Za-z0-9-]{1,40}$/.test(id)).toBe(true);
  });
});

describe("forward settings export", () => {
  it("round-trips through JSON and keeps only hosts on this panel, switched off", async () => {
    const { exportForwards, importForwards } = await import("./forwards-dialog");
    const text = exportForwards([
      { id: "a", hostId: "host-1", hostName: "web01", name: "db", target: "", port: 3306, localPort: 13306, enabled: true, listening: true, active: 2, total: 9, error: "" },
      { id: "b", hostId: "gone", hostName: "old", name: "", target: "", port: 22, localPort: 0, enabled: true, listening: false, active: 0, total: 0, error: "" },
    ]);
    expect(text).not.toContain("listening");
    const items = importForwards(text, hosts);
    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({ hostId: "host-1", port: 3306, localPort: 13306, name: "db", enabled: false });
    expect(importForwards("not json", hosts)).toEqual([]);
  });
});
