import path from "node:path";
import { createRequire } from "node:module";
import process from "node:process";
import { openGuestTerminal, runGuestTerminal } from "./vmlab-terminal-helpers.mjs";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.126:3302").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_VM_ID || "";
const commit = process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT || "";
const username = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "";
const password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
if (!username || !password || !hostId || !/^[0-9a-f]{40}$/.test(commit)) throw new Error("acceptance inputs are incomplete");

const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
const appMutationRequests = [];
const appRequests = [];
const pageErrors = [];
page.on("request", request => {
  if (request.url().includes("/api/v8/apps/")) appRequests.push({ method: request.method(), path: new URL(request.url()).pathname });
  if (request.method() !== "GET" && /\/api\/v8\/apps\/(?:instances|install|upgrade|uninstall|config|rollback)/i.test(request.url())) {
    appMutationRequests.push({ method: request.method(), path: new URL(request.url()).pathname });
  }
});
page.on("pageerror", error => pageErrors.push(String(error.message || error).slice(0, 180)));
function note(name, result, detail = "") { console.log(`${name}: ${result}${detail ? ` (${detail})` : ""}`); }
function terminal(status) { return ["success", "succeeded", "completed", "failed", "cancelled", "canceled", "interrupted", "unverified"].includes(String(status || "").toLowerCase()); }
async function api(pathname) {
  return page.evaluate(async pathname => {
    const response = await fetch(pathname, { credentials: "include" });
    let body = {};
    try { body = await response.json(); } catch { /* status is still reported */ }
    return { status: response.status, body };
  }, pathname);
}

