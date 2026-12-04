// Server Panel service worker: shows push messages (plan P-12) and opens
// the panel page a message is about when it is tapped. It does not cache or
// intercept requests, so a new panel version is never held back.
const appBase = new URL(self.location.href).searchParams.get("app") || "/app";

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (event) => event.waitUntil(self.clients.claim()));

self.addEventListener("push", (event) => {
  let data = {};
  try {
    data = event.data ? event.data.json() : {};
  } catch {
    data = { title: "Server Panel", body: event.data ? event.data.text() : "" };
  }
  const options = {
    body: data.body || "",
    icon: new URL("icon-192.png", self.location.href).href,
    badge: new URL("favicon-32.png", self.location.href).href,
    data: { path: typeof data.path === "string" ? data.path : "" },
    requireInteraction: data.level === "critical",
  };
  if (data.tag) options.tag = String(data.tag);
  event.waitUntil(self.registration.showNotification(data.title || "Server Panel", options));
});

// A panel path ("/ai?waiting=…") opens under the app; anything else opens
// the app's start page. Only this panel's own origin is ever opened.
function target(path) {
  if (typeof path !== "string" || !path.startsWith("/") || path.startsWith("//")) return new URL(`${appBase}/`, self.location.origin).href;
  const inApp = path === appBase || path.startsWith(`${appBase}/`) ? path : `${appBase}${path}`;
  return new URL(inApp, self.location.origin).href;
}

// The worker's scope is its own folder, so it cannot steer a panel window it
// does not control: a tap opens the page (an installed app opens in itself).
self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  event.waitUntil(self.clients.openWindow(target(event.notification.data && event.notification.data.path)));
});
