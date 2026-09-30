import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";
import { createHash } from "node:crypto";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://127.0.0.1:33001").replace(/\/$/, "");
const username = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "";
const password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
const expectedHostId = "host-vm-8f648cdd-d047-5901-a73f-def4669c0470";
const composeProject = "server-panel-acceptance-compose-smoke";
const composePath = "/opt/server-panel/compose/" + composeProject + "/compose.yml";
const containerName = "server-panel-acceptance-compose-worker";
const nonce = Date.now().toString(36);
const brokerBinary = process.env.PANEL_ACCEPTANCE_BROKER_BINARY || "build/debug-r16/server-panel-docker-broker";
const files = [
  { name: "vmlab-docker-broker-r17-" + nonce, path: path.resolve(brokerBinary), mimeType: "application/octet-stream" },
  { name: "vmlab-docker-broker-r17-" + nonce + ".service", path: path.resolve("deploy/systemd/server-panel-docker-broker.service"), mimeType: "text/plain" },
  { name: "vmlab-docker-broker-installer-r17-" + nonce + ".sh", path: path.resolve("deploy/vm/install-restricted-docker-broker.sh"), mimeType: "text/plain" },
];
const tasks = [];

if (!username || !password) throw new Error("temporary acceptance credentials are not available in the process environment");

function record(name, detail = "") {
  console.log(name + "=PASS" + (detail ? " " + detail : ""));
}

function reject(message) {
  throw new Error(message);
}

