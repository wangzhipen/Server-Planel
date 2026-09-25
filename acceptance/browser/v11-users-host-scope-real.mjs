import fs from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import crypto from "node:crypto";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const credentialPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
const credentials = (await fs.readFile(credentialPath, "utf8")).split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
if (credentials.length < 2) throw new Error("temporary administrator credentials are unavailable");

const username = `v11qa_${crypto.randomBytes(8).toString("hex")}`;
const password = crypto.randomBytes(32).toString("base64url");
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const adminContext = await browser.newContext({ ignoreHTTPSErrors: true });
const adminPage = await adminContext.newPage();
let memberContext;
let memberPage;
let userId = "";
let created = false;
let grantedHostId = "";
let failed = false;
let failure = "";
const evidence = {
  runtimeVersion: "",
  runtimeCommit: "",
  adminLogin: false,
  createdInUsersUI: false,
  noHostsBeforeGrant: false,
  grantPersisted: false,
  onlyGrantedHostVisible: false,
  grantedWorkspaceAllowed: false,
  unassignedHostDenied: false,
  unassignedWorkspaceDenied: false,
  unassignedDockerDenied: false,
  unassignedTasksDenied: false,
  unassignedFilesSocketDenied: false,
  webhookGetForbidden: false,
  webhookPutForbidden: false,
  userManagementForbidden: false,
  revokePersisted: false,
  revokedHostDeniedImmediately: false,
  deleteRevokedSession: false,
  auditRecorded: false,
  testUserRemoved: false,
};

async function api(page, pathname, options = {}) {
  return page.evaluate(async ({ pathname, options }) => {
    const headers = { ...(options.headers || {}) };
    if (options.body !== undefined) headers["content-type"] = "application/json";
    const response = await fetch(pathname, {
      credentials: "include",
      cache: "no-store",
      ...options,
      headers,
      body: options.body === undefined || typeof options.body === "string" ? options.body : JSON.stringify(options.body),
    });
    let body = null;
    try { body = await response.json(); } catch {}
    return { status: response.status, body };
  }, { pathname, options });
}

function listAt(body, key) {
  const candidates = [
    body?.[key],
    body?.data?.[key],
    body?.result?.[key],
    body?.data?.result?.[key],
  ];
  return candidates.find(Array.isArray) || [];
}

async function login(page, user, pass) {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  const passField = page.locator('input[type="password"]').first();
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(user);
  await passField.fill(pass);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForTimeout(300);
  if (await passField.isVisible().catch(() => false)) throw new Error("login was rejected");
}

async function expectStatus(page, pathname, expected, key) {
  const response = await api(page, pathname);
  if (response.status !== expected) throw new Error(`${key}: expected HTTP ${expected}, received ${response.status}`);
  evidence[key] = true;
  return response;
}

async function selectHostPermission(hostId, shouldGrant) {
  const row = adminPage.getByRole("row").filter({ hasText: username });
  await row.waitFor({ state: "visible", timeout: 10_000 });
  await row.getByRole("button", { name: /主机权限|host access/i }).click();
  const dialog = adminPage.getByRole("dialog");
  await dialog.waitFor({ state: "visible", timeout: 5_000 });
  const current = await api(adminPage, `/api/v8/users/${encodeURIComponent(userId)}/hosts`);
  if (current.status !== 200 || current.body?.success !== true) throw new Error("admin could not read the test user's host grants");
  const grants = current.body.hostIds || current.body.data?.hostIds || [];
  const isGranted = grants.includes(hostId);
  if (isGranted !== shouldGrant) {
    const hostsResponse = await api(adminPage, "/api/v8/hosts");
    const hosts = listAt(hostsResponse.body, "hosts");
    const host = hosts.find((item) => item.id === hostId);
    if (!host) throw new Error("the selected acceptance host disappeared");
    const label = host.name || host.address;
    const button = dialog.getByRole("button").filter({ hasText: label }).first();
    const operation = adminPage.waitForResponse((response) => response.url().includes(`/api/v8/users/${encodeURIComponent(userId)}/hosts`) && response.request().method() === (shouldGrant ? "POST" : "DELETE"));
    await button.click();
    const result = await operation;
    if (result.status() !== 200) throw new Error(`host permission change failed with HTTP ${result.status()}`);
  }
  await dialog.press("Escape").catch(() => {});
  const persisted = await api(adminPage, `/api/v8/users/${encodeURIComponent(userId)}/hosts`);
  const persistedIds = persisted.body?.hostIds || persisted.body?.data?.hostIds || [];
  if (persisted.status !== 200 || persisted.body?.success !== true || persistedIds.includes(hostId) !== shouldGrant) {
    throw new Error("host permission change did not persist");
  }
}

