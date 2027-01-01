import { describe, expect, it } from "vitest";
import { APP_BASE_PATH, APP_ROUTES, PRIMARY_NAV_KEYS, aiContextFromPath, appPath, currentPagePath, hostIdFromPath, routeFromPath, routeMetadata, settingsSectionFromPath } from "./routes";

describe("route metadata and compatibility paths", () => {
  it("keeps V8 navigation under the React application base path", () => {
    expect(appPath("/hosts")).toBe(`${APP_BASE_PATH}/hosts`);
  });

  it("keeps one canonical dashboard and splits settings sections", () => {
    expect(routeFromPath(appPath("/"))).toBe("dashboard");
    expect(routeFromPath(appPath("/overview"))).toBe("dashboard");
    expect(routeFromPath(appPath("/apps"))).toBe("apps");
    expect(routeFromPath(appPath("/apps/installed"))).toBe("apps");
    expect(routeFromPath(appPath("/apps/instances/demo"))).toBe("apps");
    expect(settingsSectionFromPath(appPath("/settings"))).toBe("general");
    expect(settingsSectionFromPath(appPath("/settings/appearance"))).toBe("appearance");
    expect(settingsSectionFromPath(appPath("/settings/ai"))).toBe("ai");
    expect(settingsSectionFromPath("/app/settings/ai?hostId=host-vm")).toBe("ai");
    expect(settingsSectionFromPath("/app/settings/credentials?hostId=host-vm#form")).toBe("credentials");
    expect(APP_ROUTES.find((route) => route.key === "settings")?.path).toBe("/settings/general");
  });

  it("exposes title, navigation and host/capability metadata for route consumers", () => {
    const metadata = routeMetadata(APP_ROUTES.find((route) => route.key === "monitor")!, "/app/monitor");
    expect(metadata.titleKey).toBe("nav.monitor.label");
    expect(metadata.navGroup).toBe("workspace");
    expect(metadata.requiresHost).toBe(true);
    expect(metadata.requiresCapability).toBe("monitoring");
    expect(routeMetadata(APP_ROUTES.find((route) => route.key === "desktop")!, "/app/remote-desktop").titleKey).toBe("remoteDesktop.title");
  });

  it("keeps AI as a direct route while hiding it from primary navigation", () => {
    expect(APP_ROUTES.find((route) => route.key === "ai")?.navHidden).toBe(true);
    expect(routeFromPath(appPath("/ai"))).toBe("ai");
  });

  it("keeps the primary product navigation compact", () => {
    expect(PRIMARY_NAV_KEYS).toEqual([
      "dashboard",
      "hosts",
      "apps",
      "monitor",
      "tasks",
      "settings",
    ]);
  });

  it("derives host workspace context without changing the current route", () => {
    expect(aiContextFromPath(appPath("/hosts/demo/monitoring"), "dashboard")).toBe("monitor");
    expect(aiContextFromPath(appPath("/settings/ai"), "dashboard")).toBe("settings");
    expect(aiContextFromPath("/app/apps/containers?hostId=h", "apps")).toBe("docker");
    expect(aiContextFromPath("/app/apps/compose#selected", "apps")).toBe("compose");
    expect(aiContextFromPath("/hosts/h/apps/software/detail", "hosts")).toBe("software");
    expect(aiContextFromPath("/hosts/h/deployments", "hosts")).toBe("deployments");
    expect(aiContextFromPath("/apps/other", "apps")).toBe("apps");
  });

  it("preserves an explicit host context on deep-linked monitoring pages", () => {
    expect(hostIdFromPath("/app/monitor?hostId=host-123")).toBe("host-123");
    expect(hostIdFromPath("/app/monitor?range=1h&hostId=host%2F123")).toBe("host/123");
    expect(hostIdFromPath("/app/monitor?hostId=")).toBeUndefined();
    expect(hostIdFromPath("/app/monitor")).toBeUndefined();
  });
});

describe("merged 应用 tabs", () => {
  it("sends old container, Compose, deployment and software addresses to their tabs", async () => {
    const { mergedAppsPath } = await import("./routes");
    expect(mergedAppsPath("/docker")).toBe("/apps/containers");
    expect(mergedAppsPath("/docker?hostId=h1")).toBe("/apps/containers?hostId=h1");
    expect(mergedAppsPath("/compose/web")).toBe("/apps/compose/web");
    expect(mergedAppsPath("/deployments")).toBe("/apps/deployments");
    expect(mergedAppsPath("/software?hostId=h2")).toBe("/apps/software?hostId=h2");
    // Only whole segments: other pages and host workspaces are untouched.
    expect(mergedAppsPath("/dockerfile")).toBeUndefined();
    expect(mergedAppsPath("/apps/compose")).toBeUndefined();
    expect(mergedAppsPath("/hosts/h1/docker")).toBeUndefined();
  });
});

describe("where an address opens", () => {
  it("keeps the AI settings tab and moves old app addresses into 应用", () => {
    expect(currentPagePath(appPath("/settings/ai"))).toBe(appPath("/settings/ai"));
    expect(currentPagePath(appPath("/settings/ai?hostId=h1"))).toBe(appPath("/settings/ai?hostId=h1"));
    expect(currentPagePath(appPath("/docker"))).not.toBe(appPath("/docker"));
  });
});

describe("待处理", () => {
  it("lights one entry for alerts, notifications and tasks", async () => {
    const { navKeyOf } = await import("./routes");
    expect(navKeyOf("alerts")).toBe("inbox");
    expect(navKeyOf("notifications")).toBe("inbox");
    expect(navKeyOf("tasks")).toBe("inbox");
    expect(navKeyOf("hosts")).toBe("hosts");
  });
});
