import { createRequire } from "node:module";
import path from "node:path";
import { verifyPostgresFixture } from "./vmlab-postgres-fixture.mjs";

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
    let response;
    for (let attempt = 0; attempt < 6; attempt++) {
      response = await page.request.get(base + url);
      if (response.status() !== 429) break;
      await page.waitForTimeout(5000);
    }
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
  const ready = await read("/ready");
  if (ready.status !== "ready" || Object.values(ready.checks || {}).some((value) => value !== true)) {
    throw new Error("isolated runtime readiness failed");
  }
  const instances = await read("/api/v8/vmlab/instances");
  const vm = (instances.instances || []).find((item) => item.id === vmId);
  if (!vm?.hostId) throw new Error("retained VM or associated Host is missing");
  console.log(`LOGIN=PASS RUNTIME_COMMIT=${expectedCommit} READY=PASS VM=${vm.id} HOST=${vm.hostId}`);

  await verifyPostgresFixture(page, base, vm, read);
} finally {
  await browser.close();
}
