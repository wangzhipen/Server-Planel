import fs from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import process from "node:process";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_HOST_ID || "host-769da43e-61de-4a1e-9a5b-6160a1fc2afa";
const acceptanceCredentialId = (process.env.PANEL_ACCEPTANCE_CREDENTIAL_ID || "").trim();
const credPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
const lines = (await fs.readFile(credPath, "utf8")).split(/\r?\n/).map((x) => x.trim()).filter(Boolean);
if (lines.length < 2) throw new Error("acceptance credentials are missing");
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
const [username, password] = lines;
function note(step, status, detail = "") { console.log(`${step}: ${status}${detail ? ` (${detail})` : ""}`); }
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
  const create = await json("/api/v8/software/tasks", { method: "POST", body: JSON.stringify({ hostId, operation, softwareId, version, targetDir: "/opt/server-panel/software" }) });
  if (create.status !== 201 || create.body?.success !== true) throw new Error(`${operation} create HTTP ${create.status}: ${JSON.stringify(create.body).slice(0, 1000)}`);
  const id = create.body?.task?.id; if (!id) throw new Error(`${operation} task id missing`);
  const start = await json(`/api/v8/software/tasks/${encodeURIComponent(id)}/start`, { method: "POST", body: "{}" });
  if (start.status !== 200 || start.body?.success !== true) throw new Error(`${operation} start HTTP ${start.status}`);
  await waitSoftwareTask(id, `${operation} ${softwareId}`); return id;
}

