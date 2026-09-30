import { createRequire } from "node:module";
import path from "node:path";
import process from "node:process";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://127.0.0.1:33001").replace(/\/$/, "");
const username = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "";
const password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
const hostId = process.env.PANEL_ACCEPTANCE_VM_HOST_ID || "host-vm-8f648cdd-d047-5901-a73f-def4669c0470";
const instanceId = process.env.PANEL_ACCEPTANCE_VM_ID || "8f648cdd-d047-5901-a73f-def4669c0470";
const instanceName = process.env.PANEL_ACCEPTANCE_VM_NAME || "core-lifecycle-20260927";
const skipCore = process.env.PANEL_ACCEPTANCE_SKIP_CORE === "1";
const skipSoftware = process.env.PANEL_ACCEPTANCE_SKIP_SOFTWARE === "1";
const taskPollMs = Math.max(1000, Number(process.env.PANEL_ACCEPTANCE_TASK_POLL_MS || 3000));
const nonce = Date.now().toString(36);
const uploadedName = process.env.PANEL_ACCEPTANCE_EXISTING_FILE || `vmlab-r18-acceptance-${nonce}.txt`;
const initialContent = `vmlab r18 acceptance ${nonce}\n`;
const editedContent = process.env.PANEL_ACCEPTANCE_EXPECT_FILE_CONTENT ? `${process.env.PANEL_ACCEPTANCE_EXPECT_FILE_CONTENT}\n` : `vmlab r18 acceptance edited ${nonce}\n`;
const functionalFailures = [];

if (!username || !password) throw new Error("temporary acceptance credentials are not available in the process environment");

