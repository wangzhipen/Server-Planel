import fs from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const expectedCommit = process.env.PANEL_ACCEPTANCE_EXPECTED_COMMIT || "";
const credentialPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
const credentials = (await fs.readFile(credentialPath, "utf8")).split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
if (credentials.length < 2) throw new Error("temporary administrator credentials are unavailable");
const [username, password] = credentials;
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
const notificationRequests = [];
page.on("request", (request) => {
  const url = new URL(request.url());
  if (!url.pathname.startsWith("/api/v8/notifications/")) return;
  const endpoint = url.pathname.endsWith("/read")
    ? "read"
    : url.pathname.includes("/read/")
      ? "read-id"
      : url.pathname.endsWith("/read-all")
        ? "read-all"
        : "other";
  notificationRequests.push(`${request.method()} ${endpoint}`);
});
let originalReadIds;
let activeNotificationIds = [];
let result = "FAIL_REAL";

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

function stableID(value) {
  if (typeof value !== "string" && typeof value !== "number") return "";
  return String(value).trim();
}

function isFailure(value) {
  return /fail|error|dead|offline|cancel|interrupted/i.test(String(value || ""));
}

async function currentReadIds() {
  const response = await api("/api/v8/notifications/read-state");
  if (response.status !== 200 || response.body?.success !== true || !Array.isArray(response.body?.readIds)) {
    throw new Error(`read-state returned HTTP ${response.status}`);
  }
  return new Set(response.body.readIds.map(String));
}

async function visibleNotificationIds() {
  const endpoints = [
    "/api/v8/tasks",
    "/api/v8/deployments",
    "/api/v8/backups/artifacts",
    "/api/v8/apps/instances",
  ];
  const responses = await Promise.all(endpoints.map((endpoint) => api(endpoint)));
  if (responses.some((response) => response.status !== 200 || response.body?.success !== true)) {
    throw new Error("one or more notification sources could not be read");
  }
  const [tasks, deployments, backups, applications] = responses.map((response) => response.body);
  const ids = [];
  for (const task of tasks.tasks || []) {
    const id = stableID(task.id ?? task.ID);
    if (id && isFailure(task.status ?? task.state)) ids.push(`task:${id}`);
  }
  for (const task of deployments.tasks || []) {
    const id = stableID(task.id ?? task.ID);
    if (id && isFailure(task.status ?? task.state ?? task.phase)) ids.push(`deployment:${id}`);
  }
  for (const backup of backups.artifacts || []) {
    const id = stableID(backup.id ?? backup.ID);
    if (id && isFailure(backup.status ?? backup.state)) ids.push(`backup:${id}`);
  }
  for (const application of applications.instances || []) {
    const id = stableID(application.id);
    if (id && (isFailure(application.status) || /degraded|unhealthy/i.test(String(application.health?.status || "")))) {
      ids.push(`application:${id}`);
    }
  }
  return ids;
}

