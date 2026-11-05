import { panelOrigin } from "./desktop";

export function notificationStorageKey(userId: string, kind = "dismissed", origin = panelOrigin()) {
  return userId ? `server-panel-notifications:${encodeURIComponent(origin)}:${encodeURIComponent(userId)}:${kind}` : "";
}

export function readDismissed(userId = ""): Set<string> {
  if (!userId) return new Set();
  try {
    const data: unknown = JSON.parse(window.localStorage.getItem(notificationStorageKey(userId)) || "[]");
    return new Set(Array.isArray(data) ? data.filter((id): id is string => typeof id === "string") : []);
  } catch { return new Set(); }
}

export function writeDismissed(userId: string, ids: Set<string>) {
  if (!userId) return;
  try { window.localStorage.setItem(notificationStorageKey(userId), JSON.stringify([...ids].slice(-500))); } catch { /* optional local preference */ }
}
