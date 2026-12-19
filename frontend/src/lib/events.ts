// Centralized registry for window-level `server-panel:*` CustomEvents so
// cross-module broadcasts share typed event names and payloads instead of
// duplicating magic strings across layouts, hooks, and pages.

export const PANEL_EVENTS = {
  navigate: "server-panel:navigate",
  beforeLeave: "server-panel:before-leave",
  runtimeEvent: "server-panel:runtime-event",
  sessionExpired: "server-panel:session-expired",
  hostAccessError: "server-panel:host-access-error",
  hostContextReset: "server-panel:host-context-reset",
  commandPalette: "server-panel:command-palette",
  commandPaletteClosed: "server-panel:command-palette-closed",
  desktopTabLimit: "server-panel:desktop-tab-limit",
  windowTransferFailed: "server-panel:window-transfer-failed",
  asyncCacheInvalidated: "server-panel:async-cache-invalidated",
  asyncCacheReset: "server-panel:async-cache-reset",
  shortcutsChanged: "server-panel:shortcuts-changed",
  clientSettings: "server-panel:client-settings",
} as const;

export type PanelEventName = (typeof PANEL_EVENTS)[keyof typeof PANEL_EVENTS];

export interface PanelEventPayloadMap {
  [PANEL_EVENTS.navigate]: { path: string; replace?: boolean } | string;
  [PANEL_EVENTS.beforeLeave]: { path?: string; cancel?: () => void };
  [PANEL_EVENTS.runtimeEvent]: { type: string; data?: unknown };
  [PANEL_EVENTS.sessionExpired]: undefined;
  [PANEL_EVENTS.hostAccessError]: { hostId?: string; message?: string };
  [PANEL_EVENTS.hostContextReset]: { hostId?: string } | undefined;
  [PANEL_EVENTS.commandPalette]: undefined;
  [PANEL_EVENTS.commandPaletteClosed]: undefined;
  [PANEL_EVENTS.desktopTabLimit]: { limit?: number } | undefined;
  [PANEL_EVENTS.windowTransferFailed]: undefined;
  [PANEL_EVENTS.asyncCacheInvalidated]: { keys?: string[]; prefixes?: string[] };
  [PANEL_EVENTS.asyncCacheReset]: undefined;
  [PANEL_EVENTS.shortcutsChanged]: undefined;
  [PANEL_EVENTS.clientSettings]: unknown;
}

export function emitPanelEvent<K extends PanelEventName>(
  name: K,
  ...args: PanelEventPayloadMap[K] extends undefined ? [] : [detail: PanelEventPayloadMap[K]]
) {
  if (typeof window === "undefined") return;
  const detail = args[0];
  window.dispatchEvent(detail === undefined ? new Event(name) : new CustomEvent(name, { detail }));
}

export function onPanelEvent<K extends PanelEventName>(
  name: K,
  handler: (detail: PanelEventPayloadMap[K], event: Event) => void,
): () => void {
  if (typeof window === "undefined") return () => {};
  const listener = (event: Event) => {
    const detail = (event as CustomEvent<PanelEventPayloadMap[K]>).detail;
    handler(detail, event);
  };
  window.addEventListener(name, listener);
  return () => window.removeEventListener(name, listener);
}
