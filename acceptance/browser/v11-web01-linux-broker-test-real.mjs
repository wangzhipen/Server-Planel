import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";
import { createHash } from "node:crypto";
import fs from "node:fs";
import { openGuestTerminal, runGuestTerminal } from "./vmlab-terminal-helpers.mjs";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const hostId = process.env.PANEL_ACCEPTANCE_VM_ID || "";
const expectedCommit = String(process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT || "").toLowerCase();
const expectedVersion = process.env.PANEL_ACCEPTANCE_EXPECT_VERSION || "";
const username = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "";
const password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
const binary = process.env.PANEL_ACCEPTANCE_LINUX_TEST_BINARY || "";
const binaryName = path.basename(binary);
if (!hostId || !/^[0-9a-f]{40}$/.test(expectedCommit) || !username || !password || !binary || !/^[A-Za-z0-9._-]{1,80}$/.test(binaryName)) {
  throw new Error("Linux broker acceptance inputs are incomplete or invalid");
}
const localHash = createHash("sha256").update(fs.readFileSync(binary)).digest("hex");
const remotePath = `/home/ubuntu/${binaryName}`;
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext();
const page = await context.newPage();
function note(name, status, detail = "") { console.log(`${name}: ${status}${detail ? ` (${detail})` : ""}`); }
async function api(pathname) {
  return page.evaluate(async pathname => {
    const response = await fetch(pathname, { credentials: "include", cache: "no-store" });
    let body = {};
    try { body = await response.json(); } catch { /* status remains useful */ }
    return { status: response.status, body };
  }, pathname);
}

