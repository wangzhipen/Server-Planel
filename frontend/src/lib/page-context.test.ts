import { describe, expect, it } from "vitest";
import { pageChips, pageContext, pageWithout, setPageRoute, type PageContext } from "@/lib/page-context";

const name = (id?: string) => (id === "h1" ? "web01" : id || "");

describe("page context", () => {
  it("keeps the route and host the shell reports", () => {
    setPageRoute({ route: "/hosts/h1/docker", title: "docker", hostId: "h1" });
    expect(pageContext()).toEqual({ route: "/hosts/h1/docker", title: "docker", hostId: "h1" });
    setPageRoute({ route: "/alerts", title: "alerts" });
    expect(pageContext().hostId).toBeUndefined();
  });

  it("shows one chip per part, the object first", () => {
    const page: PageContext = { route: "/hosts/h1/docker", hostId: "h1", object: { type: "container", name: "nginx-1", tab: "日志" }, filters: { 状态: "running" }, search: "web", timeRange: "1h" };
    expect(pageChips(page, name).map((chip) => chip.label)).toEqual(["container nginx-1 · 日志", "web01", "状态: running · “web”", "1h"]);
    expect(pageChips({ route: "/alerts", title: "alerts" }, name)).toEqual([{ key: "page", label: "alerts" }]);
  });

  it("leaves out what the user removed", () => {
    const page: PageContext = { route: "/hosts/h1/docker", hostId: "h1", object: { type: "container", name: "nginx-1" }, table: "containers", filters: { a: "b" }, timeRange: "1h" };
    expect(pageWithout(page, new Set(["object"]))).toEqual({ route: "/hosts/h1/docker", hostId: "h1", table: "containers", filters: { a: "b" }, timeRange: "1h" });
    // Without the host, the object on it goes too.
    expect(pageWithout(page, new Set(["host"]))?.object).toBeUndefined();
    expect(pageWithout(page, new Set(["filters", "timeRange"]))).toEqual({ route: "/hosts/h1/docker", hostId: "h1", object: { type: "container", name: "nginx-1" } });
    expect(pageWithout(page, new Set(["page"]))).toBeUndefined();
  });
});
