import { createRequire } from "node:module";
import path from "node:path";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.V11_AI_UI_BASE_URL || "http://127.0.0.1:4173").replace(/\/$/, "");
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const page = await browser.newPage();
const chatRequests = [];
let scenario = "partial-failure";
let pendingEnteredResolve;
let releasePending;
const pendingEntered = new Promise((resolve) => { pendingEnteredResolve = resolve; });
let cancelledChatRequest = false;
page.on("pageerror", (error) => console.error(`PAGE_ERROR ${error.message}`));
let saw429 = false;
page.on("response", (response) => {
  if (new URL(response.url()).pathname === "/api/v8/ai/chat" && response.status() === 429) saw429 = true;
});
page.on("requestfailed", (request) => {
  if (new URL(request.url()).pathname === "/api/v8/ai/chat") cancelledChatRequest = true;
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
    if (scenario === "provider-auth-failure") {
      scenario = "success";
      await route.fulfill({ status: 200, contentType: "text/event-stream", body: sse([
        { type: "error", code: "AI_PROVIDER_AUTH", message: "AI provider authentication failed" },
      ]) });
      return;
    }
    if (scenario === "provider-server-failure") {
      scenario = "success";
      await route.fulfill({ status: 200, contentType: "text/event-stream", body: sse([
        { type: "error", code: "AI_PROVIDER_UNAVAILABLE", message: "AI provider is unavailable" },
      ]) });
      return;
    }
    if (scenario === "provider-timeout") {
      scenario = "success";
      await route.fulfill({ status: 200, contentType: "text/event-stream", body: sse([
        { type: "error", code: "AI_PROVIDER_TIMEOUT", message: "AI provider request timed out" },
      ]) });
      return;
    }
    if (scenario === "pending") {
      scenario = "success";
      pendingEnteredResolve();
      await new Promise((resolve) => { releasePending = resolve; });
      try {
        await route.fulfill({ status: 200, contentType: "text/event-stream", body: sse([
          { type: "delta", content: "late response must be ignored" },
          { type: "done" },
        ]) });
      } catch {
        // Stopping the browser request can close the route before this test releases it.
      }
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

  async function verifyProviderFailure(nextScenario, prompt, expectedMessage) {
    scenario = nextScenario;
    await input.fill(prompt);
    await submit.click();
    await dialog.getByText(expectedMessage, { exact: false }).waitFor({ state: "visible", timeout: 10000 });
    if (await dialog.getByRole("button", { name: /重试|retry/i }).count() !== 1) {
      throw new Error(`${nextScenario} did not leave exactly one manual retry action`);
    }
    if (await dialog.getByText(/provider-secret|api[_ -]?key\s*[:=]/i).count() !== 0) {
      throw new Error(`${nextScenario} exposed provider details in the UI`);
    }
    await dialog.getByRole("button", { name: /重试|retry/i }).click();
    await submit.click();
    await page.getByText("recovered answer", { exact: false }).last().waitFor({ state: "visible", timeout: 10000 });
    console.log(`PASS ${nextScenario} → redacted user feedback → manual retry`);
  }

  await verifyProviderFailure("provider-auth-failure", "check provider authentication handling", /AI 服务认证失败|authentication failed/i);
  await verifyProviderFailure("provider-server-failure", "check provider server failure handling", /AI 服务不可用|provider is unavailable/i);
  await verifyProviderFailure("provider-timeout", "check provider first-byte timeout handling", /AI 服务连接超时|request timed out/i);

  scenario = "pending";
  const pendingPrompt = "wait, then cancel this response";
  await input.fill(pendingPrompt);
  await submit.click();
  await pendingEntered;
  await dialog.getByRole("button", { name: /停止生成|stop generating/i }).waitFor({ state: "visible", timeout: 5000 });
  await dialog.getByRole("status").first().waitFor({ state: "visible", timeout: 5000 });
  if (await dialog.getByText(pendingPrompt, { exact: true }).count() !== 1) {
    throw new Error("pending chat did not immediately render exactly one user message");
  }
  await page.getByText(/已等待\s*[1-9]\d*\s*秒|Waiting [1-9]\d* seconds/i).first().waitFor({ state: "visible", timeout: 4000 });
  const cancelled = page.waitForEvent("requestfailed", {
    predicate: (request) => new URL(request.url()).pathname === "/api/v8/ai/chat",
    timeout: 5000,
  });
  await dialog.getByRole("button", { name: /停止生成|stop generating/i }).click();
  await cancelled;
  releasePending?.();
  await dialog.getByText(/已停止|generation stopped/i).last().waitFor({ state: "visible", timeout: 5000 });
  if (!cancelledChatRequest) throw new Error("Stop did not abort the pending chat request");
  if (await dialog.getByText("late response must be ignored", { exact: false }).count() !== 0) {
    throw new Error("a late response was rendered after Stop");
  }
  if (await dialog.getByText(pendingPrompt, { exact: true }).count() !== 1) {
    throw new Error("Stop duplicated or removed the submitted prompt");
  }
  console.log("PASS immediate pending feedback + elapsed time + Stop abort + late response ignored");
} finally {
  releasePending?.();
  await browser.close();
}
