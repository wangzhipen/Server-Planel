import path from "node:path";
import { createRequire } from "node:module";
import process from "node:process";
import crypto from "node:crypto";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const expectedCommit = process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT || "";
const adminUser = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "acceptance-admin";
if (!/^[0-9a-f]{40}$/.test(expectedCommit)) throw new Error("expected commit is required");

function readAdminPassword() {
  return new Promise((resolve, reject) => {
    if (!process.stdin.isTTY) return reject(new Error("temporary admin password must be entered through a TTY"));
    process.stdin.setRawMode(true);
    process.stdin.resume();
    process.stdout.write("BROWSER_INPUT_READY\n");
    let value = "";
    const onData = chunk => {
      value += chunk.toString("utf8");
      if (value.includes("\n") || value.includes("\r")) {
        process.stdin.off("data", onData);
        process.stdin.setRawMode(false);
        process.stdin.pause();
        resolve(value.replace(/[\r\n].*$/s, ""));
      }
    };
    process.stdin.on("data", onData);
  });
}

async function api(page, url, method = "GET", body) {
  return page.evaluate(async ({ url, method, body }) => {
    const response = await fetch(url, {
      method,
      credentials: "include",
      headers: body === undefined ? {} : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    let value = {};
    try { value = await response.json(); } catch { /* status remains useful */ }
    return { status: response.status, body: value };
  }, { url, method, body });
}

function list(body, key) {
  if (Array.isArray(body?.[key])) return body[key];
  if (Array.isArray(body?.data?.[key])) return body.data[key];
  if (Array.isArray(body?.data)) return body.data;
  return [];
}

async function signIn(browser, username, password) {
  const context = await browser.newContext({ ignoreHTTPSErrors: true });
  const page = await context.newPage();
  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await page.locator('input[type="password"]').first().fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForURL(/\/app(?:\/|$)/, { timeout: 20000 });
  return { context, page };
}

async function main(adminPassword) {
  const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
  const suffix = Date.now().toString(36);
  const memberAName = `vmlab-user-a-${suffix}`;
  const memberBName = `vmlab-user-b-${suffix}`;
  const memberAPassword = crypto.randomBytes(18).toString("base64url");
  const memberBPassword = crypto.randomBytes(18).toString("base64url");
  let admin, memberA, memberB;
  let memberAId = "", memberBId = "", credentialId = "";
  const cleanup = [];
  try {
    admin = await signIn(browser, adminUser, adminPassword);
    const [runtime, ready, capacity, images, networks, instances] = await Promise.all([
      api(admin.page, "/api/v8/runtime"),
      api(admin.page, "/ready"),
      api(admin.page, "/api/v8/vmlab/capacity"),
      api(admin.page, "/api/v8/vmlab/images"),
      api(admin.page, "/api/v8/vmlab/networks"),
      api(admin.page, "/api/v8/vmlab/instances"),
    ]);
    const manifest = runtime.body.manifest || runtime.body.runtime || runtime.body.data || runtime.body;
    if (runtime.status !== 200 || manifest.commit !== expectedCommit || ready.status !== 200) throw new Error("deployed runtime identity or ready check did not match");
    if ([capacity, images, networks, instances].some(result => result.status !== 200)) throw new Error("VMLab read API unavailable");
    const cap = capacity.body.capacity || capacity.body;
    const allocatableMemory = Number(cap.memoryTotalBytes) - Number(cap.memoryHostReserveBytes) - Number(cap.memoryCommittedBytes);
    process.stdout.write(`RUNTIME=PASS version=${manifest.version} commit=${manifest.commit} schema=${manifest.schemaVersion}\n`);
    process.stdout.write(`READY_AND_VMLAB_READ=PASS health=200 ready=200 capacity/images/networks/instances=200 executorReady=${capacity.body.executorReady === true}\n`);
    process.stdout.write(`CAPACITY memoryAllocatable=${Math.max(0, allocatableMemory)} bytes minGuest=1073741824 bytes sufficient=${allocatableMemory >= 1073741824} instances=${list(instances.body, "instances").length}\n`);

    await admin.page.goto(`${base}/app/users`, { waitUntil: "domcontentloaded", timeout: 20000 });
    async function createMember(username, password) {
      const form = admin.page.locator("form").first();
      await form.locator("input").nth(0).fill(username);
      await form.locator('input[type="password"]').fill(password);
      await form.locator("select").selectOption("member");
      const responsePromise = admin.page.waitForResponse(response => response.request().method() === "POST" && new URL(response.url()).pathname === "/api/v8/users", { timeout: 12000 });
      await form.locator('button[type="submit"]').click();
      const response = await responsePromise;
      const body = await response.json().catch(() => ({}));
      if (!response.ok() || body.success !== true) throw new Error(`product user create failed with HTTP ${response.status()}`);
    }
    await createMember(memberAName, memberAPassword);
    await createMember(memberBName, memberBPassword);
    const persistedUsers = await api(admin.page, "/api/v8/users");
    const users = list(persistedUsers.body, "users");
    memberAId = users.find(user => user.username === memberAName)?.id || "";
    memberBId = users.find(user => user.username === memberBName)?.id || "";
    if (persistedUsers.status !== 200 || !memberAId || !memberBId) throw new Error("product-created member rows did not persist");
    process.stdout.write("PRODUCT_MEMBER_CREATE=PASS persisted=true\n");

    memberA = await signIn(browser, memberAName, memberAPassword);
    const emptyCredentials = await api(memberA.page, "/api/v8/credentials");
    if (emptyCredentials.status !== 200 || list(emptyCredentials.body, "credentials").length !== 0) throw new Error("new member credential list is not isolated and empty");
    await memberA.page.goto(`${base}/app/hosts`, { waitUntil: "domcontentloaded", timeout: 20000 });
    await memberA.page.locator("main form select").first().selectOption("direct");
    await memberA.page.getByRole("button", { name: /新建 SSH 凭据/ }).click();
    await memberA.page.locator('input[autocomplete="username"]').last().fill("vmtest");
    await memberA.page.locator('input[type="password"]').last().fill(crypto.randomBytes(24).toString("base64url"));
    const credentialResponsePromise = memberA.page.waitForResponse(response => response.request().method() === "POST" && new URL(response.url()).pathname === "/api/v8/credentials", { timeout: 12000 });
    await memberA.page.getByRole("button", { name: /保存并选择凭据/ }).click();
    const credentialResponse = await credentialResponsePromise;
    const credentialBody = await credentialResponse.json().catch(() => ({}));
    credentialId = credentialBody.credential?.id || "";
    if (!credentialResponse.ok() || credentialBody.success !== true || !credentialId) throw new Error(`product credential create failed with HTTP ${credentialResponse.status()}`);
    const ownedCredentials = await api(memberA.page, "/api/v8/credentials");
    if (!list(ownedCredentials.body, "credentials").some(item => item.id === credentialId)) throw new Error("member credential did not persist for owner");
    if ("password" in (credentialBody.credential || {}) || "privateKey" in (credentialBody.credential || {})) throw new Error("credential response disclosed secret material");
    process.stdout.write("OWNED_CREDENTIAL=PASS createdInHostsPage=true persisted=true secretRedacted=true\n");

    memberB = await signIn(browser, memberBName, memberBPassword);
    const otherCredentials = await api(memberB.page, "/api/v8/credentials");
    if (otherCredentials.status !== 200 || list(otherCredentials.body, "credentials").some(item => item.id === credentialId)) throw new Error("another member could list this credential");
    const deniedDelete = await api(memberB.page, `/api/v8/credentials/${encodeURIComponent(credentialId)}`, "DELETE");
    if (deniedDelete.status !== 404 && deniedDelete.status !== 403) throw new Error(`cross-user delete was not denied: HTTP ${deniedDelete.status}`);
    const stillOwned = await api(memberA.page, "/api/v8/credentials");
    if (!list(stillOwned.body, "credentials").some(item => item.id === credentialId)) throw new Error("cross-user request changed the owner credential");
    const memberAVms = await api(memberA.page, "/api/v8/vmlab/instances");
    const memberBVms = await api(memberB.page, "/api/v8/vmlab/instances");
    if (memberAVms.status !== 200 || memberBVms.status !== 200) throw new Error("ordinary-user VMLab list is unavailable");
    process.stdout.write(`CROSS_USER_ISOLATION=PASS credentialList=isolated deleteHTTP=${deniedDelete.status} bothOwnVMLabLists=200\n`);

    const deleteCredential = await api(memberA.page, `/api/v8/credentials/${encodeURIComponent(credentialId)}`, "DELETE");
    if (deleteCredential.status !== 200) throw new Error(`owner credential cleanup failed with HTTP ${deleteCredential.status}`);
    credentialId = "";
    cleanup.push("credential");
  } finally {
    try {
      if (credentialId && memberA?.page) {
        const result = await api(memberA.page, `/api/v8/credentials/${encodeURIComponent(credentialId)}`, "DELETE");
        cleanup.push(`credential-http-${result.status}`);
      }
      if (admin?.page && memberAId) {
        const result = await api(admin.page, `/api/v8/users/${encodeURIComponent(memberAId)}`, "DELETE");
        cleanup.push(`member-a-http-${result.status}`);
      }
      if (admin?.page && memberBId) {
        const result = await api(admin.page, `/api/v8/users/${encodeURIComponent(memberBId)}`, "DELETE");
        cleanup.push(`member-b-http-${result.status}`);
      }
    } finally {
      if (memberA) await memberA.context.close().catch(() => {});
      if (memberB) await memberB.context.close().catch(() => {});
      if (admin) await admin.context.close().catch(() => {});
      await browser.close();
      process.stdout.write(`TEST_FIXTURE_CLEANUP=${cleanup.join(",") || "none-created"}\n`);
    }
  }
}

readAdminPassword().then(main).catch(error => {
  process.stderr.write(String(error.message || error).replace(/(password|token|secret|authorization)\s*[:=]\s*\S+/ig, "$1=[redacted]") + "\n");
  process.exitCode = 1;
});
