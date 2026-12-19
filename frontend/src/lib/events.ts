// Centralized registry for window-level `server-panel:*` CustomEvents so
// cross-module broadcasts share typed event names and payloads instead of
// duplicating magic strings across layouts, hooks, and pages.

export const PANEL_EVENTS = {
  navigate: "server-panel:navigate",
  beforeLeave: "server-panel:before-leave",
  runtimeEvent: "server-panel:runtime-event",
  runtimeEventsStatus: "server-panel:runtime-events-status",
  sessionExpired: "server-panel:session-expired",
  hostAccessError: "server-panel:host-access-error",
  hostContextReset: "server-panel:host-context-reset",
  hostInvalid: "server-panel:host-invalid",
  commandPalette: "server-panel:command-palette",
  commandPaletteClosed: "server-panel:command-palette-closed",
  desktopTabLimit: "server-panel:desktop-tab-limit",
  windowTransferFailed: "server-panel:window-transfer-failed",
  asyncCacheInvalidated: "server-panel:async-cache-invalidated",
  asyncCacheReset: "server-panel:async-cache-reset",
  shortcutsChanged: "server-panel:shortcuts-changed",
  clientSettings: "server-panel:client-settings",
  overview: "server-panel:overview",
} as const;

export type PanelEventName = (typeof PANEL_EVENTS)[keyof typeof PANEL_EVENTS];

export interface PanelRuntimeEvent {
  type: string;
  resource?: string;
  hostId?: string;
  taskId?: string;
  conversationId?: string;
  requestId?: string;
  timestamp?: string;
  data?: Record<string, unknown>;
}

export interface PanelEventPayloadMap {
  [PANEL_EVENTS.navigate]: { path: string; newTab?: boolean; replace?: boolean };
  [PANEL_EVENTS.beforeLeave]: { path?: string; cancel?: () => void };
  [PANEL_EVENTS.runtimeEvent]: PanelRuntimeEvent;
  [PANEL_EVENTS.runtimeEventsStatus]: { connected: boolean };
  [PANEL_EVENTS.sessionExpired]: undefined;
  [PANEL_EVENTS.hostAccessError]: { hostId?: string; status?: number; message?: string };
  [PANEL_EVENTS.hostContextReset]: { previousHostId?: string; currentHostId?: string; hostId?: string; status?: number } | undefined;
  [PANEL_EVENTS.hostInvalid]: { hostId: string; status: number };
  [PANEL_EVENTS.commandPalette]: { toggle?: boolean } | undefined;
  [PANEL_EVENTS.commandPaletteClosed]: { chosen?: boolean } | undefined;
  [PANEL_EVENTS.desktopTabLimit]: { limit?: number } | undefined;
  [PANEL_EVENTS.windowTransferFailed]: undefined;
  [PANEL_EVENTS.asyncCacheInvalidated]: { matcher?: string | ((key: string) => boolean) };
  [PANEL_EVENTS.asyncCacheReset]: undefined;
  [PANEL_EVENTS.shortcutsChanged]: undefined;
  [PANEL_EVENTS.clientSettings]: unknown;
  [PANEL_EVENTS.overview]: undefined;
}

export function emitPanelEvent<K extends PanelEventName>(
  name: K,
  ...args: undefined extends PanelEventPayloadMap[K] ? [detail?: PanelEventPayloadMap[K]] : [detail: PanelEventPayloadMap[K]]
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
