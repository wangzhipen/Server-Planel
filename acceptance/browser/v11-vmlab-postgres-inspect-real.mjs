import { createRequire } from "node:module";
import path from "node:path";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = process.env.PANEL_ACCEPTANCE_BASE_URL || "http://127.0.0.1:33001";
const expectedCommit = process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT;
const vmId = process.env.PANEL_ACCEPTANCE_VM_ID;
const taskId = process.env.PANEL_ACCEPTANCE_TASK_ID;
if (!expectedCommit || !vmId || !taskId || !process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD) {
  throw new Error("isolated Panel identity, VM/task id, or temporary login is missing");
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
  await page.goto(base + "/login");
  await page.locator('input[name="username"], input[autocomplete="username"], input:not([type])').first().fill(process.env.PANEL_ACCEPTANCE_ADMIN_USER);
  await page.locator('input[type="password"]').fill(process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD);
  await page.getByRole("button", { name: /登录|登陆|sign in|login/i }).first().click();
  await page.waitForURL(/\/app/, { timeout: 20000 });

  const identity = await read("/api/v8/runtime");
  const runtime = identity.runtime || identity;
  if ((runtime.buildCommit || runtime.commit) !== expectedCommit) throw new Error("runtime commit mismatch");
  const [taskResult, instances] = await Promise.all([
    read(`/api/v8/tasks/${taskId}`),
    read("/api/v8/vmlab/instances"),
  ]);
  const task = taskResult.task || taskResult;
  const vm = (instances.instances || []).find((item) => item.id === vmId);
  if (!vm?.hostId) throw new Error("retained VM or associated Host is missing");
  console.log(`INSPECT_IDENTITY=PASS COMMIT=${expectedCommit} TASK=${task.id} TASK_STATUS=${task.status} TASK_SOURCE=${task.source || ""}`);

  await page.goto(`${base}/app/hosts/${vm.hostId}/compose`);
  await page.getByLabel("项目名称", { exact: true }).fill("vm-database-project");
  const pending = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === `/api/v8/hosts/${vm.hostId}/docker` &&
      response.request().method() === "POST" &&
      response.request().postDataJSON()?.action === "project_logs";
  }, { timeout: 180000 });
  await page.getByRole("button", { name: "项目日志", exact: true }).click();
  const response = await pending;
  const payload = await response.json();
  const docker = payload.response?.docker || payload.docker || {};
  const output = String(docker.output || payload.output || "");
  const scrubbed = output
    .replace(/(password|passwd|secret)(\s*[=:]\s*)\S+/gi, "$1$2[REDACTED]")
    .slice(-5000);
  console.log(`COMPOSE_LOGS_HTTP=${response.status()} OUTPUT=${JSON.stringify(scrubbed)}`);
} finally {
  await browser.close();
}