function safeDiagnosticText(value) {
  return String(value || "")
    .replace(/(password|token|secret|authorization|api[-_]?key)(\s*[:=]\s*)\S+/gi, "$1$2[redacted]")
    .replace(/https?:\/\/[^\s"'<>]+/gi, "[url]")
    .replace(/\bBearer\s+\S+/gi, "Bearer [redacted]")
    .slice(0, 220);
}

async function api(page, pathname, options = {}) {
  for (let attempt = 0; attempt < 3; attempt += 1) {
    const result = await page.evaluate(async ({ pathname, options }) => {
      const response = await fetch(pathname, {
        credentials: "include",
        cache: "no-store",
        ...options,
        headers: { ...(options.headers || {}) },
      });
      return { status: response.status, body: await response.json().catch(() => ({})) };
    }, { pathname, options });
    if (result.status !== 429 || attempt === 2) return result;
    record("RATE_LIMIT_BACKOFF", `HTTP 429 for ${new URL(pathname, base).pathname}; waiting before a bounded retry`);
    await page.waitForTimeout(62000);
  }
  throw new Error("unreachable API retry state");
}

async function waitTask(page, taskId, name, timeoutMs = 180000) {
  const deadline = Date.now() + timeoutMs;
  let throttledRetries = 0;
  while (Date.now() < deadline) {
    const result = await api(page, "/api/v8/tasks/" + encodeURIComponent(taskId));
    if (result.status === 429 && throttledRetries < 6) {
      throttledRetries++;
      await new Promise(resolve => setTimeout(resolve, Math.min(1000 * throttledRetries, 6000)));
      continue;
    }
    if (result.status !== 200 || result.body?.success !== true) reject(name + " Task detail was unavailable (HTTP " + result.status + ")");
    const task = result.body.task || {};
    const status = String(task.status || "").toLowerCase();
    if (["success", "succeeded", "completed"].includes(status)) {
      tasks.push({ id: taskId, label: name, status });
      record("TASK_" + name.toUpperCase(), "id=" + taskId + " status=" + status);
      return task;
    }
    if (["failed", "failure", "cancelled", "canceled"].includes(status)) {
      const logs = await api(page, "/api/v8/tasks/" + encodeURIComponent(taskId) + "/logs");
      const details = (logs.body?.logs || []).slice(-5).map(item => ({
        stage: safeDiagnosticText(item.stage || item.name),
        status: safeDiagnosticText(item.status),
        detail: safeDiagnosticText(item.message || item.error || item.output),
      }));
      reject(name + " Task ended " + status + " id=" + taskId + " message=" + safeDiagnosticText(task.message || task.error) + (details.length ? " events=" + JSON.stringify(details) : ""));
    }
    await new Promise(resolve => setTimeout(resolve, Math.max(1200, Number(process.env.PANEL_ACCEPTANCE_TASK_POLL_MS || 3000))));
  }
  reject(name + " Task remained active beyond the acceptance timeout");
}

async function readCurrentPath(page) {
  return page.evaluate(() => (document.querySelector("main")?.innerText || "").split(/\r?\n/)
    .map(value => value.trim())
    .find(value => /^\/[A-Za-z0-9_./-]*$/.test(value)) || "");
}

async function waitPath(page, expected) {
  await page.waitForFunction(value => (document.querySelector("main")?.innerText || "").split(/\r?\n/)
    .some(line => line.trim() === value), expected, { timeout: 20000 });
}

async function goRoot(page) {
  const current = await readCurrentPath(page);
  if (current !== "/home/ubuntu") reject("Files did not expose the restricted acceptance account root");
}

async function clickDirectory(page, name, expected) {
  await page.locator("main tbody").getByRole("button", { name, exact: true }).first().click();
  await waitPath(page, expected);
}

async function openFiles(page, hostId) {
  await page.goto(base + "/app/hosts/" + encodeURIComponent(hostId) + "/files", { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.waitForTimeout(800);
  const readiness = await Promise.all([
    api(page, "/api/v8/hosts/" + encodeURIComponent(hostId) + "/workspace"),
    api(page, "/api/v8/hosts/" + encodeURIComponent(hostId) + "/capabilities"),
  ]);
  const workspace = readiness[0].body || {};
  const capabilities = readiness[1].body || {};
  const connect = page.getByRole("button", { name: /连接|connect/i }).first();
  const disabled = await connect.isDisabled();
  const matrix = (capabilities.capabilityMatrix || []).filter(item => ["files", "terminal", "software"].includes(String(item.name || "").toLowerCase()));
  record("FILES_READINESS", JSON.stringify({
    workspaceStatus: readiness[0].status,
    workspaceSuccess: workspace.success,
    workspaceHostId: workspace.hostId || "",
    workspaceHost: workspace.host ? { id: workspace.host.id, name: workspace.host.name, connectionMode: workspace.host.connectionMode, enabled: workspace.host.enabled } : null,
    capabilityStatus: readiness[1].status,
    capabilitySuccess: capabilities.success,
    connection: capabilities.connection,
    agent: capabilities.agent ? { status: capabilities.agent.status, capabilities: capabilities.agent.capabilities } : null,
    matrix,
    connectDisabled: disabled,
  }));
  if (disabled) reject("Files connect is disabled despite the current host readiness responses; see FILES_READINESS evidence");
  const fileFrames = [];
  const socket = page.waitForEvent("websocket", {
    timeout: 20000,
    predicate: value => {
      const url = new URL(value.url());
      return url.pathname.endsWith("/ws/v8/files") && url.searchParams.get("hostId") === hostId;
    },
  });
  page.on("websocket", value => {
    if (!value.url().includes("/ws/v8/files")) return;
    value.on("framereceived", frame => {
      try {
        const message = JSON.parse(frame.payload);
        const summary = { type: String(message.type || "") };
        if (message.type === "error") summary.error = String(message.error || "").slice(0, 180);
        if (message.type === "data" && Array.isArray(message.payload)) {
          summary.items = message.payload.length;
          if (message.payload.every(item => typeof item === "string")) summary.roots = message.payload.slice(0, 8);
        }
        fileFrames.push(summary);
      } catch {
        fileFrames.push({ type: "unparseable" });
      }
    });
    value.on("socketerror", error => fileFrames.push({ type: "socketerror", error: String(error).slice(0, 140) }));
    value.on("close", () => fileFrames.push({ type: "closed" }));
  });
  await page.getByRole("button", { name: /连接|connect/i }).first().click();
  await socket;
  await page.waitForTimeout(3000);
  const mainText = await page.locator("main").innerText();
  const pathCandidates = mainText.split(/\r?\n/).map(value => value.trim()).filter(value => /^\/[A-Za-z0-9_./-]*$/.test(value));
  record("FILES_SESSION", JSON.stringify({ pathCandidates, frameTypes: fileFrames.map(item => item.type), frames: fileFrames.slice(-8) }));
  if (!pathCandidates.length) reject("Files WebSocket opened but the workspace page did not render a current path; see FILES_SESSION evidence");
}

async function upload(page, items) {
  await page.locator('input[type="file"]').first().setInputFiles(items.map(item => ({
    name: item.name,
    mimeType: item.mimeType,
    buffer: item.buffer || fs.readFileSync(item.path),
  })));
  const names = items.map(item => item.name);
  const outcome = await page.waitForFunction(expectedNames => {
    const main = document.querySelector("main");
    if (!main) return null;
    const listed = Array.from(main.querySelectorAll("tbody tr")).map(row => row.innerText || "");
    if (expectedNames.every(name => listed.some(row => row.includes(name)))) return { state: "listed" };
    const states = expectedNames.map(name => {
      const label = Array.from(main.querySelectorAll("span")).find(node => (node.textContent || "").trim() === name);
      const item = label?.parentElement?.parentElement;
      const status = item?.querySelector(".text-muted-foreground")?.textContent?.trim() || "";
      return { name, status };
    });
    if (states.some(item => /failed|失败|cancelled|已取消|denied|拒绝|超时/i.test(item.status))) return { state: "failed", states };
    return null;
  }, names, { timeout: 90000 });
  const result = await outcome.jsonValue();
  if (result?.state !== "listed") {
    const state = result?.states || [];
    reject("Files upload did not produce a persisted directory entry: " + JSON.stringify(state));
  }
}

async function uploadToAcceptanceHome(page, hostId, items) {
  await openFiles(page, hostId);
  await goRoot(page);
  await upload(page, items);
  record("FILES_UPLOAD", items.map(item => item.name).join(",") + " uploaded through the restricted /home/ubuntu Files root");
}

async function openTerminal(page, hostId) {
  await page.goto(base + "/app/hosts/" + encodeURIComponent(hostId) + "/terminal", { waitUntil: "domcontentloaded", timeout: 20000 });
  const socket = page.waitForEvent("websocket", {
    timeout: 20000,
    predicate: value => {
      const url = new URL(value.url());
      return url.pathname.endsWith("/ws/v8/terminal") && url.searchParams.get("hostId") === hostId;
    },
  });
  await page.getByRole("button", { name: /连接|connect/i }).first().click();
  await socket;
  const terminal = page.getByRole("application", { name: /终端输出|terminal output/i });
  await terminal.waitFor({ state: "visible", timeout: 20000 });
  return terminal;
}

async function runTerminal(page, terminal, command, expected, match = "exact", timeoutMs = 20000) {
  const completionToken = "__PANEL_CMD_DONE_" + Date.now().toString(36) + "_" + Math.random().toString(36).slice(2, 8) + "__";
  const wrappedCommand = command + "; __panel_cmd_rc=$?; printf '\\n" + completionToken + ":%s\\n' \"$__panel_cmd_rc\"; [ \"$__panel_cmd_rc\" -eq 0 ]";
  await terminal.click();
  await page.keyboard.type(wrappedCommand, { delay: 0 });
  await page.keyboard.press("Enter");
  let completion;
  try {
    completion = await page.waitForFunction(({ token }) => {
      const lines = (document.querySelector(".xterm-rows")?.innerText || "").split(/\r?\n/).map(value => value.trim());
      return lines.find(line => line.startsWith(token + ":")) || null;
    }, { token: completionToken }, { timeout: timeoutMs });
  } catch {
    const tail = (await page.locator(".xterm-rows").innerText().catch(() => "")).split(/\r?\n/).slice(-8).join(" | ").slice(-500);
    reject("Product Terminal did not finish command '" + command + "'; terminal tail=" + tail);
  }
  const completionLine = await completion.jsonValue();
  const exitCode = Number(completionLine.slice(completionToken.length + 1));
  const output = await page.locator(".xterm-rows").innerText();
  const outputLines = output.split(/\r?\n/).map(value => value.trim());
  const completionIndex = outputLines.findIndex(line => line.startsWith(completionToken + ":"));
  const priorCompletionIndices = outputLines.slice(0, completionIndex).map((line, index) => line.startsWith("__PANEL_CMD_DONE_") ? index : -1).filter(index => index >= 0);
  const commandOutputLines = outputLines.slice((priorCompletionIndices.at(-1) ?? -1) + 1, completionIndex);
  const isCommandEcho = line => /^\$\s/.test(line) || /^(?:ubuntu|root)@[^$#]*[$#]\s/.test(line);
  const expectedFound = match === "completed" || commandOutputLines.some(line => !isCommandEcho(line) && (match === "exact" ? line === expected : match === "prefix" ? line.startsWith(expected) : line.includes(expected)));
  if (exitCode !== 0 || !expectedFound) {
    const tail = commandOutputLines.slice(-8).join(" | ").slice(-500);
    reject("Product Terminal command failed or omitted expected output '" + expected + "' (exit=" + exitCode + "); terminal tail=" + tail);
  }
  return commandOutputLines.join("\n");
}

async function dockerAction(page, hostId, button, name, mutation) {
  const control = page.getByRole("button", { name: button }).first();
  let response;
  for (let attempt = 0; attempt < 3; attempt++) {
    await control.waitFor({ state: "visible", timeout: 15000 });
    if (!await control.isEnabled()) {
      const element = await control.elementHandle();
      if (!element) reject(name + " button was not present after the Compose page loaded");
      try {
        await page.waitForFunction(candidate => !candidate.disabled, element, { timeout: 20000 });
      } catch {
        reject(name + " button remained disabled after the host context loaded");
      }
    }
    const responsePromise = page.waitForResponse(candidate => candidate.request().method() === "POST" &&
      new URL(candidate.url()).pathname === "/api/v8/hosts/" + hostId + "/docker", { timeout: 40000 });
    try {
      await control.click({ timeout: 10000 });
    } catch (error) {
      responsePromise.catch(() => {});
      throw new Error(name + " button could not be clicked: " + safeDiagnosticText(error?.message || error));
    }
    response = await responsePromise;
    if (response.status() !== 429 || attempt === 2) break;
    const retryAfter = Number(response.headers()["retry-after"] || 0) * 1000;
    // The Gateway uses a fixed one-minute token window and does not currently
    // send Retry-After. A rejected 429 is safe to retry after that window.
    const delay = Math.min(Math.max(retryAfter || 62000, 1000), 65000);
    record("RATE_LIMIT_RETRY", name + " after HTTP 429; waiting " + delay + "ms before retry");
    await page.waitForTimeout(delay);
    await control.waitFor({ state: "visible", timeout: 10000 });
    if (!await control.isEnabled()) await page.waitForFunction(element => !element.disabled, await control.elementHandle(), { timeout: 10000 });
  }
  const body = await response.json().catch(() => ({}));
  if (response.status() >= 400 || body.success !== true) {
    const message = String(body.message || body.error || "").replace(/(password|token|secret|authorization|api[-_]?key)(\s*[:=]\s*)\S+/gi, "$1$2[redacted]").slice(0, 240);
    reject(name + " Compose action returned HTTP " + response.status() + (message ? ": " + message : ""));
  }
  if (!mutation) {
    record("COMPOSE_" + name.toUpperCase(), "HTTP " + response.status());
    return body;
  }
  const taskId = String(body.task?.id || "");
  if (!taskId) reject(name + " was accepted without a Task Center id");
  await waitTask(page, taskId, "compose-" + name);
  return body;
}

async function main() {
  const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
    const frontendErrors = [];
    page.on("pageerror", error => frontendErrors.push(safeDiagnosticText(error.stack || error.message)));
    page.on("console", message => {
      if (message.type() === "error") frontendErrors.push(safeDiagnosticText(message.text()));
    });
    await page.goto(base + "/login", { waitUntil: "domcontentloaded", timeout: 20000 });
    await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
    const passwordField = page.locator('input[type="password"]').first();
    await passwordField.fill(password);
    await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
    await page.waitForTimeout(600);
    const session = await api(page, "/api/v8/session");
    if (session.status !== 200 || session.body?.success !== true) reject("temporary administrator login failed");
    record("LOGIN", "role=" + String(session.body.user?.role || "unknown"));

    const runtimeResponse = await api(page, "/api/v8/runtime");
    const readinessResponse = await api(page, "/ready");
    const runtime = runtimeResponse.body?.runtime || runtimeResponse.body || {};
    const readiness = readinessResponse.body || {};
    const runtimeIdentity = {
      version: runtime.version || readiness.version,
      commit: runtime.commit || readiness.commit,
      schemaVersion: runtime.schemaVersion || readiness.schemaVersion,
      frontendHash: runtime.frontendHash || readiness.frontend,
      contractHash: runtime.contractHash || runtime.contract || readiness.contract,
    };
    if (runtimeResponse.status !== 200 || readinessResponse.status !== 200 || readiness.status !== "ready") {
      reject("deployed runtime or readiness endpoint did not pass acceptance preflight");
    }
    for (const [field, environment] of [
      ["version", "PANEL_ACCEPTANCE_EXPECT_VERSION"],
      ["commit", "PANEL_ACCEPTANCE_EXPECT_COMMIT"],
      ["schemaVersion", "PANEL_ACCEPTANCE_EXPECT_SCHEMA_VERSION"],
      ["frontendHash", "PANEL_ACCEPTANCE_EXPECT_FRONTEND_HASH"],
      ["contractHash", "PANEL_ACCEPTANCE_EXPECT_CONTRACT_HASH"],
    ]) {
      const expected = process.env[environment];
      if (expected && String(runtimeIdentity[field] || "") !== expected) {
        reject("deployed runtime identity mismatch for " + field);
      }
    }
    record("RUNTIME_IDENTITY", JSON.stringify(runtimeIdentity));

    const hostResponse = await api(page, "/api/v8/hosts");
    const hosts = hostResponse.body?.hosts || hostResponse.body?.items || [];
    const host = hosts.find(item => item.id === expectedHostId);
    if (hostResponse.status !== 200 || !host) reject("acceptance VM was absent from the product host list");
    record("HOST_CONTEXT", "id=" + host.id + " mode=" + String(host.connectionMode) + " address=" + String(host.address));

    if (process.env.PANEL_ACCEPTANCE_DIAG_RUNTIME === "1") {
      const runtime = await api(page, "/api/v8/runtime");
      record("RUNTIME_IDENTITY", JSON.stringify({ status: runtime.status, success: runtime.body?.success, version: runtime.body?.version || runtime.body?.runtime?.version, commit: runtime.body?.commit || runtime.body?.runtime?.commit, schemaVersion: runtime.body?.schemaVersion || runtime.body?.runtime?.schemaVersion, frontendHash: runtime.body?.frontendHash || runtime.body?.runtime?.frontendHash, contractHash: runtime.body?.contractHash || runtime.body?.runtime?.contractHash }));
      return;
    }

    if (process.env.PANEL_ACCEPTANCE_DIAG_TASKS === "1") {
      const result = await api(page, "/api/v8/tasks");
      const rows = result.body?.tasks || [];
      const candidates = rows.filter(task => /compose/i.test(String(task.name || "") + " " + String(task.source || ""))).slice(-8);
      const summaries = [];
      for (const task of candidates) {
        const logs = await api(page, "/api/v8/tasks/" + encodeURIComponent(task.id) + "/logs");
        summaries.push({
          id: task.id,
          source: task.source,
          name: safeDiagnosticText(task.name),
          status: task.status,
          message: safeDiagnosticText(task.message || task.error),
          events: (logs.body?.logs || []).slice(-6).map(item => ({ stage: safeDiagnosticText(item.stage || item.name), status: safeDiagnosticText(item.status), detail: safeDiagnosticText(item.message || item.error || item.output) })),
        });
      }
      const exactIDs = (process.env.PANEL_ACCEPTANCE_TASK_IDS || "").split(",").map(value => value.trim()).filter(Boolean);
      const exactDetails = [];
      for (const id of exactIDs) {
        const detail = await api(page, "/api/v8/tasks/" + encodeURIComponent(id));
        exactDetails.push({ id, detailStatus: detail.status, status: detail.body?.task?.status || "", listStatus: rows.find(task => String(task.id) === id)?.status || "missing" });
      }
      record("COMPOSE_TASK_DIAGNOSTICS", JSON.stringify({ listStatus: result.status, total: result.body?.total, returned: rows.length, requestedLimit: 50, taskListIds: rows.slice(0, 5).map(task => ({ id: task.id, status: task.status })), exactDetails, candidates: summaries }));
      return;
    }

    if (process.env.PANEL_ACCEPTANCE_DIAG_REGISTRY === "1") {
      const terminal = await openTerminal(page, host.id);
      const registryCommand = [
        "for host in registry-1.docker.io auth.docker.io docker.m.daocloud.io; do if getent ahostsv4 \"$host\" >/dev/null; then printf 'DNS_%s=OK\\n' \"$host\"; else printf 'DNS_%s=FAIL\\n' \"$host\"; fi; done;",
        "sudo -n docker info --format '{{json .RegistryConfig.Mirrors}}' | python3 -c 'import json,sys; v=json.load(sys.stdin) or []; print(\"DOCKER_MIRRORS_COUNT\",len(v),sep=\"=\")' 2>/dev/null || printf 'DOCKER_MIRRORS_COUNT=UNKNOWN\\n';",
        "for url in 'https://registry-1.docker.io/v2/' 'https://auth.docker.io/token?service=registry.docker.io&scope=repository:library/alpine:pull' 'https://docker.m.daocloud.io/v2/'; do",
        "curl --silent --show-error --output /dev/null --max-time 12 --write-out 'HTTPS_STATUS=%{http_code} CONNECT=%{time_connect} TLS=%{time_appconnect}\\n' \"$url\" || printf 'HTTPS_CURL=FAIL\\n'; done;",
        "if sudo -n docker image inspect alpine:3.20 >/dev/null 2>&1; then printf 'ALPINE_IMAGE=PRESENT\\n'; else printf 'ALPINE_IMAGE=ABSENT\\n'; fi",
      ].join(" ");
      const registryOutput = await runTerminal(page, terminal, registryCommand, "DNS_", "contains", 120000);
      const lines = registryOutput.split(/\r?\n/).map(value => value.trim()).filter(value => /^(DNS_|HTTPS_STATUS=|HTTPS_CURL=|ALPINE_IMAGE=|DOCKER_MIRRORS_COUNT=|curl:)/.test(value)).map(safeDiagnosticText);
      record("REGISTRY_EGRESS_DIAGNOSTIC", JSON.stringify(lines));
      return;
    }

    if (process.env.PANEL_ACCEPTANCE_DIAG_MOUNT === "1") {
      const terminal = await openTerminal(page, host.id);
      const mountCommand = "target=/opt/server-panel/compose/server-panel-acceptance-compose-smoke/compose.yml; pid=$(systemctl show -p MainPID server-panel-docker-broker.service | cut -d= -f2); printf 'PID=%s\\n' \"$pid\"; sudo -n python3 -c 'import os; p=\"/opt/server-panel/compose/server-panel-acceptance-compose-smoke/compose.yml\"; f=os.open(p,os.O_RDONLY|os.O_NOFOLLOW); os.close(f); print(\"HOST_OPEN_OK\")' 2>&1 || true; if [ -n \"$pid\" ] && [ \"$pid\" != 0 ]; then sudo -n readlink /proc/$pid/ns/mnt; readlink /proc/self/ns/mnt; sudo -n nsenter -t \"$pid\" -m -- stat -c '%u|%g|%a|%s|%F' \"$target\" 2>&1 || true; sudo -n nsenter -t \"$pid\" -m -- python3 -c 'import os; p=\"/opt/server-panel/compose/server-panel-acceptance-compose-smoke/compose.yml\"; f=os.open(p,os.O_RDONLY|os.O_NOFOLLOW); os.close(f); print(\"BROKER_NS_OPEN_OK\")' 2>&1 || true; fi";
      const mountOutput = await runTerminal(page, terminal, mountCommand, "PID=", "contains");
      const mountEvidence = mountOutput.split(/\r?\n/).map(value => value.trim()).filter(value => /^(?:PID=|mnt:\[|\d+\|\d+\|\d+\|\d+\||HOST_OPEN_OK|BROKER_NS_OPEN_OK|.*\[Errno \d+\]|nsenter:|stat:)/.test(value)).slice(-12);
      record("BROKER_MOUNT_DIAGNOSTIC", JSON.stringify(mountEvidence));
      return;
    }

    if (process.env.PANEL_ACCEPTANCE_DIAG_BROKER === "1") {
      const groupsTerminal = await openTerminal(page, host.id);
      const groupsOutput = await runTerminal(page, groupsTerminal, "id -nG", "ubuntu ", "prefix");
      const groupsLine = groupsOutput.split(/\r?\n/).map(value => value.trim()).find(value => value.startsWith("ubuntu ")) || "";
      const rootGroupsTerminal = await openTerminal(page, host.id);
      const rootGroups = await runTerminal(page, rootGroupsTerminal, "sudo -n id -nG ubuntu", "panel-docker-broker", "contains");
      const rootGroupsLine = rootGroups.split(/\r?\n/).map(value => value.trim()).find(value => value.startsWith("ubuntu ")) || "";
      const statTerminal = await openTerminal(page, host.id);
      const statOutput = await runTerminal(page, statTerminal, "sudo -n stat -c '%U:%G %a %F' /run/server-panel-docker-broker /run/server-panel-docker-broker/broker.sock", "root:panel-docker-broker", "contains");
      const evidence = statOutput.split(/\r?\n/).map(value => value.trim()).filter(value => value && !value.startsWith("$") && /root:panel-docker-broker|stat:|cannot stat|Permission denied/i.test(value)).slice(-8);
      record("BROKER_SERVICE_DIAGNOSTIC", JSON.stringify({ groupsLine, rootGroupsLine, socketAndDirectory: evidence }));
      return;
    }

    if (process.env.PANEL_ACCEPTANCE_RESUME_LIFECYCLE === "1") {
      await page.goto(base + "/app/compose", { waitUntil: "domcontentloaded", timeout: 20000 });
      await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").includes("Compose"), null, { timeout: 20000 });
      if (await page.locator("select").count()) await page.locator("select").first().selectOption(host.id);
      const composeFile = page.locator('input[placeholder="/opt/server-panel/compose/app/compose.yml"]');
      await composeFile.fill(composePath);
      const runningStatus = await dockerAction(page, host.id, /^查看状态$|^View status$/i, "resume-running-status", false);
      if (!JSON.stringify(runningStatus).includes(containerName) || !JSON.stringify(runningStatus).includes("running")) reject("existing acceptance Compose container was not running before lifecycle resume");
      record("COMPOSE_RUNNING_STATE", "product status confirms the existing acceptance service is running");

      await page.goto(base + "/app/docker", { waitUntil: "domcontentloaded", timeout: 20000 });
      await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").includes("Docker"), null, { timeout: 20000 });
      if (await page.locator("select").count()) await page.locator("select").first().selectOption(host.id);
      const row = page.getByRole("row").filter({ hasText: containerName }).first();
      await row.waitFor({ state: "visible", timeout: 30000 });
      let errorsBeforeLogs = frontendErrors.length;
      let logsResponse;
      for (let attempt = 0; attempt < 3; attempt += 1) {
        const logsPromise = page.waitForResponse(response => new URL(response.url()).pathname.endsWith("/docker/logs"), { timeout: 30000 });
        const currentRow = page.getByRole("row").filter({ hasText: containerName }).first();
        await currentRow.getByRole("button", { name: /日志|logs/i }).click();
        logsResponse = await logsPromise;
        if (logsResponse.status() !== 429) break;
        if (attempt === 2) break;
        record("RATE_LIMIT_BACKOFF", "Docker Logs returned HTTP 429; waiting for the bounded API limit window before retrying");
        await page.waitForTimeout(62000);
        await page.goto(base + "/app/docker", { waitUntil: "domcontentloaded", timeout: 20000 });
        await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").includes("Docker"), null, { timeout: 20000 });
        if (await page.locator("select").count()) await page.locator("select").first().selectOption(host.id);
        await page.getByRole("row").filter({ hasText: containerName }).first().waitFor({ state: "visible", timeout: 30000 });
        errorsBeforeLogs = frontendErrors.length;
      }
      if (logsResponse.status() >= 400) reject("Docker Logs action returned HTTP " + logsResponse.status());
      await Promise.race([
        page.getByText(/暂无日志|No logs/i).last().waitFor({ state: "visible", timeout: 10000 }),
        page.getByRole("dialog").filter({ hasText: containerName }).waitFor({ state: "visible", timeout: 10000 }),
      ]);
      if (frontendErrors.length > errorsBeforeLogs) reject("Docker Logs rendered a frontend error: " + safeDiagnosticText(frontendErrors.slice(errorsBeforeLogs).join(" ")));
      record("COMPOSE_LOGS", "empty-output Logs drawer rendered without a frontend error");

      await page.goto(base + "/app/compose", { waitUntil: "domcontentloaded", timeout: 20000 });
      await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").includes("Compose"), null, { timeout: 20000 });
      if (await page.locator("select").count()) await page.locator("select").first().selectOption(host.id);
      await page.locator('input[placeholder="/opt/server-panel/compose/app/compose.yml"]').fill(composePath);
      await dockerAction(page, host.id, /^停止服务$|^Stop services$/i, "stop", true);
      await page.reload({ waitUntil: "domcontentloaded" });
      await page.locator('input[placeholder="/opt/server-panel/compose/app/compose.yml"]').fill(composePath);
      const stoppedStatus = await dockerAction(page, host.id, /^查看状态$|^View status$/i, "stopped-status", false);
      if (!JSON.stringify(stoppedStatus).includes("exited")) reject("refreshed Compose status did not report exited");
      record("COMPOSE_STOPPED_STATE", "refreshed Compose ps reports exited");

      await page.reload({ waitUntil: "domcontentloaded" });
      await page.locator('input[placeholder="/opt/server-panel/compose/app/compose.yml"]').fill(composePath);
      await dockerAction(page, host.id, /^停止 Compose$|^Stop Compose$/i, "down", true);
      await page.reload({ waitUntil: "domcontentloaded" });
      await page.locator('input[placeholder="/opt/server-panel/compose/app/compose.yml"]').fill(composePath);
      const downStatus = await dockerAction(page, host.id, /^查看状态$|^View status$/i, "down-status", false);
      if (JSON.stringify(downStatus).includes(containerName)) reject("Compose down left the acceptance service in project status");
      const dockerInventory = await api(page, "/api/v8/hosts/" + encodeURIComponent(host.id) + "/docker");
      const snapshot = dockerInventory.body?.snapshot || {};
      if (dockerInventory.status !== 200 || (snapshot.containers || []).some(item => String(item.name || "").replace(/^\//, "") === containerName)) reject("refreshed Docker inventory did not confirm cleanup");
      record("COMPOSE_CLEANUP", "acceptance container is absent from refreshed Docker inventory");

      const taskList = await api(page, "/api/v8/tasks?limit=100&offset=0");
      const taskRows = taskList.body?.tasks || [];
      if (taskList.status !== 200 || taskList.body?.success !== true) reject("Task Center list was unavailable after bounded rate-limit retries (HTTP " + taskList.status + ")");
      for (const task of tasks) {
        const taskRow = taskRows.find(item => String(item.id) === task.id);
        if (!taskRow || !["success", "succeeded", "completed"].includes(String(taskRow.status).toLowerCase())) reject("Task Center list did not retain successful " + task.label);
      }
      await page.goto(base + "/app/tasks", { waitUntil: "domcontentloaded", timeout: 20000 });
      await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").length > 20, null, { timeout: 20000 });
      record("TASK_CENTER_PAGE", "opened after checking persisted stop/down Task records");

      const required = ["docker.compose_pull", "docker.compose_up", "docker.compose_stop", "docker.compose_down"];
      for (const action of required) {
        const audit = await api(page, "/api/v8/audit?action=" + encodeURIComponent(action) + "&limit=10");
        const events = audit.body?.events || [];
        if (audit.status !== 200 || !events.some(event => String(event.action || "").toLowerCase() === action && String(event.outcome || "").toLowerCase() === "success")) reject("Audit did not retain a successful " + action + " write event");
      }
      record("AUDIT", "Compose pull/up/stop/down writes persisted");
      console.log("FINAL_RESULT=PASS_REAL");
      return;
    }

    if (process.env.PANEL_ACCEPTANCE_VERIFY_CLEANUP === "1") {
      const composeStatus = await api(page, "/api/v8/hosts/" + encodeURIComponent(host.id) + "/docker", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action: "compose_ps", composeFile: composePath, confirm: false, containerId: "", containerName: "", imageRef: "", commandProfile: "", cpuMilli: 0, memoryMiB: 0, imageId: "", volumeName: "", networkId: "", networkName: "", networkDriver: "", tail: 100 }),
      });
      if (composeStatus.status !== 200 || composeStatus.body?.success !== true || JSON.stringify(composeStatus.body).includes(containerName)) reject("Compose ps did not verify the acceptance container is absent after down");
      record("COMPOSE_DOWN_STATUS", "V8 Compose ps confirms no acceptance service remains");
      const dockerInventory = await api(page, "/api/v8/hosts/" + encodeURIComponent(host.id) + "/docker");
      const snapshot = dockerInventory.body?.snapshot || {};
      if (dockerInventory.status !== 200 || (snapshot.containers || []).some(item => String(item.name || "").replace(/^\//, "") === containerName)) reject("refreshed Docker inventory did not confirm cleanup");
      record("COMPOSE_CLEANUP", "refreshed Docker inventory contains no acceptance container");

      const taskIDs = [process.env.PANEL_ACCEPTANCE_STOP_TASK_ID, process.env.PANEL_ACCEPTANCE_DOWN_TASK_ID].filter(Boolean);
      if (taskIDs.length !== 2) reject("stop/down Task IDs were not provided for independent verification");
      for (const taskID of taskIDs) {
        const detail = await api(page, "/api/v8/tasks/" + encodeURIComponent(taskID));
        if (detail.status !== 200 || detail.body?.task?.status !== "success") reject("Task Center did not retain a successful Compose stop/down Task");
      }
      const taskList = await api(page, "/api/v8/tasks");
      if (taskList.status !== 200 || taskIDs.some(id => !(taskList.body?.tasks || []).some(task => String(task.id) === id && String(task.status).toLowerCase() === "success"))) reject("Task Center list omitted the successful stop/down Tasks");
      await page.goto(base + "/app/tasks", { waitUntil: "domcontentloaded", timeout: 20000 });
      await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").length > 20, null, { timeout: 20000 });
      record("TASK_CENTER_PAGE", "Task Center opened after confirming persisted stop/down records");

      const required = ["docker.compose_pull", "docker.compose_up", "docker.compose_stop", "docker.compose_down"];
      for (const action of required) {
        const audit = await api(page, "/api/v8/audit?action=" + encodeURIComponent(action) + "&limit=10");
        const events = audit.body?.events || [];
        if (audit.status !== 200 || !events.some(event => String(event.action || "").toLowerCase() === action && String(event.outcome || "").toLowerCase() === "success")) reject("Audit did not retain a successful " + action + " write event");
      }
      await page.goto(base + "/app/audit", { waitUntil: "domcontentloaded", timeout: 20000 });
      await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").length > 20, null, { timeout: 20000 });
      record("AUDIT", "Compose pull/up/stop/down events persisted and Audit page loaded");
      console.log("FINAL_RESULT=PASS_REAL");
      return;
    }

    // Re-run the Software Center flow and prove Task Center and inventory persistence unless this focused rerun already passed it.
    if (process.env.PANEL_ACCEPTANCE_SKIP_SOFTWARE !== "1") {
    await page.goto(base + "/app/hosts/" + encodeURIComponent(host.id) + "/software", { waitUntil: "domcontentloaded", timeout: 20000 });
    const softwareSelect = page.getByLabel("选择软件");
    await softwareSelect.waitFor({ state: "visible", timeout: 20000 });
    await softwareSelect.selectOption("docker-compose");
    const installButton = page.getByRole("button", { name: /^安装$/ });
    await page.waitForFunction(() => {
      const button = Array.from(document.querySelectorAll("main button")).find(item => item.innerText.trim() === "安装");
      return Boolean(button && !button.disabled);
    }, null, { timeout: 40000 });
    await installButton.click();
    const dialog = page.getByRole("dialog");
    await dialog.waitFor({ state: "visible", timeout: 10000 });
    const createPromise = page.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname === "/api/v8/software/tasks", { timeout: 30000 });
    const startPromise = page.waitForResponse(response => response.request().method() === "POST" &&
      /^\/api\/v8\/software\/tasks\/[^/]+\/start$/.test(new URL(response.url()).pathname), { timeout: 40000 });
    await dialog.getByRole("button", { name: /确认|confirm/i }).click();
    const createResponse = await createPromise;
    const createBody = await createResponse.json().catch(() => ({}));
    const softwareTaskId = String(createBody.task?.id || "");
    if (createResponse.status() >= 400 || createBody.success !== true || !softwareTaskId) reject("Software Center failed to create its Compose task");
    record("SOFTWARE_INSTALL_SUBMITTED", "task=" + softwareTaskId);
    const startResponse = await startPromise;
    const startBody = await startResponse.json().catch(() => ({}));
    if (startResponse.status() >= 400 || startBody.success !== true) reject("Software Center failed to start its Compose task");
    await waitTask(page, softwareTaskId, "software-compose-install");
    await page.reload({ waitUntil: "domcontentloaded" });
    const inventory = await api(page, "/api/v8/software/installed?hostId=" + encodeURIComponent(host.id));
    const installed = inventory.body?.installed || inventory.body?.items || [];
    if (inventory.status !== 200 || !installed.some(item => String(item.id || item.softwareId || "").includes("docker-compose"))) reject("Compose install was not present in refreshed Software inventory");
    record("SOFTWARE_INVENTORY", "docker-compose persists after page refresh");
    }

    // Install the opt-in broker through Product Terminal after verifying prerequisites.
    const terminal = await openTerminal(page, host.id);
    const userOutput = await runTerminal(page, terminal, "id -un", "ubuntu", "exact");
    const groupOutput = await runTerminal(page, terminal, "id -nG", "panel-docker-broker", "contains");
    const dockerServiceOutput = await runTerminal(page, terminal, "systemctl is-active docker.service", "active", "exact");
    const dockerSocketOutput = await runTerminal(page, terminal, "test -S /run/docker.sock && stat -c %F /run/docker.sock", "socket", "exact");
    const sudoOutput = await runTerminal(page, terminal, "sudo -n id -u", "0", "exact");
    const groupsLine = groupOutput.split(/\r?\n/).map(value => value.trim()).find(value => value.startsWith("ubuntu ")) || "";
    const preflightLines = [userOutput, groupOutput, dockerServiceOutput, dockerSocketOutput, sudoOutput].flatMap(output => output.split(/\r?\n/).map(value => value.trim()));
    record("GUEST_PREFLIGHT_EVIDENCE", JSON.stringify({ lines: preflightLines.slice(-12), groupsLine }));
    if (!preflightLines.includes("active") || !preflightLines.includes("socket") || !preflightLines.includes("0") || !groupsLine || groupsLine.split(/\s+/).includes("docker")) reject("guest Docker daemon, socket or restricted sudo preflight failed");
    record("GUEST_PREFLIGHT", "actual terminal output confirms Docker active, socket present, sudo uid 0, ubuntu not in Docker group");
    const brokerPath = "/home/ubuntu/" + files[0].name;
    const unitPath = "/home/ubuntu/" + files[1].name;
    const installerPath = "/home/ubuntu/" + files[2].name;
    // The existing terminal shell can retain supplementary groups from before
    // usermod. Detect installation from the authoritative NSS membership and
    // root-owned runtime socket, then prove actual Panel access with the
    // subsequent Compose validate action over the product SSH executor.
    const accountGroupsOutput = await runTerminal(page, terminal, "sudo -n id -nG ubuntu", "panel-docker-broker", "contains");
    const accountGroupsLine = accountGroupsOutput.split(/\r?\n/).map(value => value.trim()).find(value => value.startsWith("ubuntu ")) || "";
    const brokerStatOutput = await runTerminal(page, terminal, "sudo -n stat -c '%U:%G %a %F' /run/server-panel-docker-broker/broker.sock", "root:panel-docker-broker", "contains");
    const brokerPresent = accountGroupsLine.split(/\s+/).includes("panel-docker-broker") && brokerStatOutput.includes("root:panel-docker-broker 660 socket");
    let brokerTerminal;
    if (brokerPresent) {
      brokerTerminal = terminal;
      await runTerminal(page, brokerTerminal, "systemctl is-active server-panel-docker-broker.service", "active", "exact");
      if (process.env.PANEL_ACCEPTANCE_REFRESH_BROKER === "1") {
        await uploadToAcceptanceHome(page, host.id, [files[0]]);
        brokerTerminal = await openTerminal(page, host.id);
        const backup = "/usr/local/sbin/server-panel-docker-broker.before-compose-fix-20260928";
        const refresh = "set -e; if [ ! -e " + backup + " ]; then sudo -n cp -a /usr/local/sbin/server-panel-docker-broker " + backup + "; fi; sudo -n install -o root -g root -m 0755 " + brokerPath + " /usr/local/sbin/server-panel-docker-broker; if ! sudo -n systemctl restart server-panel-docker-broker.service; then sudo -n install -o root -g root -m 0755 " + backup + " /usr/local/sbin/server-panel-docker-broker; sudo -n systemctl restart server-panel-docker-broker.service; exit 1; fi; attempt=0; while [ \"$(systemctl is-active server-panel-docker-broker.service)\" != active ] && [ $attempt -lt 15 ]; do attempt=$((attempt+1)); sleep 1; done; if [ \"$(systemctl is-active server-panel-docker-broker.service)\" != active ]; then sudo -n install -o root -g root -m 0755 " + backup + " /usr/local/sbin/server-panel-docker-broker; sudo -n systemctl restart server-panel-docker-broker.service; exit 1; fi; sha256sum /usr/local/sbin/server-panel-docker-broker";
        const refreshOutput = await runTerminal(page, brokerTerminal, refresh, "server-panel-docker-broker", "contains", 60000);
        const installedHash = refreshOutput.match(/\b([a-f0-9]{64})\s+\/usr\/local\/sbin\/server-panel-docker-broker\b/)?.[1] || "";
        if (!installedHash) reject("rebuilt restricted broker did not restart with a verifiable binary hash");
        record("RESTRICTED_BROKER_REFRESH", "isolated VM broker updated; previous binary retained for rollback; sha256=" + installedHash);
      }
    } else {
      // Direct SFTP intentionally exposes only the acceptance user's home. Upload there,
      // then use the explicitly authorized installer to place the fixed broker artifacts.
      await uploadToAcceptanceHome(page, host.id, files);
      brokerTerminal = await openTerminal(page, host.id);
      const installCommand = "chmod 755 " + brokerPath + " && sudo -n sh " + installerPath + " " + brokerPath + " " + unitPath;
      await runTerminal(page, brokerTerminal, installCommand, "Restricted Docker broker installed", "contains", 120000);
    }
    const verifyOutput = await runTerminal(page, brokerTerminal, "id -nG; systemctl is-active server-panel-docker-broker.service; id -u", "active", "exact");
    const verifyLines = verifyOutput.split(/\r?\n/).map(value => value.trim());
    const verifyGroups = verifyLines.find(value => value.startsWith("ubuntu ")) || "";
    if (verifyGroups.split(/\s+/).includes("docker") || !accountGroupsLine.split(/\s+/).includes("panel-docker-broker")) reject("restricted broker socket group or Docker-group boundary failed verification");
    record("RESTRICTED_BROKER", JSON.stringify({ service: "active", accountGroupMembership: accountGroupsLine.split(/\s+/).slice(1), currentShellGroups: verifyGroups.split(/\s+/).slice(1), dockerGroupAccess: false }));

    const socketOutput = await runTerminal(page, brokerTerminal, "sudo -n stat -c '%U:%G %a %F' /run/server-panel-docker-broker/broker.sock", "root:panel-docker-broker", "contains");
    if (!socketOutput.includes("root:panel-docker-broker 660 socket")) reject("restricted broker socket owner, group, mode or type did not pass verification");
    record("RESTRICTED_BROKER_SOCKET", "root:panel-docker-broker 660 socket verified through Product Terminal");

    const versionOutput = await runTerminal(page, brokerTerminal, "docker compose version", "Docker Compose version", "prefix");
    record("COMPOSE_VERSION_OUTPUT", versionOutput.slice(-500).replace(/\r/g, ""));
    const versionMatch = versionOutput.match(/Docker Compose version v?([^\r\n]+)/);
    if (!versionMatch) reject("Product Terminal did not return docker compose version");
    record("COMPOSE_VERSION", versionMatch[0].trim());

    // Upload the config through Files (the SFTP home boundary is intentional), then
    // stage it into the broker's fixed project directory with an ownership-preserving install.
    const composeText = [
      "services:",
      "  worker:",
      "    image: docker.m.daocloud.io/library/nginx:1.13.12-alpine",
      "    container_name: " + containerName,
      "    labels:",
      "      com.server-panel.managed: \"true\"",
      "      com.server-panel.owner: \"server-panel\"",
      "    command: [\"sleep\", \"3600\"]",
      "    cpus: 0.25",
      "    mem_limit: 64M",
      "    pids_limit: 64",
      "    read_only: true",
      "    security_opt:",
      "      - no-new-privileges:true",
      "    cap_drop:",
      "      - ALL",
      "    restart: \"no\"",
      "",
    ].join("\n");
    const composeHash = createHash("sha256").update(composeText).digest("hex");
    const terminalForStage = await openTerminal(page, host.id);
    const existingCompose = await runTerminal(page, terminalForStage, "if [ -f " + composePath + " ]; then sha256sum " + composePath + "; else printf ABSENT; fi", "", "completed");
    const existingHash = existingCompose.match(/\b([a-f0-9]{64})\s+\/opt\/server-panel\/compose\/server-panel-acceptance-compose-smoke\/compose\.yml\b/);
    const composeAbsent = existingCompose.split(/\r?\n/).some(line => line.trim() === "ABSENT");
    record("COMPOSE_EXISTING_FILE_CHECK", JSON.stringify({ hash: existingHash?.[1] || "", absent: composeAbsent }));
    if (existingHash && existingHash[1] === composeHash) {
      record("COMPOSE_FILE_UPLOAD", "existing fixture matches this run's exact SHA-256; no overwrite performed");
    } else if (composeAbsent) {
      const stagedComposeName = "compose-acceptance-" + nonce + ".yml";
      await uploadToAcceptanceHome(page, host.id, [{ name: stagedComposeName, mimeType: "text/yaml", buffer: Buffer.from(composeText) }]);
      const terminalForCopy = await openTerminal(page, host.id);
      const stageCommand = "test ! -e " + composePath + " && sudo -n install -o ubuntu -g panel-docker-broker -m 0640 /home/ubuntu/" + stagedComposeName + " " + composePath + " && stat -c '%U:%G %a' " + composePath;
      const stageOutput = await runTerminal(page, terminalForCopy, stageCommand, "ubuntu:panel-docker-broker 640", "exact");
      if (!stageOutput.includes("ubuntu:panel-docker-broker 640")) reject("could not verify the Files-uploaded Compose fixture ownership and broker group mode");
      record("COMPOSE_FILE_UPLOAD", "bounded acceptance fixture uploaded through Product Files and staged in its fixed project path");
    } else if (process.env.PANEL_ACCEPTANCE_REFRESH_COMPOSE === "1") {
      const stagedComposeName = "compose-acceptance-mirror-" + nonce + ".yml";
      await uploadToAcceptanceHome(page, host.id, [{ name: stagedComposeName, mimeType: "text/yaml", buffer: Buffer.from(composeText) }]);
      const terminalForUpdate = await openTerminal(page, host.id);
      const backupCompose = composePath + ".before-mirror-20260928";
      const updateCompose = "if [ ! -e " + backupCompose + " ]; then sudo -n cp -a " + composePath + " " + backupCompose + "; fi; sudo -n install -o ubuntu -g panel-docker-broker -m 0640 /home/ubuntu/" + stagedComposeName + " " + composePath + " && sha256sum " + composePath;
      const updateOutput = await runTerminal(page, terminalForUpdate, updateCompose, composeHash, "contains");
      if (!updateOutput.includes(composeHash)) reject("could not verify the updated acceptance Compose manifest hash");
      record("COMPOSE_FILE_REFRESH", "Docker Hub-inaccessible test image replaced with the exact pre-approved HTTPS mirror image; previous fixture preserved");
    } else {
      reject("acceptance Compose path already contains a different file; preserving it without overwrite");
    }

    const secureProjectMode = await runTerminal(page, terminalForStage, "sudo -n chgrp panel-docker-broker /opt/server-panel/compose/server-panel-acceptance-compose-smoke && sudo -n chmod 2750 /opt/server-panel/compose/server-panel-acceptance-compose-smoke && sudo -n chgrp panel-docker-broker " + composePath + " && sudo -n chmod 0640 " + composePath + " && stat -c '%U:%G %a' /opt/server-panel/compose/server-panel-acceptance-compose-smoke " + composePath, "ubuntu:panel-docker-broker 2750", "exact");
    if (!secureProjectMode.includes("ubuntu:panel-docker-broker 640")) reject("acceptance Compose fixture did not receive the restricted broker-readable group");
    record("COMPOSE_BROKER_READ_ACCESS", "Agent-owned directory/file now grant read/traverse only through panel-docker-broker group");

    const composePathStat = await runTerminal(page, terminalForStage, "sudo -n stat -c '%n|%U:%G|%a|%F' /opt /opt/server-panel /opt/server-panel/compose /opt/server-panel/compose/server-panel-acceptance-compose-smoke /opt/server-panel/compose/server-panel-acceptance-compose-smoke/compose.yml", "/opt/server-panel/compose/server-panel-acceptance-compose-smoke/compose.yml", "contains");
    const composePathEvidence = composePathStat.split(/\r?\n/).map(value => value.trim()).filter(value => value.startsWith("/opt/"));
    record("COMPOSE_PATH_METADATA", JSON.stringify(composePathEvidence));
    const brokerBinaryEvidence = await runTerminal(page, terminalForStage, "sha256sum /usr/local/sbin/server-panel-docker-broker; sudo -n stat -c '%u|%g|%a|%s|%F' " + composePath, "regular file", "contains");
    const brokerBinaryHash = brokerBinaryEvidence.match(/\b([a-f0-9]{64})\s+\/usr\/local\/sbin\/server-panel-docker-broker\b/)?.[1] || "";
    const composeNumericMetadata = brokerBinaryEvidence.split(/\r?\n/).map(value => value.trim()).filter(value => /^\d+\|\d+\|\d+\|\d+\|regular file$/.test(value));
    record("BROKER_BINARY_AND_COMPOSE_METADATA", JSON.stringify({ brokerSha256: brokerBinaryHash, compose: composeNumericMetadata }));
    const composeGuardCommand = [
      "for p in /opt /opt/server-panel /opt/server-panel/compose /opt/server-panel/compose/server-panel-acceptance-compose-smoke /opt/server-panel/compose/server-panel-acceptance-compose-smoke/compose.yml;",
      "do if [ -L \"$p\" ]; then printf 'SYMLINK %s\\n' \"$p\"; else printf 'DIRECT %s\\n' \"$p\"; fi; done;",
      "id -u ubuntu;",
      "sudo -n awk -F= '$1==\"PANEL_AGENT_USER\" {print \"BROKER_AGENT_USER=\" $2}' /etc/server-panel-docker-broker.env",
    ].join(" ");
    const composeGuardOutput = await runTerminal(page, terminalForStage, composeGuardCommand, "BROKER_AGENT_USER=ubuntu", "contains");
    const composeGuardEvidence = composeGuardOutput.split(/\r?\n/).map(value => value.trim()).filter(value => value.startsWith("DIRECT ") || value.startsWith("SYMLINK ") || /^\d+$/.test(value) || value.startsWith("BROKER_AGENT_USER="));
    record("COMPOSE_PATH_GUARD_DIAGNOSTIC", JSON.stringify(composeGuardEvidence));
    const brokerRuntimeOutput = await runTerminal(page, terminalForStage, "getent passwd ubuntu; ps -eo pid,uid,args | grep '[s]erver-panel-docker-broker'", "server-panel-docker-broker", "contains");
    const brokerRuntimeEvidence = brokerRuntimeOutput.split(/\r?\n/).map(value => value.trim()).filter(value => /^(ubuntu:|\d+\s+\d+\s+.*server-panel-docker-broker)/.test(value)).slice(-4);
    record("BROKER_RUNTIME_IDENTITY", JSON.stringify(brokerRuntimeEvidence));
    const brokerProbeCommand = "printf '%s' '{\"action\":\"compose_validate\",\"composeFile\":\"" + composePath + "\"}' | /usr/local/sbin/server-panel-docker-broker --client-stdio | python3 -c 'import json,sys;d=json.load(sys.stdin);r=d.get(\"response\",{});print(\"HANDLED=\"+str(d.get(\"handled\"))+\" SUCCESS=\"+str(r.get(\"success\"))+\" ERROR=\"+str(r.get(\"error\",\"\")))'";
    const brokerProbeOutput = await runTerminal(page, terminalForStage, brokerProbeCommand, "HANDLED=", "contains");
    const brokerProbeLine = brokerProbeOutput.split(/\r?\n/).map(value => value.trim()).filter(value => value.startsWith("HANDLED=")).at(-1) || "";
    record("BROKER_COMPOSE_VALIDATE_DIAGNOSTIC", brokerProbeLine.replace(/(password|token|secret|authorization|api[-_]?key)(\s*[:=]\s*)\S+/gi, "$1$2[redacted]").slice(0, 260));

    await page.goto(base + "/app/compose", { waitUntil: "domcontentloaded", timeout: 20000 });
    await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").includes("Compose"), null, { timeout: 20000 });
    const selects = page.locator("select");
    if (await selects.count()) await selects.first().selectOption(host.id);
    const fileField = page.locator('input[placeholder="/opt/server-panel/compose/app/compose.yml"]');
    await fileField.fill(composePath);
    await dockerAction(page, host.id, /^校验$|^Validate$/i, "validate", false);
    if (process.env.PANEL_ACCEPTANCE_REUSE_PULL_TASK) {
      await waitTask(page, process.env.PANEL_ACCEPTANCE_REUSE_PULL_TASK, "compose-pull");
    } else {
      await dockerAction(page, host.id, /^拉取镜像$|^Pull images$/i, "pull", true);
    }
    await page.reload({ waitUntil: "domcontentloaded" });
    await fileField.fill(composePath);
    await dockerAction(page, host.id, /^启动 Compose$|^Start Compose$/i, "up", true);
    await page.reload({ waitUntil: "domcontentloaded" });
    await fileField.fill(composePath);
    const statusResult = await dockerAction(page, host.id, /^查看状态$|^View status$/i, "status", false);
    const statusText = JSON.stringify(statusResult);
    if (!statusText.includes(containerName) || !statusText.includes("running")) reject("refreshed Compose status did not confirm the running service");
    record("COMPOSE_STATUS", "refreshed Compose ps confirms running");

    await page.goto(base + "/app/docker", { waitUntil: "domcontentloaded", timeout: 20000 });
    await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").includes("Docker"), null, { timeout: 20000 });
    if (await page.locator("select").count()) await page.locator("select").first().selectOption(host.id);
    const row = page.getByRole("row").filter({ hasText: containerName }).first();
    await row.waitFor({ state: "visible", timeout: 30000 });
    const logsPromise = page.waitForResponse(response => {
      const pathname = new URL(response.url()).pathname;
      return pathname.endsWith("/docker/logs");
    }, { timeout: 30000 });
    const errorsBeforeLogs = frontendErrors.length;
    await row.getByRole("button", { name: /日志|logs/i }).click();
    const logsResponse = await logsPromise;
    if (logsResponse.status() >= 400) reject("Docker Logs action returned HTTP " + logsResponse.status());
    const logsEmptyState = page.getByText(/暂无日志|No logs/i).last();
    const logsDrawer = page.getByRole("dialog").filter({ hasText: containerName });
    try {
      await Promise.race([
        logsEmptyState.waitFor({ state: "visible", timeout: 10000 }),
        logsDrawer.waitFor({ state: "visible", timeout: 10000 }),
      ]);
    } catch {
      const uiEvidence = await page.locator("body").innerText().catch(() => "");
      record("DOCKER_LOGS_RENDER_ERROR", JSON.stringify(frontendErrors.slice(errorsBeforeLogs)));
      reject("Docker Logs request succeeded but the product drawer did not render its logs state: " + safeDiagnosticText(uiEvidence.slice(-500)));
    }
    record("COMPOSE_LOGS", "Logs drawer rendered after HTTP " + logsResponse.status() + "; bounded sleep fixture may correctly show no stdout");

    await page.goto(base + "/app/compose", { waitUntil: "domcontentloaded", timeout: 20000 });
    await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").includes("Compose"), null, { timeout: 20000 });
    if (await page.locator("select").count()) await page.locator("select").first().selectOption(host.id);
    await page.locator('input[placeholder="/opt/server-panel/compose/app/compose.yml"]').fill(composePath);
    await dockerAction(page, host.id, /^停止服务$|^Stop services$/i, "stop", true);
    await page.reload({ waitUntil: "domcontentloaded" });
    await page.locator('input[placeholder="/opt/server-panel/compose/app/compose.yml"]').fill(composePath);
    const stoppedStatus = await dockerAction(page, host.id, /^查看状态$|^View status$/i, "stopped-status", false);
    if (!JSON.stringify(stoppedStatus).includes("exited")) reject("refreshed Compose status did not report exited");
    record("COMPOSE_STOPPED_STATE", "refreshed Compose ps reports exited");

    await page.reload({ waitUntil: "domcontentloaded" });
    await page.locator('input[placeholder="/opt/server-panel/compose/app/compose.yml"]').fill(composePath);
    await dockerAction(page, host.id, /^停止 Compose$|^Stop Compose$/i, "down", true);
    await page.reload({ waitUntil: "domcontentloaded" });
    await page.locator('input[placeholder="/opt/server-panel/compose/app/compose.yml"]').fill(composePath);
    const downStatus = await dockerAction(page, host.id, /^查看状态$|^View status$/i, "down-status", false);
    if (JSON.stringify(downStatus).includes(containerName)) reject("Compose down left the acceptance service in project status");
    const dockerInventory = await api(page, "/api/v8/hosts/" + encodeURIComponent(host.id) + "/docker");
    const snapshot = dockerInventory.body?.snapshot || {};
    if (dockerInventory.status !== 200 || (snapshot.containers || []).some(item => String(item.name || "").replace(/^\//, "") === containerName)) reject("refreshed Docker inventory did not confirm cleanup");
    record("COMPOSE_CLEANUP", "acceptance container is absent from refreshed Docker inventory");

    const taskList = await api(page, "/api/v8/tasks");
    const taskRows = taskList.body?.tasks || [];
    for (const task of tasks) {
      const row = taskRows.find(item => String(item.id) === task.id);
      if (!row || String(row.status).toLowerCase() !== "success") reject("Task Center list did not retain successful " + task.label);
    }
    await page.goto(base + "/app/tasks", { waitUntil: "domcontentloaded", timeout: 20000 });
    await page.waitForFunction(() => (document.querySelector("main")?.innerText || "").length > 20, null, { timeout: 20000 });
    record("TASK_CENTER_PAGE", "opened after checking persisted Task Center records");

    const expected = ["docker.compose_pull", "docker.compose_up", "docker.compose_stop", "docker.compose_down"];
    for (const action of expected) {
      const audit = await api(page, "/api/v8/audit?action=" + encodeURIComponent(action) + "&limit=10");
      const events = audit.body?.events || [];
      if (audit.status !== 200 || !events.some(event => String(event.action || "").toLowerCase() === action && String(event.outcome || "").toLowerCase() === "success")) reject("Audit did not retain a successful " + action + " write event");
    }
    record("AUDIT", "all Compose lifecycle write events persisted");
    console.log("FINAL_RESULT=PASS_REAL");
  } finally {
    await browser.close();
  }
}

main().catch(error => {
  console.error("ACCEPTANCE_FAILED=" + (error?.message || "browser acceptance failed"));
  process.exitCode = 1;
});
