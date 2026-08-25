import { describe, expect, it } from "vitest";
import type { ComponentType } from "react";
import { PluginModuleRegistry } from "./registry";

const Component: ComponentType<{ pluginId: string }> = () => null;

describe("frontend plugin module registry", () => {
  it("registers trusted build-time modules without executing manifest code", () => {
    const registry = new PluginModuleRegistry();
    registry.register({ pluginId: "Metrics", component: Component, menu: { labelKey: "plugins.metrics", path: "/plugins/metrics" } });
    expect(registry.get("metrics")?.component).toBe(Component);
    expect(registry.list()).toHaveLength(1);
  });

  it("rejects duplicate modules", () => {
    const registry = new PluginModuleRegistry();
    registry.register({ pluginId: "metrics", component: Component });
    expect(() => registry.register({ pluginId: "metrics", component: Component })).toThrow();
  });
});
