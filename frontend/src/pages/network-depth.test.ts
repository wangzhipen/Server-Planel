import { describe, expect, it } from "vitest";
import { answerGroups, mbps } from "./network-depth";
import { FIREWALL_TEMPLATES, addTemplate } from "./security-firewall";

const tx = (zh: string) => zh;
const answer = (id: string, records: string[], error?: string) => ({ resolver: { id, name: id, address: id }, records, ms: 10, error });

describe("network depth", () => {
  it("finds the common DNS answer and counts the different ones", () => {
    expect(answerGroups([answer("a", ["1.1.1.1"]), answer("b", ["1.1.1.1"]), answer("c", ["2.2.2.2"]), answer("d", [], "timeout")])).toEqual({ common: "1.1.1.1", count: 2 });
    expect(answerGroups([answer("a", [], "no such host")])).toEqual({ common: "", count: 0 });
  });
  it("converts bytes per second to megabits", () => {
    expect(mbps(12_500_000)).toBe(100);
  });
  it("adds template rules once, private networks for databases", () => {
    const mysql = FIREWALL_TEMPLATES.find((item) => item.id === "mysql")!;
    const once = addTemplate([], mysql, tx);
    expect(once.map((rule) => rule.source)).toEqual(["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"]);
    expect(addTemplate(once, mysql, tx)).toHaveLength(3);
    expect(addTemplate([], FIREWALL_TEMPLATES.find((item) => item.id === "web")!, tx).map((rule) => `${rule.port}/${rule.proto}`)).toEqual(["80/tcp", "443/tcp", "443/udp"]);
  });
});
