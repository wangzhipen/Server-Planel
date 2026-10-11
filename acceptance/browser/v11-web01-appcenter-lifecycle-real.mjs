import path from "node:path";
import { createRequire } from "node:module";
import process from "node:process";
import { openGuestTerminal, runGuestTerminal } from "./vmlab-terminal-helpers.mjs";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_VM_ID || "";
const commit = process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT || "";
const username = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "";
const password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
let cleanupInstanceId = process.env.PANEL_ACCEPTANCE_CLEANUP_INSTANCE_ID || "";
const expectedVersion = process.env.PANEL_ACCEPTANCE_EXPECT_VERSION || "";
if (!username || !password || !hostId || !/^[0-9a-f]{40}$/.test(commit)) throw new Error("acceptance inputs are incomplete");

const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
const mutations = [];
page.on("request", request => {
  if (request.method() !== "GET" && request.url().includes("/api/v8/apps/")) mutations.push({ method: request.method(), path: new URL(request.url()).pathname });
});
function note(name, result, detail = "") { console.log(`${name}: ${result}${detail ? ` (${detail})` : ""}`); }
function fail(message) { throw new Error(message); }
function isTerminal(status) { return ["success", "succeeded", "completed", "failed", "cancelled", "canceled", "interrupted", "unverified"].includes(String(status || "").toLowerCase()); }
async function api(url) {
  for (let attempt = 0; attempt < 4; attempt += 1) {
    const result = await page.evaluate(async url => {
      const response = await fetch(url, { credentials: "include", cache: "no-store" });
      return { status: response.status, body: await response.json().catch(() => ({})) };
    }, url);
    if (result.status !== 429 || attempt === 3) return result;
    await page.waitForTimeout(1000 * (attempt + 1));
  }
  fail("unreachable read retry state");
}
async function waitTask(taskId, label, timeoutMs = 240000) {
  if (!taskId) fail(`${label} response omitted its durable taskId`);
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const result = await api(`/api/v8/tasks/${encodeURIComponent(taskId)}`);
    if (result.status !== 200 || !result.body.task) fail(`${label} Task Center read failed: HTTP ${result.status}`);
    const task = result.body.task;
    const state = String(task.status || "").toLowerCase();
    if (["success", "succeeded", "completed"].includes(state)) {
      note(`${label} Task`, "PASS", `${taskId} ${state}`);
      return task;
    }
    if (isTerminal(state)) {
      const [logs, deploymentLogs, deploymentDetail] = await Promise.all([
        api(`/api/v8/tasks/${encodeURIComponent(taskId)}/logs`),
        api(`/api/v8/deployments/${encodeURIComponent(taskId)}/logs`),
        api(`/api/v8/deployments/${encodeURIComponent(taskId)}`),
      ]);
      const scrub = value => String(value || "").replace(/(password|token|authorization|api[_ -]?key)\s*[:=]\s*\S+/gi, "$1=[redacted]");
      const centerLines = (logs.body.logs || []).map(item => scrub(item.message || item.error || item)).slice(-8);
      const deploymentLines = (deploymentLogs.body.logs || []).map(item => scrub(item.message || item.error || item)).slice(-8);
      const execution = deploymentDetail.body.task || {};
      fail(`${label} Task ${state}: ${scrub(task.error || task.message || execution.error || "").slice(0, 350)}; execution=${JSON.stringify({ http: deploymentDetail.status, phase: execution.phase, error: scrub(execution.error).slice(0, 500) })}; taskLogsHttp=${logs.status} ${JSON.stringify(centerLines).slice(0, 700)}; deploymentLogsHttp=${deploymentLogs.status} ${JSON.stringify(deploymentLines).slice(0, 1200)}`);
    }
    await page.waitForTimeout(1800);
  }
  fail(`${label} Task timed out: ${taskId}`);
}
async function waitInstance(instanceId, predicate, label, timeoutMs = 90000) {
  const deadline = Date.now() + timeoutMs;
  let last;
  while (Date.now() < deadline) {
    const result = await api(`/api/v8/apps/instances/${encodeURIComponent(instanceId)}`);
    if (result.status !== 200 || !result.body.instance) fail(`${label} instance read failed: HTTP ${result.status}`);
    last = result.body.instance;
    if (predicate(last)) return last;
    await page.waitForTimeout(1800);
  }
  fail(`${label} state timeout: ${JSON.stringify({ status: last?.status, health: last?.health?.status })}`);
}
async function dockerContainers(project) {
  const result = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
  if (result.status !== 200) fail(`independent Docker refresh failed: HTTP ${result.status}`);
  const snapshot = result.body.snapshot || result.body;
  return (snapshot.containers || []).filter(item => String(item.name || "").includes(project));
}
async function runOnGuest(command, timeoutMs = 45000) {
  const terminal = await openGuestTerminal(page, base, hostId);
  return runGuestTerminal(page, terminal, command, timeoutMs);
}
async function openFilesAt(targetPath) {
  await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/files`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const socket = page.waitForEvent("websocket", { timeout: 20000, predicate: value => {
    const url = new URL(value.url());
    return url.pathname.endsWith("/ws/v8/files") && url.searchParams.get("hostId") === hostId;
  }});
  await page.getByRole("button", { name: /连接|connect/i }).first().click();
  await socket;
  const pathText = async () => (await page.locator("main").innerText()).split(/\r?\n/).map(value => value.trim()).find(value => /^\/[A-Za-z0-9_./-]*$/.test(value)) || "";
  await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").split(/\r?\n/).some(line => /^\/[A-Za-z0-9_./-]*$/.test(line.trim())), { timeout: 20000 });
  const root = await pathText();
  if (!root || (targetPath !== root && !targetPath.startsWith(root.replace(/\/$/, "") + "/"))) fail(`Direct Files root ${root || "missing"} does not contain app data path`);
  const relative = targetPath.slice(root.replace(/\/$/, "").length).split("/").filter(Boolean);
  let current = root.replace(/\/$/, "") || "/";
  for (const segment of relative) {
    const button = page.locator("main tbody").getByRole("button", { name: segment, exact: true }).first();
    await button.waitFor({ state: "visible", timeout: 10000 });
    await button.click();
    current = current === "/" ? `/${segment}` : `${current}/${segment}`;
    const expected = current;
    await page.waitForFunction(value => (document.querySelector("main")?.innerText || "").split(/\r?\n/).some(line => line.trim() === value), expected, { timeout: 15000 });
  }
  return current;
}
async function uploadMarker(dataPath, markerName, contents) {
  await openFilesAt(dataPath);
  await page.locator('input[type="file"]').first().setInputFiles({ name: markerName, mimeType: "text/html", buffer: Buffer.from(contents) });
  await page.waitForFunction(name => Array.from(document.querySelectorAll("main tbody tr")).some(row => (row.innerText || "").includes(name)), markerName, { timeout: 60000 });
  note("Files upload to application data", "PASS", markerName);
}
async function installNginx(port, label) {
  await page.goto(`${base}/app/apps`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const cards = page.locator("main div.grid > div.rounded-xl");
  await page.getByText("Nginx", { exact: true }).first().waitFor({ state: "visible", timeout: 20000 });
  let card;
  for (let index = 0; index < await cards.count(); index += 1) if (/\bNginx\b/i.test(await cards.nth(index).innerText())) { card = cards.nth(index); break; }
  if (!card) fail("official Nginx template not present");
  await card.getByRole("button", { name: /查看要求、配置和可用版本|review requirements|configuration and versions/i }).click();
  await page.waitForURL(/\/app\/apps\/nginx\/?$/, { timeout: 10000 });
  await page.getByRole("button", { name: /选择主机并预检|choose host and preflight/i }).click();
  await page.getByLabel(/选择目标主机|choose a target host/i).selectOption(hostId);
  await page.getByText(/高级设置|advanced settings/i).click();
  await page.getByLabel(/HTTP 服务端口|HTTP service port/i).fill(String(port));
  const preflight = page.getByRole("button", { name: /环境预检|preflight/i });
  await preflight.waitFor({ state: "visible", timeout: 10000 });
  await page.waitForFunction(() => {
    const button = Array.from(document.querySelectorAll("button")).find(item => /环境预检|preflight/i.test(item.innerText || ""));
    return button && !button.disabled;
  }, { timeout: 20000 });
  const preflightResponsePromise = page.waitForResponse(value => value.url().includes("/api/v8/apps/preflight") && value.request().method() === "POST", { timeout: 30000 });
  await preflight.click();
  const preflightResponse = await preflightResponsePromise;
  const preflightBody = await preflightResponse.json();
  if (preflightResponse.status() !== 200 || preflightBody.preflight?.canInstall !== true) fail(`${label} preflight failed: HTTP ${preflightResponse.status()} ${JSON.stringify(preflightBody.preflight?.errors || preflightBody).slice(0, 500)}`);
  await page.getByRole("button", { name: /下一步|next/i }).click();
  await page.getByRole("button", { name: /安装应用|install application/i }).last().click();
  const dialog = page.getByRole("dialog");
  const responsePromise = page.waitForResponse(value => value.url().includes("/api/v8/apps/install") && value.request().method() === "POST", { timeout: 45000 });
  await dialog.getByRole("button", { name: /确认|confirm/i }).click();
  const response = await responsePromise;
  const body = await response.json();
  if (response.status() !== 201 || body.success !== true || !body.instance?.id) fail(`${label} install rejected: HTTP ${response.status()} ${JSON.stringify(body).slice(0, 600)}`);
  const instanceId = body.instance.id;
  await page.waitForURL(new RegExp(`/app/apps/instances/${instanceId}$`), { timeout: 15000 });
  const taskId = body.instance.deploymentTaskId || body.deployment?.taskId;
  await waitTask(taskId, `${label} install`);
  const instance = await waitInstance(instanceId, value => value.status === "running" && value.health?.status === "healthy", `${label} installed healthy`);
  if (instance.hostId !== hostId || !instance.composeProject) fail(`${label} instance lost host/Compose association`);
  const dataPath = (instance.volumes || []).find(volume => volume.name === "html")?.hostPath;
  if (!dataPath || !/^\/home\/ubuntu\/.local\/share\/server-panel\/apps\/nginx\/[0-9a-f-]+\/html$/.test(dataPath)) fail(`${label} data directory is not instance-isolated: ${dataPath || "missing"}`);
  const containers = await dockerContainers(instance.composeProject);
  if (!containers.some(value => /running/i.test(String(value.state || value.status)))) fail(`${label} successful task has no running container in independent Docker snapshot`);
  note(`${label} install and health`, "PASS", `${instanceId}; port=${port}`);
  return { instanceId, dataPath, project: instance.composeProject, taskId, port };
}
async function submitAction(app, action, expectedStatus) {
  await page.goto(`${base}/app/apps/instances/${encodeURIComponent(app.instanceId)}`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByRole("button", { name: new RegExp(`^${action === "restart" ? "重启|Restart" : action === "stop" ? "停止|Stop" : "启动|Start"}$`, "i") }).click();
  const dialog = page.getByRole("dialog");
  const responsePromise = page.waitForResponse(value => value.url().includes(`/api/v8/apps/instances/${app.instanceId}/actions`) && value.request().method() === "POST", { timeout: 20000 });
  await dialog.getByRole("button", { name: /确认执行|确认|confirm/i }).last().click();
  const response = await responsePromise;
  const body = await response.json();
  if (response.status() !== 200 || body.success !== true) fail(`${action} product action rejected: HTTP ${response.status()} ${JSON.stringify(body).slice(0, 500)}`);
  const taskId = body.deployment?.taskId || body.instance?.deploymentTaskId;
  await waitTask(taskId, `App ${action}`);
  const instance = await waitInstance(app.instanceId, value => value.status === expectedStatus && (expectedStatus !== "running" || value.health?.status === "healthy"), `App ${action}`);
  const containers = await dockerContainers(app.project);
  const running = containers.some(value => /running/i.test(String(value.state || value.status)));
  if ((expectedStatus === "running") !== running) fail(`${action} persisted instance and Docker state disagree: ${JSON.stringify(containers.map(value => ({ state: value.state, status: value.status })))}`);
  const deployments = await api(`/api/v8/apps/instances/${encodeURIComponent(app.instanceId)}/deployments`);
  if (deployments.status !== 200 || !(deployments.body.deployments || []).some(value => value.taskId === taskId && value.operation === action && value.status === "success")) fail(`${action} was not recorded as a successful deployment matching Task Center`);
  note(`App ${action} + Docker verify`, "PASS", `${instance.status}; task=${taskId}`);
  return instance;
}
async function uninstall(app, deleteData) {
  await page.goto(`${base}/app/apps/instances/${encodeURIComponent(app.instanceId)}`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByRole("button", { name: /卸载|uninstall/i }).click();
  const dialog = page.getByRole("dialog");
  await dialog.locator('input[name="app-data-retention"]').nth(deleteData ? 1 : 0).check();
  const responsePromise = page.waitForResponse(value => value.url().includes(`/api/v8/apps/instances/${app.instanceId}/uninstall`) && value.request().method() === "POST", { timeout: 20000 });
  await dialog.getByRole("button", { name: /卸载|uninstall/i }).click();
  const response = await responsePromise;
  const body = await response.json();
  if (response.status() !== 200 || body.success !== true) fail(`uninstall request rejected: HTTP ${response.status()} ${JSON.stringify(body).slice(0, 500)}`);
  const taskId = body.deployment?.taskId || body.instance?.deploymentTaskId;
  await waitTask(taskId, `App uninstall ${deleteData ? "delete-data" : "retain-data"}`);
  await waitInstance(app.instanceId, value => value.status === "removed", "App uninstalled");
  const containers = await dockerContainers(app.project);
  if (containers.length) fail(`uninstall left Docker containers: ${JSON.stringify(containers.map(value => value.name))}`);
  const deployments = await api(`/api/v8/apps/instances/${encodeURIComponent(app.instanceId)}/deployments`);
  const op = deleteData ? "uninstall_delete_data" : "uninstall";
  if (deployments.status !== 200 || !(deployments.body.deployments || []).some(value => value.taskId === taskId && value.operation === op && value.status === "success")) fail(`uninstall history did not match Task Center for ${op}`);
  note(`App uninstall ${deleteData ? "and data deletion" : "with data retained"}`, "PASS", `${app.instanceId}; no containers`);
}

try {
  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await page.locator('input[type="password"]').first().fill(password);
  await page.getByRole("button", { name: /sign in|login|登录|登陆/i }).click();
  await page.waitForURL(/\/app(?:\/|$)/, { timeout: 20000 });
  note("web01 product login", "PASS");
  const runtime = await api("/api/v8/runtime");
  const manifest = runtime.body.manifest || runtime.body.runtime || runtime.body.data || runtime.body;
  const runtimeCommit = String(manifest.commit || "").toLowerCase();
  if (runtime.status !== 200 || !(runtimeCommit === commit || (runtimeCommit.length >= 7 && commit.startsWith(runtimeCommit))) || (expectedVersion ? manifest.version !== expectedVersion : !String(manifest.version).includes(commit.slice(0, 7)))) fail("live runtime identity does not match the tested source commit/version");
  const hostResult = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}`);
  const host = hostResult.body.host;
  if (hostResult.status !== 200 || host?.id !== hostId || host.enabled === false || String(host.connectionMode).toLowerCase() !== "direct") fail("the retained Direct SSH VM Host is not available");
  let currentApps = await api(`/api/v8/apps/instances?hostId=${encodeURIComponent(hostId)}`);
  if (currentApps.status !== 200) fail(`App Center inventory read failed: HTTP ${currentApps.status}`);
  const existingApps = currentApps.body.instances || [];
  if (!cleanupInstanceId && process.env.PANEL_ACCEPTANCE_CLEANUP_LATEST_FAILED === "1") {
    const failed = existingApps.filter(value => value.status === "failed" && value.hostId === hostId && value.templateId === "nginx" && value.composeProject);
    if (failed.length !== 1) fail(`expected one owned failed Nginx fixture for safe product cleanup; found ${failed.length}`);
    cleanupInstanceId = failed[0].id;
  }
  if (process.env.PANEL_ACCEPTANCE_INSPECT_ONLY === "1") {
    const failedDetails = await Promise.all(existingApps.filter(value => value.status === "failed" && value.deploymentTaskId).map(async value => {
      const taskResult = await api(`/api/v8/tasks/${encodeURIComponent(value.deploymentTaskId)}`);
      const task = taskResult.body.task || {};
      const logsResult = await api(`/api/v8/tasks/${encodeURIComponent(value.deploymentTaskId)}/logs`);
      const containers = await dockerContainers(value.composeProject || "");
      const error = String(task.error || task.message || "").replace(/(password|token|authorization|api[_ -]?key)\s*[:=]\s*\S+/gi, "$1=[redacted]").slice(0, 700);
      const recentLogs = (logsResult.body.logs || []).slice(-4).map(item => ({ stage: item.stage || item.type || "", message: String(item.message || item.error || "").replace(/(password|token|authorization|api[_ -]?key)\s*[:=]\s*\S+/gi, "$1=[redacted]").slice(0, 240) }));
      return { instanceId: value.id, taskId: value.deploymentTaskId, taskReadStatus: taskResult.status, taskStatus: task.status || "", stage: task.stage || "", error, matchingContainerCount: containers.length, logReadStatus: logsResult.status, recentLogs };
    }));
    console.log(JSON.stringify({ version: manifest.version, commit: manifest.commit, host: { id: host.id, name: host.name, connectionMode: host.connectionMode }, instances: existingApps.map(value => ({ id: value.id, hostId: value.hostId, templateId: value.templateId, status: value.status, composeProject: value.composeProject || "", taskId: value.deploymentTaskId || "" })), failedDetails }));
    process.exit(0);
  }
  if (existingApps.some(value => value.status === "failed" && value.id !== cleanupInstanceId)) {
    fail("an unlisted failed App Center instance exists; refusing to start another installation");
  }
  const activeApps = () => existingApps.filter(value => !["removed", "failed"].includes(String(value.status || "").toLowerCase()));
  const priorFailure = existingApps.find(value => value.id === cleanupInstanceId);
  if (priorFailure) {
    const detail = await api(`/api/v8/apps/instances/${encodeURIComponent(cleanupInstanceId)}`);
    const stale = detail.body.instance;
    if (detail.status !== 200 || stale?.hostId !== hostId || stale?.status !== "failed" || stale?.templateId !== "nginx" || !stale?.composeProject) {
      fail("the explicitly named prior App Center fixture is not the expected failed Nginx instance; refusing cleanup");
    }
    if (activeApps().some(value => value.id !== cleanupInstanceId)) fail("other active App Center resources exist; refusing cleanup");
    const staleContainers = await dockerContainers(stale.composeProject);
    if (staleContainers.length) fail(`failed App Center fixture still owns containers: ${JSON.stringify(staleContainers.map(value => value.name))}`);
    note("prior failed disposable fixture verified", "PASS", `${cleanupInstanceId}; no containers; historical task left unchanged`);
    await uninstall({ instanceId: cleanupInstanceId, project: stale.composeProject }, true);
    currentApps = await api(`/api/v8/apps/instances?hostId=${encodeURIComponent(hostId)}`);
    if (currentApps.status !== 200 || (currentApps.body.instances || []).some(value => !["removed", "failed"].includes(String(value.status || "").toLowerCase()))) {
      fail("prior failed App Center fixture cleanup did not leave the host free of active resources");
    }
  } else if (activeApps().length) {
    fail("host has active App Center resources; refusing to overwrite them");
  }
  if (process.env.PANEL_ACCEPTANCE_CLEANUP_ONLY === "1") {
    const refreshed = await api(`/api/v8/apps/instances?hostId=${encodeURIComponent(hostId)}`);
    if (refreshed.status !== 200 || (refreshed.body.instances || []).some(value => !["removed", "failed"].includes(String(value.status || "").toLowerCase()))) fail("cleanup-only run found an active App Center instance");
    const diagnostics = await runOnGuest("for url in https://registry-1.docker.io/v2/ https://docker.m.daocloud.io/v2/ https://public.ecr.aws/v2/ https://archive.ubuntu.com/ubuntu/; do host=${url#https://}; host=${host%%/*}; code=$(curl -sS -o /dev/null -w '%{http_code}' --connect-timeout 5 --max-time 12 \"$url\" 2>/dev/null || true); printf '%s=%s ' \"$host\" \"$code\"; done; for image in docker.m.daocloud.io/library/nginx:1.27.1 public.ecr.aws/nginx/nginx:1.27.1; do timeout 18s sudo -n docker manifest inspect \"$image\" >/dev/null 2>&1; printf 'manifest_%s=%s ' \"${image%%/*}\" \"$?\"; done; sudo -n docker info --format 'docker_server={{.ServerVersion}} mirrors={{json .RegistryConfig.Mirrors}}' 2>&1 | head -2; sudo -n docker image ls --format '{{.Repository}}:{{.Tag}}' | grep -E '(nginx:1\\.27\\.1$)' || true", 105000);
    note("App Center cleanup-only", "PASS", "failed fixture removed through product; historical install Task retained");
    console.log(JSON.stringify({ version: manifest.version, commit: manifest.commit, hostId, networkDiagnosticsExitCode: diagnostics.exitCode, networkDiagnostics: diagnostics.output }));
    process.exit(0);
  }
  note("App Center empty-state and target host", "PASS", `${host.name}; ${manifest.version}`);
  const port1 = 18300 + Math.floor(Math.random() * 250);
  const first = await installNginx(port1, "Nginx retain-data");
  const token1 = `VMLAB_APP_DATA_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`;
  const marker1 = `acceptance-${Date.now()}-${Math.random().toString(36).slice(2, 6)}.html`;
  await uploadMarker(first.dataPath, marker1, token1);
  const productHTTP = await runOnGuest(`curl -fsS --max-time 8 http://127.0.0.1:${port1}/${marker1} | grep -Fx '${token1}' && printf 'APP_HTTP_MARKER_OK\\n'`);
  if (productHTTP.exitCode !== 0 || !productHTTP.output.includes("APP_HTTP_MARKER_OK")) fail("product Terminal could not fetch Files-uploaded content through the app HTTP port");
  note("Files-to-App HTTP path", "PASS", `port=${port1}`);
  await submitAction(first, "restart", "running");
  const afterRestartHTTP = await runOnGuest(`curl -fsS --max-time 8 http://127.0.0.1:${port1}/${marker1} | grep -Fx '${token1}'`);
  if (afterRestartHTTP.exitCode !== 0 || !afterRestartHTTP.output.includes(token1)) fail("application marker did not survive restart");
  await submitAction(first, "stop", "stopped");
  const stoppedHTTP = await runOnGuest(`if curl -fsS --max-time 3 http://127.0.0.1:${port1}/${marker1}; then exit 1; else printf 'APP_STOPPED_HTTP_UNAVAILABLE\\n'; fi`);
  if (stoppedHTTP.exitCode !== 0 || !stoppedHTTP.output.includes("APP_STOPPED_HTTP_UNAVAILABLE")) fail("stopped app remained reachable");
  await submitAction(first, "start", "running");
  const startedHTTP = await runOnGuest(`curl -fsS --max-time 8 http://127.0.0.1:${port1}/${marker1} | grep -Fx '${token1}'`);
  if (startedHTTP.exitCode !== 0 || !startedHTTP.output.includes(token1)) fail("application marker did not return after start");
  const appLogs = await api(`/api/v8/apps/instances/${encodeURIComponent(first.instanceId)}/logs?tail=100`);
  if (appLogs.status !== 200 || !(appLogs.body.logs || []).some(value => String(value).includes(marker1))) fail("App Center logs did not record the real HTTP request");
  note("App logs + real response", "PASS", marker1);
  await uninstall(first, false);
  const retained = await runOnGuest(`test -f '${first.dataPath}/${marker1}' && test "$(cat -- '${first.dataPath}/${marker1}')" = '${token1}' && printf 'APP_DATA_RETAINED\\n'`);
  if (retained.exitCode !== 0 || !retained.output.includes("APP_DATA_RETAINED")) fail("uninstall-retain-data removed or changed the uploaded app data");
  note("retained data after product uninstall", "PASS", first.dataPath);

  const port2 = 18560 + Math.floor(Math.random() * 200);
  const second = await installNginx(port2, "Nginx delete-data");
  const token2 = `VMLAB_APP_DELETE_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`;
  const marker2 = `acceptance-delete-${Date.now()}-${Math.random().toString(36).slice(2, 6)}.html`;
  await uploadMarker(second.dataPath, marker2, token2);
  const beforeDelete = await runOnGuest(`test "$(cat -- '${second.dataPath}/${marker2}')" = '${token2}'`);
  if (beforeDelete.exitCode !== 0) fail("Files-uploaded marker missing before delete-data uninstall");
  await uninstall(second, true);
  const deleted = await runOnGuest(`test ! -e '${second.dataPath}' && printf 'APP_DATA_DELETED\\n'`);
  if (deleted.exitCode !== 0 || !deleted.output.includes("APP_DATA_DELETED")) fail("product delete-data uninstall left the instance data directory");
  note("deleted data after product uninstall", "PASS", second.dataPath);
  const refreshedApps = await api(`/api/v8/apps/instances?hostId=${encodeURIComponent(hostId)}`);
  if (refreshedApps.status !== 200 || (refreshedApps.body.instances || []).some(value => !["removed", "failed"].includes(value.status))) fail("App Center inventory contains an active test instance after cleanup");
  console.log(JSON.stringify({ version: manifest.version, commit: manifest.commit, hostId, tests: ["install", "health", "files-upload", "HTTP-response", "restart", "stop", "start", "logs", "uninstall-retain-data", "uninstall-delete-data", "Task Center", "Docker refresh"], appInstances: [first.instanceId, second.instanceId], dataPaths: [first.dataPath, second.dataPath], ports: [port1, port2], mutations }));
} catch (error) {
  note("App Center real acceptance", "FAIL", String(error?.message || error).slice(0, 1300));
  process.exitCode = 1;
} finally {
  await context.close();
  await browser.close();
}
