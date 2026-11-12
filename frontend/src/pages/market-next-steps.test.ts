import { describe, expect, it } from "vitest";
import { nextSteps } from "./market-next-steps";

describe("market next steps", () => {
  it("turns install results into actions", () => {
    const steps = nextSteps("mysql", [
      { key: "port", value: "3306" },
      { key: "secret", value: "/opt/mysql/.root-password" },
      { key: "config", value: "/opt/mysql/my.cnf" },
      { key: "service", value: "sp-mysql" },
      { key: "connect", value: "mysql -uroot -p" },
    ], "h1");
    expect(steps.map((step) => step.id)).toEqual(["port", "secret", "config", "service", "connect", "database"]);
    expect(steps[1]).toMatchObject({ href: "/app/hosts/h1/files?path=%2Fopt%2Fmysql" });
    expect(steps[3]).toMatchObject({ href: "/app/hosts/h1/services?q=sp-mysql" });
  });

  it("skips what is not there or not usable", () => {
    expect(nextSteps("jdk", [{ key: "port", value: "unix socket" }, { key: "config", value: "relative.conf" }], "h1").map((step) => step.id)).toEqual(["runtime"]);
    expect(nextSteps("nginx", [{ key: "url", value: "http://1.2.3.4:80" }, { key: "port", value: "80, 443" }], "h1").map((step) => step.id)).toEqual(["url", "port", "website"]);
    expect(nextSteps("x", [{ key: "port", value: "70000" }], "h1")).toEqual([]);
  });
});
