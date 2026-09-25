import fs from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const portArg = process.argv.find((arg) => arg.startsWith("--receiver-port="));
const receiverPort = Number(portArg?.split("=")[1] || 0);
if (!Number.isInteger(receiverPort) || receiverPort < 1 || receiverPort > 65535) {
  throw new Error("pass the temporary loopback receiver port with --receiver-port=<port>");
}
const receiverObserverURL = new URL(process.env.PANEL_ACCEPTANCE_RECEIVER_OBSERVER_URL || "http://127.0.0.1/");
if (receiverObserverURL.protocol !== "http:" || !["127.0.0.1", "::1", "[::1]"].includes(receiverObserverURL.hostname) || !receiverObserverURL.port || receiverObserverURL.pathname !== "/__observer/events" || receiverObserverURL.username || receiverObserverURL.password || receiverObserverURL.search || receiverObserverURL.hash) {
  throw new Error("PANEL_ACCEPTANCE_RECEIVER_OBSERVER_URL must target a loopback-only SSH forward");
}

const credentialPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
const credentials = (await fs.readFile(credentialPath, "utf8")).split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
if (credentials.length < 2) throw new Error("temporary administrator credentials are unavailable");
const [username, password] = credentials;
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
let previousSettings;
let temporarySettingsApplied = false;
let artifactId = "";
let failed = false;
let failureMessage = "";
const evidence = { webhookTest: false, taskId: "", taskStatus: "", taskEventStatus: "", receiverTaskEventId: "", receiverFailure: false, redirectRejected: false, connectionRefused: false, receiverTimeout: false, nonLoopbackRejected: false, anonymousRejected: false, audit: false, artifactRemoved: false, settingsRestored: false };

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

async function webhookSettings() {
  const response = await api("/api/v8/notifications/webhook");
  if (response.status !== 200 || response.body?.success !== true) throw new Error("Webhook settings could not be read");
  return response.body.settings;
}

