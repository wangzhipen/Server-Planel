import { emitPanelEvent, PANEL_EVENTS } from "@/lib/events";

/**
 * Opens a page of the app from anywhere, as a link inside it would. With
 * newTab the client opens it beside the current page instead of in its place,
 * for work started from a page that is still needed (a container's shell
 * opened from Docker, found in acceptance, r390).
 */
export function openAppPath(path: string, options: { newTab?: boolean } = {}) {
  window.history.pushState({ panelPosition: (window.history.state?.panelPosition ?? 0) + 1 }, "", path);
  emitPanelEvent(PANEL_EVENTS.navigate, { path, newTab: options.newTab === true });
}
