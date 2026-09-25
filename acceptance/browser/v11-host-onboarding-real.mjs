import fs from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import process from "node:process";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const expectedAddress = process.env.PANEL_ACCEPTANCE_HOST_ADDRESS || "192.168.64.125";
const expectedFileRoot = process.env.PANEL_ACCEPTANCE_FILE_ROOT || "/tmp/server-panel-acceptance";
const staleFileName = process.env.PANEL_ACCEPTANCE_STALE_FILE_NAME || "";
const staleFileContent = process.env.PANEL_ACCEPTANCE_STALE_FILE_CONTENT || "";
const expectedAgentHostId = process.env.PANEL_ACCEPTANCE_AGENT_HOST_ID || "host-7c863366-a9c8-49f2-95a8-d8b6dabb8a16";
const credentialPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
const loginLines = (await fs.readFile(credentialPath, "utf8")).split(/\r?\n/).map((value) => value.trim()).filter(Boolean);
if (loginLines.length < 2) throw new Error("temporary panel administrator credentials are unavailable");
const [adminUsername, adminPassword] = loginLines;
const sshUsername = (process.env.PANEL_ACCEPTANCE_SSH_USERNAME || "").trim();
const sshPassword = process.env.PANEL_ACCEPTANCE_SSH_PASSWORD || "";
if (!sshUsername || !sshPassword) throw new Error("ephemeral SSH credential environment variables are required");

const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true });
const page = await context.newPage();
const steps = [];
const requests = [];
const responses = [];
const fileSocketFailures = [];
const fileSocketResponses = [];
let credentialPayloadVerified = false;
let hostCredentialReferenceMatches = false;
const suffix = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`;
const hostName = `v11-direct-onboarding-${suffix}`;
let createdHostId = "";
let createdCredentialId = "";
let createdFileName = "";
let fileDirectory = "";

function record(step, detail = "") {
  steps.push({ step, detail });
  console.log(`${step}: PASS${detail ? ` (${detail})` : ""}`);
}

page.on("request", (request) => {
  const url = request.url();
  if (url.includes("/api/v8/") || url.includes("/ws/v8/")) requests.push({ url, method: request.method() });
  if (url.endsWith("/api/v8/credentials") && request.method() === "POST") {
    try {
      const body = request.postDataJSON();
      credentialPayloadVerified = body.username === sshUsername && body.password === sshPassword && !body.privateKey;
    } catch { credentialPayloadVerified = false; }
  }
  if (url.endsWith("/api/v8/hosts") && request.method() === "POST") {
    try { hostCredentialReferenceMatches = request.postDataJSON()?.credentialId === createdCredentialId; }
    catch { hostCredentialReferenceMatches = false; }
  }
});
page.on("requestfailed", (request) => {
  const url = new URL(request.url());
  if (url.pathname.endsWith("/ws/v8/files") && url.searchParams.get("hostId") === createdHostId) {
    fileSocketFailures.push(request.failure()?.errorText || "request failed");
  }
});
page.on("response", (response) => {
  const url = new URL(response.url());
  if (url.pathname.startsWith("/api/v8/")) {
    responses.push({ url: response.url(), method: response.request().method(), status: response.status() });
  }
  if (url.pathname.endsWith("/ws/v8/files") && url.searchParams.get("hostId") === createdHostId) {
    fileSocketResponses.push(response.status());
  }
});

async function api(pathname, options = {}) {
  return page.evaluate(async ({ pathname, options }) => {
    const response = await fetch(pathname, {
      credentials: "include",
      ...options,
      headers: { "content-type": "application/json", ...(options.headers || {}) },
    });
    const text = await response.text();
    let body;
    try { body = JSON.parse(text); } catch { body = { raw: text.slice(0, 500) }; }
    return { status: response.status, body };
  }, { pathname, options });
}

function hostList(body) { return body?.hosts || body?.items || body?.data?.hosts || []; }
function credentialList(body) { return body?.credentials || body?.items || body?.data?.credentials || []; }
function check(condition, message) { if (!condition) throw new Error(message); }
async function expectResponse(urlFragment, method, status = 200) {
  const response = await page.waitForResponse((item) => item.url().includes(urlFragment) && item.request().method() === method, { timeout: 25000 });
  check(response.status() === status, `${method} ${urlFragment} returned HTTP ${response.status()}`);
  return response;
}

async function waitForEditorContent(content) {
  await page.waitForFunction(
    (expected) => Array.from(document.querySelectorAll("textarea")).at(-1)?.value === expected,
    content,
    { timeout: 15000 },
  );
}

async function login() {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 25000 });
  const passwordInput = page.locator('input[type="password"]').first();
  await passwordInput.waitFor({ state: "visible", timeout: 15000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(adminUsername);
  await passwordInput.fill(adminPassword);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForURL((url) => !url.pathname.endsWith("/login"), { timeout: 20000 });
  record("temporary admin login");
}

async function inspectHost(hostId) {
  const response = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}/capabilities`);
  if (response.status !== 200 || response.body?.success === false) {
    const diagnostic = JSON.stringify(response.body).replaceAll(sshPassword, "[redacted]").slice(0, 220);
    throw new Error(`host capabilities returned HTTP ${response.status}: ${diagnostic}`);
  }
  return response.body;
}

