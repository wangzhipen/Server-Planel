/** Build a same-origin V8 WebSocket URL from the active panel transport. */
export function v8WebSocketURL(path: string): string {
  if (typeof window === "undefined") return path;
  const url = new URL(path, window.location.origin);
  url.protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
  return url.toString();
}

/** Fired when the connection to the panel is likely back, so live channels retry at once. */
export const CONNECTION_BACK_EVENT = "server-panel:connection-back";
