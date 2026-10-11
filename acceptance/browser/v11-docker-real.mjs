import fs from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import process from "node:process";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));

const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_HOST_ID || "host-7c863366-a9c8-49f2-95a8-d8b6dabb8a16";
const expectedHostAddress = process.env.PANEL_ACCEPTANCE_DOCKER_EXPECTED_HOST || "192.168.64.125";
const expectedConnectionMode = String(process.env.PANEL_ACCEPTANCE_DOCKER_MODE || "agent").toLowerCase();
const credPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
let username = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "";
let password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
if (!username || !password) {
  const lines = (await fs.readFile(credPath, "utf8")).split(/\r?\n/).map((x) => x.trim()).filter(Boolean);
  if (lines.length < 2) throw new Error("acceptance credentials are missing");
  [username, password] = lines;
}
const browserPath = "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
const browser = await chromium.launch({ headless: true, executablePath: browserPath });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
const result = { steps: [], tasks: [], containerId: "" };
const observedDockerPosts = [];
page.on("request", (request) => {
  if (request.method() !== "POST") return;
  const pathname = new URL(request.url()).pathname;
  if (!/^\/api\/v8\/hosts\/[^/]+\/docker$/.test(pathname)) return;
  let action = "unknown";
  try { action = String(request.postDataJSON()?.action || "unknown"); } catch {}
  observedDockerPosts.push({ hostId: pathname.split("/")[4], action });
});
const suffix = `838a9c8-${Date.now().toString(36).slice(-5)}`;
let name = `server-panel-acceptance-${suffix}`;
const imageRef = process.env.PANEL_ACCEPTANCE_DOCKER_IMAGE || "docker.m.daocloud.io/library/nginx:1.13.12-alpine";
const useProductUI = process.env.PANEL_ACCEPTANCE_DOCKER_UI === "1";
const resumeContainerId = process.env.PANEL_ACCEPTANCE_DOCKER_RESUME_ID || "";
const preCleanupId = process.env.PANEL_ACCEPTANCE_DOCKER_PRE_CLEANUP_ID || "";
let creationAttempted = false;
let pendingTaskId = "";
let activeContainerName = "";
function note(step, status, detail = "") { result.steps.push({ step, status, detail }); console.log(`${step}: ${status}${detail ? ` (${detail})` : ""}`); }
const safeFailureHints = [
  "Docker host access was denied",
  "Docker host denied the operation",
  "Docker Agent is unavailable",
  "Host access mode changed; refresh Docker state",
  "Docker request is invalid",
  "Docker broker rejected the requested action",
  "Restricted Docker broker rejected the request",
  "Restricted Docker broker returned an invalid response",
  "Docker container is no longer available",
  "Docker container is not managed by Server Panel or is unavailable",
  "Restricted Docker broker is unavailable",
  "Docker operation timed out",
  "Docker host storage is full",
  "Docker engine does not support a required container option",
  "Docker runtime could not start the container",
  "Docker operation failed",
  "Docker state verification failed",
];
function safeFailureHint(task) {
  const details = `${task?.message || ""} ${task?.errorMessage || ""}`.toLowerCase();
  return safeFailureHints.find((value) => details.includes(value.toLowerCase())) || "";
}
async function json(pathname, options = {}) {
  return page.evaluate(async ({ pathname, options }) => {
    const response = await fetch(pathname, { credentials: "include", ...options, headers: { "content-type": "application/json", ...(options.headers || {}) } });
    const text = await response.text();
    let body; try { body = JSON.parse(text); } catch { body = { raw: text }; }
    return { status: response.status, body };
  }, { pathname, options });
}
async function waitTask(taskId, label) {
  for (let i = 0; i < 120; i += 1) {
    const r = await json(`/api/v8/tasks/${encodeURIComponent(taskId)}`);
    const t = r.body?.task || r.body?.data || r.body;
    const state = String(t?.status || t?.state || "").toLowerCase();
    if (["success", "succeeded", "completed", "failed", "cancelled", "canceled", "interrupted", "unverified"].includes(state)) {
      result.tasks.push({ label, id: taskId, status: state });
      if (!["success", "succeeded", "completed"].includes(state)) {
        const hint = safeFailureHint(t);
        throw new Error(`${label} task ${state}${hint ? `: ${hint}` : ""}`);
      }
      return t;
    }
    await new Promise((resolve) => setTimeout(resolve, 700));
  }
  throw new Error(`${label} task timeout`);
}
async function dockerSnapshot(label) {
  const r = await json(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
  if (r.status !== 200 || !r.body?.success) throw new Error(`${label} snapshot HTTP ${r.status}`);
  note(label, "PASS", `${r.body.containers?.length || 0} containers`);
  return r.body;
}
async function action(label, payload) {
  if (useProductUI) {
    const route = `/app/hosts/${encodeURIComponent(hostId)}/docker`;
    await page.goto(`${baseURL}${route}`, { waitUntil: "domcontentloaded", timeout: 20000 });
    const hostPicker = page.getByLabel("选择主机");
    await hostPicker.waitFor({ state: "visible", timeout: 15000 });
    await hostPicker.selectOption(hostId);
    await page.waitForFunction((expected) => document.querySelector('select[aria-label="选择主机"]')?.value === expected, hostId, { timeout: 15000 });
    let buttonName;
    let row;
    if (payload.action === "create") {
      await page.getByLabel("验收容器名称").fill(payload.containerName);
      await page.getByLabel("验收容器镜像").selectOption(payload.imageRef);
      await page.getByLabel("CPU 毫核").fill(String(payload.cpuMilli));
      await page.getByLabel("内存 MiB").fill(String(payload.memoryMiB));
      buttonName = "创建验收容器";
      await page.getByRole("button", { name: buttonName, exact: true }).waitFor({ state: "visible", timeout: 15000 });
      await page.waitForFunction(() => Array.from(document.querySelectorAll("button")).some((button) => button.innerText.trim() === "创建验收容器" && !button.disabled), null, { timeout: 15000 });
      activeContainerName = payload.containerName;
    } else {
      row = page.getByRole("row").filter({ hasText: activeContainerName });
      buttonName = ({ start: "启动", restart: "重启", stop: "停止", remove: "删除" })[payload.action];
      if (!buttonName) throw new Error(`${label} product action is unavailable`);
      await row.waitFor({ state: "visible", timeout: 15000 }).catch(() => {});
      if (!(await row.count())) throw new Error(`${label} product row is unavailable for ${activeContainerName}`);
      await row.getByRole("button", { name: buttonName, exact: true }).click();
    }
    const responsePromise = page.waitForResponse((response) => {
      const request = response.request();
      return new URL(response.url()).pathname === `/api/v8/hosts/${hostId}/docker` &&
        request.method() === "POST" && request.postDataJSON()?.action === payload.action;
    }, { timeout: 30000 }).catch(() => null);
    if (payload.action === "create") await page.getByRole("button", { name: buttonName, exact: true }).click();
    await page.getByRole("dialog").waitFor({ state: "visible", timeout: 10000 });
    await page.getByRole("dialog").getByRole("button", { name: "确认执行", exact: true }).click();
    const response = await responsePromise;
    if (!response) throw new Error(`${label} product request was not observed; Docker posts=${JSON.stringify(observedDockerPosts.slice(-8))}`);
    const body = await response.json();
    if (![200, 202].includes(response.status()) || body?.success !== true) throw new Error(`${label} product UI rejected action (${response.status()})`);
    const taskId = body.task?.id || body.task?.taskId;
    if (!taskId) throw new Error(`${label} product UI returned no Task`);
    pendingTaskId = taskId;
    note(`${label} product UI`, "PASS", String(taskId));
    await waitTask(taskId, label);
    pendingTaskId = "";
    await page.goto(`${baseURL}${route}`, { waitUntil: "domcontentloaded", timeout: 20000 });
    const refreshedRow = page.getByRole("row").filter({ hasText: activeContainerName });
    if (payload.action === "remove") {
      await refreshedRow.waitFor({ state: "detached", timeout: 15000 });
    } else {
      await refreshedRow.waitFor({ state: "visible", timeout: 15000 });
    }
    note(`${label} page refresh`, "PASS");
    return;
  }
  const r = await json(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`, { method: "POST", body: JSON.stringify(payload) });
  if (![200, 202].includes(r.status) || !r.body?.success) throw new Error(`${label} HTTP ${r.status}`);
  const task = r.body.task || {};
  const taskId = task.id || task.taskId;
  if (!taskId) throw new Error(`${label} missing task`);
  pendingTaskId = taskId;
  note(label, "ACCEPTED", String(taskId));
  await waitTask(taskId, label);
  pendingTaskId = "";
  await dockerSnapshot(`${label} refresh`);
}

try {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const pass = page.locator('input[type="password"]').first();
  if (!(await pass.isVisible())) throw new Error("login form missing");
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await pass.fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForTimeout(500);
  if (await page.locator('input[type="password"]').first().isVisible().catch(() => false)) throw new Error("login rejected");
  note("login", "PASS");
  const hostInventory = await json("/api/v8/hosts");
  const selectedHost = (hostInventory.body?.hosts || hostInventory.body?.items || []).find((item) => item.id === hostId);
  if (hostInventory.status !== 200 || !selectedHost || selectedHost.address !== expectedHostAddress || String(selectedHost.connectionMode || "").toLowerCase() !== expectedConnectionMode) {
    throw new Error(`refusing Docker acceptance: selected host must match the expected ${expectedConnectionMode} connection and address`);
  }
  note("target host", "PASS", `${selectedHost.name} ${selectedHost.address} (${selectedHost.connectionMode})`);
  if (useProductUI) await page.goto(`${baseURL}/app/hosts/${encodeURIComponent(hostId)}/docker`, { waitUntil: "domcontentloaded", timeout: 20000 });
  if (preCleanupId) {
    const beforeCleanup = await dockerSnapshot("pre-cleanup snapshot");
    if (!/^[a-f0-9]{12,64}$/i.test(preCleanupId)) throw new Error("pre-cleanup container ID must be a 12-64 character Docker ID");
    const staleMatches = (beforeCleanup.containers || []).filter((item) => {
      const actualID = String(item.containerId || "").toLowerCase();
      const requestedID = preCleanupId.toLowerCase();
      return actualID.startsWith(requestedID) || requestedID.startsWith(actualID);
    });
    if (staleMatches.length > 1) throw new Error("pre-cleanup container ID is ambiguous");
    const stale = staleMatches[0];
    if (stale) {
      const staleName = String(stale.name || "").replace(/^\//, "");
      if (!staleName.startsWith("server-panel-acceptance-")) throw new Error("refusing to clean a container outside the acceptance prefix");
      name = staleName;
      activeContainerName = staleName;
      const staleID = String(stale.containerId || "");
      if (!/^[a-f0-9]{12,64}$/i.test(staleID)) throw new Error("snapshot returned a malformed Docker ID");
      if (/up|running/i.test(stale.status || "")) {
        await action("pre-cleanup stop", { action: "stop", containerId: staleID, confirm: true });
      }
      await action("pre-cleanup remove", { action: "remove", containerId: staleID, confirm: true });
      const afterCleanup = await dockerSnapshot("pre-cleanup verification");
      if ((afterCleanup.containers || []).some((item) => {
        const actualID = String(item.containerId || "").toLowerCase();
        const requestedID = staleID.toLowerCase();
        return actualID.startsWith(requestedID) || requestedID.startsWith(actualID);
      })) throw new Error("previous acceptance container remained after cleanup");
      note("pre-cleanup", "PASS", "removed only the explicitly supplied acceptance container through V8");
    } else {
      note("pre-cleanup", "PASS", "explicit container ID is already absent");
    }
  }
  const initial = await dockerSnapshot("initial snapshot");
  note("available images", "INFO", (initial.images || []).map((item) => `${item.repository}:${item.tag}`).join(", "));
  let snap = initial;
  let container;
  if (resumeContainerId) {
    if (!/^[a-f0-9]{12,64}$/i.test(resumeContainerId)) throw new Error("resume container ID is invalid");
    const matches = (initial.containers || []).filter((item) => {
      const actual = String(item.containerId || "").toLowerCase();
      const requested = resumeContainerId.toLowerCase();
      return actual.startsWith(requested) || requested.startsWith(actual);
    });
    if (matches.length !== 1) throw new Error("resume container must identify exactly one live Docker object");
    container = matches[0];
    name = String(container.name || "").replace(/^\//, "");
    if (!name.startsWith("server-panel-acceptance-")) throw new Error("refusing to resume a non-acceptance container");
    activeContainerName = name;
    result.containerId = String(container.containerId || "");
    creationAttempted = true;
    note("resume existing acceptance container", "PASS", name);
  } else {
    const create = { action: "create", containerId: "", containerName: name, imageRef, commandProfile: "acceptance-hold", cpuMilli: 100, memoryMiB: 64, imageId: "", volumeName: "", networkId: "", networkName: "", networkDriver: "", composeFile: "", tail: 100, confirm: true };
    creationAttempted = true;
    await action("create", create);
    snap = await dockerSnapshot("create final snapshot");
    container = (snap.containers || []).find((item) => item.name === name || item.name === `/${name}`);
  }
  if (!container) throw new Error("created container not present after verified task");
  result.containerId = String(container.containerId || result.containerId);
  note(resumeContainerId ? "resume verify" : "create verify", "PASS", result.containerId);
  await action("start", { action: "start", containerId: container.containerId, confirm: true });
  snap = await dockerSnapshot("start final snapshot");
  container = (snap.containers || []).find((item) => item.containerId === result.containerId);
  if (!container || !/up|running/i.test(container.status || "")) throw new Error("container not running after start");
  note("start verify", "PASS", container.status);
  const logs = await json(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker/logs?containerId=${encodeURIComponent(result.containerId)}&tail=100`);
  if (logs.status !== 200 || !logs.body?.success) throw new Error(`logs HTTP ${logs.status}`);
  if (useProductUI) {
    const row = page.getByRole("row").filter({ hasText: activeContainerName });
    await row.getByRole("button", { name: "日志", exact: true }).click();
    await page.getByText(/容器日志/).waitFor({ timeout: 10000 });
  }
  note("logs", "PASS");
  await action("restart", { action: "restart", containerId: result.containerId, confirm: true });
  snap = await dockerSnapshot("restart final snapshot");
  container = (snap.containers || []).find((item) => item.containerId === result.containerId);
  if (!container || !/up|running/i.test(container.status || "")) throw new Error("container not running after restart");
  note("restart verify", "PASS", container.status);
  await action("stop", { action: "stop", containerId: result.containerId, confirm: true });
  snap = await dockerSnapshot("stop final snapshot");
  container = (snap.containers || []).find((item) => item.containerId === result.containerId);
  if (!container || !/exited|created|stopped/i.test(container.status || "")) throw new Error("container not stopped after stop");
  note("stop verify", "PASS", container.status);
  await action("remove", { action: "remove", containerId: result.containerId, confirm: true });
  snap = await dockerSnapshot("remove final snapshot");
  if ((snap.containers || []).some((item) => item.containerId === result.containerId || item.name === name || item.name === `/${name}`)) throw new Error("container remains after remove");
  note("remove verify", "PASS", "container absent");
  for (const actionName of ["create", "start", "restart", "stop", "remove"]) {
    const audit = await json(`/api/v8/audit?limit=100&hostId=${encodeURIComponent(hostId)}&action=${encodeURIComponent(`docker.${actionName}`)}`);
    const auditEvents = audit.body?.events || [];
    const matched = audit.status === 200 && audit.body?.success === true && auditEvents.some((event) => {
      const target = String(event.target || "");
      const targetMatches = actionName === "create"
        ? target === name
        : target === result.containerId || target.startsWith(result.containerId) || result.containerId.startsWith(target);
      return String(event.action || "").toLowerCase() === `docker.${actionName}` &&
        event.hostId === hostId && targetMatches && String(event.outcome || "").toLowerCase() === "success";
    });
    if (!matched) throw new Error(`Audit is missing successful docker.${actionName} for this host and acceptance resource`);
  }
  note("Docker audit", "PASS", "successful create/start/restart/stop/remove events are host and resource scoped");
  const tasks = await json(`/api/v8/tasks?source=docker&hostId=${encodeURIComponent(hostId)}`);
  note("task list", tasks.status === 200 ? "PASS" : "FAIL", String(tasks.status));
  const tools = await json("/api/v8/mcp/tools");
  const toolText = JSON.stringify(tools.body || {});
  note("mcp docker tools", /docker\.container\.(create|start|restart|stop|remove)/.test(toolText) ? "PASS" : "FAIL");
  console.log(JSON.stringify(result));
} catch (error) {
  note("acceptance", "FAIL", String(error?.message || error));
  console.log(JSON.stringify(result));
  process.exitCode = 1;
} finally {
  if (creationAttempted) {
    try {
      if (pendingTaskId) await waitTask(pendingTaskId, "create reconciliation").catch(() => {});
      const snapshot = await dockerSnapshot("cleanup reconciliation");
      const matching = (snapshot.containers || []).find((item) => item.name === name || item.name === `/${name}`);
      if (matching) {
        result.containerId = matching.containerId || result.containerId;
        if (!result.containerId) throw new Error("unique acceptance container has no verified container ID");
        if (/up|running/i.test(matching.status || "")) {
          await action("failure cleanup stop", { action: "stop", containerId: result.containerId, confirm: true });
        }
        await action("failure cleanup remove", { action: "remove", containerId: result.containerId, confirm: true });
        const afterCleanup = await dockerSnapshot("cleanup verification");
        if ((afterCleanup.containers || []).some((item) => item.name === name || item.name === `/${name}`)) {
          throw new Error("unique acceptance container remained after cleanup");
        }
        note("cleanup", "PASS", "only this run's uniquely named container was removed through V8 task API");
      } else {
        note("cleanup", "PASS", "no container with this run's unique acceptance name remains");
      }
    } catch (error) {
      note("cleanup", "FAIL", String(error?.message || error));
      process.exitCode = 1;
    }
  }
  await browser.close();
}
