import fs from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import process from "node:process";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_HOST_ID || "host-769da43e-61de-4a1e-9a5b-6160a1fc2afa";
const expectedHostAddress = process.env.PANEL_ACCEPTANCE_HOST_ADDRESS || "192.168.64.126";
const skipSoftwareAcceptance = process.env.PANEL_ACCEPTANCE_SKIP_SOFTWARE === "1";
const credPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
const lines = (await fs.readFile(credPath, "utf8")).split(/\r?\n/).map((x) => x.trim()).filter(Boolean);
if (lines.length < 2) throw new Error("acceptance credentials are missing");
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
const [username, password] = lines;
function note(step, status, detail = "") { console.log(`${step}: ${status}${detail ? ` (${detail})` : ""}`); }
let softwareCleanupTarget;
let pendingSoftwareTaskId = "";
let createdArtifactId = "";
const softwareTaskIds = [];
async function json(pathname, options = {}) {
  return page.evaluate(async ({ pathname, options }) => {
    const response = await fetch(pathname, { credentials: "include", ...options, headers: { "content-type": "application/json", ...(options.headers || {}) } });
    const text = await response.text(); let body; try { body = JSON.parse(text); } catch { body = { raw: text }; }
    return { status: response.status, body };
  }, { pathname, options });
}
function taskState(body) { const t = body?.task || body?.data || body; return { task: t, status: String(t?.status || t?.state || "").toLowerCase() }; }
async function waitTask(id, label) {
  for (let i = 0; i < 180; i += 1) {
    const r = await json(`/api/v8/tasks/${encodeURIComponent(id)}`);
    const { task, status } = taskState(r.body);
    if (["success", "succeeded", "completed", "failed", "cancelled", "canceled", "interrupted"].includes(status)) {
      note(label, ["success", "succeeded", "completed"].includes(status) ? "PASS" : "FAIL", `${status} ${task?.message || ""}`);
      if (!["success", "succeeded", "completed"].includes(status)) {
        const logs = await json(`/api/v8/tasks/${encodeURIComponent(id)}/logs`);
        throw new Error(`${label} task ${status}: ${JSON.stringify(logs.body).slice(0, 1600)}`);
      }
      return task;
    }
    await new Promise((resolve) => setTimeout(resolve, 1000));
  }
  throw new Error(`${label} timeout`);
}
async function waitSoftwareTask(id, label) {
  for (let i = 0; i < 240; i += 1) {
    const r = await json(`/api/v8/software/tasks/${encodeURIComponent(id)}`);
    const t = r.body?.task || r.body?.data || r.body;
    const status = String(t?.status || "").toLowerCase();
    if (["success", "succeeded", "completed", "failed", "cancelled", "canceled", "interrupted"].includes(status)) {
      note(label, ["success", "succeeded", "completed"].includes(status) ? "PASS" : "FAIL", `${status} ${t?.message || ""}`);
      if (!["success", "succeeded", "completed"].includes(status)) {
        const logs = await json(`/api/v8/software/tasks/${encodeURIComponent(id)}/logs`);
        throw new Error(`${label} task ${status}: ${JSON.stringify(logs.body).slice(0, 1600)}`);
      }
      return t;
    }
    await new Promise((resolve) => setTimeout(resolve, 1500));
  }
  throw new Error(`${label} timeout`);
}
async function softwareTask(operation, softwareId, version) {
  const action = operation === "install" ? /^安装$|^install$/i : /^卸载$|^uninstall$/i;
  const button = page.getByRole("button", { name: action }).first();
  await button.waitFor({ state: "visible", timeout: 15000 });
  const createResponse = page.waitForResponse((response) => response.url().includes("/api/v8/software/tasks") && response.request().method() === "POST", { timeout: 20000 });
  const startResponse = page.waitForResponse((response) => /\/api\/v8\/software\/tasks\/[^/]+\/start(?:\?|$)/.test(response.url()) && response.request().method() === "POST", { timeout: 20000 });
  await button.click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor({ state: "visible", timeout: 10000 });
  await dialog.getByRole("button", { name: /确认|confirm/i }).click();
  const created = await createResponse;
  if (created.status() !== 201) throw new Error(`${operation} product form returned HTTP ${created.status()}`);
  const createdBody = await created.json();
  if (createdBody?.success !== true || createdBody?.task?.hostId !== hostId || createdBody?.task?.softwareId !== softwareId || createdBody?.task?.operation !== operation) {
    throw new Error(`${operation} product form created an unexpected task`);
  }
  const id = String(createdBody.task.id || "");
  if (!id) throw new Error(`${operation} task id missing`);
  pendingSoftwareTaskId = id;
  const started = await startResponse;
  if (started.status() !== 200) throw new Error(`${operation} product task start returned HTTP ${started.status()}`);
  await waitSoftwareTask(id, `${operation} ${softwareId}`);
  pendingSoftwareTaskId = "";
  softwareTaskIds.push({ operation, id });
  return id;
}

