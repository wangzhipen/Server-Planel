import { createRequire } from "node:module";
import path from "node:path";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.V11_SETTINGS_UI_BASE_URL || "http://127.0.0.1:4173").replace(/\/$/, "");
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const page = await browser.newPage();
const failures = [];
const saves = [];
let webhookLoaded = false;
page.on("pageerror", (error) => failures.push(error.message));

const json = (value) => ({ status: 200, contentType: "application/json", body: JSON.stringify(value) });
await page.route("**/api/v8/**", async (route) => {
  const request = route.request();
  const { pathname } = new URL(request.url());
  if (pathname === "/api/v8/session") {
    await route.fulfill(json({ success: true, user: { id: "notification-ui-admin", username: "Acceptance admin", role: "admin" } }));
    return;
  }
  if (pathname === "/api/v8/hosts") {
    await route.fulfill(json({ success: true, hosts: [] }));
    return;
  }
  if (pathname === "/api/v8/settings") {
    await route.fulfill(json({ success: true, settings: {} }));
    return;
  }
  if (pathname === "/api/v8/notifications/webhook" && request.method() === "GET") {
    await new Promise((resolve) => setTimeout(resolve, 1400));
    webhookLoaded = true;
    await route.fulfill(json({ success: true, settings: { enabled: true, endpoint: "http://127.0.0.1:9009/original", lastDeliveryStatus: "", lastDeliveryError: "" } }));
    return;
  }
  if (pathname === "/api/v8/notifications/webhook" && request.method() === "PUT") {
    const payload = request.postDataJSON();
    saves.push({ enabled: payload.enabled, endpointPath: new URL(payload.endpoint).pathname });
    await route.fulfill(json({ success: true, settings: { ...payload, lastDeliveryStatus: "", lastDeliveryError: "" } }));
    return;
  }
  await route.fulfill(json({ success: true, items: [], hosts: [], modules: [], notifications: [], tasks: [] }));
});

try {
  await page.goto(`${baseURL}/app/settings/notifications`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  try {
    await page.getByText(/本地 Webhook 投递|Local webhook delivery/i).waitFor({ state: "visible", timeout: 10_000 });
  } catch {
    console.error(`settings route did not render: url=${page.url()} body=${(await page.locator("body").innerText()).slice(0, 360)}`);
    throw new Error("Settings notification section did not render");
  }
  const checkbox = page.locator('input[type="checkbox"]').first();
  const endpoint = page.locator('input[type="url"]');
  const save = page.getByRole("button", { name: /^保存$|^Save$/i });
  const test = page.getByRole("button", { name: /发送测试事件|Send test event/i });
  if (!webhookLoaded && (!(await checkbox.isDisabled()) || !(await endpoint.isDisabled()) || !(await save.isDisabled()) || !(await test.isDisabled()))) {
    throw new Error("Webhook controls were editable before saved settings finished loading");
  }
  await page.getByRole("status").filter({ hasText: /正在读取 Webhook 设置|Loading webhook settings/i }).waitFor({ state: "visible", timeout: 3000 });
  await endpoint.waitFor({ state: "visible" });
  await page.waitForFunction(() => {
    const field = document.querySelector('input[type="url"]');
    return field && !field.disabled && field.value === "http://127.0.0.1:9009/original";
  }, { timeout: 10_000 });
  if (!webhookLoaded) throw new Error("delayed Webhook settings response did not finish");

  await endpoint.fill("http://127.0.0.1:9009/edited");
  const saveResponse = page.waitForResponse((response) => response.url().includes("/api/v8/notifications/webhook") && response.request().method() === "PUT");
  await save.click();
  await saveResponse;
  if (saves.length !== 1 || saves[0].endpointPath !== "/edited" || saves[0].enabled !== true) {
    throw new Error("saving after the delayed load did not preserve the user's edited endpoint");
  }
  if (failures.length) throw new Error(`page error: ${failures[0]}`);
  console.log("PASS delayed settings response → controls disabled → saved values loaded → user edit persisted");
} finally {
  await browser.close();
}
