import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_HOST_ID || "";
const username = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "";
const password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
const expectedCommit = String(process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT || "").toLowerCase();
const expectedVersion = process.env.PANEL_ACCEPTANCE_EXPECT_VERSION || "";
const approvedImage = "public.ecr.aws/nginx/nginx:1.27.1";
if (!hostId || !username || !password || !/^[0-9a-f]{40}$/.test(expectedCommit)) throw new Error("acceptance inputs are incomplete");

const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext();
const page = await context.newPage();
const api = async url => page.evaluate(async url => { const response = await fetch(url, { credentials: "include", cache: "no-store" }); return { status: response.status, body: await response.json().catch(() => ({})) }; }, url);
try {
  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await page.locator('input[type="password"]').first().fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForURL(/\/app(?:\/|$)/, { timeout: 20000 });
  const runtimeResponse = await api("/api/v8/runtime");
  const runtime = runtimeResponse.body.manifest || runtimeResponse.body.runtime || runtimeResponse.body.data || runtimeResponse.body;
  const commit = String(runtime.commit || "").toLowerCase();
  if (runtimeResponse.status !== 200 || !(commit === expectedCommit || (commit.length >= 7 && expectedCommit.startsWith(commit))) || runtime.version !== expectedVersion) throw new Error("runtime identity mismatch");
  const hostResponse = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}`);
  const host = hostResponse.body.host;
  if (hostResponse.status !== 200 || host?.id !== hostId || !host.enabled || String(host.connectionMode).toLowerCase() !== "direct") throw new Error("target Direct SSH Host is not authorized and ready");
  await page.goto(`${base}/app/compose?hostId=${encodeURIComponent(hostId)}`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const policyDetails = page.locator("details").filter({ has: page.getByText(/管理员镜像与资源策略|administrator image and resource policy/i) });
  await policyDetails.locator("summary").click();
  const policyArea = page.getByLabel(/管理员镜像与资源策略|administrator image and resource policy/i);
  const read = page.getByRole("button", { name: /读取策略|read policy/i });
  const readPolicy = async () => {
    const responseWait = page.waitForResponse(response => response.request().method() === "POST" && new URL(response.url()).pathname === `/api/v8/hosts/${hostId}/docker`, { timeout: 30000 });
    await read.click();
    const response = await responseWait;
    const result = await response.json().catch(() => ({}));
    const output = result.response?.docker?.output;
    if (response.status() !== 200 || result.success !== true || typeof output !== "string") throw new Error(`product policy read failed: HTTP ${response.status()}`);
    const policy = JSON.parse(output);
    await page.waitForFunction(expected => {
      const area = document.querySelector("textarea[aria-label='管理员镜像与资源策略'], textarea[aria-label='Administrator image and resource policy']");
      try { return JSON.stringify(JSON.parse(area?.value || "")) === JSON.stringify(expected); } catch { return false; }
    }, policy, { timeout: 10000 });
    return policy;
  };
  const original = await readPolicy();
  if (!Array.isArray(original.images) || original.images.length > 32) throw new Error("current broker image policy is invalid or full");
  const before = original.images.slice();
  if (!original.images.includes(approvedImage)) original.images.push(approvedImage);
  if (original.images.length > 32) throw new Error("adding the verified official image would exceed the broker image limit");
  if (original.images.join("\n") !== before.join("\n")) {
    await policyArea.fill(JSON.stringify(original));
    await page.getByRole("button", { name: /保存策略|save policy/i }).click();
    await page.getByText(/操作已提交|Action submitted/i).first().waitFor({ state: "visible", timeout: 90000 });
  }
  const verified = await readPolicy();
  if (!verified?.images?.includes(approvedImage)) throw new Error("broker did not persist the administrator-approved official image");
  console.log(JSON.stringify({ result: "PASS", version: runtime.version, commit: runtime.commit, hostId, policyImageCountBefore: before.length, policyImageCountAfter: verified.images.length, officialImageApproved: verified.images.includes(approvedImage), policyBounds: { portMin: verified.portMin, portMax: verified.portMax, cpuMilli: verified.cpuMilli, memoryMiB: verified.memoryMiB } }));
} catch (error) {
  console.error(`App Center image policy: FAIL (${String(error?.message || error).replace(/(password|token|authorization|api[_ -]?key)\s*[:=]\s*\S+/gi, "$1=[redacted]").slice(0, 700)})`);
  process.exitCode = 1;
} finally {
  await context.close();
  await browser.close();
}
