// Events between the getting-started pieces. Kept apart from lib/guide (and
// its API client) so the header can open the tour without loading it.
export const GUIDE_CHANGED = "server-panel:guide-changed";
const OPEN_TOUR = "server-panel:guide-tour";

export function onGuideChanged(listener: () => void) {
  window.addEventListener(GUIDE_CHANGED, listener);
  return () => window.removeEventListener(GUIDE_CHANGED, listener);
}

export function notifyGuideChanged() {
  window.dispatchEvent(new Event(GUIDE_CHANGED));
}

/** Opens the tour (the user menu's "Getting started"). */
export function openGuideTour() {
  window.dispatchEvent(new Event(OPEN_TOUR));
}

export function onOpenGuideTour(listener: () => void) {
  window.addEventListener(OPEN_TOUR, listener);
  return () => window.removeEventListener(OPEN_TOUR, listener);
}

/** Opens the command palette, as Ctrl+K does. */
export function openCommandPalette() {
  window.dispatchEvent(new CustomEvent("server-panel:command-palette", { detail: null }));
}
