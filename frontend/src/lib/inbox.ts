// The bell, the notifications page and the alert center share one inbox:
// whatever one of them reads, clears or acknowledges, the others follow.
const INBOX_EVENT = "server-panel-inbox-changed";

/** Tells every view of the inbox to load it again. */
export function inboxChanged() {
  window.dispatchEvent(new Event(INBOX_EVENT));
}

/** Calls back when the inbox changed elsewhere; returns the unsubscribe. */
export function onInboxChanged(callback: () => void) {
  window.addEventListener(INBOX_EVENT, callback);
  return () => window.removeEventListener(INBOX_EVENT, callback);
}
