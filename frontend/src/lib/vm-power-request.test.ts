import { describe, it, expect, vi } from "vitest";
import { VMPowerRequests } from "./vm-power-request";
describe("VM power request identity", () => {
  it("unknown response and reload reuse the accepted key without another restart", () => {
    const data = new Map<string,string>();
    const store = { getItem: (k:string) => data.get(k) || null, setItem: (k:string,v:string) => { data.set(k,v); }, removeItem: (k:string) => { data.delete(k); } };
    const create = vi.fn().mockReturnValueOnce("first").mockReturnValue("second");
    const first = new VMPowerRequests(store);
    expect(first.begin("u", "vm", "restart", create)).toBe("first");
    const reload = new VMPowerRequests(store);
    expect(reload.begin("u", "vm", "restart", create)).toBe("first");
    expect(() => reload.begin("u", "vm", "stop", create)).toThrow("POWER_RESULT_PENDING");
    reload.accepted("u", "vm", "task1");
    reload.settled("u", { id:"other",sourceId:"power:restart:vm",status:"success" });
    expect(reload.begin("u", "vm", "restart", create)).toBe("first");
    reload.settled("u", { id:"task1",sourceId:"power:restart:vm",status:"success" });
    expect(reload.begin("u", "vm", "restart", create)).toBe("second");
    expect(create).toHaveBeenCalledTimes(2);
  });
  it("retains a reachable stop recovery after the VM becomes stopped and clears after reading terminal task", () => {
    const data = new Map<string,string>();
    const store = { getItem: (k:string) => data.get(k) || null, setItem: (k:string,v:string) => { data.set(k,v); }, removeItem: (k:string) => { data.delete(k); } };
    new VMPowerRequests(store).begin("u","vm","stop",()=>"original");
    const page = new VMPowerRequests(store);
    expect(page.recovery("u","vm")?.operation).toBe("stop");
    expect(page.begin("u","vm",page.recovery("u","vm")!.operation,()=>"duplicate")).toBe("original");
    page.accepted("u","vm","t"); page.settled("u",{id:"t",sourceId:"power:stop:vm",status:"success"});
    expect(page.recovery("u","vm")).toBeUndefined();
    expect(page.begin("u","vm","start",()=>"new-start")).toBe("new-start");
  });
  it("separates users and instances and does not clear on a running status", () => {
    const requests = new VMPowerRequests();
    requests.begin("a","vm","restart",()=>"a"); requests.accepted("a","vm","t");
    requests.settled("a",{id:"t",sourceId:"power:restart:vm",status:"running"});
    expect(requests.begin("a","vm","restart",()=>"wrong")).toBe("a");
    expect(requests.begin("b","vm","stop",()=>"b")).toBe("b");
    expect(requests.begin("a","vm2","start",()=>"c")).toBe("c");
  });
});