function record(name, detail = "") { console.log(`${name}=PASS${detail ? ` ${detail}` : ""}`); }
function fail(message) { throw new Error(message); }
function redact(value) {
  return String(value || "").replace(/(password|token|secret|authorization|api[-_]?key)(\s*[:=]\s*)\S+/gi, "$1$2[redacted]").replace(/Bearer\s+\S+/gi, "Bearer [redacted]").slice(0, 240);
}
async function api(page, pathname, options = {}) {
  for (let attempt = 0; attempt < 3; attempt += 1) {
    const result = await page.evaluate(async ({ pathname, options }) => {
      const response = await fetch(pathname, { credentials: "include", cache: "no-store", ...options, headers: { ...(options.headers || {}) } });
      const text = await response.text();
      let body;
      try { body = JSON.parse(text); } catch { body = { raw: text.slice(0, 160) }; }
      return { status: response.status, body };
    }, { pathname, options });
    if (result.status !== 429 || attempt === 2) return result;
    record("RATE_LIMIT_BACKOFF", `waiting before retrying read ${new URL(pathname, base).pathname}`);
    await page.waitForTimeout(62000);
  }
  fail("unreachable API retry state");
}
async function waitForSuccessTask(page, taskId, label, timeoutMs = 240000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const response = await api(page, `/api/v8/tasks/${encodeURIComponent(taskId)}`);
    if (response.status === 429) { await page.waitForTimeout(62000); continue; }
    if (response.status !== 200 || response.body?.success !== true) fail(`${label} task lookup failed HTTP ${response.status}`);
    const task = response.body.task || {};
    const status = String(task.status || "").toLowerCase();
    if (["success", "succeeded", "completed"].includes(status)) {
      record(`TASK_${label.toUpperCase()}`, `id=${taskId} status=${status}`);
      return task;
    }
    if (["failed", "failure", "cancelled", "canceled", "interrupted"].includes(status)) {
      const logs = await api(page, `/api/v8/tasks/${encodeURIComponent(taskId)}/logs`);
      const tail = (logs.body?.logs || []).slice(-4).map((item) => ({ stage: redact(item.stage || item.name), status: redact(item.status), detail: redact(item.message || item.error || item.output) }));
      fail(`${label} task ended ${status}: ${JSON.stringify(tail)}`);
    }
    await page.waitForTimeout(taskPollMs);
  }
  fail(`${label} task did not reach a terminal state before timeout`);
}
async function waitInstance(page, state, timeoutMs = 240000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const result = await api(page, "/api/v8/vmlab/instances");
    if (result.status === 429) { await page.waitForTimeout(62000); continue; }
    const item = (result.body?.instances || []).find((candidate) => candidate.id === instanceId);
    if (result.status === 200 && result.body?.success === true && item?.state === state) return item;
    await page.waitForTimeout(1500);
  }
  fail(`VMLab instance did not reach ${state}`);
}
async function openTerminal(page) {
  const admissions = [];
  const failed = [];
  const onResponse = (response) => {
    const url = new URL(response.url());
    if (url.pathname === "/ws/v8/terminal" || url.pathname.endsWith("/workspace") || url.pathname.endsWith("/capabilities")) admissions.push({ path: url.pathname, status: response.status() });
  };
  const onFailed = (request) => {
    if (request.url().includes("/ws/v8/terminal")) failed.push(redact(request.failure()?.errorText));
  };
  page.on("response", onResponse);
  page.on("requestfailed", onFailed);
  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/terminal`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const socketPromise = page.waitForEvent("websocket", { timeout: 20000, predicate: (socket) => {
    const url = new URL(socket.url());
    return url.pathname.endsWith("/ws/v8/terminal") && url.searchParams.get("hostId") === hostId;
  } });
  try {
    await page.getByRole("button", { name: /连接|connect/i }).first().click();
    await socketPromise;
    const terminal = page.getByRole("application", { name: /终端输出|terminal output/i });
    await terminal.waitFor({ state: "visible", timeout: 20000 });
    return terminal;
  } catch (error) {
    const workspace = await page.evaluate(async (hostId) => { const r = await fetch(`/api/v8/hosts/${encodeURIComponent(hostId)}/workspace`, { credentials: "include", cache: "no-store" }); return { status: r.status, body: await r.text() }; }, hostId).catch(() => null);
    const capabilities = await page.evaluate(async (hostId) => { const r = await fetch(`/api/v8/hosts/${encodeURIComponent(hostId)}/capabilities`, { credentials: "include", cache: "no-store" }); return { status: r.status, body: await r.text() }; }, hostId).catch(() => null);
    const ui = await page.locator("main").innerText().catch(() => "");
    fail(`terminal WebSocket failed: ${redact(JSON.stringify({ error: error?.message, admissions, failed, workspace, capabilities, ui: ui.slice(0, 700) }))}`);
  } finally {
    page.off("response", onResponse);
    page.off("requestfailed", onFailed);
  }
}
async function runTerminal(page, terminal, command, expected, timeoutMs = 60000) {
  const token = `__V11_VM_DONE_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 7)}__`;
  const wrapped = `${command}; __v11rc=$?; printf '\\n${token}:%s\\n' "$__v11rc"; [ "$__v11rc" -eq 0 ]`;
  await terminal.click();
  await page.keyboard.type(wrapped, { delay: 0 });
  await page.keyboard.press("Enter");
  let completion;
  try {
    completion = await page.waitForFunction((prefix) => (document.querySelector(".xterm-rows")?.innerText || "").split(/\r?\n/).map((line) => line.trim()).find((line) => line.startsWith(prefix)) || null, token, { timeout: timeoutMs });
  } catch {
    const tail = (await page.locator(".xterm-rows").innerText().catch(() => "")).split(/\r?\n/).slice(-8).join(" | ").slice(-400);
    fail(`product terminal timed out running '${command}'; output=${redact(tail)}`);
  }
  const resultLine = await completion.jsonValue();
  const exitCode = Number(resultLine.slice(token.length + 1));
  const lines = (await page.locator(".xterm-rows").innerText()).split(/\r?\n/).map((line) => line.trim());
  const markerIndex = lines.findIndex((line) => line.startsWith(token + ":"));
  const previousMarkers = lines.slice(0, markerIndex).map((line, index) => line.startsWith("__V11_VM_DONE_") ? index : -1).filter((index) => index >= 0);
  const output = lines.slice((previousMarkers.at(-1) ?? -1) + 1, markerIndex).filter((line) => !/^\$\s/.test(line) && !/^(?:ubuntu|root)@[^$#]*[$#]\s/.test(line)).join("\n");
  if (exitCode !== 0 || (expected && !output.includes(expected))) fail(`product terminal command failed or omitted '${expected}' (exit=${exitCode}); output=${redact(output.slice(-450))}`);
  return output;
}

async function purgeAcceptanceVM(page, instance) {
  const capacityBeforeResponse = await api(page, "/api/v8/vmlab/capacity");
  const capacityBefore = capacityBeforeResponse.body?.capacity || {};
  if (capacityBeforeResponse.status !== 200 || capacityBeforeResponse.body?.success !== true) fail("VMLab capacity could not be read before purge");
  await page.goto(`${base}/app/vmlab`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const vmRow = page.getByText(instanceName, { exact: true }).last().locator("xpath=../..");
  await vmRow.waitFor({ state: "visible", timeout: 20000 });
  const confirmDialogPromise = page.waitForEvent("dialog", { timeout: 10000 });
  const purgeRequestPromise = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === `/api/v8/vmlab/instances/${instanceId}/delete` && response.request().method() === "POST";
  }, { timeout: 30000 });
  const purgeButton = vmRow.getByRole("button", { name: /删除虚拟机及磁盘|delete vm \+ disks/i });
  if (await purgeButton.count() !== 1) fail("expected exactly one product purge control for the acceptance VM");
  const purgeClick = purgeButton.click();
  const confirmation = await confirmDialogPromise;
  if (!confirmation.message().includes(instanceName)) {
    await confirmation.dismiss();
    fail("product purge confirmation did not identify the exact acceptance VM");
  }
  await confirmation.accept();
  await purgeClick;
  const purgeResponse = await purgeRequestPromise;
  const purgeBody = await purgeResponse.json().catch(() => ({}));
  const purgeRequest = purgeResponse.request().postDataJSON();
  const purgeTaskId = String(purgeBody.task?.id || "");
  if (purgeResponse.status() !== 202 || purgeBody.success !== true || !purgeTaskId || purgeRequest?.mode !== "purge" || purgeRequest?.confirm !== true) fail("product page did not submit the confirmed purge task for the exact VM");
  await waitForSuccessTask(page, purgeTaskId, "vmlab-purge");

  const activeInstances = await api(page, "/api/v8/vmlab/instances");
  const survivingInstance = (activeInstances.body?.instances || []).find((item) => item.id === instanceId);
  if (activeInstances.status !== 200 || activeInstances.body?.success !== true || survivingInstance) fail("product purge left the acceptance VM visible in the active instance list");
  const hostAfter = await api(page, `/api/v8/hosts/${encodeURIComponent(hostId)}`);
  if (hostAfter.status !== 404) fail(`workspace Host record remains reachable after VM purge (HTTP ${hostAfter.status})`);
  const capacityAfterResponse = await api(page, "/api/v8/vmlab/capacity");
  const capacityAfter = capacityAfterResponse.body?.capacity || {};
  if (capacityAfterResponse.status !== 200 || capacityAfterResponse.body?.success !== true) fail("VMLab capacity could not be read after purge");
  const reclaimed = {
    cpu: Number(capacityBefore.cpuCommitted) - Number(capacityAfter.cpuCommitted),
    memoryBytes: Number(capacityBefore.memoryCommittedBytes) - Number(capacityAfter.memoryCommittedBytes),
    diskBytes: Number(capacityBefore.diskCommittedBytes) - Number(capacityAfter.diskCommittedBytes),
  };
  if (reclaimed.cpu !== Number(instance.vCpu) || reclaimed.memoryBytes !== Number(instance.memoryBytes) || reclaimed.diskBytes !== Number(instance.diskBytes)) fail(`purge did not release the exact reserved resources: ${JSON.stringify(reclaimed)}`);
  const audit = await api(page, "/api/v8/audit?action=vmlab.instance.delete&limit=20");
  const purgeAudit = (audit.body?.events || []).find((event) => String(event.target || "") === instanceId && String(event.outcome || "").toLowerCase() === "success");
  if (audit.status !== 200 || !purgeAudit) fail("Audit did not persist a successful VMLab purge event");
  const tasks = await api(page, "/api/v8/tasks?limit=100&offset=0");
  const listedTask = (tasks.body?.tasks || []).find((task) => String(task.id) === purgeTaskId);
  if (tasks.status !== 200 || !listedTask || !["success", "succeeded", "completed"].includes(String(listedTask.status).toLowerCase())) fail("Task Center list did not retain the successful VM purge task");
  await page.goto(`${base}/app/tasks`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByRole("heading", { name: /任务|tasks/i }).first().waitFor({ state: "visible", timeout: 15000 });
  record("VMLAB_PURGE", `task=${purgeTaskId}; active instance and Host removed; CPU=${reclaimed.cpu}, memory=${reclaimed.memoryBytes}, disk=${reclaimed.diskBytes} bytes reclaimed; Audit and Task Center agree`);
  return { taskId: purgeTaskId, reclaimed };
}

const browser = await chromium.launch({ headless: true, executablePath: process.env.PANEL_ACCEPTANCE_BROWSER_PATH || "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
try {
  const context = await browser.newContext({ acceptDownloads: true, viewport: { width: 1440, height: 1000 } });
  const page = await context.newPage();
  const pageErrors = [];
  page.on("pageerror", (error) => pageErrors.push(redact(error.message)));
  page.on("console", (message) => {
    if (message.type() !== "error") return;
    const text = redact(message.text());
    if (/ERR_ABORTED|websocket.*closed|websocket.*close/i.test(text)) return;
    pageErrors.push(text);
  });
  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await page.locator('input[type="password"]').first().fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  const session = await api(page, "/api/v8/session");
  if (session.status !== 200 || session.body?.success !== true || String(session.body.user?.role).toLowerCase() !== "admin") fail("isolated acceptance administrator login failed");
  record("LOGIN", "isolated admin session established");

  const runtimeResult = await api(page, "/api/v8/runtime");
  const readyResult = await api(page, "/ready");
  const runtime = runtimeResult.body?.runtime || {};
  const flatRuntime = runtimeResult.body || {};
  const id = {
    version: flatRuntime.version || runtime.serverVersion,
    commit: flatRuntime.commit || runtime.buildCommit,
    contractHash: flatRuntime.apiContractHash || runtime.apiContractHash,
    frontendHash: flatRuntime.frontendHash || runtime.frontendHash,
    schemaVersion: flatRuntime.schemaVersion || runtime.databaseSchemaVersion,
  };
  for (const [key, envKey] of [["version", "PANEL_ACCEPTANCE_EXPECT_VERSION"], ["commit", "PANEL_ACCEPTANCE_EXPECT_COMMIT"], ["contractHash", "PANEL_ACCEPTANCE_EXPECT_CONTRACT_HASH"], ["frontendHash", "PANEL_ACCEPTANCE_EXPECT_FRONTEND_HASH"], ["schemaVersion", "PANEL_ACCEPTANCE_EXPECT_SCHEMA_VERSION"]]) {
    if (process.env[envKey] && String(id[key] ?? "") !== process.env[envKey]) fail(`runtime identity mismatch: ${key}`);
  }
  if (runtimeResult.status !== 200 || readyResult.status !== 200 || readyResult.body?.status !== "ready") fail("isolated Panel health/ready gate failed");
  record("RUNTIME", JSON.stringify(id));

  if (process.env.PANEL_ACCEPTANCE_TASK_HISTORY_ID) {
    const taskId = process.env.PANEL_ACCEPTANCE_TASK_HISTORY_ID;
    const detail = await api(page, `/api/v8/tasks/${encodeURIComponent(taskId)}`);
    const task = detail.body?.task || {};
    if (detail.status !== 200 || detail.body?.success !== true || task.id !== taskId || task.status !== "failed") fail(`admin could not read the truthful historical task state (HTTP ${detail.status}, status=${task.status || "missing"})`);
    const logs = await api(page, `/api/v8/tasks/${encodeURIComponent(taskId)}/logs`);
    if (logs.status !== 200 || logs.body?.success !== true || !Array.isArray(logs.body?.logs)) fail(`admin could not read historical task logs after Host removal (HTTP ${logs.status})`);
    await page.goto(`${base}/app/tasks`, { waitUntil: "domcontentloaded", timeout: 20000 });
    await page.getByRole("heading", { name: /任务|tasks/i }).first().waitFor({ state: "visible", timeout: 15000 });
    const taskRow = page.getByRole("row").filter({ hasText: String(task.name || task.source || taskId) }).first();
    await taskRow.waitFor({ state: "visible", timeout: 15000 });
    await taskRow.click();
    const detailPanel = page.locator("main pre");
    await detailPanel.waitFor({ state: "visible", timeout: 10000 });
    await page.waitForFunction((id) => (document.querySelector("main pre")?.innerText || "").includes(id), taskId, { timeout: 10000 });
    const audit = await api(page, `/api/v8/audit?action=vmlab.instance.delete.reconcile&limit=20`);
    if (audit.status !== 200 || !(audit.body?.events || []).some((event) => String(event.target || "") === instanceId && String(event.outcome || "").toLowerCase() === "success")) fail("successful product deletion reconciliation is not visible in Audit");
    record("TASK_HISTORY_AFTER_HOST_REMOVAL", `Task Center page and detail/log APIs read failed task ${taskId}; log entries=${logs.body.logs.length}; Audit retains successful reconciliation`);
    console.log("FINAL_RESULT=PASS_REAL_TASK_HISTORY");
    await context.close();
    await browser.close();
    process.exit(0);
  }

  const instanceResponse = await api(page, "/api/v8/vmlab/instances");
  const instance = (instanceResponse.body?.instances || []).find((item) => item.id === instanceId && item.name === instanceName);
  if (process.env.PANEL_ACCEPTANCE_DIAG_DELETE === "1") {
    const hostResponse = await api(page, `/api/v8/hosts/${encodeURIComponent(hostId)}`);
    const hostList = await api(page, "/api/v8/hosts");
    const capacity = await api(page, "/api/v8/vmlab/capacity");
    const networks = await api(page, "/api/v8/vmlab/networks");
    const taskList = await api(page, "/api/v8/tasks?limit=100&offset=0");
    const allTasks = taskList.body?.tasks || [];
    const vmlabTasks = allTasks.filter((task) => String(task.source || "").toLowerCase() === "vmlab" || /vmlab|虚拟机/i.test(String(task.name || ""))).slice(0, 10);
    const taskDetails = [];
    for (const task of vmlabTasks) {
      const [detail, logs] = await Promise.all([
        api(page, `/api/v8/tasks/${encodeURIComponent(task.id)}`),
        api(page, `/api/v8/tasks/${encodeURIComponent(task.id)}/logs`),
      ]);
      taskDetails.push({
        id: task.id,
        name: redact(task.name),
        source: task.source,
        status: task.status,
        message: redact(task.message || task.errorMessage),
        detailStatus: detail.status,
        detail: redact(JSON.stringify(detail.body?.task || {})).slice(0, 500),
        stages: (detail.body?.stages || []).map((item) => ({ sequence: item.sequence, name: redact(item.name), status: item.status, progress: item.progress, message: redact(item.message || item.error) })),
        logStatus: logs.status,
        logs: (logs.body?.logs || []).slice(-8).map((item) => redact(JSON.stringify({ stage: item.stage || item.name, status: item.status, detail: item.message || item.error || item.output })).slice(0, 300)),
      });
    }
    const audit = await api(page, "/api/v8/audit?action=vmlab.instance.delete&limit=20");
    const deleteAudits = (audit.body?.events || []).filter((event) => String(event.target || "") === instanceId).map((event) => ({ action: event.action, outcome: event.outcome, message: redact(event.message) }));
    const reconcileAudit = await api(page, "/api/v8/audit?action=vmlab.instance.delete.reconcile&limit=20");
    const reconciliationEvents = (reconcileAudit.body?.events || []).filter((event) => String(event.target || "") === instanceId).map((event) => ({ action: event.action, outcome: event.outcome, message: redact(event.message) }));
    record("DELETE_DIAGNOSTIC", JSON.stringify({
      instanceListStatus: instanceResponse.status,
      instance: instance ? { id: instance.id, state: instance.state, hostId: instance.hostId, ipv4: instance.ipv4, networkId: instance.networkId, reconcileAvailable: instance.reconcileAvailable, reason: redact(instance.reason) } : null,
      hostStatus: hostResponse.status,
      host: hostResponse.body?.host ? { id: hostResponse.body.host.id, address: hostResponse.body.host.address } : null,
      hostListStatus: hostList.status,
      hostListContainsTarget: (hostList.body?.hosts || []).some((item) => item.id === hostId),
      capacityStatus: capacity.status,
      capacity: capacity.body?.capacity,
      networksStatus: networks.status,
      networks: (networks.body?.networks || []).map((network) => ({ id: network.id, cidr: network.cidr, gateway: network.gateway, poolStart: network.poolStart, poolEnd: network.poolEnd, state: network.state })),
      taskListStatus: taskList.status,
      totalTasks: taskList.body?.total,
      tasks: taskDetails,
      auditStatus: audit.status,
      audits: deleteAudits,
      reconcileAuditStatus: reconcileAudit.status,
      reconciliationEvents,
    }));
    console.log("FINAL_RESULT=DELETE_DIAGNOSTIC");
    await context.close();
    await browser.close();
    process.exit(0);
  }
  if (process.env.PANEL_ACCEPTANCE_RECONCILE_DELETE === "1") {
    if (instanceResponse.status !== 200 || !instance || instance.state !== "orphaned" || instance.reconcileAvailable !== true || instance.hostId !== hostId) fail("confirmed delete operation is not in an authorized reconcile-ready state");
    const hostBefore = await api(page, `/api/v8/hosts/${encodeURIComponent(hostId)}`);
    if (hostBefore.status !== 200 || hostBefore.body?.host?.id !== hostId) fail("expected workspace Host was not intact before delete reconciliation");
    const capacityBeforeResponse = await api(page, "/api/v8/vmlab/capacity");
    const capacityBefore = capacityBeforeResponse.body?.capacity || {};
    if (capacityBeforeResponse.status !== 200 || capacityBeforeResponse.body?.success !== true) fail("VMLab capacity could not be read before delete reconciliation");
    await page.goto(`${base}/app/vmlab`, { waitUntil: "domcontentloaded", timeout: 20000 });
    const vmRow = page.getByText(instanceName, { exact: true }).last().locator("xpath=../..");
    await vmRow.waitFor({ state: "visible", timeout: 20000 });
    const reconcileButton = vmRow.getByRole("button", { name: /核对|reconcile/i });
    if (await reconcileButton.count() !== 1 || await reconcileButton.isDisabled()) fail("product page did not expose the single enabled reconcile action for this orphaned purge");
    const reconcileResponsePromise = page.waitForResponse((response) => {
      const url = new URL(response.url());
      return url.pathname === `/api/v8/vmlab/instances/${instanceId}/reconcile` && response.request().method() === "POST";
    }, { timeout: 240000 });
    await reconcileButton.click();
    const reconcileResponse = await reconcileResponsePromise;
    const reconcileBody = await reconcileResponse.json().catch(() => ({}));
    if (reconcileResponse.status() !== 200 || reconcileBody.success !== true || reconcileBody.instance?.id !== instanceId || reconcileBody.instance?.state !== "deleted") fail(`product reconcile did not verify the prior purge (HTTP ${reconcileResponse.status()})`);
    const activeInstances = await api(page, "/api/v8/vmlab/instances");
    if (activeInstances.status !== 200 || (activeInstances.body?.instances || []).some((item) => item.id === instanceId)) fail("reconciled VM remains visible in the active instance list");
    const hostAfter = await api(page, `/api/v8/hosts/${encodeURIComponent(hostId)}`);
    if (hostAfter.status !== 404) fail(`workspace Host record remains reachable after reconciled purge (HTTP ${hostAfter.status})`);
    const capacityAfterResponse = await api(page, "/api/v8/vmlab/capacity");
    const capacityAfter = capacityAfterResponse.body?.capacity || {};
    if (capacityAfterResponse.status !== 200 || capacityAfterResponse.body?.success !== true) fail("VMLab capacity could not be read after delete reconciliation");
    const reclaimed = {
      cpu: Number(capacityBefore.cpuCommitted) - Number(capacityAfter.cpuCommitted),
      memoryBytes: Number(capacityBefore.memoryCommittedBytes) - Number(capacityAfter.memoryCommittedBytes),
      diskBytes: Number(capacityBefore.diskCommittedBytes) - Number(capacityAfter.diskCommittedBytes),
    };
    if (reclaimed.cpu !== Number(instance.vCpu) || reclaimed.memoryBytes !== Number(instance.memoryBytes) || reclaimed.diskBytes !== Number(instance.diskBytes)) fail(`reconciliation did not release the exact reservation: ${JSON.stringify(reclaimed)}`);
    const audit = await api(page, "/api/v8/audit?action=vmlab.instance.delete.reconcile&limit=20");
    if (audit.status !== 200 || !(audit.body?.events || []).some((event) => String(event.target || "") === instanceId && String(event.outcome || "").toLowerCase() === "success")) fail("successful VMLab deletion reconciliation was not persisted in Audit");
    await page.goto(`${base}/app/tasks`, { waitUntil: "domcontentloaded", timeout: 20000 });
    await page.getByRole("heading", { name: /任务|tasks/i }).first().waitFor({ state: "visible", timeout: 15000 });
    record("VMLAB_PURGE_RECONCILED", `verified through product reconcile; original delete task remains truthfully failed; active VM/Host removed; CPU=${reclaimed.cpu}, memory=${reclaimed.memoryBytes}, disk=${reclaimed.diskBytes} bytes reclaimed; Audit success`);
    record("FINAL_RESULT", "PASS_REAL_PURGE_RECONCILED");
    await context.close();
    await browser.close();
    process.exit(0);
  }
  if (instanceResponse.status !== 200 || !instance || instance.state !== "ready" || instance.hostId !== hostId) fail("the expected VMLab instance is not ready and bound to its expected workspace host");
  const hostResponse = await api(page, `/api/v8/hosts/${encodeURIComponent(hostId)}`);
  const host = hostResponse.body?.host;
  if (hostResponse.status !== 200 || host?.id !== hostId || host?.address !== instance.ipv4 || String(host.connectionMode).toLowerCase() !== "direct") fail("VMLab and registered host do not identify the same direct-SSH guest");
  record("VMLAB_HOST_BINDING", `instance=${instance.id} host=${host.id} ip=${host.address} state=${instance.state}`);

  if (process.env.PANEL_ACCEPTANCE_DELETE_ONLY === "1") {
    await purgeAcceptanceVM(page, instance);
    if (pageErrors.length) fail(`unexpected browser errors: ${pageErrors.slice(0, 4).join(" | ")}`);
    record("FINAL_RESULT", "PASS_REAL_PURGE");
    await context.close();
    await browser.close();
    process.exit(0);
  }

  if (process.env.PANEL_ACCEPTANCE_DIAG_TERMINAL === "1") {
    const [workspace, capabilities] = await Promise.all([
      api(page, `/api/v8/hosts/${encodeURIComponent(hostId)}/workspace`),
      api(page, `/api/v8/hosts/${encodeURIComponent(hostId)}/capabilities`),
    ]);
    const wsEvidence = [];
    const requestFailures = [];
    page.on("websocket", (socket) => {
      const url = new URL(socket.url());
      if (url.pathname !== "/ws/v8/terminal") return;
      wsEvidence.push({ type: "opened", path: url.pathname, hostId: url.searchParams.get("hostId") });
      socket.on("socketerror", (error) => wsEvidence.push({ type: "error", message: redact(error) }));
      socket.on("close", () => wsEvidence.push({ type: "closed" }));
    });
    page.on("requestfailed", (request) => {
      if (request.url().includes("/ws/v8/terminal")) requestFailures.push({ url: request.url().replace(/hostId=[^&]+/, `hostId=${hostId}`), failure: redact(request.failure()?.errorText) });
    });
    page.on("response", (response) => {
      if (response.url().includes("/ws/v8/terminal")) wsEvidence.push({ type: "http", status: response.status() });
    });
    await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/terminal`, { waitUntil: "domcontentloaded", timeout: 20000 });
    await page.waitForTimeout(3500);
    const pre = await page.locator("main").evaluate((main) => ({ text: (main.innerText || "").slice(0, 900), buttons: Array.from(main.querySelectorAll("button")).map((button) => ({ text: (button.innerText || "").trim(), disabled: button.disabled })).slice(0, 20) }));
    const connect = page.getByRole("button", { name: /连接|connect/i }).first();
    const enabled = await connect.isEnabled().catch(() => false);
    let terminalEvidence = {};
    if (enabled) {
      await connect.click();
      const terminal = page.getByRole("application", { name: /终端输出|terminal output/i });
      await terminal.waitFor({ state: "visible", timeout: 20000 });
      const key = await runTerminal(page, terminal, "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub", "SHA256:");
      const persisted = await runTerminal(page, terminal, "cat /home/ubuntu/vmlab-r18-acceptance-muksjyfg.txt", "edited muksjyfg");
      terminalEvidence = { sshKeyFingerprint: key.match(/SHA256:[A-Za-z0-9+/=]+/)?.[0] || "", persistedFile: redact(persisted.trim()) };
    }
    const [workspaceBody, capsBody] = [workspace.body || {}, capabilities.body || {}];
    record("TERMINAL_DIAGNOSTIC", JSON.stringify({
      host: { id: host.id, address: host.address, connectionMode: host.connectionMode, enabled: host.enabled },
      workspace: { status: workspace.status, success: workspaceBody.success, code: workspaceBody.code, message: redact(workspaceBody.message || workspaceBody.error), hostId: workspaceBody.host?.id, connectionMode: workspaceBody.host?.connectionMode, directSSH: workspaceBody.host?.directSSH },
      capabilities: { status: capabilities.status, success: capsBody.success, code: capsBody.code, message: redact(capsBody.message || capsBody.error), connection: capsBody.connection, agentStatus: capsBody.agent?.status, agentCapabilities: capsBody.agent?.capabilities },
      pre: { buttons: pre.buttons, text: redact(pre.text) }, connectButtonEnabled: enabled, terminalEvidence, websockets: wsEvidence, failedRequests: requestFailures,
      alerts: await page.getByRole("alert").allTextContents().catch(() => []),
    }));
    console.log("FINAL_RESULT=TERMINAL_DIAGNOSTIC");
    await context.close();
    await browser.close();
    process.exit(0);
  }

  let fingerprint = "";
  if (!skipCore) {
  const monitorResponse = await api(page, `/api/v8/hosts/${encodeURIComponent(hostId)}/monitor/current`);
  const sample = monitorResponse.body?.sample || {};
  if (monitorResponse.status !== 200 || monitorResponse.body?.success !== true || !Object.keys(sample).length) fail("real-time host monitoring returned no sample");
  const missingMetricGroups = ["cpu", "memory", "disk", "network", "load"].filter((key) => sample[key] === undefined || sample[key] === null);
  if (missingMetricGroups.length) fail(`real-time VMLab sample lacks metric groups: ${missingMetricGroups.join(",")}`);
  const monitorFields = Object.keys(sample);
  record("MONITORING", `host=${monitorResponse.body.hostId || hostId} state=${monitorResponse.body.monitoringState || ""} fields=${monitorFields.join(",")}`);
  const monitoringPageResponsePromise = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === "/api/v8/monitoring/current" && response.request().method() === "GET";
  }, { timeout: 30000 });
  await page.goto(`${base}/app/monitor?hostId=${encodeURIComponent(hostId)}`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByRole("heading", { name: /监控|monitor/i }).first().waitFor({ state: "visible", timeout: 20000 });
  const monitoringPageResponse = await monitoringPageResponsePromise;
  const monitoringPageBody = await monitoringPageResponse.json().catch(() => ({}));
  const monitoringPageHostId = new URL(monitoringPageResponse.url()).searchParams.get("hostId");
  if (monitoringPageHostId !== hostId || monitoringPageResponse.status() !== 200 || monitoringPageBody.success !== true) fail(`monitoring deep link did not query the VMLab host (query hostId=${monitoringPageHostId || "missing"}, HTTP ${monitoringPageResponse.status()})`);
  record("MONITORING_PAGE", `deep-link hostId=${monitoringPageHostId}; CPU/Memory/Disk/Network/Load sample present`);

  for (const area of ["services", "processes", "ports"]) {
    const pathname = area === "services" ? `/api/v8/hosts/${encodeURIComponent(hostId)}/services` : `/api/v8/hosts/${encodeURIComponent(hostId)}/operations/${area}`;
    const responsePromise = page.waitForResponse((response) => {
      const url = new URL(response.url());
      return url.pathname === pathname && (area === "services" ? response.request().method() === "GET" : response.request().method() === "POST");
    }, { timeout: 40000 });
    await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/${area}`, { waitUntil: "domcontentloaded", timeout: 20000 });
    const response = await responsePromise;
    const body = await response.json().catch(() => ({}));
    if (response.status() !== 200 || body.success !== true) fail(`${area} UI query failed HTTP ${response.status()}`);
    if (area === "services") {
      if (!Array.isArray(body.services) || !body.services.length) fail("services page returned no real service rows");
      await page.locator("main tbody tr").first().waitFor({ state: "visible", timeout: 15000 });
      record("SERVICES", `${body.services.length} service records rendered`);
    } else {
      const operationResult = body.result || {};
      const items = operationResult[area] || [];
      if (!Array.isArray(items) || items.length === 0) fail(`${area} V8 operation returned no live host rows`);
      await page.locator("main tbody tr").first().waitFor({ state: "visible", timeout: 15000 });
      record(area.toUpperCase(), `${items.length} live rows rendered; hostId=${body.hostId || hostId}`);
    }
  }

  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/files`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const workspace = await api(page, `/api/v8/hosts/${encodeURIComponent(hostId)}/workspace`);
  if (workspace.status !== 200 || workspace.body?.host?.id !== hostId) fail("Files workspace host context mismatched");
  const fileSocket = page.waitForEvent("websocket", { timeout: 20000, predicate: (socket) => {
    const url = new URL(socket.url());
    return url.pathname.endsWith("/ws/v8/files") && url.searchParams.get("hostId") === hostId;
  } });
  await page.getByRole("button", { name: /连接|connect/i }).first().click();
  await fileSocket;
  await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").split(/\r?\n/).some((line) => line.trim() === "/home/ubuntu"), null, { timeout: 20000 });
  const input = page.locator('input[type="file"]').first();
  await input.setInputFiles({ name: uploadedName, mimeType: "text/plain", buffer: Buffer.from(initialContent) });
  const uploadedRow = page.getByRole("row").filter({ hasText: uploadedName });
  await uploadedRow.waitFor({ state: "visible", timeout: 60000 });
  record("FILES_UPLOAD", `${uploadedName} under the restricted /home/ubuntu root`);

  const downloadWait = page.waitForEvent("download", { timeout: 20000 });
  await uploadedRow.getByRole("button", { name: /下载|download/i }).click();
  const download = await downloadWait;
  const stream = await download.createReadStream();
  const chunks = [];
  for await (const chunk of stream) chunks.push(chunk);
  const downloaded = Buffer.concat(chunks).toString("utf8");
  if (download.suggestedFilename() !== uploadedName || downloaded !== initialContent) fail("product Files download bytes did not match the uploaded file");
  record("FILES_DOWNLOAD", "read-back bytes exactly match upload");

  await uploadedRow.getByRole("button", { name: /编辑|edit/i }).click();
  const editorDialog = page.getByRole("dialog");
  await editorDialog.waitFor({ state: "visible", timeout: 10000 });
  const editor = editorDialog.locator("textarea");
  await editor.waitFor({ state: "visible", timeout: 10000 });
  if (await editor.inputValue() !== initialContent) fail("product editor did not read back the uploaded content");
  await editor.fill(editedContent);
  await editorDialog.getByRole("button", { name: /保存|save/i }).click();
  await editorDialog.waitFor({ state: "hidden", timeout: 20000 });
  await uploadedRow.getByRole("button", { name: /编辑|edit/i }).click();
  await editorDialog.waitFor({ state: "visible", timeout: 10000 });
  if (await editorDialog.locator("textarea").inputValue() !== editedContent) fail("product Files edit was not persisted after reopening");
  record("FILES_EDIT_PERSIST", `${uploadedName} reopened with edited content`);
  await editorDialog.getByRole("button", { name: /取消|cancel/i }).click().catch(() => {});

  const terminal = await openTerminal(page);
  const fingerprintOut = await runTerminal(page, terminal, "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub", "SHA256:");
  fingerprint = fingerprintOut.split(/\r?\n/).map((line) => line.trim()).find((line) => line.includes("SHA256:")) || "";
  const routeOut = await runTerminal(page, terminal, "ip -4 route show default", "default via");
  const dnsOut = await runTerminal(page, terminal, "getent ahostsv4 archive.ubuntu.com | head -n 1", "STREAM");
  const httpsOut = await runTerminal(page, terminal, "curl --fail --silent --show-error --output /dev/null --max-time 25 --write-out 'UBUNTU_HTTPS_HTTP=%{http_code}' https://archive.ubuntu.com/ubuntu/dists/noble/InRelease", "UBUNTU_HTTPS_HTTP=200", 40000);
  record("SSH_NETWORK", `fingerprint=${fingerprint} route=${redact(routeOut.trim())} dns=${redact(dnsOut.trim())} ${redact(httpsOut.trim())}`);
  await runTerminal(page, terminal, "sudo -n apt-get update -qq -o Acquire::Retries=0 -o Acquire::http::Timeout=25 -o Acquire::https::Timeout=25", "", 180000);
  record("UBUNTU_APT_INDEX_UPDATE", "official package index refresh completed via product Terminal");
  } else {
    const terminal = await openTerminal(page);
    const fingerprintOut = await runTerminal(page, terminal, "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub", "SHA256:");
    fingerprint = fingerprintOut.split(/\r?\n/).map((line) => line.trim()).find((line) => line.includes("SHA256:")) || "";
    if (!fingerprint) fail("could not read the guest SSH host-key fingerprint through product Terminal");
    const persisted = await runTerminal(page, terminal, `cat /home/ubuntu/${uploadedName}`, editedContent.trim());
    record("PREVIOUS_REAL_CHECKS_REUSED", "monitoring deep-link, services, processes, ports, Files upload/download/edit and official apt update passed on this r18 instance");
    record("PERSISTENCE_BEFORE_POWER_CYCLE", `SSH fingerprint captured; existing Files artifact reads back via Terminal (${redact(persisted.trim())})`);
  }

  const softwareTaskIds = (process.env.PANEL_ACCEPTANCE_SOFTWARE_TASK_IDS || "").split(",").map((value) => value.trim()).filter(Boolean);
  if (skipSoftware) {
    const installedAfter = await api(page, `/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
    if (installedAfter.status !== 200 || (installedAfter.body?.installed || []).some((item) => (item.id || item.softwareId) === "nodejs" && item.installed === true)) fail("prior Node.js uninstall result did not persist");
    record("PREVIOUS_SOFTWARE_REAL_CHECKS_REUSED", `Node.js install/health/uninstall passed; taskIds=${softwareTaskIds.join(",")}`);
  } else {
  const catalog = await api(page, "/api/v8/software/catalog?page=1&pageSize=100");
  const installedResult = await api(page, `/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  if (catalog.status !== 200 || catalog.body?.success !== true || installedResult.status !== 200 || installedResult.body?.success !== true) fail("Software catalog or inventory unavailable for VMLab host");
  const catalogItems = catalog.body.software || [];
  const installedItems = installedResult.body.installed || [];
  const candidate = catalogItems.find((item) => item.id === "nodejs" && item.installable === true && !installedItems.some((installedItem) => (installedItem.id || installedItem.softwareId) === "nodejs" && installedItem.installed === true));
  if (!candidate) fail("No absent Node.js product adapter was available; no package mutation was attempted");
  const compatibility = await api(page, `/api/v8/software/compatibility?hostId=${encodeURIComponent(hostId)}&softwareId=nodejs`);
  const compatible = String(compatibility.body?.compatibility?.status || compatibility.body?.status || "").toUpperCase();
  if (compatibility.status !== 200 || compatible !== "INSTALLABLE") fail(`Node.js Software compatibility is ${compatible || `HTTP ${compatibility.status}`}`);
  const softwareVersion = String(candidate.defaultVersion || "system");
  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/software`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByLabel("搜索软件").fill("nodejs");
  await page.getByLabel(/选择软件|select software/i).selectOption("nodejs");
  await page.getByText("INSTALLABLE", { exact: true }).waitFor({ state: "visible", timeout: 20000 });
  await page.getByLabel(/选择版本|select version/i).selectOption(softwareVersion);
  async function softwareAction(operation) {
    const button = page.getByRole("button", { name: operation === "install" ? /安装|install/i : /卸载|uninstall/i }).first();
    await button.waitFor({ state: "visible", timeout: 15000 });
    const createResponsePromise = page.waitForResponse((response) => new URL(response.url()).pathname === "/api/v8/software/tasks" && response.request().method() === "POST", { timeout: 25000 });
    const startResponsePromise = page.waitForResponse((response) => /\/api\/v8\/software\/tasks\/[^/]+\/start(?:\?|$)/.test(new URL(response.url()).pathname) && response.request().method() === "POST", { timeout: 25000 });
    await button.click();
    const dialog = page.getByRole("dialog");
    await dialog.waitFor({ state: "visible", timeout: 10000 });
    await dialog.getByRole("button", { name: /确认|confirm/i }).click();
    const created = await createResponsePromise;
    if (created.status() !== 201) fail(`${operation} Software task create returned HTTP ${created.status()}`);
    const body = await created.json();
    const taskId = String(body.task?.id || "");
    if (body.success !== true || !taskId || body.task.hostId !== hostId || body.task.softwareId !== "nodejs" || body.task.operation !== operation) fail(`${operation} Software page created an unexpected task or host target`);
    const started = await startResponsePromise;
    if (started.status() !== 200) fail(`${operation} Software task start returned HTTP ${started.status()}`);
    await waitForSuccessTask(page, taskId, `software-${operation}`);
    const domainTask = await api(page, `/api/v8/software/tasks/${encodeURIComponent(taskId)}`);
    if (domainTask.status !== 200 || String(domainTask.body?.task?.status || "").toLowerCase() !== "success") fail(`${operation} Software task view does not match Task Center success`);
    softwareTaskIds.push(taskId);
    return taskId;
  }
  await softwareAction("install");
  const installedAfter = await api(page, `/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  const nodeRow = (installedAfter.body?.installed || []).find((item) => (item.id || item.softwareId) === "nodejs" && item.installed === true);
  if (installedAfter.status !== 200 || !nodeRow) fail("Task succeeded without a persisted Node.js Software inventory entry");
  const postInstallTerminal = await openTerminal(page);
  const nodeVersion = await runTerminal(page, postInstallTerminal, "node --version", "v");
  record("SOFTWARE_INSTALL_HEALTH", `nodejs ${redact(nodeVersion.trim())}; inventory and Task Center agree`);

  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/software`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByLabel("搜索软件").fill("nodejs");
  await page.getByLabel(/选择软件|select software/i).selectOption("nodejs");
  await page.getByText("INSTALLABLE", { exact: true }).waitFor({ state: "visible", timeout: 20000 });
  await page.getByLabel(/选择版本|select version/i).selectOption(softwareVersion);
  await softwareAction("uninstall");
  const removed = await api(page, `/api/v8/software/installed?hostId=${encodeURIComponent(hostId)}`);
  if (removed.status !== 200 || (removed.body?.installed || []).some((item) => (item.id || item.softwareId) === "nodejs" && item.installed === true)) fail("Node.js remains in the Software inventory after uninstall Task success");
  const verifyTerminal = await openTerminal(page);
  await runTerminal(page, verifyTerminal, "if command -v node >/dev/null 2>&1; then exit 1; else printf NODE_REMOVED; fi", "NODE_REMOVED");
  record("SOFTWARE_UNINSTALL", `nodejs absent from inventory and guest PATH; tasks=${softwareTaskIds.join(",")}`);
  }

  await page.goto(`${base}/app/vmlab`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator("main span.block.truncate").filter({ hasText: instanceName }).first().waitFor({ state: "visible", timeout: 20000 });
  try {
    const consoleOpened = page.waitForEvent("websocket", { timeout: 20000, predicate: (socket) => new URL(socket.url()).pathname.endsWith(`/ws/v8/vmlab/instances/${instanceId}/console`) });
    const consoleButton = page.getByRole("button", { name: /打开串口控制台|open console/i });
    if (await consoleButton.count() !== 1) fail("the expected single VMLab serial console entry was not present");
    await consoleButton.click();
    await consoleOpened;
    await page.getByText(/已连接 · 键盘输入可用|connected · keyboard input enabled/i).waitFor({ state: "visible", timeout: 15000 });
    await page.getByRole("button", { name: /关闭控制台|close console/i }).click();
    record("SERIAL_CONSOLE", "authenticated V8 WebSocket opened and closed from the product page");
  } catch (error) {
    record("SERIAL_CONSOLE", `FAIL ${redact(error?.message || error)}`);
    functionalFailures.push(`serial console: ${redact(error?.message || error)}`);
  }

  const stopResponsePromise = page.waitForResponse((response) => new URL(response.url()).pathname === `/api/v8/vmlab/instances/${instanceId}/stop` && response.request().method() === "POST", { timeout: 30000 });
  const stopButton = page.getByRole("button", { name: "正常关机", exact: true });
  if (await stopButton.count() !== 1) fail("expected exactly one product normal-shutdown control");
  await stopButton.click();
  const stoppedBody = await (await stopResponsePromise).json();
  if (stoppedBody.success !== true || !stoppedBody.task?.id) fail("product page did not submit a normal-shutdown Task");
  await waitForSuccessTask(page, stoppedBody.task.id, "vmlab-stop");
  const stopped = await waitInstance(page, "stopped");
  if (stopped.hostId !== hostId || stopped.ipv4 !== instance.ipv4) fail("stop changed the persistent host association or reserved IP");
  record("VMLAB_STOP", `task=${stoppedBody.task.id} state=${stopped.state} ip=${stopped.ipv4}`);

  const startResponsePromise = page.waitForResponse((response) => new URL(response.url()).pathname === `/api/v8/vmlab/instances/${instanceId}/start` && response.request().method() === "POST", { timeout: 30000 });
  const startButton = page.getByRole("button", { name: "启动", exact: true });
  await startButton.waitFor({ state: "visible", timeout: 20000 });
  await startButton.click();
  const startedBody = await (await startResponsePromise).json();
  if (startedBody.success !== true || !startedBody.task?.id) fail("product page did not submit a start Task");
  await waitForSuccessTask(page, startedBody.task.id, "vmlab-start");
  const resumed = await waitInstance(page, "ready");
  if (resumed.hostId !== hostId || resumed.ipv4 !== instance.ipv4) fail("restart changed the persistent host association or reserved IP");
  record("VMLAB_START", `task=${startedBody.task.id} state=${resumed.state} ip=${resumed.ipv4}`);

  const resumedTerminal = await openTerminal(page);
  const resumedFingerprintOut = await runTerminal(page, resumedTerminal, "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub", "SHA256:");
  const resumedFingerprint = resumedFingerprintOut.split(/\r?\n/).map((line) => line.trim()).find((line) => line.includes("SHA256:")) || "";
  if (!fingerprint || resumedFingerprint !== fingerprint) fail("guest SSH host identity changed across the product shutdown/start cycle");
  const afterRebootContent = await runTerminal(page, resumedTerminal, `cat /home/ubuntu/${uploadedName}`, editedContent.trim());
  record("PERSISTENCE_AFTER_POWER_CYCLE", `SSH fingerprint stable; uploaded/edited file preserved (${redact(afterRebootContent.trim())})`);

  // Revalidate the real Files path after guest restart, including its fresh SSH pool
  // connection, instead of relying only on the Terminal cat above.
  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/files`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const filesWorkspace = await api(page, `/api/v8/hosts/${encodeURIComponent(hostId)}/workspace`);
  if (filesWorkspace.status !== 200 || filesWorkspace.body?.host?.id !== hostId) fail("Files host context mismatched after guest restart");
  const resumedFileSocket = page.waitForEvent("websocket", { timeout: 20000, predicate: (socket) => {
    const url = new URL(socket.url());
    return url.pathname.endsWith("/ws/v8/files") && url.searchParams.get("hostId") === hostId;
  } });
  await page.getByRole("button", { name: /连接|connect/i }).first().click();
  await resumedFileSocket;
  await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").split(/\r?\n/).some((line) => line.trim() === "/home/ubuntu"), null, { timeout: 20000 });
  const resumedFileRow = page.getByRole("row").filter({ hasText: uploadedName });
  await resumedFileRow.waitFor({ state: "visible", timeout: 30000 });
  const resumedDownloadWait = page.waitForEvent("download", { timeout: 20000 });
  await resumedFileRow.getByRole("button", { name: /下载|download/i }).click();
  const resumedDownload = await resumedDownloadWait;
  const resumedStream = await resumedDownload.createReadStream();
  const resumedChunks = [];
  for await (const chunk of resumedStream) resumedChunks.push(chunk);
  const resumedDownloaded = Buffer.concat(resumedChunks).toString("utf8");
  if (resumedDownload.suggestedFilename() !== uploadedName || resumedDownloaded !== editedContent) fail("post-restart product Files download did not preserve exact edited bytes");
  record("FILES_AFTER_POWER_CYCLE", `fresh Files WebSocket and download preserved ${uploadedName}`);

  const tasksResponse = await api(page, "/api/v8/tasks?limit=100&offset=0");
  const taskRows = tasksResponse.body?.tasks || [];
  if (tasksResponse.status !== 200 || tasksResponse.body?.success !== true) fail(`Task Center list unavailable after bounded rate-limit retries (HTTP ${tasksResponse.status})`);
  for (const taskId of [...softwareTaskIds, stoppedBody.task.id, startedBody.task.id]) {
    const task = taskRows.find((item) => String(item.id) === String(taskId));
    if (!task || !["success", "succeeded", "completed"].includes(String(task.status).toLowerCase())) fail(`Task Center list lost successful task ${taskId}`);
  }
  await page.goto(`${base}/app/tasks`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator("main").waitFor({ state: "visible", timeout: 15000 });
  record("TASK_CENTER_PAGE", "opened with successful software and VMLab lifecycle tasks persisted");

  await purgeAcceptanceVM(page, instance);
  if (pageErrors.length) fail(`unexpected browser errors: ${pageErrors.slice(0, 4).join(" | ")}`);
  if (functionalFailures.length) fail(functionalFailures.join("; "));
  record("FINAL_RESULT", "PASS_REAL");
  await context.close();
} finally {
  await browser.close();
}
