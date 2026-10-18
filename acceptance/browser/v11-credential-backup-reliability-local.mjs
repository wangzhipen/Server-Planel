// Local HTTP fixtures only. No production writes, files, or real credentials.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import path from "node:path";
import { mkdirSync } from "node:fs";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = process.env.V11_RELIABILITY_BASE_URL || "http://127.0.0.1:5179";
assert.equal(new URL(baseURL).hostname, "127.0.0.1", "This regression harness must use loopback");
const requested = process.argv.slice(2);
const cases = requested.length ? requested : ["database-failure", "database-success", "database-save-failure", "database-member", "database-missing", "database-host-switch", "backup-failure", "backup-success", "backup-create"];
const artifactDir = process.env.V11_RELIABILITY_ARTIFACT_DIR;
if (artifactDir) mkdirSync(artifactDir, { recursive: true });
const browser = await chromium.launch({ channel: "msedge", headless: true });
let failed = false;

try {
  for (const name of cases) {
    const context = await browser.newContext({ locale: "zh-CN", viewport: { width: 1440, height: 1000 } });
    const page = await context.newPage();
    const pageErrors = [];
    page.setDefaultTimeout(10000);
    page.on("pageerror", error => pageErrors.push(error.message));
    const hostId = "reliability-host";
    const credentialId = `db-mysql-${hostId}`;
    const credential = { id: credentialId, username: "root", password: "original-secret" };
    const originalPolicy = {
      id: "existing-site-policy", name: "Existing backup", source: { id: "site-example.test", kind: "files", hostId, path: "/srv/example" },
      storageId: "local", schedule: "daily", cron: "", retentionCount: 7, maxAgeDays: 7, enabled: true,
    };
    let policy = name === "backup-create" ? undefined : structuredClone(originalPolicy);
    const probeEntered = Promise.withResolvers();
    const releaseProbe = Promise.withResolvers();
    const credentialWrites = [];
    const policyWrites = [];
    const reply = (route, value, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(value) });
    await context.route("**/api/v8/**", async route => {
      const request = route.request();
      const url = new URL(request.url());
      assert.equal(url.origin, new URL(baseURL).origin, "Never send fixture requests to production");
      const method = request.method();
      const body = method === "GET" ? undefined : request.postDataJSON();
      if (url.pathname === "/api/v8/hosts") return reply(route, { success: true, hosts: [{ id: hostId, name: "Regression host", address: "192.0.2.10", connectionMode: "agent", enabled: true }, { id: "another-host", name: "Another host", address: "192.0.2.11", connectionMode: "agent", enabled: true }] });
      if (url.pathname.endsWith("/capabilities")) return reply(route, { success: true, agent: { status: "online", capabilities: ["database_management"] }, system: { os: "linux" }, capabilityMatrix: [{ name: "databases", status: "SUPPORTED" }] });
      if (url.pathname.endsWith("/operations/database")) return reply(route, { success: true, result: { output: "service mysqld active\nversion mysql 8.0.0" } });
      if (url.pathname === "/api/v8/credentials" && method === "GET") return reply(route, { success: true, credentials: name === "database-missing" ? [] : [{ id: credentialId, displayName: credential.username, configured: true }] });
      if (url.pathname.startsWith("/api/v8/credentials") && ["POST", "PATCH"].includes(method)) {
        credentialWrites.push(method);
        if (method === "PATCH" && name === "database-save-failure") return reply(route, { success: false, message: "credential storage unavailable" }, 503);
        if (method === "PATCH" && name === "database-member") return reply(route, { success: false, message: "admin access required" }, 403);
        if (method === "PATCH" && name === "database-missing") return reply(route, { success: false, message: "credential not found" }, 404);
        Object.assign(credential, body);
        if (method === "POST" && name === "database-member") credential.id = "credential-owned-by-member";
        return reply(route, { success: true, credential: { id: credential.id, displayName: credential.username, configured: true } });
      }
      if (url.pathname.endsWith("/database/test") && method === "POST") {
        if (name === "database-host-switch") { probeEntered.resolve(); await releaseProbe.promise; }
        return body.password === "valid-new-secret"
          ? reply(route, { success: true, response: { databases: [] }, source: "agent" })
          : reply(route, { success: false, message: "database operation unavailable" }, 502);
      }
      if (url.pathname.endsWith("/database/databases")) return credential.password === "invalid-secret"
        ? reply(route, { success: false, message: "database operation unavailable" }, 502)
        : reply(route, { success: true, response: { databases: [] }, source: "agent" });
      if (url.pathname.endsWith("/database/users")) return reply(route, { success: true, response: { users: [] }, source: "agent" });
      if (url.pathname === "/api/v8/backups/artifacts") return reply(route, { success: true, artifacts: [] });
      if (url.pathname === "/api/v8/backups/policies" && method === "GET") return reply(route, { success: true, policies: policy ? [policy] : [] });
      if (url.pathname.startsWith("/api/v8/backups/policies/")) {
        policyWrites.push(method);
        if (method === "DELETE") { policy = undefined; return reply(route, { success: true }); }
        if (method === "PATCH") {
          if (name === "backup-failure") return reply(route, { success: false, message: "policy storage unavailable" }, 503);
          policy = { ...policy, ...body, id: originalPolicy.id };
          return reply(route, { success: true, policy });
        }
      }
      if (url.pathname === "/api/v8/backups/policies" && method === "POST") {
        policyWrites.push(method);
        if (name === "backup-create") { policy = { ...body, id: "new-site-policy" }; return reply(route, { success: true, policy }); }
        // The create-after-delete must fail, exposing loss of the old policy.
        return reply(route, { success: false, message: "policy storage unavailable" }, 503);
      }
      return reply(route, { success: false, message: `Unexpected fixture route ${method} ${url.pathname}` }, 500);
    });
    try {
      if (name.startsWith("database-")) {
        await page.goto(`${baseURL}/test-fixtures/reliability.html${name === "database-host-switch" ? `?switchable=1&hostId=${hostId}` : ""}`, { waitUntil: "domcontentloaded" });
        if (name !== "database-missing") await page.getByRole("button", { name: "更换账号", exact: true }).click();
        await page.getByLabel("密码", { exact: true }).fill(name === "database-failure" ? "invalid-secret" : "valid-new-secret");
        await page.getByRole("button", { name: "连接", exact: true }).click();
        if (name === "database-host-switch") {
          await probeEntered.promise;
          await page.getByRole("combobox", { name: "选择主机", exact: true }).selectOption("another-host");
          releaseProbe.resolve();
          await page.getByRole("button", { name: "连接", exact: true }).waitFor();
          await page.waitForTimeout(300);
          assert.deepEqual(credentialWrites, [], "A stale probe saved credentials after the selected host changed");
          assert.equal(credential.password, "original-secret");
        } else if (name === "database-failure") {
          await page.getByText("连接失败", { exact: true }).waitFor();
          assert.equal(credential.password, "original-secret", "Failed connection test overwrote the working credential");
          assert.equal(credentialWrites.length, 0, "A failed test must never persist credentials");
        } else if (name === "database-save-failure") {
          await page.getByText("连接失败", { exact: true }).waitFor();
          assert.equal(credential.password, "original-secret");
          assert.deepEqual(credentialWrites, ["PATCH"], "An unavailable save was retried as a second credential write");
        } else {
          await page.getByRole("button", { name: "更换账号", exact: true }).waitFor();
          assert.equal(credential.password, "valid-new-secret");
          if (name === "database-member") assert.equal(credential.id, "credential-owned-by-member");
          else assert.equal(credential.id, credentialId, "Existing backup credential references must remain valid");
          assert.deepEqual(credentialWrites, ["database-member", "database-missing"].includes(name) ? ["PATCH", "POST"] : ["PATCH"]);
        }
      } else if (name.startsWith("backup-")) {
        await page.goto(`${baseURL}/test-fixtures/reliability.html?component=site-backup`, { waitUntil: "domcontentloaded" });
        const saveLabel = name === "backup-create" ? "开启" : "更新";
        await page.getByRole("button", { name: saveLabel, exact: true }).waitFor();
        await page.locator("select").selectOption("weekly");
        await page.getByRole("button", { name: saveLabel, exact: true }).click();
        if (name === "backup-failure") {
          await page.getByText("保存失败", { exact: true }).waitFor();
          assert.deepEqual(policy, originalPolicy, "A failed schedule update lost the existing policy");
        } else {
          await page.getByText("定时备份已保存", { exact: true }).waitFor();
          assert.equal(policy?.id, name === "backup-create" ? "new-site-policy" : originalPolicy.id);
          assert.equal(policy?.schedule, "weekly");
          assert.equal(policy?.retentionCount, 7);
          assert.equal(policy?.maxAgeDays, 49);
          assert.equal(policy?.source?.id, originalPolicy.source.id);
          assert.equal(policy?.source?.hostId, originalPolicy.source.hostId);
          assert.equal(policy?.source?.path, originalPolicy.source.path);
        }
        assert.deepEqual(policyWrites, [name === "backup-create" ? "POST" : "PATCH"], "Updates must preserve the policy instead of deleting and recreating it");
      } else throw new Error(`Unknown case ${name}`);
      assert.deepEqual(pageErrors, [], "Product components must not throw browser errors");
      if (artifactDir) await page.screenshot({ path: path.join(artifactDir, `${name}.png`), fullPage: true });
      console.log(`PASS ${name}`);
    } catch (error) {
      failed = true;
      console.error(`FAIL ${name}: ${error.message}`);
    } finally {
      releaseProbe.resolve();
      await context.close();
    }
  }
} finally {
  await browser.close();
}
if (failed) process.exitCode = 1;
