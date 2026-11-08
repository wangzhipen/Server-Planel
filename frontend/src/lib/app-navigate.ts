/** Opens a page of the app from anywhere, as a link inside it would. */
export function openAppPath(path: string) {
  window.history.pushState({ panelPosition: (window.history.state?.panelPosition ?? 0) + 1 }, "", path);
  window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path } }));
}
