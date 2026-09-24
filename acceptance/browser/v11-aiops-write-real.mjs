import fs from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import process from "node:process";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_DOCKER_HOST_ID || "host-769da43e-61de-4a1e-9a5b-6160a1fc2afa";
const imageRef = process.env.PANEL_ACCEPTANCE_DOCKER_IMAGE || "alpine:3.20";
const credentialPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
const credentials = (await fs.readFile(credentialPath, "utf8")).split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
if (credentials.length < 2) throw new Error("acceptance administrator credentials are unavailable");

const containerName = `server-panel-acceptance-aiops-${Date.now()}`;
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const page = await browser.newPage({ ignoreHTTPSErrors: true });
let createdContainerId = "";
let executionError;

async function api(pathname, options = {}) {
  return page.evaluate(async ({ target, options: requestOptions }) => {
    const response = await fetch(target, {
      credentials: "include",
      cache: "no-store",
      ...requestOptions,
      headers: { "content-type": "application/json", ...(requestOptions.headers || {}) },
    });
    let body;
    try { body = await response.json(); } catch { body = null; }
    return { status: response.status, body };
  }, { target: pathname, options });
}

function output(step, detail) { console.log(`${step}: ${detail}`); }
function containers(snapshot) { return snapshot?.containers || snapshot?.snapshot?.containers || []; }
function terminal(status) { return ["success", "succeeded", "completed", "failed", "cancelled", "canceled", "interrupted"].includes(String(status || "").toLowerCase()); }

async function waitTask(taskId, label) {
  for (let attempt = 0; attempt < 120; attempt += 1) {
    const result = await api(`/api/v8/tasks/${encodeURIComponent(taskId)}`);
    const task = result.body?.task || result.body?.data || result.body;
    if (terminal(task?.status || task?.state)) {
      const status = String(task.status || task.state).toLowerCase();
      output(label, status);
      if (!["success", "succeeded", "completed"].includes(status)) throw new Error(`${label} task ${status}`);
      return task;
    }
    await new Promise((resolve) => setTimeout(resolve, 1000));
  }
  throw new Error(`${label} task timeout`);
}

