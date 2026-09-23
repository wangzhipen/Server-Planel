import fs from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_AGENT_HOST_ID || "host-7c863366-a9c8-49f2-95a8-d8b6dabb8a16";
const credentialPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
const expected = process.argv.includes("--expect-offline") ? "offline" : "online";
const timeoutMs = Number(process.env.PANEL_ACCEPTANCE_AGENT_TIMEOUT_MS || 150_000);
const intervalMs = 5_000;
const credentials = (await fs.readFile(credentialPath, "utf8")).split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
if (credentials.length < 2) throw new Error("acceptance administrator credentials are unavailable");

const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
const errors = [];
page.on("pageerror", (error) => errors.push(error.message));

async function request(url) {
  return page.evaluate(async (target) => {
    const response = await fetch(target, { credentials: "include", cache: "no-store" });
    let body;
    try { body = await response.json(); } catch { body = null; }
    return { status: response.status, body };
  }, url);
}

function agentStatus(body) {
  const candidates = [body?.status, body?.agent?.status, body?.capabilities?.status, body?.data?.status, body?.data?.agent?.status];
  return String(candidates.find((value) => value != null) || "").toLowerCase();
}

try {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  const password = page.locator('input[type="password"]').first();
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(credentials[0]);
  await password.fill(credentials[1]);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForTimeout(400);
  if (await password.isVisible().catch(() => false)) throw new Error("acceptance administrator login was rejected");

  const deadline = Date.now() + timeoutMs;
  let capabilities;
  let current;
  let observedStatus = "";
  do {
    const [capResponse, currentResponse] = await Promise.all([
      request(`/api/v8/hosts/${encodeURIComponent(hostId)}/capabilities`),
      request(`/api/v8/monitoring/current?hostId=${encodeURIComponent(hostId)}`),
    ]);
    if (capResponse.status !== 200 || currentResponse.status !== 200 || capResponse.body?.success !== true || currentResponse.body?.success !== true) {
      throw new Error(`V8 acceptance API failed: capabilities=${capResponse.status}, monitoring=${currentResponse.status}`);
    }
    capabilities = capResponse.body;
    current = currentResponse.body;
    observedStatus = agentStatus(capabilities);
    if (observedStatus === expected) break;
    if (Date.now() >= deadline) throw new Error(`Agent liveness timeout: expected ${expected}, last observed ${observedStatus || "unknown"}`);
    await new Promise((resolve) => setTimeout(resolve, intervalMs));
  } while (true);

  const sample = current.sample && typeof current.sample === "object" ? current.sample : {};
  const metricKeys = Object.keys(sample).filter((key) => ["cpu", "memory", "disk", "network", "load"].includes(key));
  if (expected === "offline") {
    const validQuality = current.status === "DEGRADED" && current.stale === true && current.noData === true && current.errorCode === "AGENT_OFFLINE" && current.monitoringState === "OFFLINE";
    if (!validQuality || metricKeys.length !== 0) {
      throw new Error(`offline monitoring exposed current data: status=${current.status}, stale=${current.stale}, noData=${current.noData}, errorCode=${current.errorCode}, metricKeys=${metricKeys.join(",")}`);
    }
    console.log("AGENT_OFFLINE_PASS_REAL: heartbeat expired; current metrics withheld and monitoring marked degraded/stale.");
  } else {
    const validSample = current.source === "agent" && current.status === "AVAILABLE" && current.noData === false && metricKeys.length > 0;
    if (!validSample) throw new Error(`online telemetry is not current: source=${current.source}, status=${current.status}, noData=${current.noData}`);
    console.log("AGENT_RECONNECT_PASS_REAL: heartbeat and current Agent telemetry are available after restart.");
  }
  if (errors.length) throw new Error(`browser page errors: ${errors[0]}`);
} finally {
  await browser.close();
}