async function gotoWorkspace(section) {
  const requestStart = requests.length;
  const responseStart = responses.length;
  const matched = page.waitForResponse((response) => {
    const url = response.url();
    return url.includes(`/api/v8/hosts/${encodeURIComponent(createdHostId)}/`) || url.includes(`/api/v8/hosts/${encodeURIComponent(createdHostId)}?`);
  }, { timeout: 25000 });
  await page.goto(`${baseURL}/app/hosts/${encodeURIComponent(createdHostId)}/${section}`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const primary = await matched;
  await page.waitForTimeout(500);
  const scopedRequests = requests.slice(requestStart).filter((item) => item.url.includes(encodeURIComponent(createdHostId)) && item.url.includes("/api/v8/"));
  const scopedResponses = responses.slice(responseStart).filter((item) => item.url.includes(encodeURIComponent(createdHostId)) && item.url.includes("/api/v8/"));
  check(primary.status() >= 200 && primary.status() < 300, `${section} primary host request returned HTTP ${primary.status()}`);
  check(scopedRequests.length > 0, `${section} issued no V8 request scoped to the selected host`);
  check(scopedResponses.some((item) => item.status >= 200 && item.status < 300), `${section} returned no successful host-scoped V8 response`);
  check(!scopedResponses.some((item) => item.status >= 400), `${section} host-scoped V8 request failed with HTTP ${scopedResponses.filter((item) => item.status >= 400).map((item) => item.status).join(",")}`);
  return { requests: scopedRequests, responses: scopedResponses };
}

async function cleanupFileFixture() {
  if (!createdFileName || !createdHostId || !fileDirectory) return;
  await page.goto(`${baseURL}/app/hosts/${encodeURIComponent(createdHostId)}/files`, { waitUntil: "domcontentloaded", timeout: 20000 });
  const alreadyConnected = page.getByRole("button", { name: /断开|disconnect/i }).first();
  if (!(await alreadyConnected.count())) {
    await page.waitForFunction(
      () => Array.from(document.querySelectorAll("main button")).some((button) => /^(连接|connect)$/i.test(button.innerText.trim()) && !button.disabled),
      null,
      { timeout: 20000 },
    );
    const opened = page.waitForEvent("websocket", { timeout: 20000 });
    await page.getByRole("button", { name: /^连接$|^connect$/i }).first().click();
    const socket = await opened;
    check(socket.url().includes(encodeURIComponent(createdHostId)), "cleanup Files WebSocket used a different hostId");
  }
  const currentPath = page.locator("main").getByText(/^\//).first();
  await currentPath.waitFor({ state: "visible", timeout: 15000 });
  check((await currentPath.innerText()).trim() === fileDirectory, "Files moved away from the acceptance root before fixture cleanup");
  const row = page.getByRole("row").filter({ hasText: createdFileName }).last();
  await row.waitFor({ state: "visible", timeout: 15000 });
  if (await row.count()) {
    await row.locator('input[type="checkbox"]').check();
    await page.getByRole("button", { name: /批量删除|delete/i }).click();
    await page.getByRole("dialog").getByRole("button", { name: /^删除$|^remove$/i }).click();
    await row.waitFor({ state: "detached", timeout: 15000 });
  }
  createdFileName = "";
  record("V8 cleanup file", "temporary file absent from refreshed /tmp listing");
}

try {
  await login();

  const inventoryBefore = await api("/api/v8/hosts");
  check(inventoryBefore.status === 200, `host inventory returned HTTP ${inventoryBefore.status}`);
  const beforeHosts = hostList(inventoryBefore.body);
  const priorAgent = beforeHosts.find((host) => host.id === expectedAgentHostId);
  check(priorAgent && priorAgent.address === expectedAddress && String(priorAgent.connectionMode).toLowerCase() === "agent", "authorized web01 Agent record changed or is missing; refusing duplicate-host test");
  check(!beforeHosts.some((host) => host.name === hostName), "generated host name unexpectedly exists");
  const credentialResult = await api("/api/v8/credentials");
  check(credentialResult.status === 200, `credential inventory returned HTTP ${credentialResult.status}`);
  const credentialIdsBefore = new Set(credentialList(credentialResult.body).map((credential) => credential.id));
  record("preflight inventory", `${beforeHosts.length} hosts; original web01 Agent binding preserved`);

  await page.goto(`${baseURL}/app/hosts`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.getByPlaceholder(/主机|host/i).first().fill(hostName);
  await page.locator("form").first().locator("input").nth(1).fill(expectedAddress);
  const duplicateNotice = page.getByRole("status").filter({ hasText: /192\.168\.64\.125|web01|duplicate|已存在|重复/i });
  await duplicateNotice.waitFor({ state: "visible", timeout: 8000 });
  record("duplicate-address warning", "existing Agent binding was not modified");

  await page.locator("form").first().locator("select").first().selectOption("direct");
  await page.getByRole("button", { name: /新建 SSH 凭据|add SSH credential/i }).click();
  await page.locator('input[autocomplete="username"]').fill(sshUsername);
  await page.locator('input[autocomplete="new-password"]').fill(sshPassword);
  await page.getByRole("button", { name: /保存并选择凭据|save and select credential/i }).click();

  let credentialInventory;
  for (let attempt = 0; attempt < 20; attempt += 1) {
    credentialInventory = await api("/api/v8/credentials");
    const added = credentialList(credentialInventory.body).find((credential) => !credentialIdsBefore.has(credential.id));
    if (added) { createdCredentialId = added.id; break; }
    await page.waitForTimeout(250);
  }
  check(createdCredentialId, "UI did not persist a new SSH credential");
  check(credentialPayloadVerified, "UI did not submit the requested SSH credential fields");
  check(credentialList(credentialInventory.body).every((credential) => !("password" in credential) && !("privateKey" in credential)), "SSH secret fields appeared in credential API response");
  record("dedicated SSH credential saved", "secret absent from API response");

  const hostCreateResponse = expectResponse("/api/v8/hosts", "POST", 201);
  await page.locator("form").first().locator('button[type="submit"]').click();
  await hostCreateResponse;
  let hostsAfter;
  for (let attempt = 0; attempt < 30; attempt += 1) {
    const response = await api("/api/v8/hosts");
    hostsAfter = hostList(response.body);
    const created = hostsAfter.find((host) => host.name === hostName && host.address === expectedAddress);
    if (created) { createdHostId = created.id; break; }
    await page.waitForTimeout(300);
  }
  check(createdHostId, "new Direct host was not persisted by the product form");
  check(hostCredentialReferenceMatches, "host creation did not reference the newly created credential");
  check(!JSON.stringify(hostsAfter.find((host) => host.id === createdHostId)).includes('"password"') && !JSON.stringify(hostsAfter.find((host) => host.id === createdHostId)).includes('"privateKey"'), "SSH secret fields appeared in host inventory response");
  const savedHost = hostsAfter.find((host) => host.id === createdHostId);
  check(String(savedHost.connectionMode).toLowerCase() === "direct", "created host did not retain Direct mode");
  check(!("credentialId" in savedHost), "host inventory unexpectedly exposes an internal credential reference");
  const agentAfter = hostsAfter.find((host) => host.id === expectedAgentHostId);
  check(agentAfter && agentAfter.connectionMode === priorAgent.connectionMode && agentAfter.address === priorAgent.address, "existing Agent host record was rebound or modified");
  const capability = await inspectHost(createdHostId);
  check(String(capability.agent?.status || "").toLowerCase() === "online", `new Direct host connection test did not pass (${String(capability.agent?.status || "unknown")})`);
  const filesCapability = capability.capabilityMatrix?.find((item) => String(item.name).toLowerCase() === "files");
  check(filesCapability?.status === "SUPPORTED", `Direct Files capability was not ready (${String(filesCapability?.status || "missing")}: ${String(filesCapability?.reason || "no reason")})`);
  record("Direct Files capability ready", "server-owned acceptance root advertised by V8 host capabilities");
  const workspacePath = `/hosts/${createdHostId}/overview`;
  let workspaceOpened = page.url().includes(workspacePath);
  if (!workspaceOpened) {
    const automaticNavigation = page
      .waitForURL((url) => url.pathname.includes(workspacePath), { timeout: 2500, waitUntil: "commit" })
      .then(() => true, () => false);
    workspaceOpened = await automaticNavigation;
  }
  if (!workspaceOpened) {
    const hostListResponse = page.waitForResponse((response) => response.url().includes("/api/v8/hosts") && response.request().method() === "GET", { timeout: 20000 });
    await page.goto(`${baseURL}/app/hosts`, { waitUntil: "domcontentloaded", timeout: 20000 });
    const loadedHostList = await hostListResponse;
    check(loadedHostList.status() === 200, `refreshed host list returned HTTP ${loadedHostList.status()}`);
    const hostTitle = page.locator("main").getByText(hostName, { exact: true }).first();
    await hostTitle.waitFor({ state: "visible", timeout: 15000 });
    const hostCard = hostTitle.locator("xpath=../../..");
    const manualNavigation = page
      .waitForURL((url) => url.pathname.includes(workspacePath), { timeout: 15000, waitUntil: "commit" })
      .then(() => true, () => false);
    await hostCard.getByRole("button", { name: /工作台|workspace/i }).click();
    workspaceOpened = await manualNavigation;
  }
  check(workspaceOpened, `workspace navigation failed; browser remained at ${page.url()}`);
  const hostTitle = page.locator("main").getByText(hostName, { exact: true }).first();
  await hostTitle.waitFor({ state: "visible", timeout: 15000 });
  record("host created, connection verified, workspace opened", `${savedHost.connectionMode}; hostId=${createdHostId}`);

  await page.reload({ waitUntil: "domcontentloaded" });
  const persisted = await api("/api/v8/hosts");
  check(hostList(persisted.body).some((host) => host.id === createdHostId), "new host disappeared after refresh");
  await gotoWorkspace("overview");
  check((await page.locator("main").innerText()).includes(hostName), "workspace did not show the selected new host after refresh");
  record("refresh persistence and workspace context");

  for (const section of ["monitoring", "services", "processes", "ports"]) {
    const activity = await gotoWorkspace(section);
    const mainText = await page.locator("main").innerText();
    check(!/permission denied|host not found|connection refused|未授权|主机不存在/i.test(mainText), `${section} showed an access or connectivity failure`);
    record(`${section} workspace`, `hostId=${createdHostId}; V8 requests=${activity.requests.length}; successful responses=${activity.responses.filter((item) => item.status >= 200 && item.status < 300).length}`);
  }

  await gotoWorkspace("terminal");
  const terminalSocket = page.waitForEvent("websocket", { timeout: 20000, predicate: (item) => new URL(item.url()).pathname.endsWith("/ws/v8/terminal") && item.url().includes(encodeURIComponent(createdHostId)) });
  await page.getByRole("button", { name: /连接|connect/i }).first().click();
  const socket = await terminalSocket;
  check(socket.url().includes(encodeURIComponent(createdHostId)), "terminal WebSocket used a different hostId");
  const terminal = page.getByRole("application", { name: /终端输出|terminal output/i });
  await terminal.click();
  await page.keyboard.type("hostname");
  await page.keyboard.press("Enter");
  await page.locator(".xterm-rows").filter({ hasText: "web01-64.125" }).waitFor({ state: "visible", timeout: 20000 });
  record("terminal input and output", "host-scoped V8 WebSocket; hostname command returned the target hostname");
  await page.getByRole("button", { name: /断开|disconnect/i }).first().click();

  await gotoWorkspace("files");
  await page.waitForFunction(
    () => Array.from(document.querySelectorAll("main button")).some((button) => /^(连接|connect)$/i.test(button.innerText.trim()) && !button.disabled),
    null,
    { timeout: 20000 },
  );
  record("Files capability loaded", "connect action enabled by the refreshed host capability query");
  const fileSocketPromise = page
    .waitForEvent("websocket", { timeout: 20000, predicate: (item) => new URL(item.url()).pathname.endsWith("/ws/v8/files") && new URL(item.url()).searchParams.get("hostId") === createdHostId })
    .then((socket) => ({ socket }), (error) => ({ error }));
  await page.getByRole("button", { name: /连接|connect/i }).first().click();
  const fileSocketResult = await fileSocketPromise;
  if (fileSocketResult.error) {
    throw new Error(`Files WebSocket did not open; HTTP statuses=${fileSocketResponses.join(",") || "none"}; network errors=${fileSocketFailures.join(",") || "none"}`);
  }
  const fileSocket = fileSocketResult.socket;
  check(fileSocket.url().includes(encodeURIComponent(createdHostId)), "Files WebSocket used a different hostId");
  const filePathDescription = page.locator("main").getByText(expectedFileRoot, { exact: true });
  await filePathDescription.waitFor({ state: "visible", timeout: 20000 });
  const rootPath = (await filePathDescription.innerText()).trim();
  check(rootPath === expectedFileRoot, `Files root was ${rootPath}, expected the isolated acceptance root`);
  {
    fileDirectory = rootPath;
    if (staleFileName) {
      check(Boolean(staleFileContent), "stale acceptance file cleanup requires its expected content");
      const staleRow = page.getByRole("row").filter({ hasText: staleFileName }).last();
      await staleRow.waitFor({ state: "visible", timeout: 10000 });
      await staleRow.getByRole("button", { name: staleFileName, exact: true }).click();
      await page.locator("textarea").last().waitFor({ state: "visible", timeout: 10000 });
      await waitForEditorContent(staleFileContent);
      record("prior acceptance file read after refresh", "V8 Files returned the exact persisted content");
      await page.getByRole("button", { name: /取消|cancel/i }).last().click();
      await staleRow.locator('input[type="checkbox"]').check();
      await page.getByRole("button", { name: /批量删除|delete/i }).click();
      await page.getByRole("dialog").getByRole("button", { name: /^删除$|^remove$/i }).click();
      await staleRow.waitFor({ state: "detached", timeout: 15000 });
      record("prior acceptance file cleanup", "only the named fixture from the previous run was deleted through V8 Files");
    }
    const createFileButton = page.getByRole("button", { name: /^新建文件$|^new file$/i });
    await createFileButton.click();
    const newRow = page.getByRole("row").filter({ hasText: /new-\d+\.txt/ }).last();
    await newRow.waitFor({ state: "visible", timeout: 10000 });
    const rowText = await newRow.innerText();
    createdFileName = rowText.match(/new-[\w.-]+\.txt/)?.[0] || "";
    check(createdFileName, "new temporary file did not appear in the file listing");
    await newRow.getByRole("button", { name: createdFileName, exact: true }).click();
    const editor = page.locator("textarea").last();
    await editor.fill(`acceptance ${suffix}`);
    await page.getByRole("button", { name: /^保存$|^save$/i }).last().click();
    await editor.waitFor({ state: "hidden", timeout: 10000 });
    await newRow.getByRole("button", { name: createdFileName, exact: true }).click();
    await page.locator("textarea").last().waitFor({ state: "visible", timeout: 10000 });
    await waitForEditorContent(`acceptance ${suffix}`);
    check((await page.locator("textarea").last().inputValue()) === `acceptance ${suffix}`, "file contents did not persist after reopening");
    await page.getByRole("button", { name: /取消|cancel/i }).last().click();
    await newRow.locator('input[type="checkbox"]').check();
    await page.getByRole("button", { name: /批量删除|delete/i }).click();
    await page.getByRole("dialog").getByRole("button", { name: /^删除$|^remove$/i }).click();
    await page.getByRole("button", { name: createdFileName, exact: true }).waitFor({ state: "detached", timeout: 15000 });
    createdFileName = "";
    record("Files temporary write/read/delete", "fixture under /tmp created, reopened, and removed through the file UI");
  }

  const originalCapabilities = await inspectHost(expectedAgentHostId);
  check(String(originalCapabilities.agent?.status || "").toLowerCase() === "online", "original web01 Agent binding did not remain online");
  const scoped = ["terminal", "files", "monitoring", "services", "processes", "ports"].every((section) => requests.some((item) => item.url.includes(encodeURIComponent(createdHostId))));
  check(scoped, "workspace calls were not consistently scoped to the test host");
  record("original Agent remains online", expectedAgentHostId);

  const afterDelete = await api(`/api/v8/hosts/${encodeURIComponent(createdHostId)}`, { method: "DELETE", body: JSON.stringify({ confirm: true }) });
  check(afterDelete.status === 200 && afterDelete.body?.success !== false, `test host cleanup failed (HTTP ${afterDelete.status})`);
  createdHostId = "";
  const deletedCredentialId = createdCredentialId;
  const credentialDelete = await api(`/api/v8/credentials/${encodeURIComponent(deletedCredentialId)}`, { method: "DELETE" });
  check(credentialDelete.status === 200 && credentialDelete.body?.success !== false, `test credential cleanup failed (HTTP ${credentialDelete.status})`);
  createdCredentialId = "";
  record("V8 cleanup", "only this run's host and credential removed");

  const inventoryAfter = await api("/api/v8/hosts");
  const credentialsAfter = await api("/api/v8/credentials");
  check(!hostList(inventoryAfter.body).some((host) => host.name === hostName), "test host remains after cleanup");
  check(!credentialList(credentialsAfter.body).some((credential) => credential.id === deletedCredentialId), "test credential remains after cleanup");
  console.log(JSON.stringify({ result: "PASS_REAL", targetAddress: expectedAddress, steps, generatedHostRemoved: true, generatedCredentialRemoved: true }, null, 2));
} catch (error) {
  console.error(`FAIL_REAL: ${error instanceof Error ? error.message : String(error)}`);
  process.exitCode = 1;
} finally {
  if (createdFileName) {
    try { await cleanupFileFixture(); }
    catch { console.log(`cleanup file: CHECK_REQUIRED (${fileDirectory}/${createdFileName})`); }
  }
  if (createdHostId) {
    const deleted = await api(`/api/v8/hosts/${encodeURIComponent(createdHostId)}`, { method: "DELETE", body: JSON.stringify({ confirm: true }) }).catch(() => ({ status: 0 }));
    if (deleted.status === 200) createdHostId = "";
    else {
      const inventory = await api("/api/v8/hosts").catch(() => ({ body: {} }));
      if (!hostList(inventory.body).some((host) => host.id === createdHostId)) createdHostId = "";
    }
    console.log(`cleanup host: ${createdHostId ? `CHECK_REQUIRED (${createdHostId})` : "PASS"}`);
  }
  if (createdCredentialId && !createdHostId) {
    const deleted = await api(`/api/v8/credentials/${encodeURIComponent(createdCredentialId)}`, { method: "DELETE" }).catch(() => ({ status: 0 }));
    if (deleted.status === 200) createdCredentialId = "";
    console.log(`cleanup credential: ${deleted.status === 200 ? "PASS" : `CHECK_REQUIRED (${createdCredentialId})`}`);
  }
  if (createdFileName && fileDirectory) console.log(`cleanup file: CHECK_REQUIRED (${fileDirectory}/${createdFileName})`);
  await context.close().catch(() => {});
  await browser.close().catch(() => {});
}
