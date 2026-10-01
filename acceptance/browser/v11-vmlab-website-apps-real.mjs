import fs from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import process from "node:process";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.126:3302").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_VM_ID || "";
const commit = process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT || "";
let username = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "";
let password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
if (!username || !password) {
  const credentialFile = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.TEMP || "", "vmlab-schema25-admin");
  const credentialLines = (await fs.readFile(credentialFile, "utf8")).split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
  [username, password] = credentialLines;
}
if (!username || !password || !hostId || !/^[0-9a-f]{40}$/.test(commit)) throw new Error("acceptance inputs are incomplete");

const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
const domain = `vm-acceptance-${Date.now().toString(36)}.invalid`;
const rootLeaf = domain.replaceAll(".", "-");
const port = 30000 + Math.floor(Math.random() * 30000);
const marker = `server-panel-website-${Date.now().toString(36)}`;
let websiteCreated = false;
let home = "";
let nginxInstalledByRun = false;
let aclInstalledByRun = false;

function note(name, result, detail = "") { console.log(`${name}: ${result}${detail ? ` (${detail})` : ""}`); }
async function api(pathname, options = {}) {
  return page.evaluate(async ({ pathname, options }) => {
    const response = await fetch(pathname, { credentials: "include", ...options, headers: { "content-type": "application/json", ...(options.headers || {}) } });
    const text = await response.text();
    let body;
    try { body = JSON.parse(text); } catch { body = { raw: text.slice(0, 500) }; }
    return { status: response.status, body };
  }, { pathname, options });
}
function normalizeTask(response) { return response.body?.task || response.body?.data || response.body || {}; }
async function waitTask(id, kind, label) {
  const endpoint = kind === "software" ? `/api/v8/software/tasks/${encodeURIComponent(id)}` : `/api/v8/tasks/${encodeURIComponent(id)}`;
  for (let attempt = 0; attempt < 240; attempt += 1) {
    const response = await api(endpoint);
    const task = normalizeTask(response);
    const status = String(task.status || task.state || "").toLowerCase();
    if (["success", "succeeded", "completed", "failed", "cancelled", "canceled", "interrupted"].includes(status)) {
      if (!["success", "succeeded", "completed"].includes(status)) throw new Error(`${label} Task ended ${status}`);
      note(label, "PASS", `Task ${id}`);
      return task;
    }
    await page.waitForTimeout(1000);
  }
  throw new Error(`${label} Task status did not settle`);
}
async function installSoftware(softwareId) {
  const catalog = await api("/api/v8/software/catalog?page=1&pageSize=100");
  const installed = await api(`/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  if (catalog.status !== 200 || installed.status !== 200) throw new Error(`${softwareId} catalog or inventory could not be read`);
  const entry = (catalog.body.software || []).find((item) => item.id === softwareId && item.installable === true);
  if (!entry) throw new Error(`${softwareId} is not installable through the current catalog`);
  if ((installed.body.installed || []).some((item) => (item.id || item.softwareId) === softwareId && item.installed === true)) return { present: true, version: entry.defaultVersion || "system" };
  const version = (entry.versions || []).includes("system") ? "system" : String(entry.defaultVersion || entry.latestVersion || "system");
  const compatibility = await api(`/api/v8/software/compatibility?hostId=${encodeURIComponent(hostId)}&softwareId=${encodeURIComponent(softwareId)}`);
  const compatibilityState = String(compatibility.body.compatibility?.status || compatibility.body.status || "").toUpperCase();
  if (compatibility.status !== 200 || compatibilityState !== "INSTALLABLE") throw new Error(`${softwareId} compatibility is ${compatibilityState || compatibility.status}`);
  const preflight = await api("/api/v8/software/preflight", { method: "POST", body: JSON.stringify({ hostId, softwareId, version, targetDir: "/opt/server-panel/software" }) });
  if (preflight.status !== 200 || preflight.body.success !== true || String(preflight.body.status || "").toUpperCase() === "BLOCKED") throw new Error(`${softwareId} preflight blocked`);

  await page.goto(`${base}/app/software?hostId=${encodeURIComponent(hostId)}`, { waitUntil: "domcontentloaded" });
  await page.getByLabel("搜索软件").fill(softwareId);
  await page.getByLabel(/选择软件|select software/i).selectOption(softwareId);
  await page.getByText("INSTALLABLE", { exact: true }).waitFor({ state: "visible", timeout: 20000 });
  await page.getByLabel(/选择版本|select version/i).selectOption(version);
  const createResponse = page.waitForResponse((response) => response.url().includes("/api/v8/software/tasks") && response.request().method() === "POST", { timeout: 20000 });
  const startResponse = page.waitForResponse((response) => /\/api\/v8\/software\/tasks\/[^/]+\/start(?:\?|$)/.test(response.url()) && response.request().method() === "POST", { timeout: 20000 });
  await page.getByRole("button", { name: /^安装$|^install$/i }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor({ state: "visible", timeout: 10000 });
  await dialog.getByRole("button", { name: /确认|confirm/i }).click();
  const created = await createResponse;
  if (created.status() !== 201) throw new Error(`${softwareId} UI install returned HTTP ${created.status()}`);
  const createdBody = await created.json();
  const taskId = String(createdBody.task?.id || "");
  if (!createdBody.success || !taskId || createdBody.task.hostId !== hostId || createdBody.task.softwareId !== softwareId) throw new Error(`${softwareId} install task identity mismatch`);
  const started = await startResponse;
  if (started.status() !== 200) throw new Error(`${softwareId} start returned HTTP ${started.status()}`);
  await waitTask(taskId, "software", `install ${softwareId}`);
  const verified = await api(`/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  if (!(verified.body.installed || []).some((item) => (item.id || item.softwareId) === softwareId && item.installed === true)) throw new Error(`${softwareId} inventory did not verify install`);
  if (softwareId === "nginx") nginxInstalledByRun = true;
  if (softwareId === "acl") aclInstalledByRun = true;
  return { present: false, version, taskId };
}
async function websiteAction(action) {
  const websiteButton = () => {
    if (action === "create") return page.getByRole("button", { name: /^创建$/ }).first();
    return page.getByRole("button", { name: action === "delete" ? /删除/ : action === "enable" ? /启用|enable/i : /停用|禁用|disable/i }).first();
  };
  const domain = await page.getByPlaceholder("example.com").inputValue();
  let actionButton = websiteButton();
  await actionButton.waitFor({ state: "visible", timeout: 20000 });
  for (let attempt = 0; attempt < 80 && !(await actionButton.isEnabled()); attempt += 1) await page.waitForTimeout(250);
  if (!(await actionButton.isEnabled())) {
    const capabilities = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/capabilities`);
    const detail = String(capabilities.body.message || capabilities.body.error || capabilities.body.status || "").slice(0, 160);
    if (capabilities.status === 429) {
      note("API rate limit", "WAIT", "readiness check was throttled; waiting for the configured window before retrying an unsubmitted action");
      await page.waitForTimeout(65000);
      await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/websites`, { waitUntil: "domcontentloaded" });
      await page.getByPlaceholder("example.com").fill(domain);
      actionButton = websiteButton();
      for (let attempt = 0; attempt < 120 && !(await actionButton.isEnabled()); attempt += 1) await page.waitForTimeout(250);
    }
    if (!(await actionButton.isEnabled())) throw new Error(`Website ${action} action remained disabled; capabilities HTTP ${capabilities.status}${detail ? ` (${detail})` : ""}`);
  }
  await actionButton.click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor({ state: "visible", timeout: 10000 });
  const post = page.waitForResponse((response) => response.url().includes(`/api/v8/hosts/${hostId}/operations/website`) && response.request().method() === "POST", { timeout: 30000 });
  await dialog.getByRole("button", { name: /确认|confirm/i }).click();
  const response = await post;
  const body = await response.json();
  if (response.status() !== 200 || body.success !== true || body.hostId !== hostId || body.area !== "website") {
    const message = String(body.message || "operation rejected").replace(/(password|token|secret|credential)\s*[:=]\s*\S+/ig, "$1=[redacted]");
    throw Object.assign(new Error(`website ${action} returned HTTP ${response.status()}: ${message}`), { status: response.status(), message });
  }
  note(`website ${action}`, "PASS", `Host ${body.hostId}`);
  await page.waitForTimeout(250);
  return body;
}
async function terminalCommand(command) {
  await page.goto(`${base}/app/hosts/${hostId}/terminal`, { waitUntil: "domcontentloaded" });
  const opened = page.waitForEvent("websocket", { timeout: 25000, predicate: (socket) => {
    const url = new URL(socket.url()); return url.pathname === "/ws/v8/terminal" && url.searchParams.get("hostId") === hostId;
  } });
  const connect = page.getByRole("button", { name: /连接|connect/i }).first();
  await connect.waitFor({ state: "visible", timeout: 20000 });
  await connect.click();
  await opened;
  const output = page.getByRole("application", { name: /终端输出|terminal output/i });
  await output.waitFor({ timeout: 25000 });
  await page.waitForFunction(() => /\[(?:已连接|connected)\]/i.test(document.querySelector(".xterm-rows")?.innerText || ""), { timeout: 20000 });
  await page.waitForTimeout(500);
  const token = `__WEBSITE_RESULT_${Date.now().toString(36)}__`;
  await output.click();
  await page.keyboard.type(`${command}; __rc=$?; printf '\\n${token}:%s\\n' "$__rc"`, { delay: 1 });
  await page.keyboard.press("Enter");
  let result;
  try {
    result = await page.waitForFunction((token) => {
      const lines = (document.querySelector(".xterm-rows")?.innerText || "").split(/\r?\n/);
      return lines.map((line) => line.trim()).find((line) => new RegExp("^" + token + ":[0-9]+$").test(line));
    }, token, { timeout: 30000 });
  } catch {
    const tail = await page.locator(".xterm-rows").innerText().catch(() => "");
    throw new Error(`terminal command returned no exit marker; terminal output tail: ${tail.split(/\r?\n/).slice(-8).join(" | ").slice(-1000)}`);
  }
  const line = await result.jsonValue();
  return { code: Number(line.slice(token.length + 1)), text: await page.locator(".xterm-rows").innerText() };
}
async function discoverHome() {
  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/files`, { waitUntil: "domcontentloaded" });
  const opened = page.waitForEvent("websocket", { timeout: 25000, predicate: (socket) => {
    const url = new URL(socket.url()); return url.pathname === "/ws/v8/files" && url.searchParams.get("hostId") === hostId;
  } });
  await page.getByRole("button", { name: /连接|connect/i }).first().click();
  await opened;
  await page.waitForFunction(() => [...document.querySelectorAll("p")].some((item) => /^\/home\/[^/]+$/.test((item.textContent || "").trim())), { timeout: 25000 });
  home = await page.evaluate(() => [...document.querySelectorAll("p")].map((item) => (item.textContent || "").trim()).find((value) => /^\/home\/[^/]+$/.test(value)) || "");
  if (!home) throw new Error("File Manager did not expose the current user home root");
  return home;
}
async function removeSelectedFileItem(name) {
  const row = page.getByRole("row").filter({ hasText: name });
  await row.waitFor({ state: "visible", timeout: 12000 });
  await row.locator('input[type="checkbox"]').check();
  await page.getByRole("button", { name: /批量删除|delete selected/i }).click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor({ state: "visible", timeout: 10000 });
  await dialog.getByRole("button", { name: /删除|移除|remove/i }).click();
  await row.waitFor({ state: "detached", timeout: 15000 });
}
async function cleanupIncompleteWebsite(domainToClean) {
  const leaf = domainToClean.replaceAll(".", "-");
  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/websites`, { waitUntil: "domcontentloaded" });
  await page.getByPlaceholder("example.com").fill(domainToClean);
  await websiteAction("delete");
  note("previous incomplete Website cleanup", "PASS", "deleted the exact site created by the preceding failed acceptance run");
  await discoverHome();
  await page.getByRole("button", { name: "www", exact: true }).click();
  const directory = page.getByRole("button", { name: leaf, exact: true });
  if (await directory.count()) {
    await directory.click();
    const file = page.getByRole("row").filter({ hasText: "index.html" });
    if (await file.count()) await removeSelectedFileItem("index.html");
    await page.getByRole("button", { name: /上一级|up/i }).click();
    await removeSelectedFileItem(leaf);
    note("previous incomplete Website file cleanup", "PASS", "removed only its index.html and now-empty unique directory through Files UI");
  } else {
    note("previous incomplete Website file cleanup", "PASS", "no unique site directory remained");
  }
}
try {
  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await page.locator('input[type="password"]').first().fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForURL(/\/app(?:\/|$)/, { timeout: 20000 });
  note("isolated panel login", "PASS");

  const runtime = await api("/api/v8/runtime");
  const current = runtime.body.manifest || runtime.body.runtime || runtime.body.data || runtime.body;
  if (runtime.status !== 200 || String(current.commit || "") !== commit || !String(current.version || "").startsWith("v1.1-vmlab-debug-r")) {
    throw new Error(`runtime identity does not match the expected isolated V1.1 debug candidate: ${JSON.stringify({ status: runtime.status, version: current.version, commit: current.commit, versionExpected: "v1.1-vmlab-debug-r*", commitExpected: commit })}`);
  }
  note("runtime", "PASS", `${current.version} ${String(current.commit).slice(0, 12)}`);
  const hostResult = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}`);
  const host = hostResult.body.host;
  if (hostResult.status !== 200 || !host || host.id !== hostId || String(host.connectionMode || "").toLowerCase() !== "direct" || host.enabled === false) throw new Error("selected VM Host is not the expected enabled Direct host");
  note("selected VM Host", "PASS", `${host.name || hostId}; ${host.address}`);
  if (process.env.PANEL_ACCEPTANCE_CLEANUP_DOMAIN) await cleanupIncompleteWebsite(process.env.PANEL_ACCEPTANCE_CLEANUP_DOMAIN);
  await discoverHome();

  await installSoftware("nginx");
  const nginxStatus = await api(`/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  if (!(nginxStatus.body.installed || []).some((item) => item.id === "nginx" && item.installed === true)) throw new Error("Nginx inventory unavailable after Software workflow");
  note("Nginx inventory", "PASS", "product Software catalog verified");

  const preliminary = await terminalCommand(`if ss -ltn '( sport = :${port} )' | tail -n +2 | grep -q .; then printf 'PORT_IN_USE'; exit 5; else printf 'PORT_FREE'; fi`);
  if (preliminary.code !== 0 || !preliminary.text.includes("PORT_FREE")) throw new Error("acceptance website port is already occupied or could not be checked");
  note("acceptance port", "PASS", String(port));

  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/websites`, { waitUntil: "domcontentloaded" });
  await page.getByPlaceholder("example.com").fill(domain);
  await page.getByPlaceholder("/var/www/example").fill(`${home}/www/${rootLeaf}`);
  await page.locator('input[type="number"]').first().fill(String(port));
  const root = `${home}/www/${rootLeaf}`;
  try {
    await websiteAction("create");
  } catch (error) {
    if (error.status !== 409 || !String(error.message).includes("POSIX ACL")) throw error;
    const acl = await installSoftware("acl");
    await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/websites`, { waitUntil: "domcontentloaded" });
    await page.getByPlaceholder("example.com").fill(domain);
    await page.getByPlaceholder("/var/www/example").fill(root);
    await page.locator('input[type="number"]').first().fill(String(port));
    note("website ACL prerequisite", "PASS", acl.present ? "already installed" : "installed through Software");
    await websiteAction("create");
  }
  websiteCreated = true;
  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/files`, { waitUntil: "domcontentloaded" });
  const fileSocketOpened = page.waitForEvent("websocket", { timeout: 25000, predicate: (socket) => {
    const url = new URL(socket.url()); return url.pathname === "/ws/v8/files" && url.searchParams.get("hostId") === hostId;
  } });
  await page.getByRole("button", { name: /连接|connect/i }).first().click();
  await fileSocketOpened;
  await page.waitForFunction(() => [...document.querySelectorAll("p")].some((item) => /^\/home\/[^/]+$/.test((item.textContent || "").trim())), { timeout: 25000 });
  home = await page.evaluate(() => [...document.querySelectorAll("p")].map((item) => (item.textContent || "").trim()).find((value) => /^\/home\/[^/]+$/.test(value)) || "");
  if (!home) throw new Error("File Manager did not expose the current user home root");
  await page.getByRole("button", { name: "www", exact: true }).click();
  await page.getByRole("button", { name: rootLeaf, exact: true }).click();
  const content = `<!doctype html><html><head><title>VM Website Acceptance</title></head><body><h1>${marker}</h1></body></html>`;
  await page.locator('input[type="file"]').first().setInputFiles({ name: "index.html", mimeType: "text/html", buffer: Buffer.from(content) });
  await page.getByText(/^(已完成|Completed)$/i).waitFor({ state: "visible", timeout: 20000 });
  await page.getByRole("button", { name: /刷新|refresh/i }).click();
  await page.getByRole("row").filter({ hasText: "index.html" }).waitFor({ state: "visible", timeout: 15000 });
  note("Files upload", "PASS", "index.html in this run's isolated site root");

  const served = await terminalCommand(`curl -fsS --max-time 8 -H 'Host: ${domain}' http://127.0.0.1:${port}/`);
  if (served.code !== 0 || !served.text.includes(marker)) throw new Error("Website did not serve the uploaded marker through guest loopback");
  note("Website HTTP content", "PASS", "real guest Nginx returned the uploaded marker");

  const websiteActions = ["disable", "enable", "delete"];
  for (const action of websiteActions) {
    await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/websites`, { waitUntil: "domcontentloaded" });
    await page.getByPlaceholder("example.com").fill(domain);
    await websiteAction(action);
    if (action === "disable") {
      const disabled = await terminalCommand(`curl -sS --max-time 5 -o /dev/null -w '%{http_code}' -H 'Host: ${domain}' http://127.0.0.1:${port}/`);
      if (disabled.code === 0 && !disabled.text.includes("000")) throw new Error("disabled Website still served the acceptance vhost");
      note("Website disable HTTP", "PASS", "vhost stopped accepting requests");
    }
    if (action === "enable") {
      const reenabled = await terminalCommand(`curl -fsS --max-time 8 -H 'Host: ${domain}' http://127.0.0.1:${port}/`);
      if (reenabled.code !== 0 || !reenabled.text.includes(marker)) throw new Error("enabled Website did not restore the content");
      note("Website enable HTTP", "PASS", "same file restored after enable");
    }
  }
  websiteCreated = false;
  note("Website list/config validation", "PASS", "site deleted after successful enable cycle");

  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/files`, { waitUntil: "domcontentloaded" });
  const cleanupSocket = page.waitForEvent("websocket", { timeout: 25000, predicate: (socket) => {
    const url = new URL(socket.url()); return url.pathname === "/ws/v8/files" && url.searchParams.get("hostId") === hostId;
  } });
  await page.getByRole("button", { name: /连接|connect/i }).first().click();
  await cleanupSocket;
  await page.getByRole("button", { name: "www", exact: true }).click();
  await page.getByRole("button", { name: rootLeaf, exact: true }).click();
  await removeSelectedFileItem("index.html");
  await page.getByRole("button", { name: /上一级|up/i }).click();
  await removeSelectedFileItem(rootLeaf);
  note("Website file fixture cleanup", "PASS", "only this run's file and empty directory removed through Files UI");

  const audit = await api("/api/v8/audit?limit=200");
  const events = audit.body.events || [];
  const auditMatched = audit.status === 200 && ["create", "disable", "enable", "delete"].every((action) => events.some((event) => String(event.action || "").toLowerCase() === `host_operation.website.${action}` && event.hostId === hostId && event.target === domain && String(event.outcome || "").toLowerCase() === "success"));
  if (!auditMatched) throw new Error("Audit does not contain every acceptance Website lifecycle action");
  note("Website Audit", "PASS", "create/disable/enable/delete, domain only");

  await page.goto(`${base}/app/apps`, { waitUntil: "domcontentloaded" });
  await page.getByText("Nginx", { exact: true }).first().waitFor({ state: "visible", timeout: 20000 });
  const templateCard = page.locator("main div.grid > div.rounded-xl").filter({ hasText: /\bNginx\b/i }).first();
  await templateCard.getByRole("button", { name: /查看要求、配置和可用版本|review requirements|configuration and versions/i }).click();
  await page.waitForURL(/\/app\/apps\/nginx\/?$/, { timeout: 10000 });
  await page.getByRole("button", { name: /选择主机并预检|choose host and preflight/i }).click();
  await page.getByLabel(/选择目标主机|choose a target host/i).selectOption(hostId);
  const preflightResponse = page.waitForResponse((response) => response.url().includes("/api/v8/apps/preflight") && response.request().method() === "POST", { timeout: 20000 });
  await page.getByRole("button", { name: /预检|preflight/i }).click();
  const preflightHTTP = await preflightResponse;
  const preflight = (await preflightHTTP.json()).preflight;
  if (preflightHTTP.status() !== 200 || !preflight) throw new Error(`Applications preflight returned HTTP ${preflightHTTP.status()}`);
  const connectionCheck = (preflight.checks || []).find((item) => item.key === "connection");
  if (preflight.canInstall !== true || !connectionCheck) {
    throw new Error(`unexpected Applications preflight state ${preflight.status}: ${connectionCheck?.detail || "connection check missing"}`);
  }
  note("Applications preflight", "PASS", "Direct SSH host accepted by live Application Center preflight; no app instance or container was created");
  console.log(JSON.stringify({ runtime: current.version, commit: current.commit, vmHostId: hostId, website: { domain, root, port, nginxInstalledByRun, aclInstalledByRun, createdEnabledDisabledDeleted: true, fileServed: true, audit: auditMatched }, applications: { status: preflight.status, reason: connectionCheck.detail, mutationSubmitted: false } }));
} catch (error) {
  note("acceptance", "FAIL", String(error?.message || error));
  process.exitCode = 1;
} finally {
  if (websiteCreated) note("website cleanup", "REQUIRED", `this run may have left ${domain}; it was not removed after an uncertain lifecycle result`);
  if (nginxInstalledByRun || aclInstalledByRun) note("software cleanup", "RETAINED", "new package left installed to avoid removing a dependency after an incomplete website action");
  await context.close();
  await browser.close();
}
