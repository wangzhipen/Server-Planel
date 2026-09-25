import fs from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { spawn } from "node:child_process";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const observerURL = new URL(process.env.PANEL_ACCEPTANCE_RECEIVER_OBSERVER_URL || "http://127.0.0.1/");
const webhookPort = Number(process.env.PANEL_ACCEPTANCE_RECEIVER_PORT || "");
const dockerImage = process.env.PANEL_ACCEPTANCE_DOCKER_IMAGE || "docker.m.daocloud.io/library/nginx:1.13.12-alpine";
const credentialPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
if (observerURL.protocol !== "http:" || !["127.0.0.1", "::1", "[::1]"].includes(observerURL.hostname) || !observerURL.port || observerURL.pathname !== "/__observer/events" || observerURL.username || observerURL.password || observerURL.search || observerURL.hash) {
  throw new Error("PANEL_ACCEPTANCE_RECEIVER_OBSERVER_URL must be a loopback-only SSH local forward");
}
if (!Number.isInteger(webhookPort) || webhookPort < 1 || webhookPort > 65535) throw new Error("PANEL_ACCEPTANCE_RECEIVER_PORT is invalid");
const credentials = (await fs.readFile(credentialPath, "utf8")).split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
if (credentials.length < 2) throw new Error("temporary administrator credentials are unavailable");
const [username, password] = credentials;

const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
let previousSettings;
let webhookChanged = false;
let passed = false;

async function api(pathname, options = {}) {
  return page.evaluate(async ({ pathname, options }) => {
    const response = await fetch(pathname, {
      credentials: "include",
      cache: "no-store",
      ...options,
      headers: { "content-type": "application/json", ...(options.headers || {}) },
    });
    let body;
    try { body = await response.json(); } catch { body = null; }
    return { status: response.status, body };
  }, { pathname, options });
}

async function readSettings() {
  const result = await api("/api/v8/notifications/webhook");
  if (result.status !== 200 || result.body?.success !== true) throw new Error("could not read Webhook settings");
  return result.body.settings;
}