try {
  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await page.locator('input[type="password"]').first().fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForURL(/\/app(?:\/|$)/, { timeout: 20000 });
  note("isolated panel login", "PASS");

  const runtime = await api("/api/v8/runtime");
  const manifest = runtime.body.manifest || runtime.body.runtime || runtime.body.data || runtime.body;
  const runtimeCommit = String(manifest.commit || "").toLowerCase();
  const runtimeVersion = String(manifest.version || "");
  const commitMatches = runtimeCommit === commit || (runtimeCommit.length >= 7 && commit.startsWith(runtimeCommit));
  if (runtime.status !== 200 || !commitMatches || !/^v1\.1-(?:web01|vmlab-debug)-/.test(runtimeVersion) || !runtimeVersion.toLowerCase().includes(commit.slice(0, 7))) {
    throw new Error(`runtime identity mismatch: ${JSON.stringify({ status: runtime.status, version: manifest.version, commit: manifest.commit, expectedCommit: commit })}`);
  }
  note("runtime identity", "PASS", `${manifest.version} ${String(manifest.commit).slice(0, 12)}`);
  const selectedHost = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}`);
  const host = selectedHost.body.host;
  if (selectedHost.status !== 200 || host?.id !== hostId || host.enabled === false) throw new Error("selected VM Host is unavailable");
  note("selected VM Host", "PASS", `${host.name || host.id}; ${host.connectionMode}`);
  if (String(host.connectionMode).toLowerCase() !== "direct") throw new Error("this test is scoped to the retained Direct SSH VM Host");

  if (process.env.PANEL_ACCEPTANCE_DIAGNOSE_COMPOSE_ACCESS === "1") {
    const terminal = await openGuestTerminal(page, base, hostId);
    const result = await runGuestTerminal(page, terminal, `id; printf 'home=%s\\n' "$HOME"; for p in /opt /opt/server-panel /opt/server-panel/compose /opt/server-panel/apps "$HOME" "$HOME/.local" "$HOME/.local/share"; do if [ -e "$p" ]; then stat -c '%A %U:%G %n' "$p"; else printf 'missing=%s\\n' "$p"; fi; done; printf 'compose_root_writable='; test -w /opt/server-panel/compose; echo $?`, 30000);
    console.log("DIRECT_COMPOSE_ACCESS_DIAGNOSTIC=" + JSON.stringify(result));
    if (result.exitCode !== 0 || !result.output.includes("compose_root_writable=")) throw new Error("product Terminal path diagnostic did not complete");
    throw new Error("READ_ONLY_HOST_PATH_DIAG_COMPLETE");
  }

  const before = await api(`/api/v8/apps/instances?hostId=${encodeURIComponent(hostId)}`);
  if (before.status !== 200) throw new Error(`cannot inspect existing application instances: HTTP ${before.status}`);
  const existingInstances = before.body.instances || [];
  console.log("EXISTING_HOST_APPLICATIONS=" + JSON.stringify(existingInstances.map(instance => ({ id: instance.id, templateId: instance.templateId, status: instance.status, deploymentTaskId: instance.deploymentTaskId, createdAt: instance.createdAt, ports: instance.ports, volumes: instance.volumes }))));
  if (process.env.PANEL_ACCEPTANCE_PROBE_ONLY === "1") {
    note("Application state reconciliation", "PASS", `${existingInstances.length} existing instance record(s); no mutation submitted`);
    const catalog = await api("/api/v8/apps");
    const docker = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
    const dockerImages = docker.body?.snapshot?.images || docker.body?.images || [];
    console.log("READ_ONLY_IMAGE_AND_CATALOG_PROBE=" + JSON.stringify({
      catalogStatus: catalog.status,
      templates: (catalog.body?.templates || []).map(item => ({ id: item.id, version: item.currentVersion || item.version, versions: (item.versions || []).map(version => version.version) })),
      dockerStatus: docker.status,
      images: dockerImages.map(item => ({ repository: item.repository || item.repoTags?.[0] || item.name, tag: item.tag || "", id: item.id || item.imageId })),
    }));
    const reconciled = [];
    for (const instance of existingInstances) {
      const taskResponse = instance.deploymentTaskId ? await api(`/api/v8/tasks/${encodeURIComponent(instance.deploymentTaskId)}`) : undefined;
      const taskLogs = instance.deploymentTaskId ? await api(`/api/v8/tasks/${encodeURIComponent(instance.deploymentTaskId)}/logs`) : undefined;
      const detailResponse = await api(`/api/v8/apps/instances/${encodeURIComponent(instance.id)}`);
      const historyResponse = await api(`/api/v8/apps/instances/${encodeURIComponent(instance.id)}/deployments`);
      const dockerResponse = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
      const containers = dockerResponse.body.snapshot?.containers || dockerResponse.body.containers || [];
      const task = taskResponse?.body?.task;
      const error = String(task?.error || task?.message || "").replace(/(password|token|secret|authorization)\s*[:=]\s*[^\s,]+/gi, "$1=[redacted]").slice(0, 420);
      reconciled.push({
        instance: { id: instance.id, templateId: instance.templateId, status: instance.status, deploymentTaskId: instance.deploymentTaskId, composeProject: instance.composeProject },
        detail: { httpStatus: detailResponse.status, health: detailResponse.body.instance?.health },
        task: task ? { httpStatus: taskResponse.status, fields: Object.keys(task), id: task.id, status: task.status, stage: task.stage, progress: task.progress, failureCode: task.failureCode, failureStage: task.failureStage, failureCategory: task.failureCategory, error } : { httpStatus: taskResponse?.status, missing: true },
        taskLogs: { httpStatus: taskLogs?.status, count: (taskLogs?.body?.logs || []).length },
        deployments: { httpStatus: historyResponse.status, items: (historyResponse.body.deployments || []).map(item => ({ operation: item.operation, status: item.status, error: String(item.error || "").replace(/(password|token|secret|authorization)\s*[:=]\s*[^\s,]+/gi, "$1=[redacted]").slice(0, 300) })) },
        docker: { httpStatus: dockerResponse.status, matchingContainers: containers.filter(container => String(container.name || "").includes(instance.composeProject)).map(container => ({ name: container.name, state: container.state, status: container.status })) },
      });
    }
    console.log(JSON.stringify({ version: manifest.version, commit: manifest.commit, hostId, reconciled }));
    throw new Error("READ_ONLY_PROBE_COMPLETE");
  }
  const port = 18300 + Math.floor(Math.random() * 500);
  const terminalPane = await openGuestTerminal(page, base, hostId);
  const homeProbe = await runGuestTerminal(page, terminalPane, `printf '%s\n' "$HOME"`, 30000);
  const home = homeProbe.output.split(/\r?\n/).map(line => line.trim()).find(line => /^\/[^\s]*$/.test(line));
  if (homeProbe.exitCode !== 0 || !home || home === "/") throw new Error("could not resolve the Direct SSH user's home through product Terminal");
  if (existingInstances.some(instance => (instance.ports || []).some(binding => Number(binding.hostPort) === port))) {
    throw new Error("generated acceptance port collides with an existing app instance");
  }

  await page.goto(`${base}/app/apps`, { waitUntil: "domcontentloaded" });
  const cards = page.locator("main div.grid > div.rounded-xl");
  await page.getByText("Nginx", { exact: true }).first().waitFor({ state: "visible", timeout: 20000 });
  let nginxCard;
  for (let i = 0; i < await cards.count(); i += 1) {
    const card = cards.nth(i);
    if (/\bNginx\b/i.test(await card.innerText())) { nginxCard = card; break; }
  }
  if (!nginxCard) throw new Error("Nginx official template card is not present in Applications catalog");
  await nginxCard.getByRole("button", { name: /查看要求、配置和可用版本|review requirements|configuration and versions/i }).click();
  await page.waitForURL(/\/app\/apps\/nginx\/?$/, { timeout: 10000 });
  await page.getByRole("button", { name: /选择主机并预检|choose host and preflight/i }).click();
  const hostSelect = page.getByLabel(/选择目标主机|choose a target host/i);
  await hostSelect.selectOption(hostId);
  await page.getByText(/高级设置|advanced settings/i).click();
  await page.getByLabel(/HTTP 服务端口|HTTP service port/i).fill(String(port));
  const preflightButton = page.getByRole("button", { name: /环境预检|preflight/i });
  await preflightButton.waitFor({ state: "visible", timeout: 10000 });
  for (let attempt = 0; attempt < 40 && !(await preflightButton.isEnabled()); attempt += 1) await page.waitForTimeout(100);
  if (!(await preflightButton.isEnabled())) {
    const selected = await hostSelect.inputValue();
    const options = await hostSelect.locator("option").evaluateAll(items => items.map(option => ({ value: option.value, label: option.textContent?.trim() })));
    const visible = (await page.locator("body").innerText().catch(() => "")).slice(0, 1400);
    const buttonHTML = await preflightButton.evaluate(button => button.outerHTML).catch(() => "missing");
    const selectHTML = await hostSelect.evaluate(select => select.outerHTML).catch(() => "missing");
    throw new Error(`host selection did not enable preflight: url=${page.url()} selected=${selected} target=${hostId} options=${JSON.stringify(options)} button=${buttonHTML} select=${selectHTML} pageErrors=${JSON.stringify(pageErrors)} visible=${visible}`);
  }
  const responsePromise = page.waitForResponse(response => response.url().includes("/api/v8/apps/preflight") && response.request().method() === "POST", { timeout: 20000 }).then(value => ({ value }), error => ({ error }));
  await preflightButton.click();
  const result = await responsePromise;
  if (result.error) {
    const visible = (await page.locator("main").innerText().catch(() => "")).slice(0, 1200);
    throw new Error(`preflight request did not reach the V8 endpoint: buttonEnabled=${await preflightButton.isEnabled()} requests=${JSON.stringify(appRequests)} pageErrors=${JSON.stringify(pageErrors)} visible=${visible} cause=${String(result.error?.message || result.error).slice(0, 200)}`);
  }
  const response = result.value;
  let body;
  try { body = await response.json(); } catch { body = {}; }
  const preflight = body.preflight || {};
  const connection = (preflight.checks || []).find(check => check.key === "host");
  if (response.status() !== 200 || preflight.canInstall !== true || !connection) {
    throw new Error(`unexpected real preflight result: HTTP ${response.status()} ${JSON.stringify({ status: preflight.status, checks: preflight.checks, errors: preflight.errors })}`);
  }
  if (appMutationRequests.length) throw new Error("unexpected app mutation was submitted during read-only preflight");
  note("Applications Direct SSH preflight", "PASS", `${preflight.status}; ${String(connection.detail).slice(0, 140)}`);

  await page.getByRole("button", { name: /下一步|next/i }).click();
  const openInstall = page.getByRole("button", { name: /安装应用|install application/i }).last();
  await openInstall.click();
  const dialog = page.getByRole("dialog");
  const installResponsePromise = page.waitForResponse(r => r.url().includes("/api/v8/apps/install") && r.request().method() === "POST", { timeout: 60000 }).then(value => ({ value }), error => ({ error }));
  await dialog.getByRole("button", { name: /确认|confirm/i }).click();
  const installObserved = await installResponsePromise;
  if (installObserved.error) throw new Error(`install click produced no response: appRequests=${JSON.stringify(appRequests)} mutations=${JSON.stringify(appMutationRequests)} pageErrors=${JSON.stringify(pageErrors)} dialog=${(await dialog.innerText().catch(() => "")).slice(0, 800)} cause=${String(installObserved.error?.message || installObserved.error).slice(0, 180)}`);
  const installResponse = installObserved.value;
  const installBody = await installResponse.json();
  if (installResponse.status() !== 201 || installBody.success !== true || !installBody.instance?.id) {
    throw new Error(`product install request failed: HTTP ${installResponse.status()} ${JSON.stringify(installBody).slice(0, 700)}`);
  }
  const instanceId = installBody.instance.id;
  const taskId = installBody.instance.deploymentTaskId || installBody.deployment?.taskId;
  if (!taskId) throw new Error("App Center response omitted its durable Deployment Task id");
  await page.waitForURL(new RegExp(`/app/apps/instances/${instanceId}$`), { timeout: 15000 });
  note("App Center install accepted", "PASS", `instance=${instanceId}; task=${taskId}`);

  let task;
  for (let attempt = 0; attempt < 180; attempt += 1) {
    const response = await api(`/api/v8/tasks/${encodeURIComponent(taskId)}`);
    if (response.status !== 200 || !response.body.task) throw new Error(`Task Center read failed: HTTP ${response.status}`);
    task = response.body.task;
    if (terminal(task.status)) break;
    await page.waitForTimeout(2000);
  }
  if (!task || !["success", "succeeded", "completed"].includes(String(task.status).toLowerCase())) {
    const logs = await api(`/api/v8/tasks/${encodeURIComponent(taskId)}/logs`);
    throw new Error(`App Center deployment Task ${task?.status || "missing"}: ${JSON.stringify({ message: task?.message, error: task?.error, logs: logs.body.logs }).slice(0, 1200)}`);
  }
  const instanceResult = await api(`/api/v8/apps/instances/${encodeURIComponent(instanceId)}`);
  if (instanceResult.status !== 200 || instanceResult.body.instance?.status !== "running" || instanceResult.body.instance?.health?.status !== "healthy") {
    throw new Error(`instance/task state mismatch after install: ${JSON.stringify(instanceResult.body).slice(0, 900)}`);
  }
  const detail = instanceResult.body.instance;
  if (detail.hostId !== hostId || !detail.composeProject || !detail.composeFile) throw new Error("installed instance lost host or Compose identity");
  const dataPath = (detail.volumes || []).find(volume => volume.name === "html")?.hostPath;
  const expectedDataPrefix = `${home}/.local/share/server-panel/apps/nginx/${instanceId}/`;
  if (!dataPath || !String(dataPath).startsWith(expectedDataPrefix)) throw new Error(`Direct application data was not isolated beneath this instance: ${dataPath || "missing"}`);
  const logs = await api(`/api/v8/apps/instances/${encodeURIComponent(instanceId)}/logs?tail=100`);
  if (logs.status !== 200) throw new Error(`application logs unavailable: HTTP ${logs.status}`);
  const deployments = await api(`/api/v8/apps/instances/${encodeURIComponent(instanceId)}/deployments`);
  if (deployments.status !== 200 || !(deployments.body.deployments || []).some(item => item.taskId === taskId && item.operation === "install")) {
    throw new Error("App Center deployment history does not reference the successful Task Center task");
  }
  const docker = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
  const containers = docker.body.snapshot?.containers || docker.body.containers || [];
  if (docker.status !== 200 || !containers.some(container => String(container.name || "").includes(detail.composeProject))) {
    throw new Error(`independent Docker snapshot did not show the installed project: HTTP ${docker.status}`);
  }
  note("App Center install + Task + health + Docker refresh", "PASS", `${task.status}; ${detail.health.status}; port=${port}`);
  await page.reload({ waitUntil: "domcontentloaded" });
  const refreshed = await api(`/api/v8/apps/instances/${encodeURIComponent(instanceId)}`);
  if (refreshed.status !== 200 || refreshed.body.instance?.status !== "running") throw new Error("App Center state did not persist after page reload");
  note("App Center refreshed state", "PASS", detail.name);

  await page.getByRole("button", { name: /卸载|uninstall/i }).click();
  const uninstallDialog = page.getByRole("dialog");
  await uninstallDialog.getByText(/删除持久化数据|delete persistent data/i).click();
  const uninstallResponsePromise = page.waitForResponse(r => r.url().includes(`/api/v8/apps/instances/${instanceId}/uninstall`) && r.request().method() === "POST", { timeout: 20000 });
  await uninstallDialog.getByRole("button", { name: /卸载|uninstall/i }).click();
  const uninstallResponse = await uninstallResponsePromise;
  const uninstallBody = await uninstallResponse.json();
  if (uninstallResponse.status() !== 200 || uninstallBody.success !== true || uninstallBody.instance?.status !== "removed") {
    throw new Error(`product uninstall failed: HTTP ${uninstallResponse.status()} ${JSON.stringify(uninstallBody).slice(0, 700)}`);
  }
  const removedDocker = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
  const removedContainers = removedDocker.body.snapshot?.containers || removedDocker.body.containers || [];
  if (removedDocker.status !== 200 || removedContainers.some(container => String(container.name || "").includes(detail.composeProject))) {
    throw new Error("Docker snapshot still contains the removed application project");
  }
  const finalInstance = await api(`/api/v8/apps/instances/${encodeURIComponent(instanceId)}`);
  if (finalInstance.status !== 200 || finalInstance.body.instance?.status !== "removed") throw new Error("removed application status did not persist");
  note("App Center product uninstall + Docker cleanup", "PASS", `dataPath=${dataPath}`);
  console.log(JSON.stringify({ version: manifest.version, commit: manifest.commit, hostId, connectionMode: host.connectionMode, template: "nginx", preflightStatus: preflight.status, taskId, taskStatus: task.status, instanceId, instanceStatus: finalInstance.body.instance.status, healthStatus: detail.health.status, port, dataPath, appMutationRequests }));
} catch (error) {
  if (["READ_ONLY_PROBE_COMPLETE", "READ_ONLY_HOST_PATH_DIAG_COMPLETE"].includes(String(error?.message || error))) {
    note("acceptance", "PASS", "read-only reconciliation only");
  } else {
  note("acceptance", "FAIL", String(error?.message || error));
  process.exitCode = 1;
  }
} finally {
  await context.close();
  await browser.close();
}