async function saveWebhookFromPage(enabled, endpoint) {
  await page.goto(`${baseURL}/app/settings/notifications`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  await page.getByText(/本地 Webhook 投递|Local webhook delivery/i).waitFor({ state: "visible", timeout: 10_000 });
  await page.waitForFunction(() => {
    const checkbox = document.querySelector('input[type="checkbox"]');
    const endpoint = document.querySelector('input[type="url"]');
    return checkbox && !checkbox.disabled && endpoint && !endpoint.disabled;
  }, { timeout: 10_000 });
  const checkbox = page.locator('input[type="checkbox"]').first();
  if (await checkbox.isChecked() !== enabled) await checkbox.click();
  await page.locator('input[type="url"]').fill(endpoint);
  const saveResponse = page.waitForResponse((response) => response.url().includes("/api/v8/notifications/webhook") && response.request().method() === "PUT");
  await page.getByRole("button", { name: /^保存$|^Save$/i }).click();
  const saved = await saveResponse;
  let saveBody;
  try { saveBody = await saved.json(); } catch { saveBody = null; }
  if (saved.status() !== 200 || saveBody?.success !== true) throw new Error(`Webhook settings save failed with HTTP ${saved.status()}`);
  for (let i = 0; i < 20; i += 1) {
    const settings = await webhookSettings();
    if (settings.enabled === enabled && settings.endpoint === endpoint) return settings;
    await page.waitForTimeout(150);
  }
  throw new Error("Webhook settings did not persist after saving from Settings");
}

async function sendTestEvent(expectedStatus) {
  const before = await webhookSettings();
  await page.getByRole("button", { name: /发送测试事件|Send test event/i }).click();
  for (let i = 0; i < 30; i += 1) {
    const settings = await webhookSettings();
    if (settings.lastDeliveryStatus === expectedStatus && settings.lastDeliveryAt && settings.lastDeliveryAt !== before.lastDeliveryAt) return settings;
    await page.waitForTimeout(150);
  }
  throw new Error(`Webhook delivery did not reach ${expectedStatus}`);
}

async function receiverEvents() {
  const response = await fetch(receiverObserverURL, { headers: { accept: "application/json" }, signal: AbortSignal.timeout(3000), cache: "no-store" });
  if (!response.ok) throw new Error(`loopback receiver observer returned HTTP ${response.status}`);
  const body = await response.json();
  if (!Array.isArray(body?.events)) throw new Error("loopback receiver observer omitted its event list");
  return body.events;
}

async function auditEventsForAction(action) {
  const events = [];
  for (let offset = 0; offset < 10_000; offset += 500) {
    const response = await api(`/api/v8/audit?limit=500&offset=${offset}&action=${encodeURIComponent(action)}`);
    if (response.status !== 200 || response.body?.success !== true || !Array.isArray(response.body?.events)) {
      throw new Error(`Audit could not list ${action} events`);
    }
    events.push(...response.body.events);
    if (!response.body.hasMore) return events;
  }
  throw new Error(`Audit pagination limit reached while reading ${action}`);
}

async function taskDetails(taskId) {
  const response = await api(`/api/v8/tasks/${encodeURIComponent(taskId)}`);
  if (response.status !== 200 || response.body?.success === false) throw new Error("Task Center could not read the acceptance task");
  return response.body?.task || response.body?.data || response.body;
}

async function waitForTerminalTask(taskId) {
  const terminal = new Set(["success", "succeeded", "completed", "failed", "cancelled", "canceled", "interrupted"]);
  for (let i = 0; i < 180; i += 1) {
    const task = await taskDetails(taskId);
    const status = String(task?.status || task?.state || "").toLowerCase();
    if (terminal.has(status)) return { task, status };
    await page.waitForTimeout(250);
  }
  throw new Error("acceptance backup task did not reach a terminal state");
}

async function restoreSettings() {
  if (!previousSettings) return;
  const saveResult = await api("/api/v8/notifications/webhook", {
    method: "PUT",
    body: JSON.stringify({ enabled: Boolean(previousSettings.enabled), endpoint: String(previousSettings.endpoint || "") }),
  });
  if (saveResult.status !== 200 || saveResult.body?.success !== true) throw new Error("original Webhook settings could not be restored");
  const restored = await webhookSettings();
  evidence.settingsRestored = restored.enabled === Boolean(previousSettings.enabled) && restored.endpoint === String(previousSettings.endpoint || "");
  if (!evidence.settingsRestored) throw new Error("original Webhook settings were not restored");
}

try {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  const passwordInput = page.locator('input[type="password"]').first();
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await passwordInput.fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForTimeout(500);
  if (await passwordInput.isVisible().catch(() => false)) throw new Error("temporary administrator login was rejected");

  previousSettings = await webhookSettings();
  const eventEndpoint = `http://127.0.0.1:${receiverPort}/events`;
  const failedEndpoint = `http://127.0.0.1:${receiverPort}/fail`;
  temporarySettingsApplied = true;
  await saveWebhookFromPage(true, eventEndpoint);
  const eventsBeforeTest = await receiverEvents();
  const testStatus = await sendTestEvent("success");
  const eventsAfterTest = await receiverEvents();
  const priorTestIds = new Set(eventsBeforeTest.map((event) => String(event?.eventId || "")));
  const receivedTestEvent = eventsAfterTest.find((event) => event?.eventType === "notification.test" && event?.status === "test" && event?.source === "settings" && !priorTestIds.has(String(event?.eventId || "")));
  evidence.webhookTest = testStatus.lastDeliveryStatus === "success" && Boolean(receivedTestEvent);
  if (!evidence.webhookTest) throw new Error("the receiver did not observe this Settings test event");

  const source = {
    id: `acceptance-notification-${Date.now()}`,
    kind: "files",
    hostId: "",
    name: "V1.1 notification acceptance source",
    path: "/var/lib/server-panel/backups/acceptance-source",
    engine: "",
    port: 0,
    database: "",
    credentialId: "",
    applicationInstanceId: "",
    includes: [],
    excludes: [],
  };
  const preflight = await api("/api/v8/backups/preflight", { method: "POST", body: JSON.stringify({ source, storageId: "local" }) });
  if (preflight.status !== 200 || preflight.body?.success !== true || String(preflight.body.status).toUpperCase() !== "PASS") {
    throw new Error("the tiny acceptance-only backup source no longer passes preflight");
  }
  const planned = await api("/api/v8/backups/plans", { method: "POST", body: JSON.stringify({ source, storageId: "local" }) });
  if (planned.status !== 200 || planned.body?.success !== true || planned.body?.plan?.canExecute !== true) {
    throw new Error("Task Center backup plan was not executable");
  }
  const created = await api("/api/v8/backups/artifacts", {
    method: "POST",
    body: JSON.stringify({ source, planId: String(planned.body.plan.id), storageId: "local", policyId: "", confirm: true, idempotencyKey: `acceptance-notification-${Date.now()}` }),
  });
  if (![201, 202].includes(created.status) || created.body?.success !== true) throw new Error(`backup task submission failed with HTTP ${created.status}`);
  artifactId = String(created.body?.artifact?.id || "");
  evidence.taskId = String(created.body?.task?.id || "");
  if (!artifactId || !evidence.taskId) throw new Error("backup response omitted its artifact or Task Center id");

  const { status } = await waitForTerminalTask(evidence.taskId);
  evidence.taskStatus = status;
  if (!["success", "succeeded", "completed"].includes(status)) {
    throw new Error(`acceptance backup Task ended as ${status}; only a verified successful backup can pass this acceptance`);
  }
  let delivered = null;
  for (let i = 0; i < 60; i += 1) {
    const current = await webhookSettings();
    if (current.lastDeliveryStatus && current.lastDeliveryAt && current.lastDeliveryAt !== testStatus.lastDeliveryAt) {
      delivered = current;
      break;
    }
    await page.waitForTimeout(250);
  }
  if (!delivered || delivered.lastDeliveryStatus !== "success") throw new Error("terminal Task event was not accepted by the local receiver");
  const observedTaskEvent = (await receiverEvents()).find((event) =>
    event?.eventId === `task:${evidence.taskId}:success` &&
    event?.eventType === "task.success" &&
    event?.taskId === evidence.taskId &&
    String(event?.status).toLowerCase() === "success",
  );
  if (!observedTaskEvent) throw new Error("loopback receiver did not observe the exact successful terminal event for this Task ID");
  evidence.taskEventStatus = String(observedTaskEvent.status).toLowerCase();
  evidence.receiverTaskEventId = String(observedTaskEvent.eventId);

  await saveWebhookFromPage(true, failedEndpoint);
  const failedStatus = await sendTestEvent("failed");
  const visibleFailure = await page.getByRole("status").filter({ hasText: /投递失败|delivery failed/i }).isVisible().catch(() => false);
  if (failedStatus.lastDeliveryStatus !== "failed" || !visibleFailure || !String(failedStatus.lastDeliveryError || "").includes("503")) {
    throw new Error("receiver HTTP 503 was not shown as a failed delivery");
  }
  if (String(failedStatus.lastDeliveryError).includes(eventEndpoint) || String(failedStatus.lastDeliveryError).includes(failedEndpoint) || String(failedStatus.lastDeliveryError).includes(password)) {
    throw new Error("Webhook failure feedback exposed a URL or credential");
  }
  evidence.receiverFailure = true;

  const redirectEndpoint = `http://127.0.0.1:${receiverPort}/redirect`;
  await saveWebhookFromPage(true, redirectEndpoint);
  const beforeRedirect = await receiverEvents();
  const redirectStatus = await sendTestEvent("failed");
  const redirectVisibleFailure = await page.getByRole("status").filter({ hasText: /投递失败|delivery failed/i }).isVisible().catch(() => false);
  const afterRedirect = await receiverEvents();
  if (redirectStatus.lastDeliveryStatus !== "failed" || !redirectVisibleFailure || !String(redirectStatus.lastDeliveryError || "").includes("302") || afterRedirect.length !== beforeRedirect.length) {
    throw new Error("Webhook redirect was followed or not reported as a failed delivery");
  }
  if (String(redirectStatus.lastDeliveryError).includes(redirectEndpoint) || String(redirectStatus.lastDeliveryError).includes(password)) {
    throw new Error("Webhook redirect failure feedback exposed an endpoint or credential");
  }
  evidence.redirectRejected = true;

  const refusedEndpoint = "http://127.0.0.1:1/events";
  await saveWebhookFromPage(true, refusedEndpoint);
  const refusedStatus = await sendTestEvent("failed");
  const visibleRefusedFailure = await page.getByRole("status").filter({ hasText: /投递失败|delivery failed/i }).isVisible().catch(() => false);
  if (refusedStatus.lastDeliveryStatus !== "failed" || refusedStatus.lastDeliveryError !== "receiver connection failed" || !visibleRefusedFailure) {
    throw new Error("a loopback connection refusal was not shown as a safe failed delivery");
  }
  evidence.connectionRefused = true;

  const timeoutEndpoint = `http://127.0.0.1:${receiverPort}/timeout`;
  await saveWebhookFromPage(true, timeoutEndpoint);
  const beforeTimeout = await receiverEvents();
  const timeoutStatus = await sendTestEvent("failed");
  const visibleTimeoutFailure = await page.getByRole("status").filter({ hasText: /投递失败|delivery failed/i }).isVisible().catch(() => false);
  const afterTimeout = await receiverEvents();
  if (timeoutStatus.lastDeliveryStatus !== "failed" || timeoutStatus.lastDeliveryError !== "receiver timed out" || !visibleTimeoutFailure || afterTimeout.length !== beforeTimeout.length) {
    throw new Error("a slow local receiver did not time out safely without a late or duplicate event");
  }
  if (String(timeoutStatus.lastDeliveryError).includes(timeoutEndpoint) || String(timeoutStatus.lastDeliveryError).includes(password)) {
    throw new Error("Webhook timeout feedback exposed an endpoint or credential");
  }
  evidence.receiverTimeout = true;

  const nonLoopbackEndpoint = `http://192.168.64.125:${receiverPort}/events`;
  const nonLoopbackSave = await api("/api/v8/notifications/webhook", {
    method: "PUT",
    body: JSON.stringify({ enabled: true, endpoint: nonLoopbackEndpoint }),
  });
  const unchangedSettings = await webhookSettings();
  if (nonLoopbackSave.status !== 400 || nonLoopbackSave.body?.success !== false || unchangedSettings.endpoint !== timeoutEndpoint || unchangedSettings.enabled !== true || JSON.stringify(nonLoopbackSave.body).includes(nonLoopbackEndpoint)) {
    throw new Error("non-loopback Webhook configuration was not rejected without changing the saved setting");
  }
  evidence.nonLoopbackRejected = true;

  const anonymousContext = await browser.newContext({ ignoreHTTPSErrors: true });
  try {
    const anonymousPage = await anonymousContext.newPage();
    await anonymousPage.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20_000 });
    const anonymousResponses = await anonymousPage.evaluate(async (endpoint) => {
      const get = await fetch("/api/v8/notifications/webhook", { credentials: "include", cache: "no-store" });
      const put = await fetch("/api/v8/notifications/webhook", {
        method: "PUT",
        credentials: "include",
        cache: "no-store",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ enabled: true, endpoint }),
      });
      let body;
      try { body = await put.json(); } catch { body = null; }
      return { getStatus: get.status, putStatus: put.status, putBody: body };
    }, eventEndpoint);
    const afterAnonymousAttempt = await webhookSettings();
    if (anonymousResponses.getStatus !== 401 || anonymousResponses.putStatus !== 401 || JSON.stringify(anonymousResponses.putBody).includes(eventEndpoint) || afterAnonymousAttempt.endpoint !== timeoutEndpoint || afterAnonymousAttempt.enabled !== true) {
      throw new Error("anonymous Webhook read or write was not rejected without changing the administrator setting");
    }
    evidence.anonymousRejected = true;
  } finally {
    await anonymousContext.close();
  }

  const [updates, tests, deliveries] = await Promise.all([
    auditEventsForAction("notification.webhook.update"),
    auditEventsForAction("notification.webhook.test"),
    auditEventsForAction("notification.webhook.delivery"),
  ]);
  const notificationEvents = [...updates, ...tests, ...deliveries];
  const expectedAudit = [
    ["webhook update", updates.some((event) => event.target === "loopback-webhook" && String(event.outcome).toLowerCase() === "success")],
    ["successful test", tests.some((event) => event.target === "loopback-webhook" && String(event.outcome).toLowerCase() === "success")],
    ["failed test", tests.some((event) => event.target === "loopback-webhook" && String(event.outcome).toLowerCase() === "failed")],
    ["Task delivery", deliveries.some((event) => event.target === `task:${evidence.taskId}` && String(event.outcome).toLowerCase() === "success")],
  ];
  const auditText = JSON.stringify(notificationEvents);
  const sensitiveSettings = [eventEndpoint, failedEndpoint, redirectEndpoint, refusedEndpoint, timeoutEndpoint, nonLoopbackEndpoint, password];
  const missingAudit = expectedAudit.filter(([, present]) => !present).map(([name]) => name);
  const leakedSettings = sensitiveSettings.some((value) => value && auditText.includes(value));
  if (missingAudit.length || leakedSettings) {
    const reason = [missingAudit.length ? `missing ${missingAudit.join(", ")}` : "", leakedSettings ? "sensitive setting found" : ""].filter(Boolean).join("; ");
    throw new Error(`Webhook audit verification failed: ${reason}`);
  }
  evidence.audit = true;

  const artifactDelete = await api(`/api/v8/backups/artifacts/${encodeURIComponent(artifactId)}`, { method: "DELETE", body: JSON.stringify({ confirm: true }) });
  if (artifactDelete.status !== 200 || artifactDelete.body?.success !== true) throw new Error("could not remove the exact temporary acceptance artifact");
  const afterDelete = await api(`/api/v8/backups/artifacts/${encodeURIComponent(artifactId)}`);
  if (afterDelete.status !== 404 && afterDelete.body?.success !== false) throw new Error("temporary acceptance artifact remained after cleanup");
  evidence.artifactRemoved = true;
  artifactId = "";
  await restoreSettings();
  temporarySettingsApplied = false;
} catch (error) {
  failed = true;
  failureMessage = String(error?.message || error);
} finally {
  if (artifactId) {
    try {
      const detail = await api(`/api/v8/backups/artifacts/${encodeURIComponent(artifactId)}`);
      if (detail.status === 200 && detail.body?.artifact?.id === artifactId) {
        const removed = await api(`/api/v8/backups/artifacts/${encodeURIComponent(artifactId)}`, { method: "DELETE", body: JSON.stringify({ confirm: true }) });
        const verification = await api(`/api/v8/backups/artifacts/${encodeURIComponent(artifactId)}`);
        evidence.artifactRemoved = removed.status === 200 && removed.body?.success === true && (verification.status === 404 || verification.body?.success === false);
      }
    } catch { evidence.artifactRemoved = false; }
  }
  if (temporarySettingsApplied) {
    try { await restoreSettings(); } catch { evidence.settingsRestored = false; }
  }
  await browser.close();
}
console.log(JSON.stringify({ result: failed ? "FAIL_REAL" : "PASS_REAL", failure: failureMessage, evidence }));
if (failed || !evidence.webhookTest || !evidence.taskId || !["success", "succeeded", "completed"].includes(evidence.taskStatus) || evidence.taskEventStatus !== "success" || evidence.receiverTaskEventId !== `task:${evidence.taskId}:success` || !evidence.receiverFailure || !evidence.redirectRejected || !evidence.connectionRefused || !evidence.receiverTimeout || !evidence.nonLoopbackRejected || !evidence.anonymousRejected || !evidence.audit || !evidence.artifactRemoved || !evidence.settingsRestored) {
  process.exitCode = 1;
}