async function saveFromSettingsPage(settings) {
  await page.goto(`${baseURL}/app/settings/notifications`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  await page.getByText(/本地 Webhook 投递|Local webhook delivery/i).waitFor({ state: "visible", timeout: 10_000 });
  await page.waitForFunction(() => {
    const enabled = document.querySelector('input[type="checkbox"]');
    const endpoint = document.querySelector('input[type="url"]');
    return enabled && endpoint && !enabled.disabled && !endpoint.disabled;
  }, { timeout: 10_000 });
  const enabled = page.locator('input[type="checkbox"]').first();
  const endpoint = page.locator('input[type="url"]').first();
  if (await enabled.isChecked() !== settings.enabled) await enabled.click();
  await endpoint.fill(settings.endpoint);
  const responsePromise = page.waitForResponse((response) => response.url().includes("/api/v8/notifications/webhook") && response.request().method() === "PUT", { timeout: 15_000 });
  await page.getByRole("button", { name: /^保存$|^Save$/i }).click();
  const response = await responsePromise;
  let body;
  try { body = await response.json(); } catch { body = null; }
  if (response.status() !== 200 || body?.success !== true) throw new Error(`Settings page Webhook save returned HTTP ${response.status()}`);
  const persisted = await readSettings();
  if (persisted.enabled !== settings.enabled || persisted.endpoint !== settings.endpoint) throw new Error("Webhook setting did not persist after the Settings save");
}

function runAcceptanceScript(scriptPath, overrides = {}) {
  return new Promise((resolve, reject) => {
    const childEnv = { ...process.env, ...overrides, PANEL_ACCEPTANCE_BASE_URL: baseURL };
    delete childEnv.PANEL_ACCEPTANCE_SKIP_SOFTWARE;
    const child = spawn(process.execPath, [scriptPath], { cwd: process.cwd(), env: childEnv, windowsHide: true });
    let stdout = "";
    let stderr = "";
    child.stdout.setEncoding("utf8").on("data", (chunk) => { stdout += chunk; });
    child.stderr.setEncoding("utf8").on("data", (chunk) => { stderr += chunk; });
    child.once("error", reject);
    child.once("close", (code) => {
      if (code !== 0) return reject(new Error(`${scriptPath} failed (${code}): ${(stderr || stdout).slice(-1800)}`));
      const jsonLines = stdout.split(/\r?\n/).filter((line) => line.trim().startsWith("{"));
      let result;
      for (const line of jsonLines) {
        try { result = JSON.parse(line); } catch { /* ignore progress lines */ }
      }
      if (!result) return reject(new Error(`${scriptPath} did not return structured acceptance evidence`));
      resolve({ result, stdout });
    });
  });
}

async function waitForTaskEvents(taskIds) {
  let events = [];
  for (let attempt = 0; attempt < 80; attempt += 1) {
    const response = await fetch(observerURL, { headers: { accept: "application/json" }, signal: AbortSignal.timeout(3000), cache: "no-store" });
    if (!response.ok) throw new Error(`loopback observer returned HTTP ${response.status}`);
    const body = await response.json();
    if (!Array.isArray(body?.events)) throw new Error("loopback observer omitted events");
    events = body.events;
    const matched = taskIds.filter((id) => events.some((event) =>
      event?.eventId === `task:${id}:success` && event?.eventType === "task.success" && event?.taskId === id && String(event?.status).toLowerCase() === "success",
    ));
    if (matched.length === taskIds.length) return events;
    await new Promise((resolve) => setTimeout(resolve, 250));
  }
  const missing = taskIds.filter((id) => !events.some((event) => event?.eventId === `task:${id}:success`));
  throw new Error(`loopback receiver missed terminal events for ${missing.length} successful Tasks`);
}

async function webhookAuditFor(taskIds) {
  const events = [];
  for (let offset = 0; offset < 10_000; offset += 500) {
    const response = await api(`/api/v8/audit?limit=500&offset=${offset}&action=${encodeURIComponent("notification.webhook.delivery")}`);
    if (response.status !== 200 || response.body?.success !== true || !Array.isArray(response.body?.events)) throw new Error("Audit delivery query failed");
    events.push(...response.body.events);
    if (!response.body.hasMore) break;
  }
  const missing = taskIds.filter((id) => !events.some((event) => event.target === `task:${id}` && String(event.outcome).toLowerCase() === "success"));
  if (missing.length) throw new Error(`Audit has no successful Task delivery rows for ${missing.length} Tasks`);
}

try {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  const passwordInput = page.locator('input[type="password"]').first();
  await passwordInput.fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForTimeout(500);
  if (await passwordInput.isVisible().catch(() => false)) throw new Error("temporary administrator login was rejected");

  previousSettings = await readSettings();
  if (previousSettings.enabled && previousSettings.endpoint && !/^http:\/\/(127\.0\.0\.1|\[?::1\]?):\d+\//.test(previousSettings.endpoint)) {
    throw new Error("saved Webhook endpoint is not loopback; refusing to replace an unrelated setting");
  }
  webhookChanged = true;
  const endpoint = `http://127.0.0.1:${webhookPort}/events`;
  await saveFromSettingsPage({ enabled: true, endpoint });

  const softwareRun = await runAcceptanceScript("acceptance/browser/v11-software-backup-real.mjs");
  const softwareTasks = softwareRun.result?.software?.taskIds;
  const backupTaskId = String(softwareRun.result?.backup?.taskId || "");
  if (!Array.isArray(softwareTasks) || softwareTasks.length !== 2 || !backupTaskId || softwareTasks.some((task) => !task.id || !["install", "uninstall"].includes(task.operation))) {
    throw new Error("Software/Backup browser run omitted completed Task IDs");
  }
  const domainTasks = [...softwareTasks.map((task) => ({ id: String(task.id), kind: `software.${task.operation}` })), { id: backupTaskId, kind: "backup.create" }];

  const dockerRun = await runAcceptanceScript("acceptance/browser/v11-docker-real.mjs", {
    PANEL_ACCEPTANCE_DOCKER_IMAGE: dockerImage,
    PANEL_ACCEPTANCE_DOCKER_EXPECTED_HOST: "192.168.64.125",
  });
  const dockerTasks = dockerRun.result?.tasks;
  if (!Array.isArray(dockerTasks) || !dockerTasks.some((task) => task.label === "create") || !dockerTasks.some((task) => task.label === "remove")) {
    throw new Error("Docker browser run omitted its real lifecycle Tasks");
  }
  domainTasks.push(...dockerTasks.map((task) => ({ id: String(task.id), kind: `docker.${task.label}` })));
  if (dockerTasks.some((task) => !task.id || !["success", "succeeded", "completed"].includes(String(task.status || "").toLowerCase()))) {
    throw new Error("a Docker Task was not reported successful by its product acceptance runner");
  }

  const observed = await waitForTaskEvents(domainTasks.map((task) => task.id));
  await webhookAuditFor(domainTasks.map((task) => task.id));
  const exact = domainTasks.map((task) => ({ ...task, eventId: `task:${task.id}:success`, observed: observed.some((event) => event?.eventId === `task:${task.id}:success`) }));
  console.log(JSON.stringify({ result: "PASS_REAL", tasks: exact }));
  passed = true;
} finally {
  if (webhookChanged && previousSettings) {
    try {
      const restored = await api("/api/v8/notifications/webhook", {
        method: "PUT",
        body: JSON.stringify({ enabled: Boolean(previousSettings.enabled), endpoint: String(previousSettings.endpoint || "") }),
      });
      if (restored.status !== 200 || restored.body?.success !== true) throw new Error("Webhook setting restoration was rejected");
      const current = await readSettings();
      if (current.enabled !== Boolean(previousSettings.enabled) || current.endpoint !== String(previousSettings.endpoint || "")) throw new Error("Webhook setting restoration did not persist");
      console.log("WEBHOOK_SETTINGS_RESTORED=PASS");
    } catch (error) {
      passed = false;
      console.error(`WEBHOOK_SETTINGS_RESTORED=FAIL (${String(error?.message || error)})`);
    }
  }
  await browser.close();
}
if (!passed) process.exitCode = 1;
