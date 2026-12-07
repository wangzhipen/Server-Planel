import { describe, expect, it } from "vitest";
import { UNSENT_LIMIT, clearUnsent, describeUnsent, gatewayUnreachable, isRead, noteUnsent, tracked, unreachable, unsentRequests } from "./slow-requests";

describe("slow request tracking", () => {
  it("tracks panel API calls only", () => {
    expect(tracked("/api/v8/hosts/h1/docker")).toBe(true);
    expect(tracked("/assets/index.js")).toBe(false);
    expect(tracked("/api/v8/ide/workspaces/w1/search?q=x")).toBe(false);
    expect(tracked("/api/v8/ide/workspaces/w1/file?path=a")).toBe(true);
  });
  it("only reads can be cancelled", () => {
    expect(isRead("GET")).toBe(true);
    expect(isRead("POST")).toBe(false);
  });
});

describe("changes the panel never answered", () => {
  it("knows an unreachable panel from other failures", () => {
    expect(unreachable(new TypeError("Failed to fetch"))).toBe(true);
    const abort = new Error("aborted");
    abort.name = "AbortError";
    expect(unreachable(abort)).toBe(false);
    expect(gatewayUnreachable({ status: 502, headers: new Headers({ "X-Gateway-Error": "unreachable" }) })).toBe(true);
    expect(gatewayUnreachable({ status: 502, headers: new Headers() })).toBe(false);
    expect(gatewayUnreachable({ status: 502, headers: new Headers({ "X-Gateway-Error": "certificate" }) })).toBe(false);
  });
  it("keeps the latest few until cleared", () => {
    clearUnsent();
    for (let index = 0; index < UNSENT_LIMIT + 3; index++) noteUnsent("POST", `/api/v8/items/${index}`);
    const list = unsentRequests();
    expect(list).toHaveLength(UNSENT_LIMIT);
    expect(list[list.length - 1].path).toBe(`/api/v8/items/${UNSENT_LIMIT + 2}`);
    clearUnsent();
    expect(unsentRequests()).toHaveLength(0);
  });
  it("names a change by its kind and path", () => {
    expect(describeUnsent({ method: "DELETE", path: "/api/v8/hosts/host-6f8db80c-77ac-45cd-a427-19755db8ec68/docker/containers/web?force=1" })).toBe("删除 hosts/host-6f8db…b8ec68/docker/containers/web");
    expect(describeUnsent({ method: "PATCH", path: "/api/v8/settings/panel" })).toBe("修改 settings/panel");
  });
});
