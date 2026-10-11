import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";
import { openGuestTerminal, runGuestTerminal } from "./vmlab-terminal-helpers.mjs";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_VM_ID || "";
const expectedCommit = (process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT || "").toLowerCase();
const username = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "";
const password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
const project = process.env.PANEL_ACCEPTANCE_PROJECT || "web01-compose-1003";
const port = Number(process.env.PANEL_ACCEPTANCE_PROJECT_PORT || "49123");
const projectRuntimeName = process.env.PANEL_ACCEPTANCE_PROJECT_RUNTIME || "";
const resumeSaved = process.env.PANEL_ACCEPTANCE_RESUME_SAVED === "1";
const image = "docker.m.daocloud.io/library/nginx:1.13.12-alpine";
if (!hostId || !/^[0-9a-f]{40}$/.test(expectedCommit) || !username || !password || !/^[a-z][a-z0-9-]{0,31}$/.test(project) || port < 1024 || port > 65535 || (resumeSaved && !/^sp-[a-f0-9]{12}-[a-z][a-z0-9-]{0,31}$/.test(projectRuntimeName))) {
  throw new Error("acceptance inputs are incomplete or invalid");
}

const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext();
const page = await context.newPage();
const taskIds = [];
function note(name, status, detail = "") { console.log(`${name}: ${status}${detail ? ` (${detail})` : ""}`); }
function terminal(status) { return ["success", "succeeded", "completed", "failed", "cancelled", "canceled", "interrupted", "unverified"].includes(String(status || "").toLowerCase()); }
async function api(pathname) {
  return page.evaluate(async pathname => {
    const response = await fetch(pathname, { credentials: "include", cache: "no-store" });
    let body = {};
    try { body = await response.json(); } catch { /* status remains useful */ }
    return { status: response.status, body };
  }, pathname);
}
async function waitTask(taskId, label) {
  const deadline = Date.now() + 180000;
  let task;
  while (Date.now() < deadline) {
    const result = await api(`/api/v8/tasks/${encodeURIComponent(taskId)}`);
    if (result.status !== 200 || !result.body.task) throw new Error(`${label}: Task Center read HTTP ${result.status}`);
    task = result.body.task;
    if (terminal(task.status)) break;
    await page.waitForTimeout(1500);
  }
  if (!task || !["success", "succeeded", "completed"].includes(String(task.status).toLowerCase())) {
    const logs = await api(`/api/v8/tasks/${encodeURIComponent(taskId)}/logs`);
    const safe = JSON.stringify({ status: task?.status, message: task?.message, error: task?.errorMessage || task?.error, logs: logs.body?.logs }).replace(/(password|token|secret|authorization)\s*[:=]\s*[^\s,]+/gi, "$1=[redacted]").slice(0, 1000);
    throw new Error(`${label}: task failed or did not settle ${safe}`);
  }
  taskIds.push({ action: label, id: taskId, status: task.status });
  return task;
}
async function perform(buttonName, label, taskExpected) {
  const responsePromise = page.waitForResponse(response => response.request().method() === "POST" && new URL(response.url()).pathname === `/api/v8/hosts/${hostId}/docker`, { timeout: 30000 }).then(response => ({ response }), error => ({ error }));
  await page.getByRole("button", { name: buttonName, exact: true }).click();
  const observed = await responsePromise;
  if (observed.error) throw new Error(`${label}: product request was not observed (${String(observed.error?.message || observed.error).slice(0, 140)})`);
  const response = observed.response;
  let body = {};
  try { body = await response.json(); } catch { /* asserted below */ }
  if (response.status() < 200 || response.status() >= 300 || body.success !== true) {
    throw new Error(`${label}: product request HTTP ${response.status()} ${JSON.stringify(body).slice(0, 700)}`);
  }
  const taskId = String(body.task?.id || "");
  if (taskExpected && !taskId) throw new Error(`${label}: response omitted Task Center id`);
  if (!taskExpected && taskId) throw new Error(`${label}: read-only operation unexpectedly created a Task`);
  if (taskId) await waitTask(taskId, label);
  if (taskExpected) {
    await page.getByRole("button", { name: buttonName, exact: true }).waitFor({ state: "visible", timeout: 10000 });
    await page.waitForFunction(name => {
      const button = [...document.querySelectorAll("button")].find(item => item.textContent?.trim() === name);
      return Boolean(button && !button.disabled);
    }, buttonName, { timeout: 120000 });
  }
  note(label, "PASS", taskId || `HTTP ${response.status()}`);
  return body;
}

