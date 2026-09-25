import { createRequire } from "node:module";
import path from "node:path";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.V11_AI_UI_BASE_URL || "http://127.0.0.1:4173").replace(/\/$/, "");
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const page = await browser.newPage();
const chatRequests = [];
let scenario = "partial-failure";
page.on("pageerror", (error) => console.error(`PAGE_ERROR ${error.message}`));
let saw429 = false;
page.on("response", (response) => {
  if (new URL(response.url()).pathname === "/api/v8/ai/chat" && response.status() === 429) saw429 = true;
});

const json = (value) => ({ status: 200, contentType: "application/json", body: JSON.stringify(value) });
const sse = (events) => events.map((event) => `data: ${JSON.stringify(event)}\n\n`).join("");

await page.route("**/api/v8/**", async (route) => {
  const request = route.request();
  const url = new URL(request.url());
  const pathname = url.pathname;
  if (pathname === "/api/v8/ai/chat" && request.method() === "POST") {
    const payload = request.postDataJSON();
    chatRequests.push(payload);
    if (scenario === "partial-failure") {
      scenario = "success";
      await route.fulfill({ status: 200, contentType: "text/event-stream", body: sse([
        { type: "status", status: "provider_request" },
        { type: "delta", content: "partial answer" },
        { type: "error", message: "AI provider is unavailable" },
      ]) });
      return;
    }
    if (scenario === "tool-failure") {
      scenario = "quota-failure";
      await route.fulfill({ status: 200, contentType: "text/event-stream", body: sse([
        { type: "status", status: "tools_running" },
        { type: "tool.started", toolName: "docker.container.create" },
        { type: "error", message: "AI provider is unavailable" },
      ]) });
      return;
    }
    if (scenario === "quota-failure") {
      scenario = "done";
      await route.fulfill({
        status: 429,
        contentType: "application/json",
        body: JSON.stringify({ success: false, code: "AI_PROVIDER_QUOTA", message: "AI provider quota exceeded" }),
      });
      return;
    }
    await route.fulfill({ status: 200, contentType: "text/event-stream", body: sse([
      { type: "delta", content: "recovered answer" },
      { type: "done" },
    ]) });
    return;
  }
  if (pathname === "/api/v8/ai/conversations" && request.method() === "POST") {
    await route.fulfill(json({ success: true, conversation: { id: "conv-ai-fault-ui", title: "AI acceptance" } }));
    return;
  }
  if (pathname === "/api/v8/ai/providers") {
    await route.fulfill(json({ success: true, providers: [{ id: "provider-test", name: "Isolated test provider", model: "gpt-5.5", models: ["gpt-5.5"], enabled: true, hasKey: true }] }));
    return;
  }
  if (pathname === "/api/v8/ai/conversations") {
    await route.fulfill(json({ success: true, conversations: [] }));
    return;
  }
  if (pathname === "/api/v8/ai/memory") {
    await route.fulfill(json({ success: true, memories: [] }));
    return;
  }
  if (pathname === "/api/v8/hosts") {
    await route.fulfill(json({ success: true, hosts: [] }));
    return;
  }
  await route.fulfill(json({ success: true, items: [], hosts: [], modules: [], notifications: [], tasks: [] }));
});

try {
  await page.goto(`${baseURL}/app/ai`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByRole("button", { name: /打开 AI|open ai/i }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor({ state: "visible", timeout: 10000 });
  const input = dialog.locator("textarea").last();
  const submit = dialog.locator('form button[type="submit"]');

  await input.fill("explain the current service status");
  await submit.click();
  await page.getByText("partial answer", { exact: false }).waitFor({ state: "visible", timeout: 10000 });
  await dialog.getByRole("button", { name: /重试|retry/i }).click();
  await submit.click();
  await page.getByText("recovered answer", { exact: false }).waitFor({ state: "visible", timeout: 10000 });
  if (chatRequests.length !== 2) throw new Error(`ordinary retry chat calls=${chatRequests.length}`);
  if (chatRequests[0].requestId !== chatRequests[1].requestId) throw new Error("retry changed the idempotency requestId");
  if (chatRequests[1].messages.filter((message) => message.role === "user" && message.content === "explain the current service status").length !== 1) {
    throw new Error("retry sent a duplicate user prompt");
  }
  if (chatRequests[1].messages.some((message) => message.content.includes("partial answer"))) {
    throw new Error("retry sent failed partial assistant content back to the provider");
  }
  if (await dialog.getByText("explain the current service status", { exact: true }).count() !== 1) {
    throw new Error("retry rendered the same user turn more than once");
  }
  console.log("PASS partial stream failure → same-ID retry → one prompt → recovered answer");

  scenario = "tool-failure";
  await input.fill("create a test Docker container");
  await submit.click();
  await dialog.getByRole("alert").waitFor({ state: "visible", timeout: 10000 });
  if (await dialog.getByRole("button", { name: /重试|retry/i }).count() !== 0) {
    throw new Error("tool failure offered a blind retry");
  }
  console.log("PASS tool activity failure → task-check warning, no blind retry");

  await input.fill("ask a normal question after the operation warning");
  await submit.click();
  await dialog.getByText(/请求失败|request failed/i).waitFor({ state: "visible", timeout: 10000 });
  await dialog.getByRole("button", { name: /重试|retry/i }).waitFor({ state: "visible", timeout: 10000 });
  if (!saw429) {
    throw new Error("HTTP 429 did not leave a manual retry action");
  }
  console.log("PASS HTTP 429 → clear failure feedback and manual retry");
} finally {
  await browser.close();
}
