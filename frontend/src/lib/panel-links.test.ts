import { describe, expect, it } from "vitest";
import { panelLinkPath, prefillFor, tableLink } from "@/lib/panel-links";

const encode = (value: unknown) => btoa(unescape(encodeURIComponent(JSON.stringify(value)))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");

describe("panel links in answers", () => {
  it("accepts pages of the route table and host workspace sections", () => {
    expect(panelLinkPath("panel:/alerts")).toBe("/alerts");
    expect(panelLinkPath("panel:/hosts/h1/docker?q=nginx&open=abc")).toBe("/hosts/h1/docker?q=nginx&open=abc");
    expect(panelLinkPath("panel:/hosts/h1/monitoring?range=6h")).toBe("/hosts/h1/monitoring?range=6h");
    expect(panelLinkPath("panel:/hosts/h1/websites?f.status=enabled&table=sites")).toBe("/hosts/h1/websites?f.status=enabled&table=sites");
    expect(panelLinkPath("panel:/settings/general")).toBe("/settings/general");
  });

  it("refuses anything else", () => {
    for (const href of [
      "javascript:alert(1)",
      "panel:javascript:alert(1)",
      "panel://evil.example/alerts",
      "panel:/nowhere",
      "panel:/hosts/h1/unknown",
      "panel:/hosts/h1/docker/extra",
      "panel:/alerts?redirect=https://evil.example",
      "panel:/alerts#x",
      "panel:/hosts/%2e%2e/docker",
      "panel:/hosts/a%2Fb/docker",
      "panel:alerts",
      "https://example.com/",
    ]) expect(panelLinkPath(href), href).toBeUndefined();
  });

  it("reads a table's search, filters and row for that table only", () => {
    expect(tableLink("?q=nginx&f.status=running,exited&open=c1", "containers")).toEqual({ search: "nginx", filters: { status: ["running", "exited"] }, open: "c1" });
    expect(tableLink("?table=sites&q=x", "containers")).toBeUndefined();
    expect(tableLink("?range=1h", "containers")).toBeUndefined();
  });

  it("reads prefilled values for the named form, as text only", () => {
    const search = `?prefill=${encode({ form: "cron", values: { name: "cleanup", schedule: "0 3 * * *", nested: { a: 1 }, port: 443 } })}`;
    expect(prefillFor(search, "cron")).toEqual({ name: "cleanup", schedule: "0 3 * * *", port: "443" });
    expect(prefillFor(search, "website")).toBeUndefined();
    expect(prefillFor("?prefill=%%%", "cron")).toBeUndefined();
    expect(prefillFor(`?prefill=${encode({ form: "cron", values: { name: "清理" } })}`, "cron")).toEqual({ name: "清理" });
  });
});

describe("entity links in answers", () => {
  it("names hosts, containers, sites and alerts with the page that shows them", async () => {
    const { entityTarget } = await import("@/lib/panel-links");
    expect(entityTarget("entity:host/h1")).toEqual({ kind: "host", id: "h1", path: "/hosts/h1/overview" });
    expect(entityTarget("entity:container/h1/abc123")).toEqual({ kind: "container", id: "abc123", hostId: "h1", path: "/hosts/h1/docker?open=abc123" });
    expect(entityTarget("entity:site/h1/example.com")).toEqual({ kind: "site", id: "example.com", hostId: "h1", path: "/hosts/h1/websites?q=example.com" });
    expect(entityTarget("entity:alert/e9")).toEqual({ kind: "alert", id: "e9", path: "/alerts?event=e9" });
    for (const href of ["entity:user/u1", "entity:host/../x", "entity:host/h1/extra", "entity:container/h1", "entity:host/a b", "host:h1"]) expect(entityTarget(href), href).toBeUndefined();
  });
});
