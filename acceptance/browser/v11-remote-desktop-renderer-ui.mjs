import { createRequire } from "node:module";
import path from "node:path";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.V11_DESKTOP_UI_BASE_URL || "http://127.0.0.1:4173").replace(/\/$/, "");
const hostId = "desktop-renderer-acceptance-host";
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const page = await browser.newPage();
let sessionCreateRequests = 0;
let statusHostIds = [];
page.on("pageerror", (error) => console.error(`PAGE_ERROR ${error.message}`));

const json = (value) => ({ status: 200, contentType: "application/json", body: JSON.stringify(value) });
await page.route("**/api/v8/**", async (route) => {
  const request = route.request();
  const url = new URL(request.url());
  const statusMatch = url.pathname.match(/^\/api\/v8\/hosts\/([^/]+)\/desktop\/status$/);
  if (url.pathname === "/api/v8/hosts" && request.method() === "GET") {
    await route.fulfill(json({ success: true, hosts: [{ id: hostId, name: "RDP acceptance host", address: "192.0.2.25", connectionMode: "agent" }] }));
    return;
  }
  if (statusMatch) {
    statusHostIds.push(decodeURIComponent(statusMatch[1]));
    await route.fulfill(json({
      success: true,
      hostId,
      agentOnline: true,
      relayOnline: true,
      recommendedProtocol: "rdp",
      target: { mode: "local", host: "127.0.0.1", port: 3389 },
      rdp: { supported: true, listener: true, serviceRunning: true, port: 3389 },
      vnc: { supported: false, listener: false, serviceRunning: false, port: 0 },
      desktopReady: true,
      state: "ready",
      reasonCode: "DESKTOP_READY",
    }));
    return;
  }
  if (url.pathname === `/api/v8/hosts/${hostId}/desktop/sessions` && request.method() === "POST") {
    sessionCreateRequests += 1;
    await route.fulfill({ status: 201, ...json({ success: true, session: { id: "unexpected-session", protocol: "rdp", websocketPath: "/ws/v8/desktop/unexpected-session" } }) });
    return;
  }
  await route.fulfill(json({ success: true, items: [], hosts: [], modules: [], notifications: [], tasks: [] }));
});

try {
  await page.goto(`${baseURL}/app/remote-desktop?hostId=${encodeURIComponent(hostId)}`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByText(/当前面板无法在浏览器中渲染|cannot render it in the browser/i).waitFor({ state: "visible", timeout: 10000 });
  const connect = page.getByRole("button", { name: /连接远程桌面|connect remote desktop/i });
  if (!(await connect.isDisabled())) throw new Error("AUTO unexpectedly enabled a session for unrenderable RDP");
  await page.getByRole("button", { name: /连接设置|connection settings/i }).click();
  const protocol = page.locator("select").filter({ has: page.locator('option[value="rdp"]') }).first();
  const rdpOption = protocol.locator('option[value="rdp"]');
  if (!(await rdpOption.evaluate((element) => element.disabled))) throw new Error("RDP protocol option was not disabled without a browser renderer");
  if (!statusHostIds.includes(hostId)) throw new Error("desktop status request did not use the selected hostId");
  if (sessionCreateRequests !== 0) throw new Error(`created ${sessionCreateRequests} RDP session(s) without a renderer`);
  console.log("PASS RDP advertised by host → renderer warning → AUTO connect blocked → no session request");
} finally {
  await browser.close();
}
