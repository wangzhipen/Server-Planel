// Push messages on this device (plan P-12): what the browser offers and the
// subscription the panel keeps as a "webpush" channel. Kept free of React
// for testing.
import { v8Api } from "@/api/v8";
import { APP_BASE_PATH } from "@/app/routes";

export type PushSupport = "ok" | "insecure" | "unsupported";

type PushEnvironment = { isSecureContext?: boolean; navigator?: { serviceWorker?: unknown }; PushManager?: unknown; Notification?: unknown };

/** Whether this browser can take push messages from this page. */
export function pushSupport(env: PushEnvironment = globalThis as unknown as PushEnvironment): PushSupport {
  if (!env.isSecureContext) return "insecure";
  if (!env.navigator?.serviceWorker || !env.PushManager || !env.Notification) return "unsupported";
  return "ok";
}

/** Whether the panel serves a certificate browsers do not trust on this
 * address (localhost is trusted by browsers whatever the certificate). */
export function untrustedPanel(certificate: { selfSigned?: boolean } | undefined, hostname: string) {
  return Boolean(certificate?.selfSigned) && !/^(localhost|127\.0\.0\.1|\[::1\])$/.test(hostname);
}

/** A self-signed certificate makes registration fail with a SecurityError. */
export function insecureRegistration(error: unknown) {
  const name = (error as { name?: string } | null)?.name;
  return name === "SecurityError" || /SSL certificate|insecure/i.test(String((error as Error | null)?.message || ""));
}

/** The VAPID key as the bytes pushManager.subscribe wants. */
export function keyBytes(base64url: string): Uint8Array {
  const padded = base64url.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(base64url.length / 4) * 4, "=");
  const raw = atob(padded);
  const bytes = new Uint8Array(raw.length);
  for (let index = 0; index < raw.length; index += 1) bytes[index] = raw.charCodeAt(index);
  return bytes;
}

/** A short name for this device from its user agent. */
export function deviceLabel(userAgent: string) {
  const system = /iPhone/.test(userAgent) ? "iPhone" : /iPad/.test(userAgent) ? "iPad" : /Android/.test(userAgent) ? "Android" : /Windows/.test(userAgent) ? "Windows" : /Mac OS X|Macintosh/.test(userAgent) ? "Mac" : /Linux/.test(userAgent) ? "Linux" : "";
  const browser = /Edg\//.test(userAgent) ? "Edge" : /Firefox\//.test(userAgent) ? "Firefox" : /Chrome\//.test(userAgent) ? "Chrome" : /Safari\//.test(userAgent) ? "Safari" : "";
  return [system, browser].filter(Boolean).join(" ") || "Browser";
}

const assetBase = (import.meta.env.BASE_URL || "/").replace(/\/?$/, "/");
export const workerURL = `${assetBase}sw.js?app=${encodeURIComponent(APP_BASE_PATH || "/app")}`;
export const workerScope = assetBase;

export const pushApi = {
  key: () => v8Api.call<{ success: boolean; publicKey: string }>("GET", "/api/v8/notifications/push/key"),
  add: (device: { name: string; endpoint: string; p256dh: string; auth: string }) => v8Api.call<{ success: boolean; channel: { id: string; name: string } }>("POST", "/api/v8/notifications/push/devices", device),
  remove: (endpoint: string) => v8Api.call<{ success: boolean }>("POST", "/api/v8/notifications/push/devices/remove", { endpoint }),
  test: (channelId: string) => v8Api.call<{ success: boolean }>("POST", "/api/v8/notifications/channels/test", { channelId }),
};

/** This page's existing push subscription, if any. */
export async function currentSubscription(): Promise<PushSubscription | null> {
  const registration = await navigator.serviceWorker.getRegistration(workerScope);
  return registration ? registration.pushManager.getSubscription() : null;
}

/** Waits for the worker to become active; push needs an active worker, and
 * navigator.serviceWorker.ready never settles for a page outside its scope. */
function activated(registration: ServiceWorkerRegistration, timeoutMs = 10_000): Promise<void> {
  if (registration.active) return Promise.resolve();
  const worker = registration.installing || registration.waiting;
  if (!worker) return Promise.resolve();
  return new Promise((resolve) => {
    const done = () => resolve();
    const timer = setTimeout(done, timeoutMs);
    worker.addEventListener("statechange", () => {
      if (worker.state === "activated") {
        clearTimeout(timer);
        done();
      }
    });
  });
}

/** Subscribes this device and registers it with the panel. */
export async function subscribe(name: string): Promise<{ subscription: PushSubscription; channelId: string }> {
  const registration = await navigator.serviceWorker.register(workerURL, { scope: workerScope });
  await activated(registration);
  const { publicKey } = await pushApi.key();
  const existing = await registration.pushManager.getSubscription();
  const subscription = existing ?? (await registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(publicKey) as BufferSource }));
  const keys = subscription.toJSON().keys || {};
  const saved = await pushApi.add({ name, endpoint: subscription.endpoint, p256dh: keys.p256dh || "", auth: keys.auth || "" });
  return { subscription, channelId: saved.channel.id };
}
