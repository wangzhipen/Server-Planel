import fs from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_AGENT_HOST_ID || "host-7c863366-a9c8-49f2-95a8-d8b6dabb8a16";
const credentialPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
const expected = process.argv.includes("--expect-degraded") ? "degraded" : "available";
const credentials = (await fs.readFile(credentialPath, "utf8")).split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
if (credentials.length < 2) throw new Error("acceptance administrator credentials are unavailable");

const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
const errors = [];
page.on("pageerror", (error) => errors.push(error.message));

async function api(pathname) {
  return page.evaluate(async (target) => {
    const response = await fetch(target, { credentials: "include", cache: "no-store" });
    let body;
    try { body = await response.json(); } catch { body = null; }
    return { status: response.status, body };
  }, pathname);
}

try {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  const password = page.locator('input[type="password"]').first();
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(credentials[0]);
  await password.fill(credentials[1]);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForTimeout(400);
  if (await password.isVisible().catch(() => false)) throw new Error("acceptance administrator login was rejected");

  const [promResponse, currentResponse, overviewResponse] = await Promise.all([
    api("/api/v8/monitoring/prometheus/status"),
    api(`/api/v8/monitoring/current?hostId=${encodeURIComponent(hostId)}`),
    api("/api/v8/monitoring/overview"),
  ]);
  if ([promResponse, currentResponse, overviewResponse].some((result) => result.status !== 200 || result.body?.success !== true)) {
    throw new Error(`monitoring API failure: prometheus=${promResponse.status}, current=${currentResponse.status}, overview=${overviewResponse.status}`);
  }

  const prometheus = promResponse.body?.prometheus || {};
  const prometheusState = String(prometheus.state || "").toLowerCase();
  const current = currentResponse.body;
  const sample = current.sample || {};
  const overview = overviewResponse.body?.overview || {};
  const host = (overview.hosts?.items || []).find((item) => String(item.hostId) === hostId);
  if (!host) throw new Error("acceptance Agent host missing from authorized monitoring overview");

  if (expected === "degraded") {
    const valid = !["running", "available", "ready"].includes(prometheusState)
      && current.status === "DEGRADED" && current.errorCode === "PROMETHEUS_UNAVAILABLE"
      && current.noData === false && current.stale === false && current.source === "agent"
      && String(sample.connectionStatus || "").toLowerCase() === "online"
      && Number(sample.cpu?.usage) > 0 && Number(sample.memory?.usage) > 0
      && String(host.status).toLowerCase() === "online"
      && String(host.readiness).toLowerCase() === "degraded"
      && String(host.agentState).toLowerCase() === "online";
    if (!valid) throw new Error(`Prometheus outage corrupted host/sample state: prom=${prometheusState}, current=${current.status}/${current.errorCode}, noData=${current.noData}, stale=${current.stale}, host=${host.status}/${host.readiness}/${host.agentState}, cpu=${sample.cpu?.usage}, memory=${sample.memory?.usage}`);

    const monitorResponse = await page.goto(`${baseURL}/app/monitor?hostId=${encodeURIComponent(hostId)}`, { waitUntil: "domcontentloaded", timeout: 15_000 });
    await page.getByText(/数据：已降级|data:\s*degraded/i).first().waitFor({ state: "visible", timeout: 15_000 });
    const text = (await page.locator("body").innerText()).toLowerCase();
    if (!monitorResponse || monitorResponse.status() >= 500 || !/数据：已降级|data:\s*degraded/i.test(text)) {
      throw new Error(`monitoring UI did not show degraded state while Prometheus was unavailable: HTTP ${monitorResponse?.status()}, body=${text.slice(0, 900)}`);
    }
    console.log("PROMETHEUS_DEGRADED_PASS_REAL: Panel stayed healthy, Agent host stayed online, and real CPU/memory data was not replaced with zeros.");
  } else {
    const valid = ["running", "available", "ready"].includes(prometheusState)
      && current.status === "AVAILABLE" && current.noData === false && current.stale === false
      && current.source === "agent" && String(sample.connectionStatus || "").toLowerCase() === "online"
      && Number(sample.cpu?.usage) > 0 && Number(sample.memory?.usage) > 0
      && String(host.status).toLowerCase() === "online";
    if (!valid) throw new Error(`Prometheus recovery did not restore current metrics: prom=${prometheusState}, status=${current.status}, host=${host.status}, cpu=${sample.cpu?.usage}, memory=${sample.memory?.usage}`);
    console.log("PROMETHEUS_RECOVERY_PASS_REAL: Prometheus, Agent host, and current metrics recovered after restart.");
  }
  if (errors.length) throw new Error(`browser page error: ${errors[0]}`);
} finally {
  await browser.close();
}
