import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const instanceId = process.env.PANEL_ACCEPTANCE_VM_ID || "";
const username = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "";
const password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
const expectedCommit = String(process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT || "").toLowerCase();
const expectedVersion = process.env.PANEL_ACCEPTANCE_EXPECT_VERSION || "";
if (!instanceId || !username || !password || !/^[0-9a-f]{40}$/.test(expectedCommit)) throw new Error("acceptance inputs are incomplete");

const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext();
const page = await context.newPage();
const api = async url => page.evaluate(async url => {
  const response = await fetch(url, { credentials: "include", cache: "no-store" });
  return { status: response.status, body: await response.json().catch(() => ({})) };
}, url);
const fail = message => { throw new Error(message); };
const wait = ms => new Promise(resolve => setTimeout(resolve, ms));
try {
  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await page.locator('input[type="password"]').first().fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForURL(/\/app(?:\/|$)/, { timeout: 20000 });
  const runtimeResult = await api("/api/v8/runtime");
  const runtime = runtimeResult.body.manifest || runtimeResult.body.runtime || runtimeResult.body.data || runtimeResult.body;
  const liveCommit = String(runtime.commit || "").toLowerCase();
  if (runtimeResult.status !== 200 || !(liveCommit === expectedCommit || (liveCommit.length >= 7 && expectedCommit.startsWith(liveCommit))) || runtime.version !== expectedVersion) fail("runtime identity mismatch");
  const listResult = await api("/api/v8/vmlab/instances");
  const instances = listResult.body.instances || [];
  const instance = instances.find(item => item.id === instanceId);
  if (listResult.status !== 200 || !instance || !["ready", "running"].includes(instance.state)) fail("target disposable VM is not in a restorable live state");
  if (!instance.hostId) fail("VM already has no Host record; restore action can be used directly");
  const oldHost = await api(`/api/v8/hosts/${encodeURIComponent(instance.hostId)}`);
  const oldHostData = oldHost.body.host || {};
  if (oldHost.status === 200 && oldHostData.enabled && String(oldHostData.connectionMode).toLowerCase() === "direct") fail("Host is already available for direct SSH; no repair needed");
  if (![200, 403, 404].includes(oldHost.status)) fail(`unexpected Host read response: HTTP ${oldHost.status}`);

  await page.goto(`${base}/app/vmlab`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByText(instance.name, { exact: false }).first().waitFor({ state: "visible", timeout: 20000 });
  const dialogs = [];
  page.on("dialog", async dialog => { dialogs.push(dialog.message()); await dialog.accept(); });
  const removeButton = page.getByRole("button", { name: /仅移除主机记录|remove host record only/i });
  if (await removeButton.count() !== 1) fail("expected exactly one product Host-record repair action for the acceptance VM");
  await removeButton.click();
  let unlinked;
  for (let i = 0; i < 30; i++) {
    const refreshed = await api("/api/v8/vmlab/instances");
    unlinked = (refreshed.body.instances || []).find(item => item.id === instanceId);
    if (unlinked && !unlinked.hostId) break;
    await wait(1000);
  }
  if (!unlinked || unlinked.hostId) fail("product Host-record removal did not unlink the unavailable Host");
  const restoreButton = page.getByRole("button", { name: /恢复主机工作台|restore workspace host/i });
  if (await restoreButton.count() !== 1) fail("product VMLab page did not offer Host workspace restoration after unlink");
  await restoreButton.click();
  let restored;
  let hostResult;
  for (let i = 0; i < 40; i++) {
    const refreshed = await api("/api/v8/vmlab/instances");
    restored = (refreshed.body.instances || []).find(item => item.id === instanceId);
    if (restored?.hostId) {
      hostResult = await api(`/api/v8/hosts/${encodeURIComponent(restored.hostId)}`);
      if (hostResult.status === 200 && hostResult.body.host?.enabled && hostResult.body.host?.id === restored.hostId) break;
    }
    await wait(1500);
  }
  if (!restored?.hostId || hostResult?.status !== 200 || !hostResult.body.host?.enabled) fail("product Host restoration did not pass guest SSH verification or restore an enabled Host");
  const capabilities = await api(`/api/v8/hosts/${encodeURIComponent(restored.hostId)}/capabilities`);
  if (capabilities.status !== 200) fail(`restored Host capabilities are unavailable: HTTP ${capabilities.status}`);
  console.log(JSON.stringify({ result: "PASS", version: runtime.version, commit: runtime.commit, instanceId, previousHostStatus: oldHost.status, previousHostEnabled: oldHostData.enabled, previousConnectionMode: oldHostData.connectionMode, hostId: restored.hostId, state: restored.state, hostEnabled: hostResult.body.host.enabled, connectionMode: hostResult.body.host.connectionMode, capabilitiesStatus: capabilities.status, productConfirmations: dialogs.length }));
} catch (error) {
  console.error(`VMLab Host repair: FAIL (${String(error?.message || error).replace(/(password|token|authorization|api[_ -]?key)\s*[:=]\s*\S+/gi, "$1=[redacted]").slice(0, 800)})`);
  process.exitCode = 1;
} finally {
  await context.close();
  await browser.close();
}