try {
  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await page.locator('input[type="password"]').first().fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForURL(/\/app(?:\/|$)/, { timeout: 20000 });
  note("panel login", "PASS");

  const runtime = await api("/api/v8/runtime");
  const manifest = runtime.body.manifest || runtime.body.runtime || runtime.body.data || runtime.body;
  const runtimeCommit = String(manifest.commit || "").toLowerCase();
  if (runtime.status !== 200 || !(runtimeCommit === expectedCommit || (runtimeCommit.length >= 7 && expectedCommit.startsWith(runtimeCommit))) || !String(manifest.version || "").toLowerCase().includes(expectedCommit.slice(0, 7))) {
    throw new Error(`runtime identity mismatch ${JSON.stringify({ status: runtime.status, version: manifest.version, commit: runtime.commit || manifest.commit })}`);
  }
  const selectedHost = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}`);
  const host = selectedHost.body.host;
  if (selectedHost.status !== 200 || host?.id !== hostId || host.enabled === false || String(host.connectionMode).toLowerCase() !== "direct") {
    throw new Error("target VM is not an enabled authorized Direct SSH host");
  }
  note("runtime and target Host", "PASS", `${manifest.version}; ${host.name}`);

  await page.goto(`${base}/app/compose?hostId=${encodeURIComponent(hostId)}`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const hostSelect = page.getByRole("main").getByLabel(/选择主机|select host/i);
  if (await hostSelect.count()) await hostSelect.selectOption(hostId);
  const nameBox = page.getByLabel(/项目名称|project name/i);
  await nameBox.fill(project);

  if (process.env.PANEL_ACCEPTANCE_READ_SAVED_ONLY === "1") {
    let projectRead;
    let projectReadError = "";
    try { projectRead = await perform("读取项目", "read persisted project without mutation", false); }
    catch (error) { projectReadError = String(error?.message || error).slice(0, 280); }
    const tasks = await api(`/api/v8/tasks?source=docker&hostId=${encodeURIComponent(hostId)}`);
    const relevantTasks = (tasks.body?.tasks || []).filter(item => String(item.name || item.title || "").includes(project));
    const snapshot = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
    const brokerRuntime = await openGuestTerminal(page, base, hostId);
    const projectRuntimeName = process.env.PANEL_ACCEPTANCE_PROJECT_RUNTIME || "";
    const runtimePath = `/var/lib/server-panel-docker-broker/${projectRuntimeName}/project.json`;
    const brokerEvidence = await runGuestTerminal(page, brokerRuntime, `sudo -n python3 -c 'import json; p=${JSON.stringify(runtimePath)}; d=json.load(open(p)); print(json.dumps({"source":d.get("source"),"canonical":d.get("canonical"),"files":d.get("files"),"generation":d.get("generation")}))'`, 30000);
    console.log("READ_ONLY_SAVED_PROJECT_STATE=" + JSON.stringify({
      projectReadSuccess: projectRead?.success === true,
      projectReadError,
      taskHttpStatus: tasks.status,
      tasks: relevantTasks.map(item => ({ id: item.id, name: item.name || item.title, status: item.status, stage: item.stage, error: item.errorMessage || item.error })),
      dockerHttpStatus: snapshot.status,
      containers: (snapshot.body.snapshot?.containers || snapshot.body.containers || []).filter(item => String(item.name || "").includes(project)).map(item => ({ name: item.name, status: item.status })),
      brokerTerminalExitCode: brokerEvidence.exitCode,
      brokerProjectRecord: brokerEvidence.output,
    }));
    throw new Error("READ_ONLY_SAVED_PROJECT_COMPLETE");
  }

  if (process.env.PANEL_ACCEPTANCE_DIAGNOSE_SAVE === "1") {
    const taskList = await api(`/api/v8/tasks?source=docker&hostId=${encodeURIComponent(hostId)}`);
    const candidateTasks = (taskList.body?.tasks || []).filter(item => String(item.name || item.title || "").includes(project) && /project_up/i.test(String(item.name || item.title || "")));
    const failedTaskId = process.env.PANEL_ACCEPTANCE_FAILED_TASK_ID || candidateTasks[0]?.id || "";
    const failedTask = failedTaskId ? await api(`/api/v8/tasks/${encodeURIComponent(failedTaskId)}`) : undefined;
    const failedLogs = failedTaskId ? await api(`/api/v8/tasks/${encodeURIComponent(failedTaskId)}/logs`) : undefined;
    const terminal = await openGuestTerminal(page, base, hostId);
    const projectRuntimeName = process.env.PANEL_ACCEPTANCE_PROJECT_RUNTIME || "";
    if (!/^sp-[a-f0-9]{12}-[a-z][a-z0-9-]{0,31}$/.test(projectRuntimeName)) throw new Error("invalid managed project runtime name for diagnostics");
    const diagnosticCommand = `ids=$(sudo -n docker ps -aq --filter label=com.server-panel.project=${projectRuntimeName}); sudo -n docker ps -a --filter label=com.server-panel.project=${projectRuntimeName} --format '{{.ID}}|{{.Names}}|{{.Status}}|{{.Image}}'; for id in $ids; do sudo -n docker inspect --format 'CMD={{json .Config.Cmd}}|ENTRY={{json .Config.Entrypoint}}|USER={{.Config.User}}|RO={{.HostConfig.ReadonlyRootfs}}|STATE={{.State.Status}}/{{.State.ExitCode}}' "$id"; sudo -n docker logs --tail 12 "$id" 2>&1; done; sudo -n find /var/lib/server-panel-docker-broker/${projectRuntimeName} -maxdepth 2 -type f -name nginx.conf -exec grep -E '^(user|pid|events|http|  access_log|  client_body_temp_path|  server)' {} \\; 2>/dev/null`;
    const diagnostic = await runGuestTerminal(page, terminal, diagnosticCommand, 30000);
    const docker = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
    let readError = "";
    let readback = {};
    try {
      const read = await perform("读取项目", "read persisted project after Task failure", false);
      const savedSource = String(read.response?.docker?.output || "");
      readback = JSON.parse(savedSource);
    } catch (error) { readError = String(error?.message || error).slice(0, 240); }
    console.log("READ_ONLY_SAVE_FAILURE_DIAG=" + JSON.stringify({
      terminalExitCode: diagnostic.exitCode,
      terminalOutput: diagnostic.output.slice(-1600),
      projectReadError: readError,
      readback: { name: readback.name, hasExpectedImage: String(readback.composeContent || "").includes(image), hasExpectedPort: String(readback.composeContent || "").includes(String(port)), files: Object.keys(readback.projectFiles || {}) },
      task: failedTask?.body?.task ? { id: failedTask.body.task.id, status: failedTask.body.task.status, stage: failedTask.body.task.stage, failureStage: failedTask.body.task.failureStage, failureCode: failedTask.body.task.failureCode, message: failedTask.body.task.message } : { status: failedTask?.status },
      taskLogs: (failedLogs?.body?.logs || []).map(item => ({ sequence: item.sequence, stream: item.stream, message: String(item.message || "").slice(0, 180) })),
      dockerStatus: docker.status,
      matchingContainers: (docker.body.snapshot?.containers || docker.body.containers || []).filter(item => String(item.name || "").includes(project)).map(item => ({ name: item.name, state: item.state, status: item.status })),
    }));
    throw new Error("READ_ONLY_SAVE_FAILURE_DIAGNOSTIC_COMPLETE");
  }

  const marker = `Server Panel managed Compose acceptance ${project}`;
  if (resumeSaved) {
    const saved = await perform("读取项目", "read persisted Compose project before resuming", false);
    const returned = saved.response?.docker?.output || saved.response?.output || "";
    if (returned && !String(returned).includes(project)) throw new Error("project readback omitted the persisted project name");
    const rendered = await page.getByLabel(/Compose 配置|Compose configuration/i).inputValue();
    const files = JSON.parse(await page.getByLabel(/项目数据文件|Project data files/i).inputValue());
    if (!rendered.includes(image) || !rendered.includes(String(port)) || files["index.html"] !== marker) throw new Error("saved project does not match the expected Compose fixture");
    const priorSave = await api("/api/v8/tasks/ab1a1231-b965-45fe-ac99-468b4ed3659d");
    if (priorSave.status !== 200 || priorSave.body.task?.status !== "failed") throw new Error("historical failed project-save Task unexpectedly changed state");
    note("persisted Compose fixture + historical Task", "PASS", "read back; prior failed Task remains failed");
    const beforeUpdate = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
    const beforeContainers = beforeUpdate.body.snapshot?.containers || beforeUpdate.body.containers || [];
    const ownedFixture = beforeContainers.filter(item => String(item.name || "").startsWith(`${projectRuntimeName}-`));
    if (beforeUpdate.status !== 200 || ownedFixture.length > 1 || ownedFixture.some(item => /up|running/i.test(String(item.status || "")))) throw new Error("refusing to replace the Compose fixture while its owned container is running or ambiguous");
    if (ownedFixture.length) {
      const labels = ownedFixture[0].labels || {};
      if (labels["com.server-panel.project"] && labels["com.server-panel.project"] !== projectRuntimeName) throw new Error("stopped container project ownership does not match the acceptance project");
      await perform("停止 Compose", "down Compose project", true);
      const afterCleanup = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
      const remaining = (afterCleanup.body.snapshot?.containers || afterCleanup.body.containers || []).filter(item => String(item.name || "").startsWith(`${projectRuntimeName}-`));
      if (afterCleanup.status !== 200 || remaining.length) throw new Error("product Compose cleanup did not remove the prior failed container");
      note("product cleanup of stopped failed fixture", "PASS", "only its exact managed project container was removed");
    }
    const hardenedCompose = `services:\n  web:\n    image: ${image}\n    user: "100:100"\n    command: ["nginx", "-c", "/usr/share/nginx/html/nginx.conf", "-g", "daemon off;"]\n    cpus: 0.1\n    mem_limit: 64m\n    ports: ["0.0.0.0:${port}:8080"]\n    volumes: ["./files:/usr/share/nginx/html:ro", "./data:/var/cache/nginx:rw"]\n`;
    const nginxConfig = `worker_processes 1;\npid /var/cache/nginx/nginx.pid;\nerror_log /dev/stderr warn;\nevents { worker_connections 64; }\nhttp {\n  access_log /dev/stdout;\n  client_body_temp_path /var/cache/nginx/client_temp;\n  proxy_temp_path /var/cache/nginx/proxy_temp;\n  fastcgi_temp_path /var/cache/nginx/fastcgi_temp;\n  uwsgi_temp_path /var/cache/nginx/uwsgi_temp;\n  scgi_temp_path /var/cache/nginx/scgi_temp;\n  server { listen 8080; location / { root /usr/share/nginx/html; index index.html; } }\n}\n`;
    await page.getByLabel(/Compose 配置|Compose configuration/i).fill(hardenedCompose);
    await page.getByLabel(/项目数据文件|Project data files/i).fill(JSON.stringify({ "index.html": marker, "nginx.conf": nginxConfig }));
    await perform("保存项目", "save controlled Compose project and files", true);
    const updated = await perform("读取项目", "read back hardened Compose paths", false);
    const updatedCompose = await page.getByLabel(/Compose 配置|Compose configuration/i).inputValue();
    const updatedFiles = JSON.parse(await page.getByLabel(/项目数据文件|Project data files/i).inputValue());
    if (!updatedCompose.includes("/usr/share/nginx/html/nginx.conf") || !updatedCompose.includes("/var/cache/nginx") || updatedFiles["index.html"] !== marker || updatedFiles["nginx.conf"] !== nginxConfig || !updated.response) throw new Error("updated Compose project did not persist bounded Nginx config and writable paths");
    note("read-only Nginx runtime paths", "PASS", "uploaded config, cache and pid use only managed project paths");
  } else {
    const policyDetails = page.getByText(/管理员镜像与资源策略|administrator image and resource policy/i, { exact: true });
    await policyDetails.click();
    const policyBox = page.getByLabel(/管理员镜像与资源策略|administrator image and resource policy/i).last();
    const readPolicy = page.getByRole("button", { name: /读取策略|read policy/i });
    await perform(await readPolicy.innerText(), "read current administrator policy", false);
    const policy = JSON.parse(await policyBox.inputValue());
    const requiredImages = [image, "nginx:1.27.1"];
    for (const item of requiredImages) if (!policy.images.includes(item)) policy.images.push(item);
    if (policy.images.length > 32) throw new Error("current image policy is at its configured limit");
    await policyBox.fill(JSON.stringify(policy));
    await perform("保存策略", "save bounded administrator image policy", true);

    const compose = `services:\n  web:\n    image: ${image}\n    cpus: 0.1\n    mem_limit: 64m\n    ports: [\"0.0.0.0:${port}:80\"]\n    volumes: [\"./files:/usr/share/nginx/html:ro\"]\n`;
    await page.getByLabel(/Compose 配置|Compose configuration/i).fill(compose);
    await page.getByLabel(/项目数据文件|Project data files/i).fill(JSON.stringify({ "index.html": marker }));
    await perform("保存项目", "save controlled Compose project and files", true);
    const saved = await perform("读取项目", "read persisted Compose project", false);
    const returned = saved.response?.docker?.output || saved.response?.output || "";
    if (returned && !String(returned).includes(project)) throw new Error("project readback omitted the persisted project name");
    const rendered = await page.getByLabel(/Compose 配置|Compose configuration/i).inputValue();
    const files = JSON.parse(await page.getByLabel(/项目数据文件|Project data files/i).inputValue());
    if (!rendered.includes(image) || !rendered.includes(String(port)) || files["index.html"] !== marker) throw new Error("Compose configuration or project files changed during save/readback");
    note("Compose configuration and uploaded file persistence", "PASS", `${project}; ${port}`);
  }

  await perform("校验", "validate project configuration", false);
  await perform("启动 Compose", "start Compose project", true);
  const snapshot = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
  const containers = snapshot.body.snapshot?.containers || snapshot.body.containers || [];
  const matching = containers.filter(item => String(item.name || "").includes(project));
  if (snapshot.status !== 200 || matching.length !== 1 || !/up|running/i.test(String(matching[0].status || ""))) {
    throw new Error(`independent Docker refresh did not show exactly one running project container: ${JSON.stringify(matching)}`);
  }
  note("independent Docker inventory after project start", "PASS", matching[0].status);
  const projectStatus = await perform("查看状态", "read Compose project status", false);
  if (!/running/i.test(JSON.stringify(projectStatus))) throw new Error("Compose project status did not report a running service");
  const terminal = await openGuestTerminal(page, base, hostId);
  const http = await runGuestTerminal(page, terminal, `curl -fsS --max-time 8 http://127.0.0.1:${port}/`, 30000);
  if (http.exitCode !== 0 || !http.output.includes(marker)) throw new Error(`Compose service did not return persisted project content: ${JSON.stringify(http)}`);
  note("Compose service HTTP response from guest", "PASS", "content served from the read-only project file mount");
  await page.goto(`${base}/app/compose?hostId=${encodeURIComponent(hostId)}`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const refreshedHostSelect = page.getByRole("main").getByLabel(/选择主机|select host/i);
  if (await refreshedHostSelect.count()) await refreshedHostSelect.selectOption(hostId);
  await page.getByLabel(/项目名称|project name/i).fill(project);
  await perform("读取项目", "re-read persisted project after guest HTTP check", false);
  const logs = await perform("项目日志", "read project logs", false);
  const logText = JSON.stringify(logs.response?.docker?.output || logs.response?.output || logs.response || logs);
  if (!/GET \/ HTTP\/1\.[01]/.test(logText)) throw new Error(`product Compose logs did not include the verified HTTP request: ${logText.slice(0, 400)}`);
  await perform("重启服务", "restart Compose project", true);
  await perform("停止服务", "stop Compose project", true);
  const stopped = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
  const stoppedContainers = stopped.body.snapshot?.containers || stopped.body.containers || [];
  if (!stoppedContainers.some(item => String(item.name || "").includes(project) && /exited|created|stopped/i.test(String(item.status || "")))) {
    throw new Error("Docker inventory did not confirm the Compose project stopped");
  }
  note("independent Docker inventory after stop", "PASS");
  await perform("启动 Compose", "start stopped Compose project", true);
  await perform("停止 Compose", "down Compose project", true);
  const after = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
  const leftovers = (after.body.snapshot?.containers || after.body.containers || []).filter(item => String(item.name || "").includes(project));
  if (after.status !== 200 || leftovers.length) throw new Error(`project containers remain after down: ${JSON.stringify(leftovers)}`);
  note("independent Docker inventory after down", "PASS", "no project containers remain");

  const actions = resumeSaved
    ? ["project_save", "project_up", "project_restart", "project_stop", "project_down"]
    : ["project_policy_set", "project_save", "project_up", "project_restart", "project_stop", "project_down"];
  for (const action of actions) {
    const audit = await api(`/api/v8/audit?limit=100&hostId=${encodeURIComponent(hostId)}&action=${encodeURIComponent(`docker.${action}`)}`);
    const events = audit.body.events || [];
    const actionTasks = taskIds.filter(item => item.status && (
      (action === "project_policy_set" && item.action === "save bounded administrator image policy") ||
      (action === "project_save" && item.action === "save controlled Compose project and files") ||
      (action === "project_up" && (item.action === "start Compose project" || item.action === "start stopped Compose project")) ||
      (action === "project_restart" && item.action === "restart Compose project") ||
      (action === "project_stop" && item.action === "stop Compose project") ||
      (action === "project_down" && item.action === "down Compose project")
    ));
    if (audit.status !== 200 || !actionTasks.length || !actionTasks.some(task => events.some(event => event.hostId === hostId && String(event.action).toLowerCase() === `docker.${action}` && String(event.outcome).toLowerCase() === "success" && String(event.target || "") === task.id))) {
      throw new Error(`successful Audit event missing for docker.${action}`);
    }
  }
  note("Task Center and Audit lifecycle", "PASS", `${taskIds.length} successful Tasks; project actions audited`);
  console.log(JSON.stringify({ version: manifest.version, commit: manifest.commit, hostId, project, image, port, resumedPersistedProject: resumeSaved, taskIds }));
} catch (error) {
  if (String(error?.message || error) === "READ_ONLY_SAVE_FAILURE_DIAGNOSTIC_COMPLETE") {
    note("acceptance", "PASS", "read-only Task and persisted project diagnostic");
  } else if (String(error?.message || error) === "READ_ONLY_SAVED_PROJECT_COMPLETE") {
    note("acceptance", "PASS", "read-only persisted Compose project reconciliation");
  } else {
    note("acceptance", "FAIL", String(error?.message || error));
    console.log(JSON.stringify({ hostId, project, taskIds }));
    process.exitCode = 1;
  }
} finally {
  await context.close();
  await browser.close();
}
