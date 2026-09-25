import fs from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";
const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const credentialPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
const credentials = (await fs.readFile(credentialPath, "utf8")).split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
if (credentials.length < 2) throw new Error("temporary administrator credentials are unavailable");
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
const failures = [];
const result = { runtime: {}, hosts: [], pages: { overview: true, monitoring: true, services: true, processes: true, ports: true, network: true } };
function fail(message) { failures.push(message); }
async function checkSection(row, name, action) {
  try {
    await action();
    row[name] = true;
  } catch (error) {
    const message = `${row.connectionMode} ${name}: ${String(error?.message || error)}`;
    row.errors.push(message);
    fail(message);
  }
}
function hostsFrom(body) { return body?.hosts || body?.data?.hosts || []; }
function arrayValue(value) { return Array.isArray(value) ? value : []; }

async function browserAPI(pathname) {
  return page.evaluate(async (path) => {
    const response = await fetch(path, { credentials: "include", cache: "no-store" });
    let body = null;
    try { body = await response.json(); } catch {}
    return { status: response.status, body };
  }, pathname);
}
async function login() {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  const password = page.locator('input[type="password"]').first();
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(credentials[0]);
  await password.fill(credentials[1]);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForTimeout(300);
  if (await password.isVisible().catch(() => false)) throw new Error("temporary administrator login was rejected");
}
async function visitForResponse(host, section, method, routeCheck) {
  const expectedPath = `/app/hosts/${encodeURIComponent(host.id)}/${section}`;
  const pending = page.waitForResponse((response) => {
    const request = response.request();
    if (!response.url().includes(routeCheck) ||
      request.method() !== method ||
      !response.url().includes(encodeURIComponent(host.id))) return false;
    if (method !== "POST") return true;
    try {
      const payload = request.postDataJSON();
      const action = section === "network" ? "status" : "list";
      return payload?.area === section && payload?.action === action;
    } catch { return false; }
  }, { timeout: 25_000 });
  const navigation = await page.goto(`${baseURL}${expectedPath}`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  if (!navigation || navigation.status() >= 500 || !page.url().includes(`/app/hosts/${encodeURIComponent(host.id)}/`)) {
    throw new Error(`${section} workspace route did not render for selected host`);
  }
  const response = await pending;
  let body = null;
  try { body = await response.json(); } catch {}
  if (response.status() !== 200 || body?.success !== true) throw new Error(String(section) + " host-scoped request failed with HTTP " + response.status() + ": " + String(body?.message || "no safe error detail"));
  return body;
}
function operationPageMatches(response, hostId, area) {
  const request = response.request();
  if (request.method() !== "POST" || !response.url().includes(`/api/v8/hosts/${encodeURIComponent(hostId)}/operations/${area}`)) return false;
  try {
    const data = request.postDataJSON();
    return data?.area === area && (area !== "network" || data?.action === "status");
  } catch { return false; }
}

try {
  await login();
  const runtime = await browserAPI("/api/v8/runtime");
  if (runtime.status !== 200 || runtime.body?.success !== true) throw new Error("authenticated runtime identity unavailable");
  result.runtime.version = runtime.body.version || "";
  result.runtime.commit = runtime.body.commit || "";

  const hostResponse = await browserAPI("/api/v8/hosts");
  const hosts = hostsFrom(hostResponse.body).filter((host) => host?.id && host.enabled !== false);
  if (hostResponse.status !== 200 || hostResponse.body?.success !== true || hosts.length < 2) throw new Error("expected two enabled acceptance hosts");
  for (const host of hosts) {
    const row = { connectionMode: String(host.connectionMode || "unknown"), targetIsWeb01Agent: String(host.connectionMode || "").toLowerCase() === "agent" && String(host.address || "").trim() === "192.168.64.125", overview: false, monitoring: false, services: false, processes: false, ports: false, network: false, metrics: {}, serviceCount: 0, processCount: 0, portCount: 0, errors: [] };
    result.hosts.push(row);
    await checkSection(row, "overview", async () => {
      const workspace = await visitForResponse(host, "overview", "GET", `/api/v8/hosts/${encodeURIComponent(host.id)}/workspace`);
      if ((workspace.host?.id || workspace.workspace?.hostId || workspace.hostId) !== host.id) throw new Error("overview response host identity did not match URL");
    });

    await checkSection(row, "monitoring", async () => {
      const monitor = await visitForResponse(host, "monitoring", "GET", "/api/v8/monitoring/current");
      if (monitor?.hostId && monitor.hostId !== host.id) throw new Error("monitoring response hostId mismatch");
      const sample = monitor?.sample || monitor?.data;
      const quality = monitor?.status === "AVAILABLE" && monitor?.noData === false && monitor?.stale === false && Boolean(monitor?.sampleTime || sample?.capturedAt);
      const groups = {
        cpu: Boolean(sample?.cpu && Number(sample.cpu.cores) > 0),
        memory: Boolean(sample?.memory && Number(sample.memory.totalBytes) > 0),
        disk: arrayValue(sample?.disk).length > 0,
        network: arrayValue(sample?.network).length > 0,
        load: Boolean(sample?.load && sample.load.one !== undefined),
      };
      if (!quality || Object.values(groups).some((value) => !value)) {
        throw new Error("monitoring sample rejected: " + JSON.stringify({ status: monitor?.status, noData: monitor?.noData, stale: monitor?.stale, metrics: groups }));
      }
      row.metrics = groups;
    });

    await checkSection(row, "services", async () => {
      const services = await visitForResponse(host, "services", "GET", `/api/v8/hosts/${encodeURIComponent(host.id)}/services`);
      if (services.hostId !== host.id || !Array.isArray(services.services)) throw new Error("Services response was not scoped to current host");
      row.serviceCount = services.services.length;
    });

    await checkSection(row, "processes", async () => {
      const processBody = await visitForResponse(host, "processes", "POST", `/api/v8/hosts/${encodeURIComponent(host.id)}/operations/processes`);
      if (processBody.hostId !== host.id || processBody.area !== "processes") throw new Error("Processes response identity/action mismatch");
      const processRows = arrayValue(processBody.result?.processes);
      if (processRows.length === 0) throw new Error("Processes returned no real records");
      row.processCount = processRows.length;
    });

    await checkSection(row, "ports", async () => {
      const portsBody = await visitForResponse(host, "ports", "POST", `/api/v8/hosts/${encodeURIComponent(host.id)}/operations/ports`);
      if (portsBody.hostId !== host.id || portsBody.area !== "ports" || !Array.isArray(portsBody.result?.ports)) throw new Error("Ports response identity/action mismatch");
      row.portCount = portsBody.result.ports.length;
    });

    await checkSection(row, "network", async () => {
      const networkBody = await visitForResponse(host, "network", "POST", `/api/v8/hosts/${encodeURIComponent(host.id)}/operations/network`);
      if (networkBody.hostId !== host.id || networkBody.area !== "network") throw new Error("Network response identity/action mismatch");
    });

  }
} catch (error) {
  fail(String(error?.message || error));
} finally {
  await context.close().catch(() => {});
  await browser.close().catch(() => {});
}
const pass = failures.length === 0 && result.hosts.length >= 2 && result.hosts.some((host) => host.connectionMode.toLowerCase() === "direct") && result.hosts.some((host) => host.targetIsWeb01Agent) && result.hosts.every((host) => Object.entries(host).filter(([key]) => !["connectionMode", "targetIsWeb01Agent", "serviceCount", "processCount", "portCount", "metrics", "errors"].includes(key)).every(([, value]) => value === true));
console.log(JSON.stringify({ result: pass ? "PASS_REAL" : "FAIL_REAL", failure: failures.join("; "), evidence: result }));
if (!pass) process.exitCode = 1;
