import { createRequire } from "node:module";
import path from "node:path";
import { createHash } from "node:crypto";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = process.env.PANEL_ACCEPTANCE_BASE_URL || "http://127.0.0.1:33001";
const expectedCommit = process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT;
const artifactName = "vm-postgres-target-after-restore";
if (!expectedCommit || !process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD) {
  throw new Error("isolated Panel identity or temporary login is missing");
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
  const waitTask = async (id) => {
    const deadline = Date.now() + 240000;
    while (Date.now() < deadline) {
      const task = (await read(`/api/v8/tasks/${id}`)).task;
      if (task.status === "success") return task;
      if (["failed", "cancelled", "interrupted"].includes(task.status)) throw new Error(`artifact verification Task failed: ${id}`);
      await page.waitForTimeout(3000);
    }
    throw new Error(`artifact verification Task remains unverified: ${id}`);
  };

  await page.goto(base + "/login");
  await page.locator('input[name="username"], input[autocomplete="username"], input:not([type])').first().fill(process.env.PANEL_ACCEPTANCE_ADMIN_USER);
  await page.locator('input[type="password"]').fill(process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD);
  await page.getByRole("button", { name: /登录|登陆|sign in|login/i }).first().click();
  await page.waitForURL(/\/app/, { timeout: 20000 });
  const identity = await read("/api/v8/runtime");
  const runtime = identity.runtime || identity;
  if ((runtime.buildCommit || runtime.commit) !== expectedCommit) throw new Error("runtime commit mismatch");

  let items = (await read("/api/v8/backups/artifacts")).artifacts || [];
  const matches = items.filter((item) => item.name === artifactName && item.source?.kind === "database" && item.source?.database === "panel_vm_restore");
  if (matches.length !== 1) throw new Error(`expected one target database artifact, found ${matches.length}`);
  let item = matches[0];
  await page.goto(base + "/app/backups/artifacts");
  const row = page.getByRole("row").filter({ hasText: artifactName });
  await row.waitFor({ timeout: 30000 });
  if (item.verification !== "verified") {
    const pending = page.waitForResponse((response) =>
      new URL(response.url()).pathname === `/api/v8/backups/artifacts/${item.id}/verify` && response.request().method() === "POST",
      { timeout: 180000 },
    );
    const clicked = await page.evaluate((name) => {
      const rows = [...document.querySelectorAll("tr")].filter((candidate) => candidate.innerText.includes(name));
      if (rows.length !== 1) return `row-count=${rows.length}`;
      const button = [...rows[0].querySelectorAll("button")].find((candidate) => candidate.innerText.trim() === "校验");
      if (!button || button.disabled) return "verify-button-unavailable";
      button.click();
      return "clicked";
    }, artifactName);
    if (clicked !== "clicked") throw new Error(`target Artifact verify action unavailable: ${clicked}`);
    const response = await pending;
    const result = await response.json();
    if (!response.ok() || result.success === false) throw new Error("target database Artifact verification rejected");
    if (result.task?.id) await waitTask(result.task.id);
    items = (await read("/api/v8/backups/artifacts")).artifacts || [];
    item = items.find((candidate) => candidate.id === item.id);
  }
  if (item?.verification !== "verified") throw new Error("target database Artifact is not checksum verified");

  const downloaded = await page.request.get(`${base}/api/v8/backups/artifacts/${item.id}/download`);
  if (!downloaded.ok()) throw new Error(`product Artifact download HTTP ${downloaded.status()}`);
  const dump = Buffer.from(await downloaded.body()).toString("utf8");
  const checksum = createHash("sha256").update(dump).digest("hex");
  const hasSchema = /CREATE TABLE public\.vm_lab_fixture\s*\(/.test(dump);
  const hasData = /COPY public\.vm_lab_fixture \(id, value\) FROM stdin;\r?\n1\s+7\r?\n\\\./.test(dump);
  if (checksum !== item.checksum || !hasSchema || !hasData) {
    throw new Error(`restored target dump mismatch: checksum=${checksum === item.checksum} schema=${hasSchema} data=${hasData}`);
  }
  console.log(`POSTGRES_RESTORE_SCHEMA_AND_ROW=PASS VERIFIED_ARTIFACT=${item.id} SIZE=${item.size} SHA256_MATCH=PASS`);
} finally {
  await browser.close();
}