async function waitForReadState(notificationId, shouldBeRead) {
  for (let attempt = 0; attempt < 40; attempt += 1) {
    const state = await currentReadIds();
    if (state.has(notificationId) === shouldBeRead) return state;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error(`notification state did not persist: ${notificationId}`);
}

function notificationToggleButtons() {
  // Scope rows through their unique per-notification state toggle. A global
  // `.space-y-3 > div` selector also matches layout groups elsewhere on the
  // authenticated shell and can falsely disagree with the V8 source count.
  return page.getByRole("button", {
    name: /^(标为已读|标为未读|Mark read|Mark unread)$/,
  });
}

async function clickRowState(index, shouldBeRead) {
  const toggle = notificationToggleButtons().nth(index);
  const responsePromise = page.waitForResponse((response) =>
    response.url().includes("/api/v8/notifications/read") && response.request().method() === (shouldBeRead ? "POST" : "DELETE"),
    { timeout: 15000 },
  ).catch((error) => {
    throw new Error(`notification request timed out for ${shouldBeRead ? "read" : "unread"}; observed=${notificationRequests.slice(-8).join(",") || "none"}; ${error.message}`);
  });
  await toggle.click();
  const response = await responsePromise;
  if (response.status() !== 200) throw new Error(`notification mutation returned HTTP ${response.status()}`);
}

try {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const passwordInput = page.locator('input[type="password"]').first();
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await passwordInput.fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForTimeout(500);
  if (await passwordInput.isVisible().catch(() => false)) throw new Error("temporary administrator login was rejected");

  const runtime = await api("/api/v8/runtime");
  if (runtime.status !== 200 || runtime.body?.success !== true) throw new Error(`runtime returned HTTP ${runtime.status}`);
  const runtimeCommit = String(runtime.body.commit || runtime.body.runtime?.commit || "");
  if (expectedCommit && runtimeCommit !== expectedCommit) throw new Error("runtime commit does not match the expected candidate");
  originalReadIds = await currentReadIds();
  activeNotificationIds = await visibleNotificationIds();
  if (activeNotificationIds.length === 0) throw new Error("there are no active notification fixtures to verify");

  await page.goto(`${baseURL}/app/notifications`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByText(/当前提醒|Current alerts/i).waitFor({ state: "visible", timeout: 15000 });
  await notificationToggleButtons().first().waitFor({ state: "visible", timeout: 15000 });
  const toggles = notificationToggleButtons();
  if (await toggles.count() !== activeNotificationIds.length) {
    throw new Error(`notification toggle count ${await toggles.count()} differs from V8 source count ${activeNotificationIds.length}`);
  }

  const selectedId = activeNotificationIds[0];
  const selectedIndex = 0;
  const initiallyRead = originalReadIds.has(selectedId);
  if (initiallyRead) {
    await clickRowState(selectedIndex, false);
    await waitForReadState(selectedId, false);
    await page.reload({ waitUntil: "domcontentloaded" });
    await page.getByText(/当前提醒|Current alerts/i).waitFor({ state: "visible", timeout: 15000 });
    await clickRowState(selectedIndex, true);
    await waitForReadState(selectedId, true);
  } else {
    await clickRowState(selectedIndex, true);
    await waitForReadState(selectedId, true);
    await page.reload({ waitUntil: "domcontentloaded" });
    await page.getByText(/当前提醒|Current alerts/i).waitFor({ state: "visible", timeout: 15000 });
    await clickRowState(selectedIndex, false);
    await waitForReadState(selectedId, false);
  }
  await page.reload({ waitUntil: "domcontentloaded" });
  await page.getByText(/当前提醒|Current alerts/i).waitFor({ state: "visible", timeout: 15000 });

  let state = await currentReadIds();
  if (activeNotificationIds.every((id) => state.has(id))) {
    await clickRowState(0, false);
    state = await waitForReadState(selectedId, false);
    await page.reload({ waitUntil: "domcontentloaded" });
    await page.getByText(/当前提醒|Current alerts/i).waitFor({ state: "visible", timeout: 15000 });
  }
  const allReadResponsePromise = page.waitForResponse((response) =>
    response.url().includes("/api/v8/notifications/read-all") && response.request().method() === "POST",
    { timeout: 15000 },
  );
  await page.getByRole("button", { name: /全部标为已读|mark all as read/i }).click();
  const allReadResponse = await allReadResponsePromise;
  if (allReadResponse.status() !== 200) throw new Error(`mark-all-read returned HTTP ${allReadResponse.status()}`);
  state = await currentReadIds();
  if (!activeNotificationIds.every((id) => state.has(id))) throw new Error("mark-all-read did not persist all visible notification IDs");
  await page.reload({ waitUntil: "domcontentloaded" });
  await page.getByText(/当前提醒|Current alerts/i).waitFor({ state: "visible", timeout: 15000 });
  if (await page.getByRole("button", { name: /全部标为已读|mark all as read/i }).count() !== 0) throw new Error("mark-all-read control remained visible after refresh");

  // Restore exactly the original state for the visible fixtures via the same
  // product UI so this acceptance run leaves no notification changes behind.
  for (let index = 0; index < activeNotificationIds.length; index += 1) {
    const id = activeNotificationIds[index];
    if (!originalReadIds.has(id)) await clickRowState(index, false);
  }
  state = await currentReadIds();
  for (const id of activeNotificationIds) {
    if (state.has(id) !== originalReadIds.has(id)) throw new Error("notification fixture state was not restored");
  }
  const unrelatedOriginal = [...originalReadIds].filter((id) => !activeNotificationIds.includes(id)).sort();
  const unrelatedCurrent = [...state].filter((id) => !activeNotificationIds.includes(id)).sort();
  if (JSON.stringify(unrelatedCurrent) !== JSON.stringify(unrelatedOriginal)) throw new Error("unrelated read-state IDs changed");
  const screenshotPath = process.env.PANEL_ACCEPTANCE_SCREENSHOT;
  if (screenshotPath) await page.screenshot({ path: screenshotPath, fullPage: true });
  result = "PASS_REAL";
  console.log(JSON.stringify({ result, commit: runtimeCommit, visibleNotifications: activeNotificationIds.length, individualReadAndUnread: true, markAllRead: true, refreshPersistence: true, originalStateRestored: true }));
} finally {
  if (originalReadIds && activeNotificationIds.length) {
    // Safety restoration uses only the documented V8 read-state endpoints and
    // touches exactly the IDs discovered from current read-only source queries.
    let current = await currentReadIds().catch(() => new Set());
    for (const id of activeNotificationIds) {
      if (current.has(id) === originalReadIds.has(id)) continue;
      const encoded = encodeURIComponent(id);
      const restored = originalReadIds.has(id)
        ? await api("/api/v8/notifications/read", { method: "POST", body: JSON.stringify({ notificationId: id }) })
        : await api(`/api/v8/notifications/read/${encoded}`, { method: "DELETE" });
      if (restored.status !== 200 || restored.body?.success !== true) result = "FAIL_REAL_RESTORE";
      current = await currentReadIds().catch(() => current);
    }
    await page.goto(`${baseURL}/app/notifications`, { waitUntil: "domcontentloaded", timeout: 20000 }).catch(() => {});
  }
  await browser.close();
  if (result !== "PASS_REAL") process.exitCode = 1;
}