try {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const pass = page.locator('input[type="password"]').first(); if (!(await pass.isVisible())) throw new Error("login form missing");
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username); await pass.fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click(); await page.waitForTimeout(500);
  if (await page.locator('input[type="password"]').first().isVisible().catch(() => false)) throw new Error("login rejected"); note("login", "PASS");
  let softwareResult = null;
  if (!skipSoftwareAcceptance) {
  const hostResult = await json(`/api/v8/hosts/${encodeURIComponent(hostId)}`);
  const host = hostResult.body?.host;
  if (!host || host.address !== expectedHostAddress || String(host.connectionMode || "").toLowerCase() !== "direct" || host.enabled === false) throw new Error("refusing software acceptance: expected the enabled Direct lb01 host");
  note("target host", "PASS", `${host.name} ${host.address}; host and credential records are read-only in this test`);
  const catalog = await json("/api/v8/software/catalog?page=1&pageSize=100");
  if (catalog.status !== 200 || catalog.body?.success !== true) throw new Error(`catalog HTTP ${catalog.status}`);
  const installedResponse = await json(`/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  if (installedResponse.status !== 200 || installedResponse.body?.success !== true) throw new Error(`installed HTTP ${installedResponse.status}`);
  const installed = Array.isArray(installedResponse.body.installed) ? installedResponse.body.installed : [];
  const items = Array.isArray(catalog.body.software) ? catalog.body.software : [];
  note("software catalog", "PASS", `${items.length} entries; installed ${installed.length}`);
  const selectedId = "nodejs";
  const selected = items.find((item) => String(item.id) === selectedId && item.installable === true);
  const wasInstalled = installed.some((item) => String(item.id || item.softwareId || "") === selectedId && item.installed === true);
  if (!selected || wasInstalled) throw new Error("Node.js is not an absent installable acceptance package; no host changes were made");
  const comp = await json(`/api/v8/software/compatibility?hostId=${encodeURIComponent(hostId)}&softwareId=${encodeURIComponent(selectedId)}`);
  const compatibility = String(comp.body?.compatibility?.status || comp.body?.status || "").toUpperCase();
  if (comp.status !== 200 || compatibility !== "INSTALLABLE") throw new Error(`Node.js compatibility did not pass (${comp.status} ${compatibility})`);
  const version = String(selected.defaultVersion || selected.latestVersion || "system");
  note("software search and compatibility", "PASS", `${selectedId}@${version}; ${compatibility}`);
  const pre = await json("/api/v8/software/preflight", { method: "POST", body: JSON.stringify({ hostId, softwareId: selectedId, version, targetDir: "/opt/server-panel/software" }) });
  if (pre.status !== 200 || pre.body?.success !== true) throw new Error(`software preflight HTTP ${pre.status}: ${JSON.stringify(pre.body).slice(0, 1000)}`);
  const preflightStatus = String(pre.body.status || pre.body.preflight?.status || "").toUpperCase();
  if (preflightStatus === "BLOCKED") throw new Error("Node.js software preflight blocked installation");
  note("software dependency preflight", "PASS", preflightStatus || "not blocked");

  await page.goto(`${baseURL}/app/software?hostId=${encodeURIComponent(hostId)}`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByLabel("搜索软件").fill(selectedId);
  await page.getByLabel(/选择软件|select software/i).selectOption(selectedId);
  await page.getByText("INSTALLABLE", { exact: true }).waitFor({ state: "visible", timeout: 15000 });
  await page.getByLabel(/选择版本|select version/i).selectOption(version);
  softwareCleanupTarget = { id: selectedId, version };
  const installTaskId = await softwareTask("install", selectedId, version);
  const afterInstall = await json(`/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  const installedRow = (afterInstall.body?.installed || []).find((item) => String(item.id || item.softwareId || "") === selectedId && item.installed === true);
  if (!installedRow) throw new Error("installed inventory did not contain Node.js after SUCCESS");
  note("software health/inventory", "PASS", `${selectedId}; Task ${installTaskId}`);
  await page.getByRole("button", { name: /刷新|refresh/i }).click();
  await softwareTask("uninstall", selectedId, version);
  const afterRemove = await json(`/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  if ((afterRemove.body?.installed || []).some((item) => String(item.id || item.softwareId || "") === selectedId && item.installed === true)) throw new Error("Node.js remains installed after uninstall SUCCESS");
  softwareCleanupTarget = undefined;
  note("software uninstall verify", "PASS", selectedId);
  softwareResult = { id: selectedId, version, installed: true, uninstalled: true, taskIds: softwareTaskIds };
  }

  const storage = await json("/api/v8/backups/storage");
  if (storage.status !== 200 || storage.body?.success !== true || !(storage.body.storage || []).some((item) => item.id === "local" && item.writable === true)) throw new Error("local backup storage is not writable");
  note("backup storage", "PASS", "local storage writable");
  const sourcePath = "/var/lib/server-panel/backups/acceptance-source";
  const sourceName = `v11-acceptance-${Date.now()}`;
  await page.goto(`${baseURL}/app/backups`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByLabel("源类型").selectOption("files");
  await page.getByLabel("备份名称").fill(sourceName);
  await page.getByLabel("源路径").fill(sourcePath);
  const preflightResponsePromise = page.waitForResponse((response) => response.url().includes("/api/v8/backups/preflight") && response.request().method() === "POST", { timeout: 20000 });
  await page.getByRole("button", { name: /预检/ }).click();
  const preflightResponse = await preflightResponsePromise;
  if (preflightResponse.status() !== 200) throw new Error(`backup UI preflight returned HTTP ${preflightResponse.status()}`);
  const preflightBody = await preflightResponse.json();
  if (preflightBody?.success !== true || String(preflightBody.status || "").toUpperCase() === "BLOCKED") throw new Error("backup UI preflight blocked the acceptance source");
  note("backup preflight UI", "PASS", `${sourcePath}; ${String(preflightBody.status || "")}`);
  const planResponsePromise = page.waitForResponse((response) => response.url().includes("/api/v8/backups/plans") && response.request().method() === "POST", { timeout: 20000 });
  await page.getByRole("button", { name: /生成计划/ }).click();
  const planResponse = await planResponsePromise;
  if (planResponse.status() !== 200) throw new Error(`backup UI plan returned HTTP ${planResponse.status()}`);
  const planBody = await planResponse.json();
  if (planBody?.success !== true || planBody.plan?.canExecute !== true) throw new Error("backup UI plan did not permit the isolated acceptance source");
  note("backup plan UI", "PASS", String(planBody.plan.status || ""));
  const createResponse = page.waitForResponse((response) => response.url().includes("/api/v8/backups/artifacts") && response.request().method() === "POST", { timeout: 20000 });
  const confirmation = page.waitForEvent("dialog", { timeout: 10000 });
  const createClick = page.getByRole("button", { name: /^创建$/ }).click();
  const confirmationDialog = await confirmation;
  if (!/确认创建备份/.test(confirmationDialog.message())) throw new Error("backup confirmation dialog did not match the requested operation");
  await confirmationDialog.accept();
  await createClick;
  const created = await createResponse;
  if (![201, 202].includes(created.status())) throw new Error(`backup UI create returned HTTP ${created.status()}`);
  const createBody = await created.json();
  const artifact = createBody?.artifact;
  const taskId = String(createBody?.task?.id || "");
  createdArtifactId = String(artifact?.id || "");
  if (createBody?.success !== true || !createdArtifactId || !taskId) throw new Error("backup UI response missing artifact/task");
  note("backup accepted from UI", "PASS", `${createdArtifactId} task=${taskId} source=${sourcePath}`);
  await waitTask(taskId, "backup");
  const detail = await json(`/api/v8/backups/artifacts/${encodeURIComponent(createdArtifactId)}`);
  if (detail.status !== 200 || detail.body?.success !== true) throw new Error("backup artifact detail unavailable");
  const current = detail.body.artifact || {}; if (!current.size || !current.checksum || !current.metadata) throw new Error("backup artifact missing size/checksum/metadata");
  note("backup artifact verify fields", "PASS", `${current.size} bytes`);
  const verifyResponse = page.waitForResponse((response) => response.url().includes(`/api/v8/backups/artifacts/${createdArtifactId}/verify`) && response.request().method() === "POST", { timeout: 20000 });
  const artifactRow = page.getByRole("row").filter({ hasText: sourceName }).last();
  await artifactRow.waitFor({ state: "visible", timeout: 15000 });
  await artifactRow.getByRole("button", { name: /校验/ }).click();
  const verified = await verifyResponse;
  if (verified.status() !== 200) throw new Error(`backup UI verify returned HTTP ${verified.status()}`);
  const verifiedBody = await verified.json();
  if (verifiedBody?.success !== true || String(verifiedBody.artifact?.verification || "").toLowerCase() !== "verified") throw new Error("backup integrity verification did not return verified");
  note("backup checksum verify UI", "PASS", String(verifiedBody.artifact.verification));
  const audit = await json("/api/v8/audit?limit=200");
  const auditEvents = audit.body?.events || [];
  const backupAudit = audit.status === 200 && auditEvents.some((event) => String(event.target || "").includes(createdArtifactId) || String(event.target || "").includes(sourceName));
  if (!backupAudit) throw new Error("Audit did not contain this acceptance backup artifact");
  note("backup audit", "PASS");
  page.once("dialog", (dialog) => void dialog.accept());
  const deleteResponse = page.waitForResponse((response) => response.url().includes(`/api/v8/backups/artifacts/${createdArtifactId}`) && response.request().method() === "DELETE", { timeout: 20000 });
  await artifactRow.locator("button").last().click();
  const deleted = await deleteResponse;
  if (deleted.status() !== 200) throw new Error(`backup artifact cleanup returned HTTP ${deleted.status()}`);
  await artifactRow.waitFor({ state: "detached", timeout: 15000 });
  const artifacts = await json("/api/v8/backups/artifacts?limit=100");
  if (artifacts.status !== 200 || (artifacts.body?.artifacts || []).some((item) => item.id === createdArtifactId)) throw new Error("acceptance Artifact remained after UI cleanup");
  note("backup artifact cleanup", "PASS", "only this run's Artifact removed through the product UI");
  const auditTask = auditEvents.some((event) => String(event.action || "").toLowerCase().includes("backup") && String(event.outcome || "").toLowerCase() === "success");
  if (!auditTask) throw new Error("Audit has no successful backup event");
  console.log(JSON.stringify({ software: softwareResult, backup: { artifactId: createdArtifactId, taskId, size: current.size, checksum: current.checksum, verification: verifiedBody.artifact.verification, artifactRemoved: true } }));
  createdArtifactId = "";
} catch (error) { note("acceptance", "FAIL", String(error?.message || error)); process.exitCode = 1; }
finally {
  try {
    if (pendingSoftwareTaskId) {
      const pending = await json(`/api/v8/software/tasks/${encodeURIComponent(pendingSoftwareTaskId)}`);
      const state = String(pending.body?.task?.status || pending.body?.status || "").toLowerCase();
      if (["pending", "queued", "running", "installing", "uninstalling"].includes(state)) {
        note("software cleanup", "CHECK_REQUIRED", "task is still active; no duplicate lifecycle request was sent");
        process.exitCode = 1;
      } else pendingSoftwareTaskId = "";
    }
    if (softwareCleanupTarget && !pendingSoftwareTaskId) {
      const inventory = await json(`/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
      const remains = (inventory.body?.installed || []).some((item) => String(item.id || item.softwareId || "") === softwareCleanupTarget.id && item.installed === true);
      if (remains) {
        const created = await json("/api/v8/software/tasks", { method: "POST", body: JSON.stringify({ hostId, operation: "uninstall", softwareId: softwareCleanupTarget.id, version: softwareCleanupTarget.version, targetDir: "/opt/server-panel/software" }) });
        const cleanupId = String(created.body?.task?.id || "");
        if (created.status !== 201 || created.body?.success !== true || !cleanupId) throw new Error("unable to create an exact software cleanup Task");
        const started = await json(`/api/v8/software/tasks/${encodeURIComponent(cleanupId)}/start`, { method: "POST", body: "{}" });
        if (started.status !== 200 || started.body?.success !== true) throw new Error("software cleanup Task did not start");
        await waitSoftwareTask(cleanupId, "failure cleanup uninstall");
        const after = await json(`/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
        if ((after.body?.installed || []).some((item) => String(item.id || item.softwareId || "") === softwareCleanupTarget.id && item.installed === true)) throw new Error("software remains after cleanup Task");
        note("software cleanup", "PASS", "only this run's Node.js package removed through Software Task API");
      }
    }
    if (createdArtifactId) {
      const deleted = await json(`/api/v8/backups/artifacts/${encodeURIComponent(createdArtifactId)}`, { method: "DELETE", body: JSON.stringify({ confirm: true }) });
      if (deleted.status !== 200 || deleted.body?.success !== true) throw new Error("exact acceptance Artifact cleanup failed");
      note("backup failure cleanup", "PASS", "only the Artifact created by this run was deleted");
    }
  } catch (cleanupError) {
    note("cleanup", "FAIL", String(cleanupError?.message || cleanupError));
    process.exitCode = 1;
  }
  await browser.close();
}
