import { createRequire } from "node:module";
import path from "node:path";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = process.env.PANEL_ACCEPTANCE_BASE_URL || "http://127.0.0.1:33001";
const expectedCommit = process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT;
const vmId = process.env.PANEL_ACCEPTANCE_VM_ID;
if (!expectedCommit || !vmId || !process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD) {
  throw new Error("isolated Panel identity, VM id, or temporary login is missing");
}

const browser = await chromium.launch({
  headless: true,
  executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
});
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
  const read = async (url) => {
    const response = await page.request.get(base + url);
    if (response.status() !== 200) throw new Error(`read ${url} HTTP ${response.status()}`);
    return response.json();
  };
  const action = async (label, actionName, confirm = false) => {
    const endpoint = `/api/v8/hosts/${hostId}/docker`;
    await page.waitForFunction((text) => [...document.querySelectorAll("button")].some((button) => button.innerText.trim() === text && !button.disabled), label, { timeout: 30000 });
    const pending = page.waitForResponse((response) =>
      new URL(response.url()).pathname === endpoint &&
      response.request().method() === "POST" &&
      response.request().postDataJSON()?.action === actionName,
      { timeout: 180000 },
    );
    if (confirm) page.once("dialog", (dialog) => dialog.accept());
    const clicked = await page.evaluate((text) => {
      const button = [...document.querySelectorAll("button")].find((candidate) => candidate.innerText.trim() === text);
      if (!button || button.disabled) return "button-unavailable";
      button.click();
      return "clicked";
    }, label);
    if (clicked !== "clicked") {
      void pending.catch(() => undefined);
      throw new Error(`${label} action unavailable`);
    }
    const response = await pending;
    const result = await response.json();
    if (!response.ok() || result.success === false) throw new Error(`${label} rejected HTTP ${response.status()}`);
    const taskId = String(result.task?.id || "");
    if (taskId) {
      const deadline = Date.now() + 240000;
      let done = false;
      while (Date.now() < deadline) {
        const task = (await read(`/api/v8/tasks/${taskId}`)).task;
        if (task.status === "success") { done = true; break; }
        if (["failed", "cancelled", "interrupted"].includes(task.status)) throw new Error(`${label} Task failed: ${taskId}`);
        await page.waitForTimeout(3000);
      }
      if (!done) throw new Error(`${label} Task remains unverified: ${taskId}`);
    }
    return result;
  };

  await page.goto(base + "/login");
  await page.locator('input[name="username"], input[autocomplete="username"], input:not([type])').first().fill(process.env.PANEL_ACCEPTANCE_ADMIN_USER);
  await page.locator('input[type="password"]').fill(process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD);
  await page.getByRole("button", { name: /登录|登陆|sign in|login/i }).first().click();
  await page.waitForURL(/\/app/, { timeout: 20000 });
  const identity = await read("/api/v8/runtime");
  const runtime = identity.runtime || identity;
  if ((runtime.buildCommit || runtime.commit) !== expectedCommit) throw new Error("runtime commit mismatch");
  const instances = await read("/api/v8/vmlab/instances");
  const vm = (instances.instances || []).find((item) => item.id === vmId);
  if (!vm?.hostId) throw new Error("retained VM or associated Host is missing");
  const hostId = vm.hostId;
  for (const route of [`/api/v8/hosts/${hostId}`, `/api/v8/hosts/${hostId}/capabilities`, `/api/v8/hosts/${hostId}/docker`]) {
    const response = await page.request.get(base + route);
    let body = {};
    try { body = await response.json(); } catch { /* report status only */ }
    const host = body.host || body;
    console.log(`HOST_READINESS=${JSON.stringify({ route, httpStatus: response.status(), connectionMode: host.connectionMode, hostStatus: host.status, agentStatus: host.agentStatus, docker: body.capabilities?.docker || body.docker || body.agent?.capabilities?.docker })}`);
  }
  await page.goto(`${base}/app/hosts/${hostId}/compose`);
  await page.getByLabel("项目名称", { exact: true }).fill("vm-database-project");
  const controls = await page.locator("button").evaluateAll((buttons) => buttons.map((button) => ({ text: button.innerText.trim(), disabled: button.disabled })).filter((button) => button.text && /Compose|服务|日志/.test(button.text)));
  console.log("COMPOSE_CONTROLS=" + JSON.stringify(controls));

  await action("启动 Compose", "project_up", true);
  await action("停止服务", "project_stop", true);
  await action("启动 Compose", "project_up", true);
  const logs = await action("项目日志", "project_logs");
  const output = JSON.stringify(logs.response?.docker?.output || logs.response || logs);
  if (!output.includes("vm-restore-structure-data-verified")) {
    throw new Error("fresh Compose restart did not observe restored PostgreSQL schema and row");
  }
  console.log(`POSTGRES_RESTORE_AFTER_RESTART=PASS COMMIT=${expectedCommit} VM=${vm.id} HOST=${hostId}`);
  await action("停止 Compose", "project_down", true);
  const retained = await action("读取项目", "project_read");
  const stored = JSON.parse(retained.response?.docker?.output || "{}");
  const files = stored.projectFiles || {};
  if (stored.dataRetained !== true || !String(files["01-init.sql"] || "").includes("CREATE DATABASE panel_vm_source") || !String(files["start.txt"] || "").includes("vm-restore-structure-data-verified")) {
    throw new Error("PostgreSQL Compose definition/data was not retained after container removal");
  }
  console.log("POSTGRES_FIXTURE_CONTAINERS_REMOVED_DATA_RETAINED=PASS");
} finally {
  await browser.close();
}
