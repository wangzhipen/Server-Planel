import { describe, expect, it } from "vitest";
import { parseAccessStats } from "./website-access";
import { parseWebsiteList } from "./operations-pages";

describe("website access", () => {
  it("reads the traffic summary", () => {
    const stats = parseAccessStats(["file /var/log/nginx/a-example-com.access.log", "total 3", "bytes 621", "status 200 2", "status 404 1", "ip 2 1.2.3.4", "url 2 /a", "hour 27/Oct/2026:01 1", "hour 26/Oct/2026:23 2"].join("\n"));
    expect(stats?.total).toBe(3);
    expect(stats?.ips).toEqual([["1.2.3.4", 2]]);
    expect(stats?.hours.map(([hour]) => hour)).toEqual(["26/Oct/2026:23", "27/Oct/2026:01"]);
    expect(parseAccessStats("none")).toBeNull();
  });
  it("reads kind and access rules from the site list", () => {
    const { sites } = parseWebsiteList("site\ta.example.com\t1\t80\t/var/www/a\t\tserver-panel-a-example-com.conf\t\tphp\tadmin\t10.0.0.0/8,1.2.3.4\t20\n");
    expect(sites[0]).toMatchObject({ kind: "php", authUser: "admin", allow: ["10.0.0.0/8", "1.2.3.4"], rateLimit: 20 });
  });
});
