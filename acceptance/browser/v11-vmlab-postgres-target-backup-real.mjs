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
  const post = async (label, url) => {
    const pending = page.waitForResponse((response) => new URL(response.url()).pathname === url && response.request().method() === "POST", { timeout: 180000 });
    if (label === "创建") page.once("dialog", (dialog) => dialog.accept());
    await page.getByRole("button", { name: label, exact: true }).click();
    const response = await pending;
    const result = await response.json();
    if (!response.ok() || result.success === false) throw new Error(`${label} rejected HTTP ${response.status()}`);
    const taskId = String(result.task?.id || "");
    if (taskId) {
      const deadline = Date.now() + 240000;
      let completed = false;
      while (Date.now() < deadline) {
        const current = (await read(`/api/v8/tasks/${taskId}`)).task;
        if (current.status === "success") { completed = true; break; }
        if (["failed", "cancelled", "interrupted"].includes(current.status)) throw new Error(`${label} task failed: ${current.id}`);
        await page.waitForTimeout(3000);
      }
      if (!completed) throw new Error(`${label} task remains unverified: ${taskId}`);
    }
    await page.waitForTimeout(1000);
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
  const credentials = (await read("/api/v8/credentials")).credentials || [];
  const matches = credentials.filter((credential) => credential.displayName === "panel_vm_dbadmin");
  if (matches.length !== 1) throw new Error("isolated database credential association is ambiguous");

  await page.goto(`${base}/app/hosts/${vm.hostId}/backups`);
  await page.locator("label").filter({ hasText: "源类型" }).locator("select").selectOption("database");
  await page.getByLabel("备份名称", { exact: true }).fill("vm-postgres-target-after-restore");
  await page.locator("label").filter({ hasText: "目标主机" }).locator("select").selectOption(vm.hostId);
  const engine = page.locator("label").filter({ hasText: "数据库引擎 / 端口" });
  await engine.locator("select").selectOption("postgresql");
  await engine.locator('input[type="number"]').fill("15432");
  await page.getByLabel("数据库名", { exact: true }).fill("panel_vm_restore");
  await page.locator("label").filter({ hasText: "数据库凭据" }).locator("select").selectOption(matches[0].id);
  await post("预检", "/api/v8/backups/preflight");
  const plan = await post("生成计划", "/api/v8/backups/plans");
  if (!plan.plan?.canExecute) throw new Error("target database backup plan blocked");
  const backup = await post("创建", "/api/v8/backups/artifacts");
  const artifactId = backup.artifact?.id;
  if (!artifactId) throw new Error("target database backup artifact id missing");
  const item = (await read(`/api/v8/backups/artifacts/${artifactId}`)).artifact;
  console.log(`TARGET_DATABASE_BACKUP=${JSON.stringify({ size: item.size, checksum: item.checksum, verification: item.verification })}`);
} finally {
  await browser.close();
}