async function filesSocketDenied(page, hostId) {
  return page.evaluate(async (id) => new Promise((resolve) => {
    const scheme = location.protocol === "https:" ? "wss:" : "ws:";
    let opened = false;
    let settled = false;
    const finish = (result) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      resolve(result);
    };
    let socket;
    const timer = setTimeout(() => {
      try { socket?.close(); } catch {}
      finish({ opened, timeout: true });
    }, 5000);
    try {
      socket = new WebSocket(`${scheme}//${location.host}/ws/v8/files?hostId=${encodeURIComponent(id)}`);
      socket.onopen = () => { opened = true; socket.close(1000, "acceptance"); finish({ opened: true }); };
      socket.onerror = () => finish({ opened: false });
      socket.onclose = () => finish({ opened });
    } catch {
      finish({ opened: false });
    }
  }), hostId);
}

async function auditContains(action, userID, hostID = "") {
  const events = [];
  for (let offset = 0; offset < 10_000; offset += 500) {
    const response = await api(adminPage, `/api/v8/audit?limit=500&offset=${offset}&action=${encodeURIComponent(action)}`);
    const items = listAt(response.body, "events");
    if (response.status !== 200 || response.body?.success !== true) throw new Error(`audit query failed for ${action}`);
    events.push(...items);
    if (!response.body.hasMore) break;
  }
  return events.some((event) => {
    const resource = String(event.resourceId || event.resourceID || event.target || "");
    const host = String(event.hostId || event.hostID || "");
    return resource === userID && (!hostID || host === hostID);
  });
}

