import type { ComponentType } from "react";

export interface FrontendPluginModule {
  pluginId: string;
  menu?: { labelKey: string; path: string };
  route?: { path: string };
  component: ComponentType<{ pluginId: string }>;
}

export class PluginModuleRegistry {
  private readonly modules = new Map<string, FrontendPluginModule>();

  register(module: FrontendPluginModule) {
    const pluginId = module.pluginId.trim().toLowerCase();
    if (!pluginId || !module.component || this.modules.has(pluginId)) {
      throw new Error("invalid or duplicate frontend plugin module");
    }
    this.modules.set(pluginId, { ...module, pluginId });
  }

  get(pluginId: string) {
    return this.modules.get(pluginId.trim().toLowerCase());
  }

  list() {
    return Array.from(this.modules.values());
  }
}

export const frontendPluginRegistry = new PluginModuleRegistry();