try {
  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(username);
  await page.locator('input[type="password"]').first().fill(password);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  await page.waitForURL(/\/app(?:\/|$)/, { timeout: 20000 });
  const runtime = await api("/api/v8/runtime");
  const manifest = runtime.body.manifest || runtime.body.runtime || runtime.body.data || runtime.body;
  const actual = String(manifest.commit || "").toLowerCase();
  if (runtime.status !== 200 || !(actual === expectedCommit || (actual.length >= 7 && expectedCommit.startsWith(actual))) || (expectedVersion ? manifest.version !== expectedVersion : !String(manifest.version || "").toLowerCase().includes(expectedCommit.slice(0, 7)))) throw new Error("runtime identity mismatch");
  const host = await api(`/api/v8/hosts/${encodeURIComponent(hostId)}`);
  if (process.env.PANEL_ACCEPTANCE_STATE_ONLY === "1") {
    const [capacityResult, instancesResult, hostsResult] = await Promise.all([api("/api/v8/vmlab/capacity"), api("/api/v8/vmlab/instances"), api("/api/v8/hosts")]);
    const cap = capacityResult.body.capacity || capacityResult.body;
    const instances = instancesResult.body.instances || instancesResult.body.data?.instances || [];
    const hostData = host.body.host || {};
    const safeHost = Object.fromEntries(["id", "name", "enabled", "connectionMode", "status", "state", "os", "address", "port", "lastSeenAt"].filter(key => key in hostData).map(key => [key, hostData[key]]));
    const hostList = hostsResult.body.hosts || hostsResult.body.data?.hosts || [];
    const listedHost = hostList.find(item => item.id === hostId);
    const safeListedHost = listedHost ? Object.fromEntries(["id", "name", "enabled", "connectionMode", "status", "state", "address"].filter(key => key in listedHost).map(key => [key, listedHost[key]])) : null;
    console.log(JSON.stringify({ version: manifest.version, commit: manifest.commit, hostStatus: host.status, host: safeHost, hostsStatus: hostsResult.status, listedHost: safeListedHost, capacityStatus: capacityResult.status, capacity: { cpuTotal: cap.cpuTotal, cpuHostReserve: cap.cpuHostReserve, cpuCommitted: cap.cpuCommitted, memoryTotalBytes: cap.memoryTotalBytes, memoryHostReserveBytes: cap.memoryHostReserveBytes, memoryCommittedBytes: cap.memoryCommittedBytes, diskTotalBytes: cap.diskTotalBytes, diskHostReserveBytes: cap.diskHostReserveBytes, diskCommittedBytes: cap.diskCommittedBytes }, instancesStatus: instancesResult.status, instances: instances.map(item => ({ id: item.id, hostId: item.hostId, userId: item.userId, name: item.name, vcpu: item.vcpu, memoryBytes: item.memoryBytes, diskBytes: item.diskBytes, state: item.state })) }));
    process.exit(0);
  }
  if (host.status !== 200 || host.body.host?.id !== hostId || String(host.body.host.connectionMode).toLowerCase() !== "direct") throw new Error("test target Host is unavailable or not Direct SSH");
  note("runtime and VM identity", "PASS", `${manifest.version}; ${hostId}`);

  if (process.env.PANEL_ACCEPTANCE_CAPACITY_ONLY === "1") {
    const [capacityResult, instancesResult] = await Promise.all([api("/api/v8/vmlab/capacity"), api("/api/v8/vmlab/instances")]);
    const cap = capacityResult.body.capacity || capacityResult.body;
    const instances = instancesResult.body.instances || instancesResult.body.data?.instances || [];
    const cpuAvailable = Math.max(0, Number(cap.cpuTotal) - Number(cap.cpuHostReserve) - Number(cap.cpuCommitted));
    const memoryAvailable = Math.max(0, Number(cap.memoryTotalBytes) - Number(cap.memoryHostReserveBytes) - Number(cap.memoryCommittedBytes));
    const diskAvailable = Math.max(0, Number(cap.diskTotalBytes) - Number(cap.diskHostReserveBytes) - Number(cap.diskCommittedBytes));
    if (capacityResult.status !== 200 || instancesResult.status !== 200) throw new Error("VMLab capacity or instance inventory is unavailable");
    console.log(JSON.stringify({ version: manifest.version, commit: manifest.commit, capacity: { cpuTotal: cap.cpuTotal, cpuHostReserve: cap.cpuHostReserve, cpuCommitted: cap.cpuCommitted, cpuAvailable, memoryTotalBytes: cap.memoryTotalBytes, memoryHostReserveBytes: cap.memoryHostReserveBytes, memoryCommittedBytes: cap.memoryCommittedBytes, memoryAvailable, diskTotalBytes: cap.diskTotalBytes, diskHostReserveBytes: cap.diskHostReserveBytes, diskCommittedBytes: cap.diskCommittedBytes, diskAvailable }, instances: instances.map(item => ({ id: item.id, ownerId: item.ownerId, vcpu: item.vcpu, memoryBytes: item.memoryBytes, diskBytes: item.diskBytes, state: item.state })) }));
    process.exit(0);
  }

  if (process.env.PANEL_ACCEPTANCE_DIAGNOSE_ONLY === "1") {
    await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/files`, { waitUntil: "domcontentloaded", timeout: 20000 });
    const opened = page.waitForEvent("websocket", { timeout: 25000, predicate: socket => {
      const url = new URL(socket.url());
      return url.pathname === "/ws/v8/files" && url.searchParams.get("hostId") === hostId;
    } });
    await page.getByRole("button", { name: /连接|connect/i }).first().click();
    await opened;
    await page.getByText(/已连接|connected/i).first().waitFor({ state: "visible", timeout: 15000 });
    const fileView = await page.getByRole("main").innerText();
    note("read-only Files listing", "PASS", fileView.includes(binaryName) ? "test file is listed in the active Files root" : "test file is not listed in the active Files root");
    const terminal = await openGuestTerminal(page, base, hostId);
    const diagnosticsCommand = `printf 'proxy_var_names='; env | cut -d= -f1 | grep -iE '^(http|https|all)_proxy$' | tr '\\n' ',' || true; printf ' docker_unit_proxy='; if sudo -n systemctl show docker.service --property=Environment --value 2>/dev/null | grep -qi proxy; then printf present; else printf absent_or_unreadable; fi; printf ' mirror_via_environment='; curl -sS -o /dev/null -w '%{http_code}' --connect-timeout 5 --max-time 10 https://docker.m.daocloud.io/v2/ 2>/dev/null || true; printf ' mirror_direct='; curl --noproxy '*' -sS -o /dev/null -w '%{http_code}' --connect-timeout 5 --max-time 12 https://docker.m.daocloud.io/v2/ 2>/dev/null || true; printf ' dockerhub_direct='; curl --noproxy '*' -sS -o /dev/null -w '%{http_code}' --connect-timeout 5 --max-time 12 https://registry-1.docker.io/v2/ 2>/dev/null || true; printf ' docker_server='; sudo -n docker info --format '{{.ServerVersion}}' 2>/dev/null || true; printf ' public_ecr='; curl --noproxy '*' -sS -o /dev/null -w '%{http_code}' --connect-timeout 5 --max-time 10 https://public.ecr.aws/v2/ 2>/dev/null || true; printf ' public_ecr_manifest='; timeout 18s sudo -n docker manifest inspect public.ecr.aws/nginx/nginx:1.27.1 >/dev/null 2>&1; printf '%s' "$?"`;
    const diagnostics = await runGuestTerminal(page, terminal, diagnosticsCommand, 60000);
    note("product Terminal registry diagnostics", "PASS", diagnostics.exitCode === 0 ? "read-only commands completed" : `exit=${diagnostics.exitCode}`);
    console.log(JSON.stringify({ version: manifest.version, commit: manifest.commit, hostId, fileListed: fileView.includes(binaryName), diagnosticExitCode: diagnostics.exitCode, diagnostics: diagnostics.output }));
  } else {
    await page.goto(`${base}/app/hosts/${encodeURIComponent(hostId)}/files`, { waitUntil: "domcontentloaded", timeout: 20000 });
    const opened = page.waitForEvent("websocket", { timeout: 25000, predicate: socket => {
      const url = new URL(socket.url());
      return url.pathname === "/ws/v8/files" && url.searchParams.get("hostId") === hostId;
    } });
    await page.getByRole("button", { name: /连接|connect/i }).first().click();
    await opened;
    const uploadLabel = page.getByRole("main").locator("label").filter({ hasText: /上传|upload/i });
    const uploadCount = await uploadLabel.count();
    if (uploadCount !== 1) throw new Error(`Files product upload label count is ${uploadCount}`);
    const uploadedName = page.getByRole("main").getByText(binaryName, { exact: true }).first();
    if (!await uploadedName.count()) {
      const chooserPromise = page.waitForEvent("filechooser", { timeout: 10000 });
      await uploadLabel.click();
      const chooser = await chooserPromise;
      await chooser.setFiles(binary);
      await uploadedName.waitFor({ state: "visible", timeout: 20000 });
      const progressRow = uploadedName.locator("xpath=..");
      let progress = "";
      const deadline = Date.now() + 180000;
      while (Date.now() < deadline) {
        progress = await progressRow.innerText().catch(() => "");
        if (/已完成|completed/i.test(progress)) break;
        if (/failed|失败|timeout|超时|拒绝|不可用/i.test(progress)) throw new Error(`Files reported upload failure: ${progress.slice(-400)}`);
        await page.waitForTimeout(500);
      }
      if (!/已完成|completed/i.test(progress)) throw new Error(`Files upload did not finish within three minutes: ${progress.slice(-400)}`);
      await page.getByRole("main").getByRole("row").filter({ hasText: binaryName }).waitFor({ state: "visible", timeout: 20000 });
    }
    note("product Files upload", "PASS", `${binaryName}; ${localHash}`);

    const terminal = await openGuestTerminal(page, base, hostId);
    const command = `sudo -n chmod 0700 '${remotePath}' && printf 'file_sha256=' && sudo -n sha256sum '${remotePath}' && sudo -n '${remotePath}' -test.run '^TestProtectedProjectDataDirectoryAllowsOnlyRootOwnedStickyData$' -test.v`;
    const result = await runGuestTerminal(page, terminal, command, 120000);
    if (result.exitCode !== 0 || !result.output.includes(localHash) || !result.output.includes("--- PASS: TestProtectedProjectDataDirectoryAllowsOnlyRootOwnedStickyData") || !result.output.includes("PASS")) {
      throw new Error(`Linux broker regression test did not pass: ${JSON.stringify(result).slice(0, 1500)}`);
    }
    note("Linux root-owned sticky-data regression", "PASS", "executed on the guest through the product Terminal");
    console.log(JSON.stringify({ version: manifest.version, commit: manifest.commit, hostId, binaryName, sha256: localHash, test: "TestProtectedProjectDataDirectoryAllowsOnlyRootOwnedStickyData", output: result.output }));
  }
} catch (error) {
  note("acceptance", "FAIL", String(error?.message || error));
  process.exitCode = 1;
} finally {
  await context.close();
  await browser.close();
}