try {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const pass = page.locator('input[type="password"]').first(); if (!(await pass.isVisible())) throw new Error("login form missing");
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username); await pass.fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click(); await page.waitForTimeout(500);
  if (await page.locator('input[type="password"]').first().isVisible().catch(() => false)) throw new Error("login rejected"); note("login", "PASS");
  const hostResult = await json(`/api/v8/hosts/${encodeURIComponent(hostId)}`);
  const host = hostResult.body?.host;
  if (!host) throw new Error("host detail unavailable");
  if (!acceptanceCredentialId) throw new Error("PANEL_ACCEPTANCE_CREDENTIAL_ID is required to preserve the host credential reference");
  const hostUpdate = await json(`/api/v8/hosts/${encodeURIComponent(hostId)}`, { method: "PATCH", body: JSON.stringify({ id: host.id, name: host.name, address: host.address, connectionMode: host.connectionMode, os: "CentOS 7 x86_64", environment: host.environment, monitorType: host.monitorType, sshPort: host.sshPort, rdpPort: host.rdpPort, credentialId: acceptanceCredentialId, enabled: host.enabled }) });
  if (hostUpdate.status !== 200 || hostUpdate.body?.success !== true) throw new Error(`host platform metadata update HTTP ${hostUpdate.status}`);
  note("host platform metadata", "PASS", "CentOS 7 x86_64 from authorized SSH probe");
  const catalog = await json("/api/v8/software/catalog?page=1&pageSize=100");
  if (catalog.status !== 200 || catalog.body?.success !== true) throw new Error(`catalog HTTP ${catalog.status}`);
  const installedResponse = await json(`/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  if (installedResponse.status !== 200 || installedResponse.body?.success !== true) throw new Error(`installed HTTP ${installedResponse.status}`);
  const installed = Array.isArray(installedResponse.body.installed) ? installedResponse.body.installed : [];
  const items = Array.isArray(catalog.body.software) ? catalog.body.software : [];
  note("software catalog", "PASS", `${items.length} entries; installed ${installed.length}`);
  note("software inventory", "INFO", installed.map((item) => `${item.id || item.softwareId}:${item.installed}`).join(", "));
  if (installed.some((item) => String(item.id || item.softwareId || "") === "memcached" && item.installed === true)) {
    note("cleanup prior failed memcached install", "INFO");
    await softwareTask("uninstall", "memcached", "system");
  }
  const candidates = ["memcached", "supervisor", "git", "python", "nodejs", "redis"];
  let selected;
  for (const id of candidates) {
    const row = items.find((item) => String(item.id) === id && item.installable === true);
    const present = installed.some((item) => String(item.id || item.softwareId || "") === id && item.installed === true);
    if (!row || present) continue;
    const comp = await json(`/api/v8/software/compatibility?hostId=${encodeURIComponent(hostId)}&softwareId=${encodeURIComponent(id)}`);
    const status = String(comp.body?.compatibility?.status || comp.body?.status || "").toUpperCase();
    note(`compatibility ${id}`, comp.status === 200 && status === "INSTALLABLE" ? "PASS" : "SKIP", `${status || comp.status} ${JSON.stringify(comp.body?.compatibility || {}).slice(0, 420)}`);
    if (comp.status === 200 && status === "INSTALLABLE") { selected = { id, row, compatibility: comp.body }; break; }
  }
  if (!selected) throw new Error("no absent installable low-risk software adapter on lb01");
  const version = String(selected.row.defaultVersion || selected.row.latestVersion || "system");
  note("software selected", "PASS", `${selected.id}@${version}`);
  const pre = await json("/api/v8/software/preflight", { method: "POST", body: JSON.stringify({ hostId, softwareId: selected.id, version, targetDir: "/opt/server-panel/software" }) });
  if (pre.status !== 200 || pre.body?.success !== true) throw new Error(`software preflight HTTP ${pre.status}: ${JSON.stringify(pre.body).slice(0, 1000)}`);
  note("software preflight", "PASS", String(pre.body.status || pre.body.preflight?.status || ""));
  await softwareTask("install", selected.id, version);
  const afterInstall = await json(`/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  const installedRow = (afterInstall.body?.installed || []).find((item) => String(item.id || item.softwareId || "") === selected.id && item.installed === true);
  if (!installedRow) throw new Error("installed inventory did not contain selected software after SUCCESS");
  note("software health/inventory", "PASS", selected.id);
  await softwareTask("uninstall", selected.id, version);
  const afterRemove = await json(`/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  if ((afterRemove.body?.installed || []).some((item) => String(item.id || item.softwareId || "") === selected.id && item.installed === true)) throw new Error("software remains installed after uninstall SUCCESS");
  note("software uninstall verify", "PASS", selected.id);

  const storage = await json("/api/v8/backups/storage"); note("backup storage", storage.status === 200 && storage.body?.success === true ? "PASS" : "FAIL", `${storage.status} ${JSON.stringify(storage.body?.storage || []).slice(0, 900)}`);
  const sourcePaths = ["/var/lib/server-panel/backups/acceptance-source", "/opt/server-panel/current/data/acceptance-source", "/opt/server-panel/data", "/tmp/server-panel-acceptance"];
  let sourcePath = ""; let plan;
  for (const candidate of sourcePaths) {
    const source = { id: `acceptance-files-${Date.now()}`, kind: "files", hostId: "", name: "V1.1 acceptance files", path: candidate, engine: "", port: 0, database: "", credentialId: "", applicationInstanceId: "", includes: [], excludes: [] };
    const preflight = await json("/api/v8/backups/preflight", { method: "POST", body: JSON.stringify({ source, storageId: "local" }) });
    note(`backup preflight ${candidate}`, preflight.status === 200 && preflight.body?.success === true ? "PASS" : "SKIP", `${preflight.body?.status || preflight.status} ${JSON.stringify(preflight.body?.checks || []).slice(0, 800)}`);
    if (preflight.status === 200 && preflight.body?.success === true && String(preflight.body.status).toUpperCase() !== "BLOCKED") {
      const planned = await json("/api/v8/backups/plans", { method: "POST", body: JSON.stringify({ source, storageId: "local" }) });
      if (planned.status === 200 && planned.body?.success === true && planned.body.plan?.canExecute === true) { sourcePath = candidate; plan = { source, plan: planned.body.plan }; break; }
    }
  }
  if (!plan) throw new Error("no allowed local backup source path passed preflight");
  const create = await json("/api/v8/backups/artifacts", { method: "POST", body: JSON.stringify({ source: plan.source, planId: String(plan.plan.id), storageId: "local", policyId: "", confirm: true, idempotencyKey: `acceptance-${Date.now()}` }) });
  if ((create.status !== 201 && create.status !== 202) || create.body?.success !== true) {
    const failedTasks = await json("/api/v8/tasks?source=backup&limit=10");
    const failedArtifacts = await json("/api/v8/backups/artifacts?limit=10");
    throw new Error(`backup create HTTP ${create.status}: ${JSON.stringify(create.body).slice(0, 1200)} tasks=${JSON.stringify(failedTasks.body).slice(0, 2200)} artifacts=${JSON.stringify(failedArtifacts.body).slice(0, 1800)}`);
  }
  const artifact = create.body.artifact; const taskId = create.body.task?.id;
  if (!artifact?.id || !taskId) throw new Error("backup response missing artifact/task");
  note("backup accepted", "PASS", `${artifact.id} task=${taskId} source=${sourcePath}`);
  await waitTask(taskId, "backup");
  const detail = await json(`/api/v8/backups/artifacts/${encodeURIComponent(artifact.id)}`);
  if (detail.status !== 200 || detail.body?.success !== true) throw new Error("backup artifact detail unavailable");
  const current = detail.body.artifact || {}; if (!current.size || !current.checksum || !current.metadata) throw new Error("backup artifact missing size/checksum/metadata");
  note("backup artifact verify fields", "PASS", `${current.size} bytes`);
  const verified = await json(`/api/v8/backups/artifacts/${encodeURIComponent(artifact.id)}/verify`, { method: "POST", body: "{}" });
  if (verified.status !== 200 || verified.body?.success !== true || String(verified.body.artifact?.verification || "").toLowerCase() !== "verified") throw new Error(`backup verify failed: ${JSON.stringify(verified.body).slice(0, 1200)}`);
  note("backup checksum verify", "PASS", String(verified.body.artifact.verification));
  const artifacts = await json("/api/v8/backups/artifacts?limit=100"); note("backup artifact list refresh", artifacts.status === 200 && artifacts.body?.success === true ? "PASS" : "FAIL");
  console.log(JSON.stringify({ software: { id: selected.id, version, installed: true, uninstalled: true }, backup: { artifactId: artifact.id, taskId, size: current.size, checksum: current.checksum, verification: verified.body.artifact.verification } }));
} catch (error) { note("acceptance", "FAIL", String(error?.message || error)); process.exitCode = 1; }
finally { await browser.close(); }
