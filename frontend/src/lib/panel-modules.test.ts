import { afterEach, describe, expect, it, vi } from "vitest";
import { APP_ROUTES } from "@/app/routes";
import { NAV_GROUPS } from "@/components/sidebar";
const call = vi.fn();
vi.mock("@/api/v8", () => ({ v8Api: { call: (...args: unknown[]) => call(...args) } }));
import {
  ALL_MODULES,
  DEFAULT_MODULES,
  DESKTOP_ONLY_ROUTES,
  OPTIONAL_MODULES,
  filterNavGroups,
  loadPanelModules,
  normalizeModules,
  pathShown,
  peekPanelModules,
  resetPanelModulesForTests,
  routeShown,
  savePanelModules,
} from "@/lib/panel-modules";

afterEach(() => {
  call.mockReset();
  resetPanelModulesForTests();
});

describe("optional modules", () => {
  it("are the four heavy modules, all off by default, and real routes", () => {
    expect([...OPTIONAL_MODULES].sort()).toEqual(["k8s", "mcp", "plugins", "vmlab"]);
    expect(Object.values(DEFAULT_MODULES).every((on) => !on)).toBe(true);
    expect(peekPanelModules()).toEqual({ modules: DEFAULT_MODULES, ready: false });
    for (const key of OPTIONAL_MODULES) expect(APP_ROUTES.some((route) => route.key === key)).toBe(true);
  });

  it("leave the navigation while off and come back when on", () => {
    const all = NAV_GROUPS.flatMap((group) => group.keys);
    const keys = (modules: typeof DEFAULT_MODULES) => filterNavGroups(NAV_GROUPS, modules, true).flatMap((group) => group.keys);
    // Everything else stays, in the same order.
    expect(keys(DEFAULT_MODULES)).toEqual(all.filter((key) => key !== "k8s" && key !== "vmlab"));
    expect(keys(ALL_MODULES)).toEqual(all);
    expect(keys({ ...DEFAULT_MODULES, vmlab: true })).toContain("vmlab");
    expect(keys({ ...DEFAULT_MODULES, vmlab: true })).not.toContain("k8s");
    // The groups themselves (and the folded "More") stay.
    expect(filterNavGroups(NAV_GROUPS, DEFAULT_MODULES, true).map((group) => [group.en, group.folded])).toEqual(NAV_GROUPS.map((group) => [group.en, group.folded]));
  });

  it("decide which routes and addresses are shown", () => {
    for (const key of OPTIONAL_MODULES) {
      expect(routeShown(key, DEFAULT_MODULES)).toBe(false);
      expect(routeShown(key, { ...DEFAULT_MODULES, [key]: true })).toBe(true);
    }
    expect(routeShown("hosts", DEFAULT_MODULES)).toBe(true);
    expect(routeShown("settings", DEFAULT_MODULES)).toBe(true);
    for (const path of ["/k8s", "/k8s/clusters/a?tab=nodes", "/app/vmlab", "/mcp#tools", "/plugins"]) expect(pathShown(path, DEFAULT_MODULES)).toBe(false);
    expect(pathShown("/plugins", { ...DEFAULT_MODULES, plugins: true })).toBe(true);
    for (const path of ["/", "", "/hosts", "/apps/stacks", "/settings/advanced", "/ai"]) expect(pathShown(path, DEFAULT_MODULES)).toBe(true);
  });

  it("keep the code editor to the Windows client", () => {
    expect(DESKTOP_ONLY_ROUTES).toEqual(["ide"]);
    expect(routeShown("ide", ALL_MODULES, false)).toBe(false);
    expect(routeShown("ide", DEFAULT_MODULES, true)).toBe(true);
    expect(pathShown("/ide", ALL_MODULES, false)).toBe(false);
    expect(pathShown("/app/ide", ALL_MODULES, true)).toBe(true);
    // In a browser (as in these tests) the default is the browser.
    expect(routeShown("ide", ALL_MODULES)).toBe(false);
    const web = filterNavGroups(NAV_GROUPS, ALL_MODULES, false).flatMap((group) => group.keys);
    expect(web).not.toContain("ide");
    expect(filterNavGroups(NAV_GROUPS, ALL_MODULES, true).flatMap((group) => group.keys)).toContain("ide");
  });

  it("read anything missing or malformed from the server as off", () => {
    expect(normalizeModules(undefined)).toEqual(DEFAULT_MODULES);
    expect(normalizeModules({ k8s: true })).toEqual({ ...DEFAULT_MODULES, k8s: true });
    // Single sign-on and audit keeping are advanced features: off unless the server says on.
    expect(normalizeModules({ sso: true })).toEqual({ ...DEFAULT_MODULES, sso: true });
    expect(DEFAULT_MODULES.sso || DEFAULT_MODULES.auditKeep).toBe(false);
    expect(ALL_MODULES.sso && ALL_MODULES.auditKeep).toBe(true);
    expect(normalizeModules({ k8s: "yes" as unknown as boolean, mcp: true })).toEqual({ ...DEFAULT_MODULES, mcp: true });
  });
});

describe("module switches from the server", () => {
  it("loads the saved switches", async () => {
    call.mockResolvedValue({ success: true, modules: { k8s: false, vmlab: true, mcp: false, plugins: false } });
    await loadPanelModules(true);
    expect(call).toHaveBeenCalledWith("GET", "/api/v8/settings/modules");
    expect(peekPanelModules()).toEqual({ modules: { ...DEFAULT_MODULES, vmlab: true }, ready: true });
  });

  it("shows every module when the panel predates the switch", async () => {
    call.mockRejectedValue(Object.assign(new Error("V8 request failed: 404"), { status: 404 }));
    await loadPanelModules(true);
    expect(peekPanelModules()).toEqual({ modules: ALL_MODULES, ready: true });
  });

  it("keeps what it knows when the read fails otherwise", async () => {
    resetPanelModulesForTests({ modules: { ...DEFAULT_MODULES, k8s: true }, ready: false });
    call.mockRejectedValue(Object.assign(new Error("V8 request failed: 403"), { status: 403 }));
    await loadPanelModules(true);
    expect(peekPanelModules()).toEqual({ modules: { ...DEFAULT_MODULES, k8s: true }, ready: true });
  });

  it("saves through the admin-only route and applies the answer at once", async () => {
    call.mockResolvedValue({ success: true, modules: { k8s: true, vmlab: false, mcp: false, plugins: true } });
    const saved = await savePanelModules({ ...DEFAULT_MODULES, k8s: true, plugins: true });
    expect(call).toHaveBeenCalledWith("PUT", "/api/v8/settings/modules", { modules: { ...DEFAULT_MODULES, k8s: true, plugins: true } });
    expect(saved).toEqual({ ...DEFAULT_MODULES, k8s: true, plugins: true });
    expect(peekPanelModules()).toEqual({ modules: saved, ready: true });
  });
});