try {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(credentials[0]);
  const password = page.locator('input[type="password"]').first();
  await password.fill(credentials[1]);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  if (await password.isVisible().catch(() => false)) throw new Error("acceptance administrator login was rejected");

  const before = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
  if (before.status !== 200 || before.body?.success !== true) throw new Error(`Docker snapshot unavailable: HTTP ${before.status}`);
  if (containers(before.body).some((container) => String(container.name || "").replace(/^\//, "") === containerName)) throw new Error("generated acceptance name already exists");

  const input = {
    goal: {
      intent: "Create one isolated low privilege container to verify the AI Ops write lifecycle",
      targetType: "docker.container",
      hostIds: [hostId],
      resource: containerName,
      desiredState: "created",
      constraints: { acceptanceOnly: true, cpuMilli: 100, memoryMiB: 64, noPorts: true, noMounts: true },
      risk: "L2",
    },
    steps: [
      { tool: "docker.container.list", targetHostId: hostId, arguments: { containerName } },
      {
        tool: "docker.container.create",
        targetHostId: hostId,
        arguments: { containerName, imageRef, cpuMilli: 100, memoryMiB: 64 },
        verification: "docker.container.list",
        verificationArguments: { containerName },
      },
    ],
  };
  const planned = await api("/api/v8/ai/ops/plans", { method: "POST", body: JSON.stringify(input) });
  if (planned.status !== 201 || planned.body?.success !== true) throw new Error(`AI Ops plan rejected: HTTP ${planned.status}; ${planned.body?.message || "no detail"}`);
  const plan = planned.body.plan;
  const exposedPlan = JSON.stringify(plan);
  if (/"confirmationToken"\s*:/.test(exposedPlan)) throw new Error("AI Ops plan exposed confirmation material");
  if (String(plan?.state || "").toUpperCase() !== "WAITING_CONFIRMATION") throw new Error(`unexpected plan state: ${plan?.state}`);
  output("GOAL_INSPECT_PLAN", `created ${plan.planId}; state=${plan.state}; confirmation token stayed server-side`);

  const executed = await api(`/api/v8/ai/ops/plans/${encodeURIComponent(plan.planId)}/execute`, { method: "POST", body: "{}" });
  if (executed.status !== 200 || executed.body?.success !== true) throw new Error(`AI Ops confirmation/execute failed: HTTP ${executed.status}; ${executed.body?.message || "no detail"}`);
  let currentPlan = executed.body.plan;
  const writeStep = currentPlan?.steps?.find((step) => step.tool === "docker.container.create");
  const taskId = String(writeStep?.taskId || "");
  if (!taskId || String(currentPlan?.state).toUpperCase() !== "WAITING_TASK" || String(currentPlan?.steps?.find((step) => step.tool === "docker.container.list")?.status).toUpperCase() !== "SUCCESS") throw new Error(`write did not enter Task Center lifecycle after inspection: state=${currentPlan?.state}`);
  output("CONFIRM_EXECUTE", `explicit authenticated confirmation accepted; task=${taskId}`);
  await waitTask(taskId, "TASK_CENTER");

  for (let attempt = 0; attempt < 10; attempt += 1) {
    const observed = await api(`/api/v8/ai/ops/plans/${encodeURIComponent(plan.planId)}/observe`, { method: "POST", body: "{}" });
    if (observed.status !== 200 || observed.body?.success !== true) throw new Error(`AI Ops verification failed: HTTP ${observed.status}`);
    currentPlan = observed.body.plan;
    if (["SUCCESS", "FAILED", "PARTIAL_SUCCESS"].includes(String(currentPlan?.state).toUpperCase())) break;
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
  const finalStep = currentPlan?.steps?.find((step) => step.tool === "docker.container.create");
  if (String(currentPlan?.state).toUpperCase() !== "SUCCESS" || String(finalStep?.status).toUpperCase() !== "SUCCESS" || !finalStep?.result?.verification?.verified) {
    throw new Error(`AI Ops did not verify real container state: plan=${currentPlan?.state}, step=${finalStep?.status}, evidence=${finalStep?.evidence}`);
  }
  const after = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
  const found = containers(after.body).find((container) => String(container.name || "").replace(/^\//, "") === containerName);
  if (!found?.containerId) throw new Error("verified acceptance container was missing from refreshed Docker snapshot");
  createdContainerId = found.containerId;
  output("VERIFY", `PASS_REAL; exact acceptance container visible after refresh; task=${taskId}`);

  const audit = await api("/api/v8/audit?limit=100");
  const events = audit.body?.events || [];
  const audited = audit.status === 200 && audit.body?.success === true && events.some((event) => String(event.action || "").toLowerCase() === "ai.ops.execute" && String(event.target || "").includes(plan.planId));
  if (!audited) throw new Error("Audit did not contain the successful AI Ops plan execution");
  output("AUDIT", "PASS_REAL; successful AI Ops plan execution is recorded");
} catch (error) {
  executionError = error;
} finally {
  if (!createdContainerId) {
    // A transport interruption can hide a completed create task. Reconcile by
    // the unique generated name before cleanup; never re-submit the write.
    try {
      const latest = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
      const matching = containers(latest.body).find((container) => String(container.name || "").replace(/^\//, "") === containerName);
      if (latest.status === 200 && latest.body?.success === true && matching?.containerId) createdContainerId = String(matching.containerId);
    } catch { /* preserve the original failure and require operator attention */ }
  }
  if (createdContainerId) {
    try {
      const remove = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`, {
        method: "POST",
        body: JSON.stringify({ action: "remove", containerId: createdContainerId, confirm: true }),
      });
      if (remove.status !== 202 || remove.body?.success !== true || !remove.body?.task?.id) throw new Error(`structured cleanup rejected: HTTP ${remove.status}`);
      await waitTask(remove.body.task.id, "ACCEPTANCE_CONTAINER_CLEANUP");
      const afterRemove = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/docker`);
      if (containers(afterRemove.body).some((container) => String(container.name || "").replace(/^\//, "") === containerName)) throw new Error("acceptance container remained after cleanup");
      output("CLEANUP", "PASS_REAL; only the generated acceptance container was removed through V8 task API");
    } catch (error) {
      executionError = new Error(`${executionError ? `${executionError.message}; ` : ""}acceptance resource cleanup requires attention: ${error?.message || error}`);
    }
  }
  await browser.close();
}

if (executionError) {
  output("AI_OPS_WRITE", `FAIL: ${executionError.message}`);
  process.exitCode = 1;
} else {
  output("AI_OPS_WRITE", "PASS_REAL: Goal → Inspect/Plan → authenticated Confirm/Execute → Task → live Docker Verify → Audit → V8 cleanup");
}
