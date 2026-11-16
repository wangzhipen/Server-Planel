import { describe, expect, it, vi } from "vitest";
vi.mock("@/api/v8", () => ({ v8Api: { call: vi.fn() } }));
import { dbName, fieldLabel, previewValue, type BlueprintParam } from "@/pages/operations/blueprint-launch";

const params: BlueprintParam[] = [
  { name: "domain", type: "domain", required: true, ask: { zh: "域名", en: "the domain" } },
  { name: "root", type: "path", required: false, default: "/var/www/{domain}", ask: { zh: "网站目录", en: "the site folder" } },
  { name: "database", type: "name", required: true, default: "{domain_}", ask: { zh: "数据库名", en: "the database name" } },
  { name: "dbuser", type: "name", required: true, default: "{database}", ask: { zh: "数据库用户", en: "the database user" } },
];
const label = (param: BlueprintParam) => fieldLabel(param.ask.en);

describe("blueprint fields (design B)", () => {
  it("reads questions as labels", () => {
    expect(fieldLabel("the domain")).toBe("Domain");
    expect(fieldLabel("域名")).toBe("域名");
  });

  it("matches the server's database names", () => {
    expect(dbName("Shop.Example.com")).toBe("shop_example_com");
    expect(dbName("1shop.cn")).toBe("db_1shop_cn");
    expect(dbName("a".repeat(40)).length).toBe(32);
  });

  it("shows defaults with what is typed so far", () => {
    expect(previewValue("root", params, {}, label)).toBe("/var/www/‹Domain›");
    expect(previewValue("root", params, { domain: "shop.example.com" }, label)).toBe("/var/www/shop.example.com");
    expect(previewValue("dbuser", params, { domain: "shop.example.com" }, label)).toBe("shop_example_com");
    expect(previewValue("dbuser", params, { domain: "x.cn", database: "mine" }, label)).toBe("mine");
  });
});
