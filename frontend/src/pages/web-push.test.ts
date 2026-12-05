import { describe, expect, it } from "vitest";
import { deviceLabel, insecureRegistration, keyBytes, pushSupport, untrustedPanel } from "./system/web-push";

describe("web push", () => {
  it("needs a trusted https page, a service worker and the push api", () => {
    expect(pushSupport({ isSecureContext: false, navigator: { serviceWorker: {} }, PushManager: {}, Notification: {} })).toBe("insecure");
    expect(pushSupport({ isSecureContext: true, navigator: {}, PushManager: {}, Notification: {} })).toBe("unsupported");
    expect(pushSupport({ isSecureContext: true, navigator: { serviceWorker: {} }, PushManager: {}, Notification: {} })).toBe("ok");
  });

  it("turns the base64url key into bytes", () => {
    expect(Array.from(keyBytes("AQID_-8"))).toEqual([1, 2, 3, 255, 239]);
  });

  it("names the device from its user agent", () => {
    expect(deviceLabel("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile/15E148 Safari/604.1")).toBe("iPhone Safari");
    expect(deviceLabel("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0 Safari/537.36 Edg/120.0")).toBe("Windows Edge");
    expect(deviceLabel("Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/120.0 Mobile Safari/537.36")).toBe("Android Chrome");
    expect(deviceLabel("curl/8")).toBe("Browser");
  });

  it("recognises a registration refused over the certificate", () => {
    expect(insecureRegistration({ name: "SecurityError", message: "x" })).toBe(true);
    expect(insecureRegistration(new Error("An SSL certificate error occurred when fetching the script."))).toBe(true);
    expect(insecureRegistration(new Error("network down"))).toBe(false);
  });
});

describe("untrusted panel certificate", () => {
  it("blocks push on a self-signed panel except on localhost", () => {
    expect(untrustedPanel({ selfSigned: true }, "server.example.com")).toBe(true);
    expect(untrustedPanel({ selfSigned: true }, "localhost")).toBe(false);
    expect(untrustedPanel({ selfSigned: false }, "panel.example.com")).toBe(false);
    expect(untrustedPanel(undefined, "panel.example.com")).toBe(false);
  });
});