try {
  await login(adminPage, credentials[0], credentials[1]);
  evidence.adminLogin = true;
  const runtime = await api(adminPage, "/api/v8/runtime");
  if (runtime.status !== 200 || runtime.body?.success === false) throw new Error("authenticated runtime identity could not be read");
  const runtimeObject = runtime.body?.runtime || runtime.body?.manifest || runtime.body;
  evidence.runtimeVersion = String(runtime.body?.version || runtimeObject?.version || runtimeObject?.release?.version || "");
  evidence.runtimeCommit = String(runtime.body?.commit || runtimeObject?.commit || runtimeObject?.sourceCommit || runtimeObject?.release?.commit || "");

  const initialHostsResponse = await api(adminPage, "/api/v8/hosts");
  const hosts = listAt(initialHostsResponse.body, "hosts").filter((host) => host?.id && host.enabled !== false);
  if (initialHostsResponse.status !== 200 || initialHostsResponse.body?.success !== true || hosts.length < 2) {
    throw new Error("at least two enabled existing acceptance hosts are required for a real scope-isolation check");
  }
  const grantedHost = hosts[0];
  const unassignedHost = hosts.find((host) => host.id !== grantedHost.id);
  grantedHostId = grantedHost.id;

  await adminPage.goto(`${baseURL}/app/users`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  const form = adminPage.locator("form").first();
  await form.locator("input").nth(0).fill(username);
  await form.locator('input[type="password"]').fill(password);
  await form.locator("select").selectOption("member");
  const createResponse = adminPage.waitForResponse((response) => response.url().endsWith("/api/v8/users") && response.request().method() === "POST");
  await form.getByRole("button").click();
  const createdResponse = await createResponse;
  let createdBody = null;
  try { createdBody = await createdResponse.json(); } catch {}
  if (![200, 201].includes(createdResponse.status()) || createdBody?.success !== true) throw new Error(`user creation from Users page failed with HTTP ${createdResponse.status()}`);
  created = true;
  const user = createdBody.user || createdBody.data?.user;
  userId = String(user?.id || user?.userId || "");
  if (!userId) throw new Error("created member response did not include an ID");
  await adminPage.getByRole("row").filter({ hasText: username }).waitFor({ state: "visible", timeout: 10_000 });
  evidence.createdInUsersUI = true;

  memberContext = await browser.newContext({ ignoreHTTPSErrors: true });
  memberPage = await memberContext.newPage();
  await login(memberPage, username, password);
  const beforeGrant = await api(memberPage, "/api/v8/hosts");
  const beforeGrantHosts = listAt(beforeGrant.body, "hosts");
  if (beforeGrant.status !== 200 || beforeGrant.body?.success !== true || beforeGrantHosts.length !== 0) {
    throw new Error("new member could see a host before any grant");
  }
  evidence.noHostsBeforeGrant = true;

  await selectHostPermission(grantedHost.id, true);
  const visible = await api(memberPage, "/api/v8/hosts");
  const visibleHosts = listAt(visible.body, "hosts");
  if (visible.status !== 200 || visible.body?.success !== true || visibleHosts.length !== 1 || visibleHosts[0]?.id !== grantedHost.id) {
    throw new Error("member host list did not contain exactly the single granted host");
  }
  evidence.onlyGrantedHostVisible = true;
  const persistedGrant = await api(adminPage, `/api/v8/users/${encodeURIComponent(userId)}/hosts`);
  if (persistedGrant.status !== 200 || !(persistedGrant.body?.hostIds || []).includes(grantedHost.id)) {
    throw new Error("the host grant was not persisted");
  }
  evidence.grantPersisted = true;

  const allowedWorkspace = await api(memberPage, `/api/v8/hosts/${encodeURIComponent(grantedHost.id)}/workspace`);
  if (allowedWorkspace.status !== 200 || allowedWorkspace.body?.success !== true) throw new Error("granted host workspace read was not allowed");
  evidence.grantedWorkspaceAllowed = true;

  for (const [path, label] of [
    [`/api/v8/hosts/${encodeURIComponent(unassignedHost.id)}`, "unassignedHostDenied"],
    [`/api/v8/hosts/${encodeURIComponent(unassignedHost.id)}/workspace`, "unassignedWorkspaceDenied"],
    [`/api/v8/hosts/${encodeURIComponent(unassignedHost.id)}/docker`, "unassignedDockerDenied"],
    [`/api/v8/tasks?hostId=${encodeURIComponent(unassignedHost.id)}`, "unassignedTasksDenied"],
  ]) await expectStatus(memberPage, path, 403, label);

  const fileSocket = await filesSocketDenied(memberPage, unassignedHost.id);
  if (fileSocket.opened || fileSocket.timeout) throw new Error("an unauthorized host Files WebSocket was not rejected promptly");
  evidence.unassignedFilesSocketDenied = true;

  await expectStatus(memberPage, "/api/v8/notifications/webhook", 403, "webhookGetForbidden");
  const originalWebhook = await api(adminPage, "/api/v8/notifications/webhook");
  if (originalWebhook.status !== 200 || originalWebhook.body?.success !== true) throw new Error("admin Webhook state could not be captured");
  const settings = originalWebhook.body.settings || originalWebhook.body.data?.settings || {};
  const attemptedWrite = await api(memberPage, "/api/v8/notifications/webhook", {
    method: "PUT",
    body: { enabled: Boolean(settings.enabled), endpoint: String(settings.endpoint || "") },
  });
  if (attemptedWrite.status !== 403) throw new Error(`member Webhook update expected 403, received ${attemptedWrite.status}`);
  evidence.webhookPutForbidden = true;
  const afterWebhook = await api(adminPage, "/api/v8/notifications/webhook");
  const afterSettings = afterWebhook.body?.settings || afterWebhook.body?.data?.settings || {};
  if (afterWebhook.status !== 200 || Boolean(afterSettings.enabled) !== Boolean(settings.enabled) || String(afterSettings.endpoint || "") !== String(settings.endpoint || "")) {
    throw new Error("member Webhook update changed the administrator's settings");
  }
  await expectStatus(memberPage, "/api/v8/users", 403, "userManagementForbidden");
  const memberHostAdmin = await api(memberPage, `/api/v8/users/${encodeURIComponent(userId)}/hosts`);
  if (memberHostAdmin.status !== 403) throw new Error("member could inspect administrative host grants");

  await selectHostPermission(grantedHost.id, false);
  const afterRevoke = await api(memberPage, "/api/v8/hosts");
  if (afterRevoke.status !== 200 || afterRevoke.body?.success !== true || listAt(afterRevoke.body, "hosts").length !== 0) {
    throw new Error("host revocation did not immediately remove the host from the active member session");
  }
  const revokedWorkspace = await api(memberPage, `/api/v8/hosts/${encodeURIComponent(grantedHost.id)}/workspace`);
  if (revokedWorkspace.status !== 403) throw new Error(`revoked host workspace expected 403, received ${revokedWorkspace.status}`);
  const revokedDocker = await api(memberPage, `/api/v8/hosts/${encodeURIComponent(grantedHost.id)}/docker`);
  if (revokedDocker.status !== 403) throw new Error(`revoked host Docker expected 403, received ${revokedDocker.status}`);
  evidence.revokePersisted = true;
  evidence.revokedHostDeniedImmediately = true;

  const auditChecks = await Promise.all([
    auditContains("user.create", userId),
    auditContains("user.host.grant", userId, grantedHost.id),
    auditContains("user.host.remove", userId, grantedHost.id),
  ]);
  if (auditChecks.some((value) => !value)) throw new Error("user create/grant/revoke Audit records did not match the temporary member and host");
  evidence.auditRecorded = true;
} catch (error) {
  failed = true;
  failure = String(error?.message || error);
} finally {
  try {
    if (created || userId) {
      if (!userId) {
        const current = await api(adminPage, "/api/v8/users");
        const listed = listAt(current.body, "users");
        const match = listed.find((item) => item.username === username);
        userId = String(match?.id || match?.userId || "");
      }
      if (userId) {
        const grants = await api(adminPage, `/api/v8/users/${encodeURIComponent(userId)}/hosts`);
        const ids = grants.body?.hostIds || grants.body?.data?.hostIds || [];
        for (const id of ids) {
          const revoke = await api(adminPage, `/api/v8/users/${encodeURIComponent(userId)}/hosts/${encodeURIComponent(id)}`, { method: "DELETE" });
          if (revoke.status !== 200) throw new Error("cleanup could not revoke an exact host grant");
        }
        const removed = await api(adminPage, `/api/v8/users/${encodeURIComponent(userId)}`, { method: "DELETE" });
        if (removed.status !== 200 || removed.body?.success !== true) throw new Error("cleanup could not soft-delete the temporary member");
        const after = await api(adminPage, "/api/v8/users");
        const remaining = listAt(after.body, "users");
        if (after.status !== 200 || remaining.some((item) => String(item.id || item.userId) === userId || item.username === username)) {
          throw new Error("temporary member remained active after cleanup");
        }
        evidence.testUserRemoved = true;
        if (memberPage) {
          const invalidated = await api(memberPage, "/api/v8/hosts");
          if (invalidated.status !== 401) throw new Error(`deleted member session expected 401, received ${invalidated.status}`);
          evidence.deleteRevokedSession = true;
        }
        const deleteAudited = await auditContains("user.delete", userId);
        if (!deleteAudited) throw new Error("temporary user deletion was not audited");
      }
    }
  } catch (cleanupError) {
    failed = true;
    failure = [failure, `cleanup: ${String(cleanupError?.message || cleanupError)}`].filter(Boolean).join("; ");
  }
  await memberContext?.close().catch(() => {});
  await adminContext.close().catch(() => {});
  await browser.close().catch(() => {});
}
console.log(JSON.stringify({ result: failed ? "FAIL_REAL" : "PASS_REAL", failure, evidence }));
if (failed || Object.entries(evidence).some(([key, value]) => key !== "runtimeVersion" && key !== "runtimeCommit" && value !== true)) process.exitCode = 1;
