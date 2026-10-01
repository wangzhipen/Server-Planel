import path from "node:path";
import { createRequire } from "node:module";
import process from "node:process";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = "http://192.168.64.126:3302";
const hostId = process.env.PANEL_ACCEPTANCE_VM_ID || "";
const commit = process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT || "";
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();

try {
  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded" });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(process.env.PANEL_ACCEPTANCE_ADMIN_USER || "");
  await page.locator('input[type="password"]').first().fill(process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "");
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForURL(/\/app(?:\/|$)/, { timeout: 20000 });
  const result = await page.evaluate(async ({ hostId }) => {
    const response = await fetch(`/api/v8/hosts/${encodeURIComponent(hostId)}/operations/website`, {
      method: "POST", credentials: "include", headers: { "content-type": "application/json" },
      body: JSON.stringify({ area: "website", action: "list", confirm: true }),
    });
    const text = await response.text();
    let body;
    try { body = JSON.parse(text); } catch { body = { text: text.slice(0, 400) }; }
    return { status: response.status, success: body.success, hostId: body.hostId, result: body.result ?? body.output ?? body };
  }, { hostId });
  const serialized = JSON.stringify(result.result);
  const configs = [...new Set(serialized.match(/server-panel-vm-acceptance-[a-z0-9]+-invalid\.conf/g) || [])];
  const domains = configs.map((name) => name.replace(/^server-panel-/, "").replace(/-invalid\.conf$/, ".invalid").replace(/^(vm-acceptance-[a-z0-9]+)$/, "$1"));
  if (!hostId || !/^[0-9a-f]{40}$/.test(commit)) throw new Error("acceptance identity inputs missing");
  const capabilities = await page.evaluate(async ({ hostId }) => {
    const response = await fetch(`/api/v8/hosts/${encodeURIComponent(hostId)}/capabilities`, { credentials: "include" });
    const body = await response.json();
    return { status: response.status, mode: body.host?.connectionMode || body.connectionMode, agentStatus: body.agent?.status };
  }, { hostId });
  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/websites`, { waitUntil: "domcontentloaded" });
  if (domains[0]) await page.getByPlaceholder("example.com").fill(domains[0]);
  await page.waitForTimeout(12000);
  const pageState = await page.evaluate(() => ({
    actions: [...document.querySelectorAll("button")].map((button) => ({ text: (button.innerText || "").trim(), disabled: button.disabled })).filter((button) => /创建|更新|启用|停用|删除|create|update|enable|disable|delete/i.test(button.text)),
    notice: [...document.querySelectorAll('[role="alert"],p')].map((item) => (item.textContent || "").trim()).filter((value) => /ready|准备|权限|连接|offline|loading|加载|错误|失败/i.test(value)).slice(0, 10),
  }));
  console.log(JSON.stringify({ commit, hostId, status: result.status, success: result.success, acceptanceDomains: domains, configFiles: configs, capabilities, pageState }));
} finally {
  await context.close();
  await browser.close();
}
